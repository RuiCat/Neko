// 路由规则测试：全局库 ⊕ 实体库的读回落、写归属、跨实体隔离。
package router

import (
	"errors"
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
)

// newStore builds one in-memory store and returns it.
func newStore(t *testing.T) *entity.MemStore {
	t.Helper()
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	return store
}

// fixture builds 全局库 + 猫猫 + 梦梦 三个库。
func fixture(t *testing.T) (*Router, *entity.MemStore, *entity.MemStore, *entity.MemStore) {
	t.Helper()
	world := newStore(t)
	world.AddTemplate("场景", map[string]any{"名称": ""})
	if _, err := world.Create("客厅", "场景", map[string]any{"名称": "客厅"}, nil); err != nil {
		t.Fatalf("world create: %v", err)
	}

	cat := newStore(t)
	cat.AddTemplate("角色", map[string]any{"基础": map[string]any{"名字": ""}})
	if _, err := cat.Create("猫猫", "角色", map[string]any{"基础": map[string]any{"名字": "猫猫"}}, nil); err != nil {
		t.Fatalf("cat create: %v", err)
	}

	dog := newStore(t)
	dog.AddTemplate("角色", map[string]any{"基础": map[string]any{"名字": ""}})
	if _, err := dog.Create("梦梦", "角色", map[string]any{"基础": map[string]any{"名字": "梦梦"}}, nil); err != nil {
		t.Fatalf("dog create: %v", err)
	}

	r := New(world)
	r.Attach("猫猫", cat)
	r.Attach("梦梦", dog)
	return r, world, cat, dog
}

// TestViewSeesOwnAndGlobal 验证「先自己、后全局」。
func TestViewSeesOwnAndGlobal(t *testing.T) {
	r, _, _, _ := fixture(t)
	view := r.View("猫猫")

	if got := view.Get("猫猫"); got == nil || got.GetOrNone("基础.名字") != "猫猫" {
		t.Fatalf("看不到自己: %v", got)
	}
	if got := view.Get("客厅"); got == nil {
		t.Fatal("看不到全局库里的场景")
	}
	if got := view.Get("梦梦"); got != nil {
		t.Fatalf("不该看见别的角色的实体: %v", got.ID)
	}
	if got := view.Count(); got != 2 {
		t.Fatalf("Count() = %d, want 2（自己 + 场景）", got)
	}
}

// TestListAllMergesBothStores 验证合并列表去重且有序。
func TestListAllMergesBothStores(t *testing.T) {
	r, _, _, _ := fixture(t)
	ids := []string{}
	for _, ent := range r.View("猫猫").ListAll() {
		ids = append(ids, ent.ID)
	}
	want := []string{"客厅", "猫猫"}
	if len(ids) != len(want) || ids[0] != want[0] || ids[1] != want[1] {
		t.Fatalf("ListAll = %v, want %v", ids, want)
	}
}

// TestCrossEntityReadIsRefused 是隔离的核心断言。
func TestCrossEntityReadIsRefused(t *testing.T) {
	r, _, _, _ := fixture(t)
	view := r.View("猫猫")
	if _, err := view.GetOrRaise("梦梦"); !errors.Is(err, ErrCrossEntityRead) {
		t.Fatalf("跨实体读应被拒绝，得到 %v", err)
	}
}

// TestWriteGoesToOwnStore 验证写落在自己的库，不污染全局库。
func TestWriteGoesToOwnStore(t *testing.T) {
	r, world, cat, _ := fixture(t)
	view := r.View("猫猫")

	if err := view.Get("猫猫").Set("基础.名字", "改过的猫猫"); err != nil {
		t.Fatalf("set: %v", err)
	}
	if got := cat.Get("猫猫").GetOrNone("基础.名字"); got != "改过的猫猫" {
		t.Fatalf("自己的库没改到: %v", got)
	}
	// 全局库里没有「猫猫」，所以也没被写脏。
	if world.Get("猫猫") != nil {
		t.Fatal("全局库不该出现角色实体")
	}
}

// TestWriteToGlobalEntityDoesNotLeak 验证改全局实体时改的是全局库本身
// （场景在场同步这类引擎写入走这条），但不会凭空在世界库造角色。
func TestWriteToGlobalEntityDoesNotLeak(t *testing.T) {
	r, world, _, _ := fixture(t)
	view := r.View("猫猫")

	scene := view.Get("客厅")
	if scene == nil {
		t.Fatal("看不到场景")
	}
	if err := scene.Set("在场", []any{"猫猫"}); err != nil {
		t.Fatalf("set: %v", err)
	}
	ids, _ := world.Get("客厅").GetOrNone("在场").([]any)
	if len(ids) != 1 || ids[0] != "猫猫" {
		t.Fatalf("全局库的在场 = %v", ids)
	}
}

// TestAttachDetach 验证动态挂载/卸载。
func TestAttachDetach(t *testing.T) {
	r, _, _, _ := fixture(t)
	if got := len(r.Entities()); got != 2 {
		t.Fatalf("Entities() = %d", got)
	}
	r.Detach("梦梦")
	if got := len(r.Entities()); got != 1 {
		t.Fatalf("Detach 后 Entities() = %d", got)
	}
	// 没有自己的库时只看全局库。
	if got := r.View("梦梦").Get("客厅"); got == nil {
		t.Fatal("无自有库的视图仍应看到全局库")
	}
}

// TestResolveReportsOwner 验证「谁拥有这个实体」的诊断口径。
func TestResolveReportsOwner(t *testing.T) {
	r, _, _, _ := fixture(t)
	if owner, _ := r.Resolve("猫猫", "猫猫"); owner != "own" {
		t.Fatalf("猫猫 的归属 = %q, want own", owner)
	}
	if owner, _ := r.Resolve("猫猫", "客厅"); owner != "world" {
		t.Fatalf("客厅 的归属 = %q, want world", owner)
	}
	if owner, _ := r.Resolve("猫猫", "不存在"); owner != "" {
		t.Fatalf("不存在的实体归属 = %q, want 空", owner)
	}
}

// TestSaveAllFlushesEverything 验证收尾时所有库都落盘。
func TestSaveAllFlushesEverything(t *testing.T) {
	r, world, cat, dog := fixture(t)
	if err := r.SaveAll(); err != nil {
		t.Fatalf("save all: %v", err)
	}
	// SaveAll 之后再 Load，数据仍在即为落盘成功。
	for name, store := range map[string]*entity.MemStore{"world": world, "cat": cat, "dog": dog} {
		if err := store.Load(); err != nil {
			t.Fatalf("%s reload: %v", name, err)
		}
	}
	if cat.Get("猫猫") == nil {
		t.Fatal("猫猫 落盘后丢失")
	}
	if world.Get("客厅") == nil {
		t.Fatal("客厅 落盘后丢失")
	}
}
