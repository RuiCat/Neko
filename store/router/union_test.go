// 并集视图测试：Router 作为 entity.Store 时，引擎看到「所有实体」，
// 而写操作落在实体所属的那个库——这是「每实体一库」不需要改引擎的依据。
package router

import (
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
)

// unionFixture 建全局库（含场景）+ 猫猫 + 梦梦。
func unionFixture(t *testing.T) (*Router, *entity.MemStore, *entity.MemStore, *entity.MemStore) {
	t.Helper()
	world := newStore(t)
	world.AddTemplate("场景", map[string]any{"名称": ""})
	world.AddTemplate("角色", map[string]any{"基础": map[string]any{"名字": ""}})
	if _, err := world.Create("客厅", "场景", map[string]any{"名称": "客厅"}, nil); err != nil {
		t.Fatalf("world create: %v", err)
	}
	cat := newStore(t)
	if _, err := cat.Create("猫猫", "角色", map[string]any{"基础": map[string]any{"名字": "猫猫"}}, nil); err != nil {
		t.Fatalf("cat create: %v", err)
	}
	dog := newStore(t)
	if _, err := dog.Create("梦梦", "角色", map[string]any{"基础": map[string]any{"名字": "梦梦"}}, nil); err != nil {
		t.Fatalf("dog create: %v", err)
	}
	r := New(world)
	r.Attach("猫猫", cat)
	r.Attach("梦梦", dog)
	return r, world, cat, dog
}

// TestUnionSeesEverything 验证引擎视角能枚举到所有库的实体。
func TestUnionSeesEverything(t *testing.T) {
	r, _, _, _ := unionFixture(t)
	if got := r.Count(); got != 3 {
		t.Fatalf("Count() = %d, want 3（客厅 + 猫猫 + 梦梦）", got)
	}
	ids := []string{}
	for _, ent := range r.ListAll() {
		ids = append(ids, ent.ID)
	}
	// 断言排序而不写死具体顺序：按 id 的码位升序。
	want := []string{"客厅", "梦梦", "猫猫"}
	if len(ids) != len(want) {
		t.Fatalf("ListAll = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("ListAll = %v, want %v", ids, want)
		}
	}
	for _, id := range []string{"客厅", "猫猫", "梦梦"} {
		if r.Get(id) == nil {
			t.Fatalf("Get(%q) 为 nil", id)
		}
	}
}

// TestUnionWriteLandsInOwningStore 是核心断言：改哪个实体，就写进它自己的库。
// Entity.Set 是在对象上直接改，对象属于哪个库，Save 就写回哪个库——
// 所以引擎不需要知道「每实体一库」这件事。
func TestUnionWriteLandsInOwningStore(t *testing.T) {
	r, world, cat, dog := unionFixture(t)

	if err := r.Get("猫猫").Set("基础.名字", "改过"); err != nil {
		t.Fatalf("set cat: %v", err)
	}
	if err := r.Get("梦梦").Set("基础.名字", "也改过"); err != nil {
		t.Fatalf("set dog: %v", err)
	}
	if err := r.Get("客厅").Set("名称", "大客厅"); err != nil {
		t.Fatalf("set world: %v", err)
	}

	if err := r.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}

	// 各库重新 Load 后断言隔离：猫猫的改动不该出现在梦梦或全局库里。
	if err := cat.Load(); err != nil {
		t.Fatal(err)
	}
	if err := dog.Load(); err != nil {
		t.Fatal(err)
	}
	if err := world.Load(); err != nil {
		t.Fatal(err)
	}
	if got := cat.Get("猫猫").GetOrNone("基础.名字"); got != "改过" {
		t.Fatalf("猫猫库里的名字 = %v", got)
	}
	if got := dog.Get("梦梦").GetOrNone("基础.名字"); got != "也改过" {
		t.Fatalf("梦梦库里的名字 = %v", got)
	}
	if cat.Get("梦梦") != nil {
		t.Fatal("猫猫库里不该有梦梦")
	}
	if world.Get("猫猫") != nil {
		t.Fatal("全局库里不该有猫猫")
	}
	if got := world.Get("客厅").GetOrNone("名称"); got != "大客厅" {
		t.Fatalf("全局库里的场景名 = %v", got)
	}
}

// TestUnionQuerySelectorAcrossStores 验证规则匹配能跨库选到实体。
func TestUnionQuerySelectorAcrossStores(t *testing.T) {
	r, _, _, _ := fixture(t)
	// $[角色] 应命中两个角色，且都来自各自的库。
	sel, err := entity.ParseEntityRef("角色[*]")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := r.QuerySelector(sel)
	if len(got) != 2 {
		t.Fatalf("QuerySelector(角色[*]) = %d 个, want 2", len(got))
	}
}

// TestCreateInPlacesByPolicy 验证新建实体按策略落库。
func TestCreateInPlacesByPolicy(t *testing.T) {
	r, world, cat, _ := unionFixture(t)
	// 策略：类型含「角色」的新建实体放进「猫猫」的库（演示用）。
	r.SetCreateIn(func(id, typeName string) string {
		if typeName == "角色" {
			return "猫猫"
		}
		return ""
	})
	if _, err := r.Create("猫猫:新角色", "角色", map[string]any{"基础": map[string]any{"名字": "新的"}}, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	if cat.Get("猫猫:新角色") == nil {
		t.Fatal("按策略应落进猫猫的库")
	}
	if world.Get("猫猫:新角色") != nil {
		t.Fatal("不该落进全局库")
	}
}

// TestCreateDefaultsToWorld 验证没有策略时等价单库。
func TestCreateDefaultsToWorld(t *testing.T) {
	r, world, _, _ := unionFixture(t)
	if _, err := r.Create("新场景", "场景", map[string]any{"名称": "新"}, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	if world.Get("新场景") == nil {
		t.Fatal("默认应落进全局库")
	}
}

// TestTemplateLivesInWorld 验证模板权威位置是全局库。
func TestTemplateLivesInWorld(t *testing.T) {
	r, world, cat, _ := unionFixture(t)
	r.AddTemplate("只在全局", map[string]any{"字段": 1})
	if !world.HasTemplate("只在全局") {
		t.Fatal("模板应写进全局库")
	}
	if cat.HasTemplate("只在全局") {
		t.Fatal("模板不该写进实体库")
	}
	if !r.HasTemplate("只在全局") {
		t.Fatal("并集视图应能看到全局库的模板")
	}
}
