package entity

// 快照还原的路径计算（纯函数，不碰磁盘也不碰 store）。
//
// 拆出来的理由：还原是**破坏性**操作，最该被测的是「哪些路径会被写、
// 哪些会被跳过」，而不是文件 IO。这层不依赖任何状态，可以直接喂构造
// 出来的快照与实体来断言。

import (
	"strings"
)

// RestoreMode 是还原的口径。
type RestoreMode string

const (
	// RestoreMerge 只覆盖「快照与模板都有」的叶子路径。
	//
	// 这是默认口径：模板后来新增的字段（例如 器官性状.直肠 整块、
	// 发育.阴道 三项）不会被旧快照抹掉。用旧快照整体覆盖会让实体回到
	// 「缺字段」状态，那些字段一被规则读到就出错——g3MarkRectum 的
	// `float64 - string` 就是这么来的。
	RestoreMerge RestoreMode = "merge"
	// RestoreReplace 把实体数据整体换成快照里的内容。
	//
	// 用于破坏性测试后精确回到当时的形状，包括把后来新增的字段一并
	// 抹掉。危险在于模板演进后会缺字段，所以调用方必须显式要求。
	RestoreReplace RestoreMode = "replace"
)

// RestorePlan 是一次还原要写入的内容。
type RestorePlan struct {
	// EntityID 是目标实体。
	EntityID string
	// Writes 是要写的叶子路径与值（按路径排序，便于比对与回显）。
	Writes []RestoreWrite
	// Missing 是快照里有、当前模板没有的路径（replace 模式下也会写）。
	Missing []string
	// Skipped 是被跳过的路径及原因。
	Skipped []RestoreSkip
	// TemplatePaths 是当前模板的叶子路径数（诊断用）。
	TemplatePaths int
	// SnapshotPaths 是快照里的叶子路径数（诊断用）。
	SnapshotPaths int
	// Created 表示实体当前不存在，还原会新建它。
	Created bool
}

// RestoreWrite 是一条要写的路径。
type RestoreWrite struct {
	Path  string `json:"path"`
	Value any    `json:"value"`
}

// RestoreSkip 是一条被跳过的路径。
type RestoreSkip struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// PlanRestore 计算还原一个实体要写什么。
//
// snapshot 是快照文件里该实体的 data；entity 是当前实体（nil 表示不存在）；
// template 是当前模板解析后的叶子路径集合（nil 表示模板解析不出来）。
func PlanRestore(entityID string, snapshot map[string]any, entity *Entity, template map[string]any, mode RestoreMode) RestorePlan {
	plan := RestorePlan{EntityID: entityID, Created: entity == nil}
	if mode != RestoreReplace {
		mode = RestoreMerge
	}

	flat := map[string]any{}
	flattenRestore("", snapshot, flat, 0)
	plan.SnapshotPaths = len(flat)

	templateLeaves := TemplateLeafPaths(template)
	plan.TemplatePaths = len(templateLeaves)

	paths := make([]string, 0, len(flat))
	for path := range flat {
		paths = append(paths, path)
	}
	sortStrings(paths)

	for _, path := range paths {
		value := flat[path]
		_, inTemplate := templateLeaves[path]
		if !inTemplate {
			// 合并口径只动模板认得的字段。快照里有、模板没有的路径
			// 一律跳过并报告——它们可能是模板演进删掉的字段，也可能是
			// 旧的笔误残留，两种都不该被还原动作写回去。
			plan.Missing = append(plan.Missing, path)
			if mode == RestoreMerge {
				plan.Skipped = append(plan.Skipped, RestoreSkip{
					Path: path, Reason: "当前模板没有这个字段（合并模式跳过）",
				})
				continue
			}
		}
		if entity != nil && entity.readonlyField(path) {
			// readonly 字段不允许经 Set 写。还原不该绕过这条约束：
			// 它存在是为了防止派生值被外部覆盖。
			plan.Skipped = append(plan.Skipped, RestoreSkip{
				Path: path, Reason: "readonly 字段",
			})
			continue
		}
		plan.Writes = append(plan.Writes, RestoreWrite{Path: path, Value: value})
	}
	return plan
}

// flattenRestore 把嵌套 map 展平成叶子路径。
//
// 与 flattenLeaves 的区别：**空 map 不算叶子**。模板里的 {"内容": []} 是
// 叶子（空数组有意义），但 {"敏感度修正": {}} 这种空对象展开成没有任何
// 路径，不该被当成「要写一个空 map」——那会把整块子树覆盖掉。
func flattenRestore(prefix string, value any, out map[string]any, depth int) {
	if depth > MAX_SYNC_DEPTH {
		return
	}
	if m, ok := value.(map[string]any); ok {
		if len(m) == 0 {
			if prefix != "" {
				out[prefix] = value
			}
			return
		}
		for key, child := range m {
			if key == "__annotations__" || key == "__parents__" {
				continue
			}
			path := key
			if prefix != "" {
				path = prefix + "." + key
			}
			flattenRestore(path, child, out, depth+1)
		}
		return
	}
	if prefix != "" {
		out[prefix] = value
	}
}

// sortStrings 是 sort.Strings 的薄封装，避免本文件为了一个调用引入 import。
func sortStrings(items []string) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j] < items[j-1]; j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

// SnapshotSummary 是一个快照文件的概览（列表用）。
type SnapshotSummary struct {
	Name      string   `json:"name"`
	SavedAt   string   `json:"savedAt,omitempty"`
	Bytes     int64    `json:"bytes"`
	Entities  int      `json:"entities"`
	EntityIDs []string `json:"entityIds,omitempty"`
	// Error 非空表示这个文件读不出来（半截写入 / 手工改坏了）。
	Error string `json:"error,omitempty"`
}

// SnapshotEntities 从快照 payload 里取出实体表。
//
// 兼容两种形状：`{"version":1,"entities":{...}}`（entity_snapshot 写的）
// 与「直接把实体表放在顶层」（手工存的文件）。
func SnapshotEntities(payload map[string]any) map[string]any {
	if raw, ok := payload["entities"].(map[string]any); ok {
		return raw
	}
	return nil
}

// SnapshotEntityData 从快照里取某个实体的 data。
func SnapshotEntityData(payload map[string]any, entityID string) (map[string]any, bool) {
	entities := SnapshotEntities(payload)
	if entities == nil {
		return nil, false
	}
	raw, ok := entities[entityID].(map[string]any)
	if !ok {
		return nil, false
	}
	data, ok := raw["data"].(map[string]any)
	return data, ok
}

// TrimName 去掉可能带上的 .json 后缀与两端空白。
func TrimName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.TrimSuffix(name, ".json")
	return name
}

// MergeTemplateTree 把模板树合并进 dst（按路径取并集）。
//
// 用途：实体可能带多张模板（类型链），而 PlanRestore 只关心「这个路径
// 存不存在」，所以把几张的叶子路径并起来即可，值不重要。
func MergeTemplateTree(dst, src map[string]any) {
	for key, value := range src {
		if key == "__annotations__" || key == "__parents__" {
			continue
		}
		child, childIsMap := value.(map[string]any)
		if !childIsMap {
			if _, exists := dst[key]; !exists {
				dst[key] = value
			}
			continue
		}
		existing, exists := dst[key].(map[string]any)
		if !exists {
			existing = map[string]any{}
			dst[key] = existing
		}
		MergeTemplateTree(existing, child)
	}
}
