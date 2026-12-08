package router

import (
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
)

// TestViewCreateUsesPlacementPolicy 固定一条曾让新角色挤进别人库的缺陷：
// View.Create 直接落到 primary，绕过了 router 的放置策略。
func TestViewCreateUsesPlacementPolicy(t *testing.T) {
	world := entity.NewStore(t.TempDir())
	if err := world.Load(); err != nil {
		t.Fatal(err)
	}
	world.AddTemplate("角色基础", map[string]any{"基础": map[string]any{"名字": ""}})

	r := New(world)
	opened := map[string]entity.Store{}
	// 放置策略：角色进自己的库，其余进全局库。
	r.SetCreateIn(func(id, typeName string) string {
		if typeName == "角色基础" {
			return id
		}
		return ""
	})
	r.SetOpenStore(func(entityID string) (entity.Store, error) {
		own := entity.NewStore(t.TempDir())
		if err := own.Load(); err != nil {
			return nil, err
		}
		own.AddTemplate("角色基础", world.GetTemplate("角色基础"))
		opened[entityID] = own
		return own, nil
	})

	// 猫猫先有库，然后从她的视图新建梦梦。
	if _, err := r.Create("角色:猫猫", "角色基础", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	view := r.View("角色:猫猫")
	if _, err := view.Create("角色:梦梦", "角色基础", map[string]any{}, nil); err != nil {
		t.Fatalf("view.Create: %v", err)
	}

	if _, ok := opened["角色:梦梦"]; !ok {
		t.Fatal("新建的角色应当开出自己的库，而不是挤进猫猫的库")
	}
	if opened["角色:猫猫"].Get("角色:梦梦") != nil {
		t.Fatal("梦梦不该出现在猫猫的库里")
	}
}
