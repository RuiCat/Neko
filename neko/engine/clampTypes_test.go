// clampTypes_test.go 固定一个影响面很大的缺陷：
// `@实例` 建出来的实体 Type 是空的，只用 Type 解析模板链会让
// **所有 min/max 声明失效**。
package engine

import (
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
)

// TestClampWorksForComposedEntities 是这次修复的主因。
func TestClampWorksForComposedEntities(t *testing.T) {
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	// 模板声明 0–100 的字段，实体用组合类型建（Type 留空，类型在 Types 里）。
	// 真实形态：@定义 编译后会带 __annotations__ 表，clamp 读的是它。
	store.AddTemplate("社交内核", map[string]any{
		"社交": map[string]any{"主人互动": 50},
		"__annotations__": map[string]any{
			"社交.主人互动": map[string]any{"type": "int", "min": float64(0), "max": float64(100)},
		},
	})
	ent, err := store.CreateWithTypes("角色:猫猫", []string{"社交内核"}, map[string]any{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ent.Type != "" {
		t.Fatalf("前提：@实例 组合实体的 Type 应为空，实际 %q", ent.Type)
	}

	machine := New(store)
	// 直接走 applyOp 的 add 分支：+20 三次，应当被夹在 100。
	for i := 0; i < 3; i++ {
		machine.applyOp(ent, Op{Op: "add", Path: "社交.主人互动", Value: float64(20)},
			machine.newEntityResolver(ent), nil)
	}
	got, _ := ent.Get("社交.主人互动")
	if got != float64(100) && got != 100 {
		t.Fatalf("应被夹在 max=100，实际 %v（Type 为空导致模板注解没解析到？）", got)
	}
}

// TestClampFallsBackToTypeWhenTypesEmpty 老式单类型实体仍要正常工作。
func TestClampFallsBackToTypeWhenTypesEmpty(t *testing.T) {
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	store.AddTemplate("内测", map[string]any{
		"值": 5,
		"__annotations__": map[string]any{
			"值": map[string]any{"type": "int", "min": float64(0), "max": float64(10)},
		},
	})
	ent, err := store.Create("老式", "内测", map[string]any{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	machine := New(store)
	got := machine.clampValue(ent, "值", float64(999))
	if got != float64(10) && got != 10 {
		t.Fatalf("应被夹在 10，实际 %v", got)
	}
}

// TestSelfIDResolves 固定自引用字段：{e}.ID 必须返回实体 id。
//
// 没有它时脚本没法从名单里剔除自己（读场景 在场 列表时是必需的）。
// 失败方式很隐蔽：解析失败后 `{e}.ID` 会被当成字面量写进数据。
func TestSelfIDResolves(t *testing.T) {
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	store.AddTemplate("测试内核", map[string]any{"值": ""})
	ent, err := store.Create("角色:猫猫", "测试内核", map[string]any{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	machine := New(store)
	resolver := machine.newEntityResolver(ent)
	got, err := resolver("{e}.ID")
	if err != nil {
		t.Fatalf("{e}.ID 应能解析，实际报错: %v", err)
	}
	if got != "角色:猫猫" {
		t.Fatalf("{e}.ID 应返回实体 id，实际 %v（若退化成字面量说明没走自引用分支）", got)
	}
}
