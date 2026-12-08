// sceneItems_test.go 固定「房间的物品列表由物品的所属场景反推」。
package engine

import (
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
)

// TestSceneItemsReconciledFromItemScene 是这次修复的主因：
// 物品的 所属场景 一改，房间的 物品 列表要跟着变。
//
// 不维护的话，物品永远「不在任何房间」，而拾取要求
// `物品.所属场景 = 角色.位置.场景` —— 于是房间里有苹果却谁都拿不起。
func TestSceneItemsReconciledFromItemScene(t *testing.T) {
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	store.AddTemplate("场景", map[string]any{"名称": "", "物品": []any{}, "在场": []any{}})
	if _, err := store.Create("客厅", "场景", map[string]any{"名称": "客厅"}, nil); err != nil {
		t.Fatal(err)
	}
	store.AddTemplate("物品", map[string]any{"名称": "", "所属场景": "", "持有人": ""})
	if _, err := store.Create("苹果", "物品", map[string]any{"名称": "苹果", "所属场景": "客厅"}, nil); err != nil {
		t.Fatal(err)
	}

	machine := New(store)
	machine.reconcileSceneItems()

	scene := store.Get("客厅")
	got, _ := scene.Get("物品")
	list, ok := got.([]any)
	if !ok {
		t.Fatalf("场景.物品 应是列表，实际 %T(%v)", got, got)
	}
	if len(list) != 1 || list[0] != "苹果" {
		t.Fatalf("场景.物品 应是 [苹果]，实际 %v", list)
	}

	// 物品被拿走（所属场景清空）→ 房间列表要变空。
	item := store.Get("苹果")
	_ = item.Set("所属场景", "")
	machine.reconcileSceneItems()
	got2, _ := scene.Get("物品")
	list2, _ := got2.([]any)
	if len(list2) != 0 {
		t.Fatalf("物品离开后场景.物品 应为空，实际 %v", list2)
	}
}

// TestCarriedItemLeavesSceneList 固定一条语义：被拿在手里的东西
// **仍然算房间里的东西**，但不可捡。
//
// 曾经把它从房间列表里排除，理由是「看起来像还在地上」。后果是：
// 一个人抱着食物，其他人就完全看不到那些食物（跨库看不到别人的携带列表），
// 实测另一个角色在同一个房间饿到 0 且永远「无解」。
//
// 拆成两个概念才对：
//
//	房间有什么（物理）  ← 本字段
//	我能捡什么（可用）  ← 持有人 为空
func TestCarriedItemLeavesSceneList(t *testing.T) {
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	store.AddTemplate("场景", map[string]any{"名称": "", "物品": []any{}, "在场": []any{}})
	if _, err := store.Create("客厅", "场景", map[string]any{"名称": "客厅"}, nil); err != nil {
		t.Fatal(err)
	}
	store.AddTemplate("物品", map[string]any{"名称": "", "所属场景": "", "持有人": ""})
	item, err := store.Create("苹果", "物品", map[string]any{"名称": "苹果", "所属场景": "客厅"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	machine := New(store)
	machine.reconcileSceneItems()
	scene := store.Get("客厅")
	if got, _ := scene.Get("物品"); len(got.([]any)) != 1 {
		t.Fatalf("在地上时应列在房间里，实际 %v", got)
	}

	// 被拿起：仍然列在房间里（物理上还在这个房间），
	// 「能不能捡」由持有人是否为空单独判断。
	_ = item.Set("持有人", "猫猫")
	machine.reconcileSceneItems()
	if got, _ := scene.Get("物品"); len(got.([]any)) != 1 {
		t.Fatalf("被拿在手里时仍应列在房间里（物理事实），实际 %v", got)
	}

	// 放下：回到房间列表。
	_ = item.Set("持有人", "")
	machine.reconcileSceneItems()
	if got, _ := scene.Get("物品"); len(got.([]any)) != 1 {
		t.Fatalf("放下后应回到房间列表，实际 %v", got)
	}
}
