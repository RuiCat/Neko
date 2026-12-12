package mcpserver

// entity_state_set_batch 的工具层。

import (
	"context"
	"sort"

	nekomcp "github.com/RuiCat/Neko/mcp"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RuiCat/Neko/neko/observation"
)

type batchSetArgs struct {
	// Entries 是写入列表。
	Entries []struct {
		Entity string `json:"entity" jsonschema:"实体ID"`
		Path   string `json:"path" jsonschema:"点分路径"`
		Value  any    `json:"value" jsonschema:"值（JSON 或纯文本）"`
	} `json:"entries" jsonschema:"写入列表，按顺序不保证执行顺序（内部按实体+路径排序）"`
	// DryRun 只校验不写。
	DryRun bool `json:"dryRun,omitempty" jsonschema:"填 true 只校验并回报将要写入的值，不落盘"`
}

func (s *Server) addBatchWriteTool(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "entity_state_set_batch",
		Description: "一次写入多个实体的多个路径，持着状态锁完成——写入期间不会插进一次 tick。" +
			"先全部校验再全部写入：任何一条不合法（实体不存在、路径无效、值越界）整批放弃，零写入。" +
			"多角色同时改值（如「两人一起被叫醒」）用它，不要连着调两次 entity_state_set。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args batchSetArgs) (*mcp.CallToolResult, any, error) {
		if len(args.Entries) == 0 {
			return fail("entries 不能为空")
		}
		entries := make([]BatchWriteEntry, 0, len(args.Entries))
		for _, raw := range args.Entries {
			entries = append(entries, BatchWriteEntry{
				Entity: raw.Entity, Path: raw.Path, Value: parseValueForBatch(raw.Value),
			})
		}

		// 可见性：多实体凭据只允许写自己绑定的实体。没有实体绑定的凭据
		// （如纯脚本用的 key）不受限，行为与 entity_state_set 一致。
		var bound func(string) bool
		if principal, ok := nekomcp.PrincipalFrom(ctx); ok && principal.HasEntity() {
			bound = principal.Binds
		}

		// 共享实体（世界/场景）对普通凭据只读——批写同样要拦，
		// 否则「一条一条写被拦、批量写能过」就成了绕过口子。
		for _, entry := range entries {
			if writeErr := s.checkEntityWrite(ctx, entry.Entity); writeErr != nil {
				return fail("%s", writeErr)
			}
		}

		plan, err := s.ValidateBatch(entries, bound)
		if err != nil {
			return fail("%s", err.Error())
		}

		entities := make([]string, 0, len(plan.Stores))
		seen := map[string]bool{}
		for _, entry := range plan.Entries {
			if !seen[entry.Entity] {
				seen[entry.Entity] = true
				entities = append(entities, entry.Entity)
			}
		}
		sort.Strings(entities)

		if args.DryRun {
			writes := make([]map[string]any, 0, len(plan.Entries))
			for _, entry := range plan.Entries {
				writes = append(writes, map[string]any{
					"entity": entry.Entity, "path": entry.Path, "value": entry.Value,
				})
			}
			return jsonResult(map[string]any{
				"dryRun": true, "validated": len(plan.Entries), "entities": entities,
				"stores": len(plan.Stores), "writes": writes,
				"提示": "这是校验结果（值已按模板 clamp）。去掉 dryRun 执行写入。",
			})
		}

		changes, err := s.ApplyBatch(plan)
		if err != nil {
			return fail("%s", err.Error())
		}
		// 观察流：一次批写按实体分别推送，订阅方看到的是各实体的净变化。
		for _, entityID := range entities {
			scoped := make([]observation.Change, 0, len(changes))
			for i, entry := range plan.Entries {
				if entry.Entity == entityID && i < len(changes) {
					scoped = append(scoped, changes[i])
				}
			}
			if len(scoped) > 0 {
				s.observeDirect(entityID, scoped, "batch")
			}
		}

		writes := make([]map[string]any, 0, len(plan.Entries))
		for _, entry := range plan.Entries {
			writes = append(writes, map[string]any{
				"entity": entry.Entity, "path": entry.Path, "value": entry.Value,
			})
		}
		return jsonResult(map[string]any{
			"written": len(changes), "entities": entities,
			"stores": len(plan.Stores), "writes": writes,
		})
	})
}

// parseValueForBatch 让批写的值走与 entity_state_set 相同的解析规则。
//
// 不另写一份解析：直接调 parseValue，两个工具对「"100" 是数字还是文本」
// 必须给出同一个答案，否则同一个值经不同入口写进去会变成两种类型。
func parseValueForBatch(raw any) any {
	text, ok := raw.(string)
	if !ok {
		return raw
	}
	return parseValue(text)
}
