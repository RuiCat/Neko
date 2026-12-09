// batchQuery.go 是「一次调用读多个目标」的实现。
//
// 为什么需要它：模型问「猫猫和梦梦各自的体力和饥饿」时，单目标工具要调
// 4 次（2 实体 × 2 路径）。每次调用都是一轮往返 + 一段上下文，而答案本来
// 只是一张两行两列的表。批量读把这件事压成一次调用。
//
// 三条原则：
//
//  1. **部分失败不算失败**：某个实体不存在/无权，记进 errors 并继续读其余的。
//     批量查询的价值就是「一次尽量多拿」，因为一条坏数据整体报错等于白跑。
//  2. **越权不静默**：无权的实体必须出现在 errors 里，不能悄悄跳过——
//     静默跳过会让调用方以为「查过了，没数据」。
//  3. **总量有上限**：实体数、路径数、返回条数都有硬上限。批量接口最容易
//     被误用成「把整个库拉出来」，那会把上下文一次撑爆。
package mcpserver

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/RuiCat/Neko/config"
	nekomcp "github.com/RuiCat/Neko/mcp"
	"github.com/RuiCat/Neko/neko/entity"
)

const (
	// MaxBatchEntities 是一次批量读的实体数上限。
	MaxBatchEntities = 50
	// MaxBatchPaths 是一次批量读的路径数上限。
	MaxBatchPaths = 50
	// MaxBatchQueries 是一次 entity_query 的查询条数上限。
	MaxBatchQueries = 20
	// MaxBatchRows 是 entity_query 批量时的返回总条数上限。
	MaxBatchRows = 200
)

// batchRead 是归一化之后的批量读请求。
type batchRead struct {
	entities    []string
	paths       []string
	diagnostics string
}

// single 报告这次请求是不是「一个实体一个路径」——那种情况返回老形状，
// 不破坏已按旧格式写的调用方。
func (b batchRead) single() bool {
	return len(b.entities) == 1 && len(b.paths) == 1
}

// normalize 把 Entity/Entities 与 Path/Paths 合并去重。
func (a entityGetArgs) normalize() (batchRead, error) {
	entities := dedupeStrings(append(append([]string(nil), a.Entities...), a.Entity))
	paths := dedupeStrings(append(append([]string(nil), a.Paths...), a.Path))
	if len(entities) == 0 {
		return batchRead{}, fmt.Errorf("缺少 entity 或 entities")
	}
	if len(entities) > MaxBatchEntities {
		return batchRead{}, fmt.Errorf("一次最多读 %d 个实体（给了 %d 个）", MaxBatchEntities, len(entities))
	}
	if len(paths) > MaxBatchPaths {
		return batchRead{}, fmt.Errorf("一次最多读 %d 个路径（给了 %d 个）", MaxBatchPaths, len(paths))
	}
	return batchRead{entities: entities, paths: paths, diagnostics: a.Diagnostics}, nil
}

// storeFor 取某个实体「自己的视图」（它自己的库 + 全局库）。
//
// 为什么不能一律用 resolveStore：那个视图只覆盖**主实体**的库 + 全局库。
// 一把凭据绑了猫猫和梦梦时，梦梦的数据在她自己的库里，用主视图查就是
// 「实体不存在」——实测踩过。按 id 取它自己的视图才对。
//
// 只有绑定在自己名下的实体才这样取；其余（世界物件）走默认视图，
// 因为默认视图已经包含全局库，而且越权的 id 会在 checkEntityAccess 被拦。
func (s *Server) storeFor(ctx context.Context, id string) entity.Store {
	fallback := s.resolveStore(ctx)
	if s.router == nil {
		return fallback
	}
	principal, ok := nekomcp.PrincipalFrom(ctx)
	if !ok || !principal.Binds(id) {
		return fallback
	}
	return s.router.View(id)
}

// queryStores 返回一次查询要扫的全部库：默认视图 + 每个绑定实体自己的视图。
//
// 单实体凭据只返回一个库（和以前一样）；多实体凭据要扫全部，否则
// `[*]` 这类查询会漏掉其它角色的数据。
func (s *Server) queryStores(ctx context.Context) []entity.Store {
	primary := s.resolveStore(ctx)
	if s.router == nil {
		return []entity.Store{primary}
	}
	principal, ok := nekomcp.PrincipalFrom(ctx)
	if !ok {
		return []entity.Store{primary}
	}
	stores := []entity.Store{primary}
	for _, id := range principal.BoundEntities() {
		view := s.router.View(id)
		// 主实体的视图就是 primary，别重复扫。
		if view == primary {
			continue
		}
		stores = append(stores, view)
	}
	return stores
}

// readBatch 读一批实体。返回值形状：
//
//	单实体单路径：{"实体","路径","值"}          （与旧版一致）
//	其它：        {"count","results":[…],"errors":[…]}
func (s *Server) readBatch(ctx context.Context, req batchRead) map[string]any {
	// 单目标走老路径：形状不变，老调用方不用改。
	if req.single() {
		payload, err := s.readOne(ctx, s.storeFor(ctx, req.entities[0]), req.entities[0], req.paths[0])
		if err != nil {
			return map[string]any{"count": 0, "results": []any{}, "errors": []map[string]any{
				{"entity": req.entities[0], "error": err.Error()},
			}}
		}
		return payload
	}

	results := make([]map[string]any, 0, len(req.entities))
	failures := make([]map[string]any, 0)
	for _, id := range req.entities {
		if err := s.checkEntityAccess(ctx, id); err != nil {
			failures = append(failures, map[string]any{"entity": id, "error": err.Error()})
			continue
		}
		// 每个实体用自己的视图取：多实体凭据下它们各自在不同的库里。
		ent := s.storeFor(ctx, id).Get(id)
		if ent == nil {
			failures = append(failures, map[string]any{"entity": id, "error": "实体不存在"})
			continue
		}
		row := map[string]any{"entity": ent.ID, "type": ent.Type}
		if len(req.paths) == 0 {
			row["data"] = ent.Snapshot()
		} else {
			values := make(map[string]any, len(req.paths))
			missing := make([]string, 0)
			for _, path := range req.paths {
				value, err := ent.Get(path)
				if err != nil {
					missing = append(missing, path)
					continue
				}
				values[path] = value
			}
			row["values"] = values
			if len(missing) > 0 {
				// 「这个字段这个实体没有」是正常情况（不同角色模板可能不同），
				// 明说缺哪些，比返回 null 让调用方猜要清楚。
				row["missing"] = missing
			}
		}
		results = append(results, row)
	}

	payload := map[string]any{
		"count":     len(results),
		"requested": len(req.entities),
		"results":   results,
	}
	if len(failures) > 0 {
		payload["errors"] = failures
	}
	return payload
}

// readOne 读单实体单路径（保持旧返回形状）。
func (s *Server) readOne(ctx context.Context, store entity.Store, id, path string) (map[string]any, error) {
	if err := s.checkEntityAccess(ctx, id); err != nil {
		return nil, err
	}
	ent := store.Get(id)
	if ent == nil {
		return nil, fmt.Errorf("实体 '%s' 不存在。可用: %s", id, jsonString(s.entityIDs(ctx)))
	}
	value, err := ent.Get(path)
	if err != nil {
		return nil, fmt.Errorf("路径 '%s' 不存在（实例和模板都没有）", path)
	}
	return map[string]any{"实体": ent.ID, "路径": path, "值": value}, nil
}

// runQueries 执行多条查询并取并集（按实体 id 去重）。
//
// 去重是必要的：`角色:猫猫` 与 `角色:*` 会同时命中同一个实体，
// 不去重就会出现重复行，调用方还得自己再滤一遍。
func (s *Server) runQueries(ctx context.Context, queries []string, limit int) (map[string]any, error) {
	seen := map[string]bool{}
	order := make([]string, 0)
	byID := map[string]*entity.Entity{}

	stores := s.queryStores(ctx)
	perQuery := make([]map[string]any, 0, len(queries))
	for _, query := range queries {
		// 每条查询扫一遍全部可见库，再按 id 去重——多实体凭据的
		// 角色分散在不同库里，只扫主视图会漏。
		matched := make([]*entity.Entity, 0)
		seenMatch := map[string]bool{}
		for _, one := range stores {
			hits, err := one.Query(query)
			if err != nil {
				return nil, fmt.Errorf("查询 %q 失败: %w", query, err)
			}
			for _, ent := range hits {
				if seenMatch[ent.ID] {
					continue
				}
				seenMatch[ent.ID] = true
				matched = append(matched, ent)
			}
		}
		hit := make([]string, 0, len(matched))
		for _, ent := range matched {
			// 多实体凭据只能看自己绑定的那些；越权命中也算「没查到」，
			// 但要在 per_query 里标出条数，免得调用方以为真的空。
			if err := s.checkEntityAccess(ctx, ent.ID); err != nil {
				continue
			}
			hit = append(hit, ent.ID)
			if !seen[ent.ID] {
				seen[ent.ID] = true
				order = append(order, ent.ID)
				byID[ent.ID] = ent
			}
		}
		perQuery = append(perQuery, map[string]any{
			"query": query, "matched": len(matched), "visible": len(hit),
		})
	}

	if limit <= 0 || limit > MaxBatchRows {
		limit = MaxBatchRows
	}
	truncated := false
	if len(order) > limit {
		order = order[:limit]
		truncated = true
	}
	sort.Strings(order)

	cfg := config.Current()
	rows := make([]map[string]any, 0, len(order))
	for _, id := range order {
		ent := byID[id]
		rows = append(rows, map[string]any{
			"id": ent.ID, "type": ent.Type, "keys": ent.Keys,
			cfg.StateGroup:           ent.GetOrNone(cfg.StateGroup),
			cfg.DefaultStateSubgroup: ent.GetOrNone(cfg.DefaultStateSubgroup),
		})
	}
	payload := map[string]any{
		"queries":   perQuery,
		"count":     len(rows),
		"entities":  rows,
		"truncated": truncated,
	}
	if truncated {
		payload["提示"] = fmt.Sprintf("命中超过 %d 条，只返回前 %d 条；用更具体的查询缩小范围", limit, limit)
	}
	return payload, nil
}

// dedupeStrings 去空白、去重、保序。
func dedupeStrings(items []string) []string {
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}
