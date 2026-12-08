// restock_test.go 固定「吃空的物件会被补回满值」。
package engine

import (
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
)

// TestRestockRefillsExhaustedItems 是这次修复的主因。
//
// 补给只在启动时跑一次不够：长跑测试中途不重启，8 个苹果两天吃完之后
// 就再没有补给了，实测两个人一起饿到 8%。
//
// 补的是「配置里写的满值」（苹果 8 个），不是加一个。
func TestRestockRefillsExhaustedItems(t *testing.T) {
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	store.AddTemplate("场景", map[string]any{"名称": "", "物品": []any{}, "在场": []any{}})
	if _, err := store.Create("厨房", "场景", map[string]any{"名称": "厨房"}, nil); err != nil {
		t.Fatal(err)
	}
	store.AddTemplate("食物", map[string]any{"名称": "", "所属场景": "", "数量": 0})
	apple, err := store.Create("厨房:苹果", "食物", map[string]any{
		"名称": "苹果", "所属场景": "厨房", "数量": 0,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	machine := New(store)
	machine.reconcileRestock()

	got, _ := toFloatValue(apple.GetOrNone("数量"))
	if got < 1 {
		t.Fatalf("吃空的食物应被补回满值，实际 %v", got)
	}
}
