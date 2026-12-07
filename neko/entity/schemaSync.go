// schemaSync.go 把「模板新增的字段」补到已有实例上。
//
// 为什么需要它：实例的数据是在创建那一刻按模板涞出来的，之后模板再改就
// 与实例无关了。于是给内核加一个字段（比如 判定阈值.饥饿档）后，老角色
// 身上根本没有这个路径——规则里写 `{e}.判定阈值.饥饿档` 读出来是空，
// 条件不成立，**规则静默不触发**，不报任何错。
//
// 这是最难查的一类失效：脚本注册了、tick 在跑、日志干净，只是那条规则
// 永远不成立。所以每次启动都要对齐一次。
//
// 两条铁律：
//  1. 只补缺失，不覆盖。实例上的值是角色活过的痕迹（体力、记忆、关系），
//     永远比模板默认值更可信。
//  2. 模板里已经删掉的字段不做清理，但报告出来。删数据不可逆，
//     而多余字段只会在读取时被忽略。
package entity

import (
	"fmt"
	"sort"
	"strings"
)

// MAX_SYNC_DEPTH 防止病态嵌套的模板把递归撑爆。
const MAX_SYNC_DEPTH = 32

// FieldDiff 是一个实体的对齐结果。
type FieldDiff struct {
	// EntityID 是实体 id。
	EntityID string `json:"entity_id"`
	// Types 是这个实体的组合类型列表（诊断用）。
	Types []string `json:"types,omitempty"`
	// Added 是补上的叶子路径。
	Added []string `json:"added,omitempty"`
	// Orphaned 是模板里已经没有、实例还留着的路径。
	//
	// 只报告不删除：那些值可能是真实状态（模板改过结构不代表数据没意义），
	// 也可能是历史残留。交给调用方判断，不替它做主。
	Orphaned []string `json:"orphaned,omitempty"`
}

// Empty 报告这次对齐有没有实际改动。
func (d FieldDiff) Empty() bool { return len(d.Added) == 0 && len(d.Orphaned) == 0 }

// SchemaSyncReport 是一次批量对齐的结果。
type SchemaSyncReport struct {
	Diffs []FieldDiff `json:"diffs"`
	// EntityCount 是检查过的实体数（含没有差异的）。
	EntityCount int `json:"entity_count"`
	// AddedCount 是补上的字段总数。
	AddedCount int `json:"added_count"`
	// OrphanedCount 是悬空字段总数。
	OrphanedCount int `json:"orphaned_count"`
}

// SyncAllSchemas 把所有实例对齐到当前模板。
//
// 只读实体列表与模板，写入只发生在缺失字段上，所以对同一个库反复跑是幂等的。
func SyncAllSchemas(store Store) (SchemaSyncReport, error) {
	report := SchemaSyncReport{}
	entities := store.ListAll()
	report.EntityCount = len(entities)
	// 按 id 排序，让报告顺序稳定（ListAll 的顺序取决于 map 遍历）。
	sort.Slice(entities, func(i, j int) bool { return entities[i].ID < entities[j].ID })

	changed := false
	for _, ent := range entities {
		diff, err := syncOneSchema(store, ent)
		if err != nil {
			return report, fmt.Errorf("对齐 %s 失败: %w", ent.ID, err)
		}
		if len(diff.Added) > 0 {
			changed = true
		}
		report.AddedCount += len(diff.Added)
		report.OrphanedCount += len(diff.Orphaned)
		if !diff.Empty() {
			report.Diffs = append(report.Diffs, diff)
		}
	}
	// 只落盘一次：补字段可能涉及几十个实体，每个实体一次事务纯属浪费。
	// 没有实际改动时也不写，避免把只读操作变成写操作。
	if changed {
		if err := store.Save(); err != nil {
			return report, fmt.Errorf("保存对齐结果失败: %w", err)
		}
	}
	return report, nil
}

// SyncOneSchema 对齐单个实体。
func SyncOneSchema(store Store, entityID string) (FieldDiff, error) {
	ent := store.Get(entityID)
	if ent == nil {
		return FieldDiff{}, fmt.Errorf("实体 %q 不存在", entityID)
	}
	diff, err := syncOneSchema(store, ent)
	if err != nil {
		return diff, err
	}
	if len(diff.Added) > 0 {
		if err := store.Save(); err != nil {
			return diff, fmt.Errorf("保存对齐结果失败: %w", err)
		}
	}
	return diff, nil
}

// syncOneSchema 是单个实体的实现。
func syncOneSchema(store Store, ent *Entity) (FieldDiff, error) {
	types := entityTypes(ent)
	diff := FieldDiff{EntityID: ent.ID, Types: types}
	if len(types) == 0 {
		// 没有类型就没有模板可对，跳过而不是报错：世界/场景这类
		// 早期实体可能只靠数据块建出来。
		return diff, nil
	}

	diff = PreviewSchema(store, ent)

	// 补值：从合并后的模板默认值里取，保证类型（int/bool/list）跟模板一致，
	// 而不是一律写成空字符串——`"数": ""` 跟 `"数": 0` 在算术里完全不同。
	defaults := store.ComposeDefaults(types, nil)
	applied := make([]string, 0, len(diff.Added))
	for _, path := range diff.Added {
		value, ok := lookupPath(defaults, path)
		if !ok {
			// 模板里也没有具体值（只声明了结构），退回空字符串。
			value = ""
		}
		if err := ent.Set(path, value); err != nil {
			return diff, fmt.Errorf("写入 %s 失败: %w", path, err)
		}
		applied = append(applied, path)
	}
	diff.Added = applied
	return diff, nil
}

// entityTypes 取实体的组合类型列表。
//
// 优先 Types（@实例 的组合列表）；老式单类型实体退回 Type。两者都空说明
// 这个实体没有模板，调用方应当跳过而不是当成错误。
func entityTypes(ent *Entity) []string {
	if len(ent.Types) > 0 {
		return append([]string(nil), ent.Types...)
	}
	if strings.TrimSpace(ent.Type) != "" {
		return []string{ent.Type}
	}
	return nil
}

// templateLeaves 返回一组类型声明链上的全部叶子路径。
func templateLeaves(store Store, types []string) map[string]bool {
	out := map[string]bool{}
	for _, typeName := range types {
		for _, name := range store.ResolveOrder(typeName) {
			template := store.GetTemplate(name)
			if template == nil {
				continue
			}
			for path := range leafPathsOf(template) {
				out[path] = true
			}
		}
	}
	return out
}

// leafPathsOf 把一个嵌套 map 展平成叶子路径集合。
//
// 模板里的注解元数据（__annotations__ / __parents__）不是字段，跳过。
func leafPathsOf(value any) map[string]bool {
	out := map[string]bool{}
	flattenLeaves("", value, out, 0)
	return out
}

func flattenLeaves(prefix string, value any, out map[string]bool, depth int) {
	if depth > MAX_SYNC_DEPTH {
		return
	}
	if m, ok := value.(map[string]any); ok {
		for key, child := range m {
			if key == "__annotations__" || key == "__parents__" {
				continue
			}
			path := key
			if prefix != "" {
				path = prefix + "." + key
			}
			flattenLeaves(path, child, out, depth+1)
		}
		return
	}
	if prefix != "" {
		out[prefix] = true
	}
}

// PreviewSchema 算出对齐会补哪些字段，但一个字节都不写。
//
// 「预览」和「执行」必须共用同一套比较逻辑，否则预览说没问题、执行却改了
// 东西——那种不一致比没有预览更糟。
func PreviewSchema(store Store, ent *Entity) FieldDiff {
	types := entityTypes(ent)
	diff := FieldDiff{EntityID: ent.ID, Types: types}
	if len(types) == 0 {
		return diff
	}
	want := templateLeaves(store, types)
	have := leafPathsOf(ent.Snapshot())
	for path := range want {
		if has, ok := have[path]; ok && has {
			continue
		}
		diff.Added = append(diff.Added, path)
	}
	sort.Strings(diff.Added)
	for path := range have {
		if _, ok := want[path]; !ok {
			diff.Orphaned = append(diff.Orphaned, path)
		}
	}
	sort.Strings(diff.Orphaned)
	return diff
}
