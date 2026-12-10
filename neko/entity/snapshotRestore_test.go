package entity

import (
	"testing"
)

func snapshotOf(pairs map[string]any) map[string]any { return pairs }

func tmpl(paths ...string) map[string]any {
	out := map[string]any{}
	for _, path := range paths {
		cur := out
		parts := splitPath(path)
		for i, key := range parts {
			if i == len(parts)-1 {
				cur[key] = 1
				break
			}
			next, ok := cur[key].(map[string]any)
			if !ok {
				next = map[string]any{}
				cur[key] = next
			}
			cur = next
		}
	}
	return out
}

func writeMap(plan RestorePlan) map[string]any {
	out := map[string]any{}
	for _, w := range plan.Writes {
		out[w.Path] = w.Value
	}
	return out
}

func skipMap(plan RestorePlan) map[string]string {
	out := map[string]string{}
	for _, s := range plan.Skipped {
		out[s.Path] = s.Reason
	}
	return out
}

// TestPlanRestoreMergeKeepsNewTemplateFields 是这条功能存在的核心理由。
//
// 场景：快照存于模板还只有 体力 的时候，之后模板加了 器官性状.直肠 整块。
// 用旧快照整体覆盖会让实体回到缺字段状态，那正是 g3MarkRectum 里
// `float64 - string` 的来源。合并模式必须只写两边都有的路径。
func TestPlanRestoreMergeKeepsNewTemplateFields(t *testing.T) {
	snapshot := snapshotOf(map[string]any{
		"角色状态": map[string]any{"体力": 50},
	})
	template := tmpl("角色状态.体力", "器官性状.直肠.内容量", "发育.阴道.训练量")
	ent := &Entity{ID: "角色:猫猫", Type: "猫娘", Data: map[string]any{}}

	plan := PlanRestore("角色:猫猫", snapshot, ent, template, RestoreMerge)

	writes := writeMap(plan)
	if writes["角色状态.体力"] != 50 {
		t.Fatalf("体力应被还原成 50，实际 %v", writes["角色状态.体力"])
	}
	// 模板新增的字段不该出现在 writes 里（不写 = 保留现值）。
	if _, ok := writes["器官性状.直肠.内容量"]; ok {
		t.Fatal("合并模式不该写模板新增的字段")
	}
	if plan.TemplatePaths != 3 {
		t.Fatalf("模板叶子路径应为 3，实际 %d", plan.TemplatePaths)
	}
}

// TestPlanRestoreMergeSkipsUnknownPaths 快照里有、模板没有的路径要报告出来。
func TestPlanRestoreMergeSkipsUnknownPaths(t *testing.T) {
	snapshot := snapshotOf(map[string]any{
		"角色状态":  map[string]any{"体力": 50, "已废弃字段": 7},
		"行为.主动": "被摸",
	})
	template := tmpl("角色状态.体力", "行为.主动")
	ent := &Entity{ID: "e", Data: map[string]any{}}

	plan := PlanRestore("e", snapshot, ent, template, RestoreMerge)

	skips := skipMap(plan)
	if _, ok := skips["角色状态.已废弃字段"]; !ok {
		t.Fatalf("模板没有的字段应被跳过并报告，实际跳过 %v", skips)
	}
	if len(plan.Missing) != 1 || plan.Missing[0] != "角色状态.已废弃字段" {
		t.Fatalf("Missing 应记录该路径，实际 %v", plan.Missing)
	}
	if writes := writeMap(plan); writes["角色状态.已废弃字段"] != nil {
		t.Fatal("被跳过的字段不该写")
	}
}

// TestPlanRestoreReplaceWritesEverything 替换模式把快照里有的都写回去。
func TestPlanRestoreReplaceWritesEverything(t *testing.T) {
	snapshot := snapshotOf(map[string]any{
		"角色状态": map[string]any{"体力": 50, "已废弃字段": 7},
	})
	template := tmpl("角色状态.体力")
	ent := &Entity{ID: "e", Data: map[string]any{}}

	plan := PlanRestore("e", snapshot, ent, template, RestoreReplace)

	writes := writeMap(plan)
	if writes["角色状态.已废弃字段"] != 7 {
		t.Fatalf("替换模式应写入模板没有的路径，实际 %v", writes)
	}
	if len(plan.Skipped) != 0 {
		t.Fatalf("替换模式不该跳过路径（除 readonly），实际 %v", plan.Skipped)
	}
}

// TestPlanRestoreEmptyMapIsLeaf 空数组是叶子，空对象不是。
func TestPlanRestoreEmptyMapIsLeaf(t *testing.T) {
	snapshot := snapshotOf(map[string]any{
		"器官性状": map[string]any{
			"胃":  map[string]any{"内容": []any{}},
			"空表": map[string]any{},
		},
	})
	template := tmpl("器官性状.胃.内容", "器官性状.空表")
	ent := &Entity{ID: "e", Data: map[string]any{}}

	writes := writeMap(PlanRestore("e", snapshot, ent, template, RestoreMerge))
	if _, ok := writes["器官性状.胃.内容"]; !ok {
		t.Fatal("空数组应作为叶子写入")
	}
	if _, ok := writes["器官性状.空表"]; !ok {
		t.Fatal("空对象在模板里是叶子，也应写入")
	}
}

// TestPlanRestoreNestedValues 嵌套 map 要展平成叶子路径，而不是整块覆盖。
//
// 整块覆盖的问题：快照里的 器官性状.直肠 若是旧版本（没有 破口 字段），
// 写进去会把现有的 破口 抹掉。逐叶子写不会。
func TestPlanRestoreNestedValues(t *testing.T) {
	snapshot := snapshotOf(map[string]any{
		"器官性状": map[string]any{
			"直肠": map[string]any{"当前直径": 25, "破口": false},
		},
	})
	template := tmpl("器官性状.直肠.当前直径", "器官性状.直肠.破口", "器官性状.直肠.容量")
	ent := &Entity{ID: "e", Data: map[string]any{}}

	writes := writeMap(PlanRestore("e", snapshot, ent, template, RestoreMerge))
	if writes["器官性状.直肠.当前直径"] != 25 {
		t.Fatalf("当前直径应为 25，实际 %v", writes["器官性状.直肠.当前直径"])
	}
	if _, ok := writes["器官性状.直肠"]; ok {
		t.Fatal("不该写整块子树——那会抹掉快照里没有的兄弟字段")
	}
}

// TestPlanRestoreSkipsReadonly readonly 字段不能被还原动作绕过。
func TestPlanRestoreSkipsReadonly(t *testing.T) {
	// readonlyField 读的是实体自己的 Templates 注解，这里直接构造。
	ent := &Entity{
		ID:   "e",
		Data: map[string]any{},
		Templates: map[string]map[string]any{
			"e": {
				"__annotations__": map[string]any{
					"派生值": map[string]any{"readonly": true},
				},
			},
		},
	}
	ent.Type = "e"
	snapshot := snapshotOf(map[string]any{"派生值": 1, "普通值": 2})
	template := tmpl("派生值", "普通值")

	plan := PlanRestore("e", snapshot, ent, template, RestoreMerge)
	writes := writeMap(plan)
	if _, ok := writes["派生值"]; ok {
		t.Fatal("readonly 字段不该被写")
	}
	if _, ok := writes["普通值"]; !ok {
		t.Fatal("普通字段应该写")
	}
	skips := skipMap(plan)
	if skips["派生值"] != "readonly 字段" {
		t.Fatalf("跳过原因应为 readonly，实际 %q", skips["派生值"])
	}
}

// TestPlanRestoreMissingEntity 实体不存在时标记 Created，照样给出写入计划。
func TestPlanRestoreMissingEntity(t *testing.T) {
	snapshot := snapshotOf(map[string]any{"角色状态": map[string]any{"体力": 80}})
	plan := PlanRestore("新角色", snapshot, nil, tmpl("角色状态.体力"), RestoreMerge)
	if !plan.Created {
		t.Fatal("实体为 nil 时应标记 Created")
	}
	if len(plan.Writes) != 1 {
		t.Fatalf("应给出 1 条写入，实际 %d", len(plan.Writes))
	}
}

// TestPlanRestoreNilTemplate 模板解析不出来时（类型缺失），
// 合并模式应当一条都不写——没有模板就无法判断哪些路径是安全的。
func TestPlanRestoreNilTemplate(t *testing.T) {
	snapshot := snapshotOf(map[string]any{"角色状态": map[string]any{"体力": 80}})
	plan := PlanRestore("e", snapshot, &Entity{ID: "e", Data: map[string]any{}}, nil, RestoreMerge)
	if len(plan.Writes) != 0 {
		t.Fatalf("模板为空时合并模式不该写任何路径，实际 %v", writeMap(plan))
	}
	if len(plan.Missing) != 1 {
		t.Fatalf("应报告这条路径模板没有，实际 %v", plan.Missing)
	}
}

// TestTrimName 还原时允许带 .json 后缀——validateSnapshotName 拒绝点号，
// 而用户在列表里看到的名字带后缀，两种都得能过。
func TestTrimName(t *testing.T) {
	for in, want := range map[string]string{
		"before_bath":      "before_bath",
		"before_bath.json": "before_bath",
		"  before_bath  ":  "before_bath",
	} {
		if got := TrimName(in); got != want {
			t.Fatalf("TrimName(%q) = %q，想要 %q", in, got, want)
		}
	}
}

// TestSnapshotEntityData 兼容两种 payload 形状。
func TestSnapshotEntityData(t *testing.T) {
	payload := map[string]any{
		"version": float64(1),
		"entities": map[string]any{
			"角色:猫猫": map[string]any{
				"data": map[string]any{"角色状态": map[string]any{"体力": 100}},
			},
		},
	}
	data, ok := SnapshotEntityData(payload, "角色:猫猫")
	if !ok {
		t.Fatal("应能取出实体 data")
	}
	if len(data) != 1 {
		t.Fatalf("data 应有 1 个域，实际 %d", len(data))
	}
	if _, ok := SnapshotEntityData(payload, "不存在的实体"); ok {
		t.Fatal("不存在的实体应返回 false")
	}
}

// TestMergeTemplateTree 模板合并按路径取并集，元数据表要跳过。
func TestMergeTemplateTree(t *testing.T) {
	dst := map[string]any{}
	MergeTemplateTree(dst, map[string]any{
		"基础":              map[string]any{"名字": "", "年龄": 0},
		"__annotations__": map[string]any{"x": 1},
	})
	MergeTemplateTree(dst, map[string]any{
		"基础":          map[string]any{"名字": "覆盖不该生效", "性别": ""},
		"角色状态":        map[string]any{"体力": 0},
		"__parents__": []any{"内核"},
	})
	base, ok := dst["基础"].(map[string]any)
	if !ok {
		t.Fatal("基础 应被合并出来")
	}
	for _, key := range []string{"名字", "年龄", "性别"} {
		if _, ok := base[key]; !ok {
			t.Fatalf("基础.%s 应存在（取并集）", key)
		}
	}
	if _, ok := dst["角色状态"]; !ok {
		t.Fatal("角色状态 应被合并进来")
	}
	if _, ok := dst["__annotations__"]; ok {
		t.Fatal("__annotations__ 不是字段，不该合并")
	}
	if _, ok := dst["__parents__"]; ok {
		t.Fatal("__parents__ 不是字段，不该合并")
	}
}
