// schemaSync_test.go 固定两条铁律：只补缺失、绝不覆盖已有值。
package entity

import (
	"testing"
)

// newSyncStore 建一个带模板的内核存储。
func newSyncStore(t *testing.T) *MemStore {
	t.Helper()
	store := NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	return store
}

// TestSyncAddsMissingField 是最基本的场景：模板加字段后老实例补上。
func TestSyncAddsMissingField(t *testing.T) {
	store := newSyncStore(t)
	// 先有旧版模板，实例按它建出来。
	store.AddTemplate("内核", map[string]any{
		"身体": map[string]any{"体力": 80},
	})
	if _, err := store.CreateWithTypes("角色:猫猫", []string{"内核"}, map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	// 之后内核才加上新字段——这正是「老角色身上没有这个路径」的成因。
	store.AddTemplate("内核", map[string]any{
		"阈值": map[string]any{"饥饿档": 85},
	})

	report, err := SyncAllSchemas(store)
	if err != nil {
		t.Fatalf("同步失败: %v", err)
	}
	if report.AddedCount != 1 {
		t.Fatalf("应补 1 个字段，实际 %d（%+v）", report.AddedCount, report.Diffs)
	}
	got, err := store.Get("角色:猫猫").Get("阈值.饥饿档")
	if err != nil {
		t.Fatalf("补后应能读到该路径: %v", err)
	}
	// 类型必须跟模板一致：写成 "" 而不是 85 会让后续比较全部失配。
	if got != 85 {
		t.Fatalf("补的默认值应为模板里的 85，实际 %#v", got)
	}
}

// TestSyncNeverOverwrites 是最重要的一条：实例上的值比模板默认值可信。
func TestSyncNeverOverwrites(t *testing.T) {
	store := newSyncStore(t)
	store.AddTemplate("内核", map[string]any{
		"身体": map[string]any{"体力": 100},
	})
	if _, err := store.CreateWithTypes("角色:猫猫", []string{"内核"}, map[string]any{
		"身体": map[string]any{"体力": 42},
	}, nil); err != nil {
		t.Fatal(err)
	}

	report, err := SyncAllSchemas(store)
	if err != nil {
		t.Fatal(err)
	}
	if report.AddedCount != 0 {
		t.Fatalf("字段已存在，不该补任何东西，实际 %+v", report.Diffs)
	}
	if got, _ := store.Get("角色:猫猫").Get("身体.体力"); got != 42 {
		t.Fatalf("已有值被覆盖了：应为 42，实际 %#v", got)
	}
}

// TestSyncReportsOrphanedWithoutDeleting 固定「只报告不删除」。
func TestSyncReportsOrphanedWithoutDeleting(t *testing.T) {
	store := newSyncStore(t)
	// 悬空字段的真实来源：模板只声明了一部分，数据层/旧脚本另外写入了
	// 模板里没有的路径（内容层手工数据、历史字段改名都会留下这种痕迹）。
	store.AddTemplate("内核", map[string]any{"新字段": map[string]any{"值": 1}})
	if _, err := store.CreateWithTypes("角色:猫猫", []string{"内核"}, map[string]any{
		"旧字段": map[string]any{"值": 99},
	}, nil); err != nil {
		t.Fatal(err)
	}

	report, err := SyncAllSchemas(store)
	if err != nil {
		t.Fatal(err)
	}
	if report.OrphanedCount != 1 {
		t.Fatalf("应报告 1 个悬空字段，实际 %d", report.OrphanedCount)
	}
	if got, err := store.Get("角色:猫猫").Get("旧字段.值"); err != nil || got != 99 {
		t.Fatalf("悬空字段不该被删：%v / %#v", err, got)
	}
}

// TestSyncFollowsCompositionChain 确认多级模板链上的字段都会补。
func TestSyncFollowsCompositionChain(t *testing.T) {
	store := newSyncStore(t)
	store.AddTemplate("基础", map[string]any{})
	store.AddTemplate("修饰", map[string]any{})
	store.SetTemplateParents("组合", []string{"基础", "修饰"})
	store.AddTemplate("组合", map[string]any{})
	if _, err := store.CreateWithTypes("角色:猫猫", []string{"组合"}, map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	// 组合建好之后，两级父模板各自加了字段。
	store.AddTemplate("基础", map[string]any{"甲": map[string]any{"v": 1}})
	store.AddTemplate("修饰", map[string]any{"乙": map[string]any{"v": 2}})
	report, err := SyncAllSchemas(store)
	if err != nil {
		t.Fatal(err)
	}
	if report.AddedCount != 2 {
		t.Fatalf("两级模板的字段都该补，实际 %d（%+v）", report.AddedCount, report.Diffs)
	}
}

// TestSyncIsIdempotent 确认反复跑不会越补越多。
func TestSyncIsIdempotent(t *testing.T) {
	store := newSyncStore(t)
	store.AddTemplate("内核", map[string]any{})
	if _, err := store.CreateWithTypes("角色:猫猫", []string{"内核"}, map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	store.AddTemplate("内核", map[string]any{"阈值": map[string]any{"饥饿档": 85}})
	first, err := SyncAllSchemas(store)
	if err != nil {
		t.Fatal(err)
	}
	second, err := SyncAllSchemas(store)
	if err != nil {
		t.Fatal(err)
	}
	if first.AddedCount == 0 {
		t.Fatal("第一次该有补写")
	}
	if second.AddedCount != 0 {
		t.Fatalf("第二次不该再补，实际 %d", second.AddedCount)
	}
}

// TestSyncSkipsEntitiesWithoutTypes 确认没有模板的实体被跳过而不是报错。
func TestSyncSkipsEntitiesWithoutTypes(t *testing.T) {
	store := newSyncStore(t)
	if _, err := store.Create("世界", "", map[string]any{"天气": "晴"}, nil); err != nil {
		t.Fatal(err)
	}
	report, err := SyncAllSchemas(store)
	if err != nil {
		t.Fatalf("没有类型的实体不该让同步失败: %v", err)
	}
	if report.EntityCount != 1 || report.AddedCount != 0 {
		t.Fatalf("report = %+v", report)
	}
}
