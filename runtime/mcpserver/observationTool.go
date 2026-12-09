// observationTool.go registers the read-only observation_get tool.
//
// 这是「只获取变化」的那一个工具：mode=delta 返回 since 之后的净变化
// （服务端已按策略滤掉噪声），mode=state 返回各路径的当前值。
//
// 为什么值得单独说：不指定 paths 时，一次 tick 的几十条行为/器官变化会把
// 预算（默认 12 条）占满，真正想看的「体力」根本挤不进来——实测过。
// 所以必须支持路径过滤，并且显式 limit 能覆盖预算。
package mcpserver

import (
	"context"
	"fmt"
	"strings"

	nekomcp "github.com/RuiCat/Neko/mcp"
	"github.com/RuiCat/Neko/neko/observation"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// MaxObservationEntities 是一次最多查多少个 scope。
	MaxObservationEntities = 20
	// MaxObservationLimit 是单 scope 一次最多返回多少条（显式 limit 的上限）。
	MaxObservationLimit = 200
)

type observationArgs struct {
	Entity   string   `json:"entity,omitempty" jsonschema:"单个实体ID；与 entities 合并去重"`
	Entities []string `json:"entities,omitempty" jsonschema:"一次读多个实体的变化（≤20 个）；与 entity 合并去重"`
	Scope    string   `json:"scope,omitempty" jsonschema:"scope（优先于 entity），如 entity:<实体ID>"`
	Since    int64    `json:"since,omitempty" jsonschema:"只返回 seq > since 的变化；单 scope 用"`
	// SinceByScope 是每 scope 各自的游标：多实体时用它，避免调用方把
	// 一组游标拼成一个数字（拼错就漏事件或重复读）。
	SinceByScope map[string]int64 `json:"since_by_scope,omitempty" jsonschema:"每个 scope 各自的游标（多实体时用）；优先于 since"`
	Mode         string           `json:"mode,omitempty" jsonschema:"delta（默认，变化流）或 state（当前值投影）"`
	Paths        []string         `json:"paths,omitempty" jsonschema:"只保留这些路径前缀下的变化（点号边界），如 [\"角色状态\"]；空表示全部"`
	Limit        int              `json:"limit,omitempty" jsonschema:"单 scope 一次最多返回多少条（默认用策略预算 12，可覆盖到 200）"`
}

// addObservationTool registers the read-only observation reader.
func (s *Server) addObservationTool(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "observation_get",
		Description: "读取变化流（「只拿变更」用这个，不要去轮询 entity_state_get）。" +
			"mode=delta 返回 since 之后值得推送的净变化（服务端已按策略滤掉噪声、合并同路径）；" +
			"mode=state 返回各路径当前值。entities[] 可一次查多个实体，" +
			"paths[] 只看关心的字段（强烈建议：不过滤时预算会被行为/器官噪声占满）。" +
			"返回值带 cursors 映射，下次原样回传给 since_by_scope 即可续读，不必自己算游标。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args observationArgs) (*mcp.CallToolResult, any, error) {
		scopes, err := args.scopes(ctx, s)
		if err != nil {
			return fail("%s", err)
		}
		policy := s.ObservationPolicy()
		bus := s.observations
		if bus == nil {
			return fail("观察流未启用")
		}
		limit := args.Limit
		if limit <= 0 {
			limit = 0 // 用策略预算
		}
		if limit > MaxObservationLimit {
			return fail("limit 最大 %d（给了 %d）", MaxObservationLimit, limit)
		}

		// 单 scope 且 mode=state：保持老形状 {ok, scope, version, entries, truncated}。
		// 老调用方（含仓库里的测试与 REST 契约）读的是顶层 entries。
		if len(scopes) == 1 && strings.TrimSpace(args.Mode) == "state" {
			scope := scopes[0]
			entries, version, truncated := observation.State(bus, scope, policy)
			if len(args.Paths) > 0 {
				entries = filterEntries(entries, args.Paths)
			}
			if entries == nil {
				entries = []observation.StateEntry{}
			}
			return jsonResult(map[string]any{
				"ok": true, "scope": scope, "version": version,
				"entries": entries, "truncated": truncated,
			})
		}

		// 单 scope 保持老形状：{scope, version, since, cursor, events, ...}
		if len(scopes) == 1 {
			scope := scopes[0]
			since := args.sinceFor(scope)
			selection := observation.SelectWith(bus, scope, observation.SelectOptions{
				Since: since, Limit: limit, Paths: args.Paths,
			}, policy)
			events := selection.Events
			if events == nil {
				// 空结果给 []，不给 null：调用方（尤其是模型）会把 null
				// 当成「出错了」而不是「这段时间没有变化」。
				events = []observation.Event{}
			}
			return jsonResult(map[string]any{
				"ok": true, "scope": scope, "version": selection.Version,
				"since": since, "cursor": selection.Cursor,
				"events": events, "truncated": selection.Truncated,
				"dropped": selection.Dropped,
			})
		}

		// 多 scope（或多实体 state）：每个 scope 各一份，外加一张游标表。
		results := make([]map[string]any, 0, len(scopes))
		cursors := make(map[string]int64, len(scopes))
		state := strings.TrimSpace(args.Mode) == "state"
		for _, scope := range scopes {
			if state {
				entries, version, truncated := observation.State(bus, scope, policy)
				if len(args.Paths) > 0 {
					entries = filterEntries(entries, args.Paths)
				}
				cursors[scope] = version
				results = append(results, map[string]any{
					"scope": scope, "version": version,
					"entries": entries, "truncated": truncated,
				})
				continue
			}
			since := args.sinceFor(scope)
			selection := observation.SelectWith(bus, scope, observation.SelectOptions{
				Since: since, Limit: limit, Paths: args.Paths,
			}, policy)
			cursors[scope] = selection.Cursor
			events := selection.Events
			if events == nil {
				events = []observation.Event{}
			}
			results = append(results, map[string]any{
				"scope": scope, "since": since, "cursor": selection.Cursor,
				"version": selection.Version, "events": events,
				"truncated": selection.Truncated, "dropped": selection.Dropped,
			})
		}
		return jsonResult(map[string]any{
			"ok": true, "mode": map[bool]string{true: "state", false: "delta"}[state],
			"results": results, "cursors": cursors,
			"提示": "把 cursors 原样回传给 since_by_scope 即可续读",
		})
	})
}

// scopes 把 entity/entities/scope 归一化成 scope 列表，并逐个校验权限。
//
// 越权的实体直接报错而不是静默跳过：观察流是「这个人发生了什么」，
// 静默返回空会让调用方以为她这段时间没有变化。
func (a observationArgs) scopes(ctx context.Context, s *Server) ([]string, error) {
	list := dedupeStrings(append(append([]string(nil), a.Entities...), a.Entity))
	if strings.TrimSpace(a.Scope) != "" {
		list = append([]string{strings.TrimSpace(a.Scope)}, list...)
		list = dedupeStrings(list)
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("需要 entity / entities / scope 之一")
	}
	if len(list) > MaxObservationEntities {
		return nil, fmt.Errorf("一次最多查 %d 个实体（给了 %d 个）", MaxObservationEntities, len(list))
	}
	scopes := make([]string, 0, len(list))
	for _, item := range list {
		scope := item
		if !observation.IsEntityScope(scope) {
			scope = observation.ScopeForEntity(item)
		}
		entityID := observation.EntityOfScope(scope)
		// 观察流只按实体 scope 读。没有 router 时 checkEntityAccess 会放行一切
		// （它分不清「世界物件」和「别人的角色」），所以这里补一层绑定判定：
		// 宁可在测试环境更严，也不能让「查别人的变化」变成静默空结果。
		if s.router == nil {
			if principal, ok := nekomcp.PrincipalFrom(ctx); ok && principal.HasEntity() && !principal.Binds(entityID) {
				return nil, fmt.Errorf("无权读取实体 %q 的变化（这把凭据绑定的是 %s）",
					entityID, strings.Join(principal.BoundEntities(), "、"))
			}
		} else if err := s.checkEntityAccess(ctx, entityID); err != nil {
			return nil, err
		}
		scopes = append(scopes, scope)
	}
	return scopes, nil
}

// sinceFor 取某个 scope 的游标：since_by_scope 优先，其次 since。
func (a observationArgs) sinceFor(scope string) int64 {
	if value, ok := a.SinceByScope[scope]; ok {
		return value
	}
	// 也接受不带 "entity:" 前缀的 key，省得调用方两套写法都得试。
	if value, ok := a.SinceByScope[observation.EntityOfScope(scope)]; ok {
		return value
	}
	return a.Since
}

// filterEntries 按路径前缀过滤 state 投影。
func filterEntries(entries []observation.StateEntry, paths []string) []observation.StateEntry {
	out := make([]observation.StateEntry, 0, len(entries))
	for _, entry := range entries {
		if observation.MatchPath(entry.Path, paths) {
			out = append(out, entry)
		}
	}
	return out
}
