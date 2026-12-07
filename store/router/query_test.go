// 视图查询测试：绑定连接必须能查到全局库里的实体。
//
// 这条来自一次真实现场：entity_state_get("世界") 能读到值，但
// entity_query("世界") 返回 0——因为 view.Query 只查了自己的库。
package router_test

import (
	"path/filepath"
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/store/router"
	"github.com/RuiCat/Neko/store/sqlite"
)

// buildRouter 建全局库（含场景）+ 一个角色的库。
func buildRouter(t *testing.T) (*router.Router, entity.Store) {
	t.Helper()
	dir := t.TempDir()
	world, err := sqlite.Open(filepath.Join(dir, "world.db"))
	if err != nil {
		t.Fatalf("open world: %v", err)
	}
	// 直接用 Create：CreateWithTypes 要求类型列表非空，而这里只是要一个
	// 能按 id 查到的全局实体。
	if _, err := world.Create("客厅", "", map[string]any{"名称": "客厅"}, nil); err != nil {
		t.Fatalf("create 客厅: %v", err)
	}
	r := router.New(world)
	r.SetCreateIn(func(id, typeName string) string {
		if id == "客厅" {
			return ""
		}
		return id
	})
	r.SetOpenStore(func(entityID string) (entity.Store, error) {
		own, openErr := sqlite.Open(filepath.Join(dir, "entities", entityID+".db"))
		if openErr != nil {
			return nil, openErr
		}
		return own, nil
	})
	view := r.View("猫猫")
	if _, err := view.Create("猫猫", "", map[string]any{"名字": "猫猫"}, nil); err != nil {
		t.Fatalf("create 猫猫: %v", err)
	}
	return r, world
}

// TestViewQuerySeesGlobalEntities 是这次修的核心断言。
func TestViewQuerySeesGlobalEntities(t *testing.T) {
	r, _ := buildRouter(t)
	view := r.View("猫猫")

	for _, query := range []string{"客厅", "[*]"} {
		results, err := view.Query(query)
		if err != nil {
			t.Fatalf("Query(%q): %v", query, err)
		}
		found := false
		for _, ent := range results {
			if ent.ID == "客厅" {
				found = true
			}
		}
		if !found {
			ids := make([]string, 0, len(results))
			for _, ent := range results {
				ids = append(ids, ent.ID)
			}
			t.Fatalf("Query(%q) 没查到全局实体 客厅，只返回 %v", query, ids)
		}
	}
}

// TestViewQuerySeesOwnEntity 固定自己的库照样查得到。
func TestViewQuerySeesOwnEntity(t *testing.T) {
	r, _ := buildRouter(t)
	results, err := r.View("猫猫").Query("猫猫")
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(results) != 1 || results[0].ID != "猫猫" {
		t.Fatalf("results = %v", results)
	}
}

// TestViewQueryDoesNotDuplicate 固定同名实体不重复出现。
func TestViewQueryDoesNotDuplicate(t *testing.T) {
	r, _ := buildRouter(t)
	all, err := r.View("猫猫").Query("[*]")
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	seen := map[string]int{}
	for _, ent := range all {
		seen[ent.ID]++
	}
	for id, count := range seen {
		if count > 1 {
			t.Fatalf("%s 出现了 %d 次", id, count)
		}
	}
}
