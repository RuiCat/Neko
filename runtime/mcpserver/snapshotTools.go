package mcpserver

// 快照的读回侧：列表与还原。
//
// entity_snapshot 只写不读，导致 data/archives 下堆了 62 个文件、4.8 MB，
// 却从来没被程序读回去过——每次回滚都是人肉写脚本把 JSON 逐字段灌回去
// （误删 角色:猫猫 那次就是这么救的，59 个域、1259 条路径）。
//
// 这层补上两件事：
//   · snapshot_list   看清有哪些快照，哪些是一次性的能删
//   · snapshot_restore 把某个快照写回实体，带 dry_run 与两种口径

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/RuiCat/Neko/neko/entity"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MAX_RESTORE_WRITES 是单次还原允许写的路径上限。
//
// 一个角色的完整快照有 1259 条叶子路径。这个量级正常；设上限是为了拦住
// 「把别人的快照往这个实体上灌」这种明显错误，而不是限制正常还原。
const MAX_RESTORE_WRITES = 20000

type snapshotListArgs struct {
	Limit int `json:"limit,omitempty" jsonschema:"最多列多少个；默认 20，上限 200"`
}

type snapshotRestoreArgs struct {
	Name string `json:"name" jsonschema:"快照名（可带 .json 后缀）"`
	// Entity 留空表示还原快照里的全部实体；给了就只还原它。
	Entity string `json:"entity,omitempty" jsonschema:"只还原这一个是实体；留空表示快照里的全部实体"`
	// Mode 是 merge（默认，只写模板认得的字段）或 replace（整体替换）。
	Mode string `json:"mode,omitempty" jsonschema:"merge（默认，保留模板新增字段）或 replace（整体替换）"`
	// DryRun 只算不写。
	DryRun bool `json:"dryRun,omitempty" jsonschema:"填 true 只算要写什么，不落盘"`
	// Backup 为真时先把当前状态存一份快照（默认 true）。
	//
	// 还原是破坏性的，默认留后路。设 false 一般只在「我已经手动存过了」
	// 或者做幂等重放时才合理。
	Backup *bool `json:"backup,omitempty" jsonschema:"还原前先存一份当前状态（默认 true）"`
	// ClearTransient 为真时清掉还原出来的瞬态动作（默认 true），避免回滚后继续执行快照里没跑完的吃饭/玩。
	ClearTransient *bool `json:"clearTransient,omitempty" jsonschema:"还原后清空行为.主动/行动.当前/交互.动作等瞬态动作（默认 true）"`
}

// addSnapshotReadTools 注册 snapshot_list 与 snapshot_restore。
func (s *Server) addSnapshotReadTools(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "snapshot_list",
		Description: "列出 <dataDir>/archives 下的快照：名字、时间、大小、实体数。" +
			"按保存时间从新到旧。读不出来的文件也会列出来并标错误——半截写入或手工改坏的文件" +
			"比看不见更值得知道。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args snapshotListArgs) (*mcp.CallToolResult, any, error) {
		if s.dataDir == "" {
			return fail("未设置 data-dir，读不到快照")
		}
		dir := filepath.Join(s.dataDir, "archives")
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				return jsonResult(map[string]any{
					"dir": dir, "count": 0, "snapshots": []any{},
					"提示": "还没有任何快照",
				})
			}
			return fail("读快照目录失败: %s", err)
		}

		limit := args.Limit
		if limit <= 0 {
			limit = 20
		}
		if limit > 200 {
			limit = 200
		}

		type fileInfo struct {
			name string
			mod  int64
			size int64
		}
		files := make([]fileInfo, 0, len(entries))
		var totalBytes int64
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			files = append(files, fileInfo{
				name: entity.TrimName(entry.Name()),
				mod:  info.ModTime().Unix(),
				size: info.Size(),
			})
			totalBytes += info.Size()
		}
		// 从新到旧：想看的一般是刚才存的那份。
		sort.Slice(files, func(i, j int) bool { return files[i].mod > files[j].mod })

		rows := make([]map[string]any, 0, limit)
		for i, file := range files {
			if i >= limit {
				break
			}
			row := map[string]any{
				"name": file.name, "bytes": file.size,
				"modified": time.Unix(file.mod, 0).Format(time.RFC3339),
			}
			// 只解 name/saved_at/entities 计数，不把 data 读进内存——
			// 62 个快照各 60 KB，全解会白占几 MB。
			if summary := readSnapshotHead(dir, file.name); summary != nil {
				row["savedAt"] = summary.savedAt
				row["entities"] = summary.entities
				row["entityIds"] = summary.entityIDs
				if summary.err != "" {
					row["error"] = summary.err
				}
			}
			rows = append(rows, row)
		}

		return jsonResult(map[string]any{
			"dir": dir, "count": len(files), "shown": len(rows),
			"totalBytes": totalBytes, "snapshots": rows,
			"提示": "还原用 snapshot_restore（先传 dryRun=true 看要写什么）",
		})
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: "snapshot_restore",
		Description: "把快照写回实体。默认 merge 口径：只覆盖快照与当前模板都有的字段，" +
			"模板后来新增的字段保持现值（用旧快照整体覆盖会让实体缺字段）。" +
			"mode=replace 才整体替换。默认先存一份当前状态做后路；先传 dryRun=true 看要写什么。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args snapshotRestoreArgs) (*mcp.CallToolResult, any, error) {
		if s.dataDir == "" {
			return fail("未设置 data-dir，读不到快照")
		}
		name := entity.TrimName(args.Name)
		if name == "" {
			return fail("name 不能为空")
		}
		if err := validateSnapshotName(name); err != nil {
			return fail("非法快照名: %s", err)
		}
		mode := entity.RestoreMode(strings.ToLower(strings.TrimSpace(args.Mode)))
		if mode == "" {
			mode = entity.RestoreMerge
		}
		if mode != entity.RestoreMerge && mode != entity.RestoreReplace {
			return fail("mode 只能是 merge 或 replace，收到 %q", args.Mode)
		}

		path := filepath.Join(s.dataDir, "archives", name+".json")
		raw, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				return fail("快照不存在: %s（用 snapshot_list 看有哪些）", name)
			}
			return fail("读快照失败: %s", err)
		}
		var payload map[string]any
		if err := json.Unmarshal(raw, &payload); err != nil {
			return fail("快照不是合法 JSON: %s", err)
		}
		entities := entity.SnapshotEntities(payload)
		if len(entities) == 0 {
			return fail("快照里没有 entities（文件可能是半截写入的）")
		}

		// 挑出要还原的实体。
		targets := make([]string, 0, len(entities))
		if want := strings.TrimSpace(args.Entity); want != "" {
			if _, ok := entities[want]; !ok {
				return fail("快照里没有实体 %q；有的是: %s", want, strings.Join(sortedKeys(entities), ", "))
			}
			targets = append(targets, want)
		} else {
			targets = sortedKeys(entities)
		}

		store := s.resolveStore(ctx)
		plans := make([]entity.RestorePlan, 0, len(targets))
		totalWrites := 0
		for _, id := range targets {
			data, _ := entity.SnapshotEntityData(payload, id)
			ent := store.Get(id)
			template := s.templateLeavesFor(store, ent)
			plan := entity.PlanRestore(id, data, ent, template, mode)
			plans = append(plans, plan)
			totalWrites += len(plan.Writes)
		}
		if totalWrites > MAX_RESTORE_WRITES {
			return fail("要写 %d 条路径，超过上限 %d——多半是把整份快照灌到不该灌的实体上了。",
				totalWrites, MAX_RESTORE_WRITES)
		}

		// dryRun：只报计划。
		if args.DryRun {
			return jsonResult(map[string]any{
				"dryRun": true, "snapshot": name, "mode": string(mode),
				"totalWrites": totalWrites, "plans": planSummaries(plans),
				"提示": "这是预算。确认无误后去掉 dryRun 执行。",
			})
		}

		// 后路：先把当前状态存一份。
		backup := args.Backup == nil || *args.Backup
		backupName := ""
		if backup {
			backupName = fmt.Sprintf("before_restore_%s", time.Now().Format("20060102-150405"))
			if err := s.writeSnapshot(ctx, backupName); err != nil {
				// 存不了后路就不动手：还原是破坏性的，没有回退点比不还原更糟。
				return fail("还原前的备份失败，已中止: %s", err)
			}
		}

		written := 0
		clearTransient := args.ClearTransient == nil || *args.ClearTransient
		transientCleared := 0
		problems := make([]string, 0)
		created := make([]string, 0)
		for _, plan := range plans {
			ent := store.Get(plan.EntityID)
			if ent == nil {
				// 实体不存在：用快照里的 type 建一个。拿不到 type 就不猜。
				typeName := entityTypeOf(entities, plan.EntityID)
				if typeName == "" {
					problems = append(problems, fmt.Sprintf("%s: 实体不存在且快照里没有 type，跳过", plan.EntityID))
					continue
				}
				if _, err := store.Create(plan.EntityID, typeName, map[string]any{}, nil); err != nil {
					problems = append(problems, fmt.Sprintf("%s: 建实体失败 %s", plan.EntityID, err))
					continue
				}
				created = append(created, plan.EntityID)
				ent = store.Get(plan.EntityID)
				if ent == nil {
					problems = append(problems, fmt.Sprintf("%s: 建完仍取不到，跳过", plan.EntityID))
					continue
				}
			}
			for _, write := range plan.Writes {
				if err := ent.Set(write.Path, write.Value); err != nil {
					// 单条失败不中断整批：一条 readonly 或越界不该让另外
					// 一千条白写。失败原因逐条收集。
					problems = append(problems, fmt.Sprintf("%s: %s", write.Path, err))
					continue
				}
				written++
			}
			if clearTransient {
				for _, path := range []string{"行为.主动", "行动.当前", "行动.目标", "交互.动作", "交互.目标"} {
					if _, err := ent.Get(path); err == nil {
						if err := ent.Set(path, ""); err == nil {
							transientCleared++
						}
					}
				}
			}
		}
		if written > 0 {
			if err := store.Save(); err != nil {
				problems = append(problems, fmt.Sprintf("落盘失败: %s", err))
			}
		}

		result := map[string]any{
			"snapshot": name, "mode": string(mode),
			"written": written, "created": created,
			"clearTransient": clearTransient, "transientCleared": transientCleared,
			"backup": backupName, "totalWrites": totalWrites,
			"plans": planSummaries(plans),
		}
		if len(problems) > 0 {
			// 截断：路径级错误可能上千条，全给会撑爆响应。
			if len(problems) > 20 {
				result["problemCount"] = len(problems)
				problems = problems[:20]
				problems = append(problems, "...（其余省略）")
			}
			result["problems"] = problems
		}
		return jsonResult(result)
	})
}

type snapshotHead struct {
	savedAt   string
	entities  int
	entityIDs []string
	err       string
}

// readSnapshotHead 只取快照的头部信息，不解析 data。
func readSnapshotHead(dir, name string) *snapshotHead {
	raw, err := os.ReadFile(filepath.Join(dir, name+".json"))
	if err != nil {
		return &snapshotHead{err: err.Error()}
	}
	var payload struct {
		SavedAt  string                     `json:"saved_at"`
		Entities map[string]json.RawMessage `json:"entities"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return &snapshotHead{err: "不是合法 JSON"}
	}
	ids := make([]string, 0, len(payload.Entities))
	for id := range payload.Entities {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return &snapshotHead{savedAt: payload.SavedAt, entities: len(ids), entityIDs: ids}
}

// templateLeavesFor 取实体的模板叶子路径。
//
// 两条来源，缺一不可：
//  1. 按 ent.Type 查 store 里的模板——常规路径。
//  2. 退回 ent.Templates 自己带着的模板表。
//
// 第 2 条是实测踩到的：`角色:猫猫` 的 type 是**空字符串**（历史数据，
// 从 Python 版迁过来时丢了 type），GetTemplate("") 永远返回空，于是
// templatePaths=0、合并模式一条都不写——dryRun 看起来像「什么都不会还原」，
// 实际是模板没找到。实体自己带 Templates 时就该用它，那才是它就地的真相。
func (s *Server) templateLeavesFor(store entity.Store, ent *entity.Entity) map[string]any {
	if ent == nil {
		return nil
	}
	if typeName := strings.TrimSpace(ent.Type); typeName != "" {
		if template := store.GetTemplate(typeName); len(template) > 0 {
			return template
		}
	}
	// 实体自带的模板表：多个模板时合并成一份（叶子路径取并集，
	// 值不重要，PlanRestore 只关心「有没有这个路径」）。
	if len(ent.Templates) == 0 {
		return nil
	}
	merged := map[string]any{}
	for _, template := range ent.Templates {
		entity.MergeTemplateTree(merged, template)
	}
	return merged
}

// entityTypeOf 从快照里取某个实体的 type。
func entityTypeOf(entities map[string]any, id string) string {
	raw, ok := entities[id].(map[string]any)
	if !ok {
		return ""
	}
	text, _ := raw["type"].(string)
	return text
}

// planSummaries 把计划压成可读的几行，别把上千条路径全塞进响应。
func planSummaries(plans []entity.RestorePlan) []map[string]any {
	out := make([]map[string]any, 0, len(plans))
	for _, plan := range plans {
		row := map[string]any{
			"entity": plan.EntityID, "writes": len(plan.Writes),
			"snapshotPaths": plan.SnapshotPaths, "templatePaths": plan.TemplatePaths,
		}
		if plan.Created {
			row["created"] = true
		}
		if len(plan.Missing) > 0 {
			row["missingCount"] = len(plan.Missing)
			row["missingSample"] = headStrings(plan.Missing, 8)
		}
		if len(plan.Skipped) > 0 {
			row["skippedCount"] = len(plan.Skipped)
		}
		out = append(out, row)
	}
	return out
}

func headStrings(items []string, n int) []string {
	if len(items) <= n {
		return items
	}
	return items[:n]
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for key := range m {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

// writeSnapshot 把当前全部实体存一份快照。
//
// 从 entity_snapshot 工具里抽出来：还原前留后路要用同一个写法，
// 两处各写一遍文件格式迟早会漂成两种。
func (s *Server) writeSnapshot(ctx context.Context, name string) error {
	if s.dataDir == "" {
		return fmt.Errorf("未设置 data-dir")
	}
	name = entity.TrimName(name)
	if err := validateSnapshotName(name); err != nil {
		return fmt.Errorf("非法快照名: %w", err)
	}
	entities := map[string]any{}
	for _, ent := range s.resolveStore(ctx).ListAll() {
		entities[ent.ID] = map[string]any{
			"id": ent.ID, "type": ent.Type, "keys": ent.Keys,
			"data": ent.Snapshot(), "_meta": ent.Meta,
		}
	}
	payload := map[string]any{
		"version": 1, "saved_at": time.Now().UTC().Format(time.RFC3339),
		"entities": entities,
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化失败: %w", err)
	}
	dir := filepath.Join(s.dataDir, "archives")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建 archives 失败: %w", err)
	}
	return atomicWriteFile(filepath.Join(dir, name+".json"), raw)
}
