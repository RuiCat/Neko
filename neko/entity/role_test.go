// role_test.go 固定「是不是角色」的判据。
package entity

import "testing"

// TestIsRoleEntityFollowsParentChain 固定一条漏判：
//
//	@实体 角色定义:猫娘 [角色基础, 猫娘, 猫耳, ...]
//	@实例 角色:梦梦     [角色定义:猫娘]
//
// 梦梦的 Types 只有 角色定义:猫娘，而 角色基础 在它的父链上。
// 只看 Types 数组会判成「不是角色」——于是所有按「是不是角色」分流的功能
// （携带.物品 同步、脚本隔离判据）都跳过她。
//
// 实测后果：她抱着苹果却说「家里没吃的」，因为携带列表没人给她同步。
func TestIsRoleEntityFollowsParentChain(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	store.AddTemplate("角色基础", map[string]any{"基础": map[string]any{"名字": ""}})
	store.AddTemplate("猫娘", map[string]any{"外形": map[string]any{"耳": "猫耳"}})
	// 组合类型：父列表里有 角色基础。
	store.AddTemplate("角色定义:猫娘", map[string]any{})
	store.SetTemplateParents("角色定义:猫娘", []string{"角色基础", "猫娘"})
	// 实例只写组合类型（模拟 @实例 的写法）。
	ent, err := store.CreateWithTypes("角色:梦梦", []string{"角色定义:猫娘"},
		map[string]any{"基础": map[string]any{"名字": "梦梦"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ent.Types) != 1 || ent.Types[0] != "角色定义:猫娘" {
		t.Fatalf("前提：实例 Types 应只有组合类型，实际 %v", ent.Types)
	}

	if !IsRoleEntity(store, "角色基础", "角色:梦梦") {
		t.Fatal("沿父链看 角色基础 应在链上，应判为角色")
	}
	// 非角色实体仍要判 false。
	if _, err := store.Create("苹果", "猫娘", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	if IsRoleEntity(store, "角色基础", "苹果") {
		t.Fatal("苹果不是角色")
	}
}
