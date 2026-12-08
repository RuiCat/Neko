// carriedItems_test.go 固定「角色能知道自己手里有什么」。
package engine

import (
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
)

// TestCarriedItemsReconciledFromHolder 是这次修复的主因。
//
// 物品只有 `持有人 = 角色名字` 这一个方向，角色无法回答「我手里有什么」。
// 后果：手里攥着苹果却视而不见，饿了还跑去别的房间找饭。
func TestCarriedItemsReconciledFromHolder(t *testing.T) {
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	store.AddTemplate("角色基础", map[string]any{
		"基础": map[string]any{"名字": ""},
		"携带": map[string]any{"物品": []any{}},
	})
	if _, err := store.Create("角色:猫猫", "角色基础", map[string]any{
		"基础": map[string]any{"名字": "猫猫"},
	}, nil); err != nil {
		t.Fatal(err)
	}
	store.AddTemplate("物品", map[string]any{"名称": "", "所属场景": "", "持有人": ""})
	apple, err := store.Create("苹果", "物品", map[string]any{"名称": "苹果", "持有人": "猫猫"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	machine := New(store)
	machine.reconcileCarriedItems()

	role := store.Get("角色:猫猫")
	got, _ := role.Get("携带.物品")
	list, ok := got.([]any)
	if !ok || len(list) != 1 || list[0] != "苹果" {
		t.Fatalf("携带.物品 应是 [苹果]，实际 %v", got)
	}

	// 放下 → 列表变空。
	_ = apple.Set("持有人", "")
	machine.reconcileCarriedItems()
	got2, _ := role.Get("携带.物品")
	if list2, _ := got2.([]any); len(list2) != 0 {
		t.Fatalf("放下后 携带.物品 应为空，实际 %v", list2)
	}
}

// TestCarriedItemsSkipsAmbiguousNames 重名时不猜。
//
// `持有人` 存的是名字不是 id，两个角色同名时无法确定是谁——宁可不显示，
// 也不能把物品挂到别人手上（那会让角色「凭空多出一件东西」）。
func TestCarriedItemsSkipsAmbiguousNames(t *testing.T) {
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	store.AddTemplate("角色基础", map[string]any{
		"基础": map[string]any{"名字": ""},
		"携带": map[string]any{"物品": []any{}},
	})
	for _, id := range []string{"角色:甲", "角色:乙"} {
		if _, err := store.Create(id, "角色基础", map[string]any{
			"基础": map[string]any{"名字": "同名"},
		}, nil); err != nil {
			t.Fatal(err)
		}
	}
	store.AddTemplate("物品", map[string]any{"名称": "", "所属场景": "", "持有人": ""})
	if _, err := store.Create("苹果", "物品", map[string]any{"名称": "苹果", "持有人": "同名"}, nil); err != nil {
		t.Fatal(err)
	}

	machine := New(store)
	machine.reconcileCarriedItems()

	for _, id := range []string{"角色:甲", "角色:乙"} {
		got, _ := store.Get(id).Get("携带.物品")
		if list, _ := got.([]any); len(list) != 0 {
			t.Fatalf("%s 不该拿到重名者的物品，实际 %v", id, list)
		}
	}
}
