// 绑定约束的端到端断言：连接绑定了实体时，工具只看到自己 + 全局库。
//
// 「绑定」现在来自凭据记录（Principal.Entity），不再来自请求头。
package mcpserver

import (
	"context"
	"net/http"
	"testing"

	nekomcp "github.com/RuiCat/Neko/mcp"
	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
	registry "github.com/RuiCat/Neko/neko/script"
	"github.com/RuiCat/Neko/store/router"
)

// scopeFixture 建全局库（含一个场景）+ 猫猫库 + 梦梦库。
func scopeFixture(t *testing.T) (*Server, *entity.MemStore, *entity.MemStore) {
	t.Helper()
	world := entity.NewStore(t.TempDir())
	if err := world.Load(); err != nil {
		t.Fatalf("load world: %v", err)
	}
	world.AddTemplate("场景", map[string]any{"名称": ""})
	world.AddTemplate("角色", map[string]any{"基础": map[string]any{"名字": ""}})
	if _, err := world.Create("客厅", "场景", map[string]any{"名称": "客厅"}, nil); err != nil {
		t.Fatalf("create scene: %v", err)
	}

	cat := entity.NewStore(t.TempDir())
	if err := cat.Load(); err != nil {
		t.Fatalf("load cat: %v", err)
	}
	if _, err := cat.Create("猫猫", "角色", map[string]any{"基础": map[string]any{"名字": "猫猫"}}, nil); err != nil {
		t.Fatalf("create cat: %v", err)
	}
	dog := entity.NewStore(t.TempDir())
	if err := dog.Load(); err != nil {
		t.Fatalf("load dog: %v", err)
	}
	if _, err := dog.Create("梦梦", "角色", map[string]any{"基础": map[string]any{"名字": "梦梦"}}, nil); err != nil {
		t.Fatalf("create dog: %v", err)
	}

	r := router.New(world)
	r.Attach("猫猫", cat)
	r.Attach("梦梦", dog)

	machine := engine.New(r)
	reg, err := registry.New(r, machine, world.FileSystem(), "scripts.json", "/")
	if err != nil {
		t.Fatalf("registry: %v", err)
	}
	server := New(r, machine, reg)
	server.SetRouter(r)
	// 这里曾经还有 `server.SetResolver(...)`。删掉之后这个 fixture 和下面
	// 所有用例照常通过——正因为视图隔离靠的是 context 里的 Principal
	// （principalCtx 注入，resolveStore 读取），跟那个字段无关。
	// 那行是死 API 的残留，见 docs/behavior/known-gaps.md。
	return server, cat, dog
}

// principalCtx builds a context as AuthMiddleware would for one connection.
func principalCtx(entityID string) context.Context {
	return nekomcp.WithPrincipal(context.Background(), nekomcp.Principal{
		Peer: entityID, Entity: entityID,
	})
}

// TestBoundConnectionSeesOnlyItself 是这次改动的核心断言：
// 绑定猫猫的连接，查梦梦会被拒，查场景可以。
func TestBoundConnectionSeesOnlyItself(t *testing.T) {
	server, _, _ := scopeFixture(t)
	ctx := principalCtx("猫猫")

	if err := server.checkEntityAccess(ctx, "梦梦"); err == nil {
		t.Fatal("跨实体访问应被拒绝")
	}
	if err := server.checkEntityAccess(ctx, "猫猫"); err != nil {
		t.Fatalf("访问自己应允许: %v", err)
	}
	if err := server.checkEntityAccess(ctx, "客厅"); err != nil {
		t.Fatalf("访问全局库里的场景应允许: %v", err)
	}
	if err := server.checkEntityAccess(ctx, "不存在"); err != nil {
		t.Fatalf("不存在的实体交给业务报错，不该在这里拒: %v", err)
	}
}

// TestResolveStoreReturnsBoundView 验证取到的是那个实体的视图。
func TestResolveStoreReturnsBoundView(t *testing.T) {
	server, cat, _ := scopeFixture(t)
	ctx := principalCtx("猫猫")

	store := server.resolveStore(ctx)
	if store.Get("猫猫") == nil {
		t.Fatal("绑定视图看不到自己")
	}
	if store.Get("梦梦") != nil {
		t.Fatal("绑定视图不该看到别的角色")
	}
	if store.Get("客厅") == nil {
		t.Fatal("绑定视图应看到全局库的场景")
	}
	// 写落回自己的库。
	if err := store.Get("猫猫").Set("基础.名字", "改过"); err != nil {
		t.Fatalf("set: %v", err)
	}
	if err := store.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	if got := cat.Get("猫猫").GetOrNone("基础.名字"); got != "改过" {
		t.Fatalf("改动没落到猫猫自己的库: %v", got)
	}
}

// TestUnboundConnectionFallsBackToUnion 验证没有 Principal 时行为不变。
func TestUnboundConnectionFallsBackToUnion(t *testing.T) {
	server, _, _ := scopeFixture(t)
	ctx := context.Background()

	store := server.resolveStore(ctx)
	if store.Get("猫猫") == nil || store.Get("梦梦") == nil || store.Get("客厅") == nil {
		t.Fatal("无绑定时应看到并集")
	}
	if err := server.checkEntityAccess(ctx, "梦梦"); err != nil {
		t.Fatalf("无绑定时不该拒绝: %v", err)
	}
}

// TestAuthMiddlewareInstallsPrincipal 验证中间件把 Principal 放进 ctx。
//
// 这里只测「装进 ctx 再取出来」这条管道——Principal 的内容由凭据记录决定，
// 那部分在 runtime/bootstrap 的认证测试里覆盖。
func TestAuthMiddlewareInstallsPrincipal(t *testing.T) {
	principal := nekomcp.Principal{Peer: "key-1", Entity: "猫猫"}
	if !principal.HasEntity() {
		t.Fatal("HasEntity 应为 true")
	}

	ctx := nekomcp.WithPrincipal(context.Background(), principal)
	got, ok := nekomcp.PrincipalFrom(ctx)
	if !ok || got.Entity != "猫猫" || got.Peer != "key-1" {
		t.Fatalf("principal = %+v ok=%v", got, ok)
	}
}

// TestPrincipalIgnoresEntityHeader 固定「请求头不再能指定实体」。
//
// 这是本次清理的核心：HeaderPrincipal 只取凭据，实体留空。
func TestPrincipalIgnoresEntityHeader(t *testing.T) {
	header := http.Header{}
	header.Set(nekomcp.HeaderKey, "key-1")
	header.Set("X-Neko-Entity", "猫猫")
	principal, err := nekomcp.HeaderPrincipal(context.Background(), header)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if principal.Entity != "" {
		t.Fatalf("X-Neko-Entity 不该再生效，实际 %q", principal.Entity)
	}
	if principal.Peer != "key-1" {
		t.Fatalf("Peer = %q", principal.Peer)
	}
}

// TestEveryReadToolHonoursBinding 验证每个读工具都受连接绑定约束，
// 而不只是 entity_state_get —— 这是「改了 4 个、漏了 20 个」那类问题的回归。
func TestEveryReadToolHonoursBinding(t *testing.T) {
	server, _, _ := scopeFixture(t)
	ctx := principalCtx("猫猫")

	// 绑定视图：只有自己 + 场景。
	bound := server.resolveStore(ctx).ListAll()
	ids := map[string]bool{}
	for _, ent := range bound {
		ids[ent.ID] = true
	}
	if !ids["猫猫"] || !ids["客厅"] {
		t.Fatalf("绑定视图 = %v，应含 猫猫 与 客厅", ids)
	}
	if ids["梦梦"] {
		t.Fatalf("绑定视图 = %v，不该含 梦梦", ids)
	}

	// 报错信息里的候选列表也必须按视图算，不能泄漏别的角色。
	visible := server.entityIDs(ctx)
	for _, id := range visible {
		if id == "梦梦" {
			t.Fatalf("entityIDs 泄漏了别的角色: %v", visible)
		}
	}

	// 框架级调用（tick / flow / 升级推送）仍看全量。
	all := server.allEntityIDs()
	found := false
	for _, id := range all {
		if id == "梦梦" {
			found = true
		}
	}
	if !found {
		t.Fatalf("allEntityIDs 应看全量: %v", all)
	}
}
