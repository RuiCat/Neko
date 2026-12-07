// schemaSyncTool.go 是 entity_sync_schema：把模板新增的字段补到已有实例。
//
// 启动时已经自动跑一次（bootstrap 里），这个工具补的是「运行中又改了内核脚本、
// 加了新字段」的情况——不重启服务也能让老角色拿到新路径。
//
// 只补缺失，绝不覆盖：实例上的值是角色活过的痕迹，永远比模板默认值可信。
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RuiCat/Neko/neko/entity"
)

type schemaSyncArgs struct {
	Entity string `json:"entity,omitempty" jsonschema:"只对齐这一个实体；留空表示对齐全部"`
	DryRun bool   `json:"dry_run,omitempty" jsonschema:"填 true 只报告差异，不写盘"`
}

// addSchemaSyncTool registers entity_sync_schema.
func (s *Server) addSchemaSyncTool(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "entity_sync_schema",
		Description: "把模板新增的字段补到已有实体上（只补缺失，已有值不动；模板已没有的字段只报告不删除）。" +
			"启动时会自动跑一次，运行中改了内核字段后用这个，不必重启。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args schemaSyncArgs) (*mcp.CallToolResult, any, error) {
		// 这里**不能**用 resolveStore(ctx)：它返回的是按实体过滤的视图，
		// 那个视图看不到全局模板，对齐时会以为「所有字段都是模板里没有的」，
		// 于是把每个字段都报成悬空、一个都不补。
		// 模板对齐需要能读全局模板的完整 store。
		store := s.store
		if store == nil {
			return fail("运行时未装配存储")
		}
		if args.DryRun {
			// 试跑：只算差异不写。复用同一套比较逻辑，避免「预览」和「执行」
			// 两套代码给出不同答案。
			return jsonResult(s.previewSchemaSync(store, args.Entity))
		}
		if args.Entity != "" {
			diff, err := entity.SyncOneSchema(store, args.Entity)
			if err != nil {
				return fail("%s", err.Error())
			}
			return jsonResult(map[string]any{
				"entity":   diff.EntityID,
				"added":    diff.Added,
				"orphaned": diff.Orphaned,
				"提示":       "已补上的字段现在可被规则读写；悬空字段保留未删",
			})
		}
		report, err := entity.SyncAllSchemas(store)
		if err != nil {
			return fail("%s", err.Error())
		}
		return jsonResult(map[string]any{
			"checked":        report.EntityCount,
			"added_count":    report.AddedCount,
			"orphaned_count": report.OrphanedCount,
			"diffs":          report.Diffs,
			"提示":             "模板已有的字段现在都在；悬空字段只报告、未删除",
		})
	})
}

// previewSchemaSync 只算差异，不落盘。
//
// 用完就把写入回滚是不行的（中间可能有别的写），所以这里直接比对，不调 Set。
func (s *Server) previewSchemaSync(store entity.Store, entityID string) map[string]any {
	entities := store.ListAll()
	type diffView struct {
		EntityID string   `json:"entity"`
		Added    []string `json:"would_add,omitempty"`
		Orphaned []string `json:"orphaned,omitempty"`
	}
	out := make([]diffView, 0, len(entities))
	for _, ent := range entities {
		if entityID != "" && ent.ID != entityID {
			continue
		}
		diff := entity.PreviewSchema(store, ent)
		if len(diff.Added) == 0 && len(diff.Orphaned) == 0 {
			continue
		}
		out = append(out, diffView{EntityID: diff.EntityID, Added: diff.Added, Orphaned: diff.Orphaned})
	}
	return map[string]any{
		"dry_run": true,
		"checked": len(entities),
		"diffs":   out,
		"提示":      "以上是将会补上的字段；确认后去掉 dry_run 再调一次",
	}
}
