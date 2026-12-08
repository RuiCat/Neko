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
