// 作用域配置测试：headerResolver 把 key 翻译成带 Scopes 的 Principal。
package bootstrap

import (
	"context"
	"net/http"
	"testing"

	"github.com/RuiCat/Neko/config"
	nekomcp "github.com/RuiCat/Neko/mcp"
)

// TestResolverUsesPrincipals 固定「配了 principals 就按表授权」。
func TestResolverUsesPrincipals(t *testing.T) {
	cfg := config.Default()
	cfg.HttpToken = ""
	cfg.Principals = []config.PrincipalRule{
		{Key: "panel-0123456789abcdefghij", Name: "面板", Scopes: []string{"engine"}},
		{Key: "dsh-0123456789abcdefghijkl", Name: "DSH", Entity: "猫猫"},
	}
	if err := config.Set(cfg); err != nil {
		t.Fatalf("config.Set: %v", err)
	}
	t.Cleanup(func() { _ = config.Set(config.Default()) })

	resolver := headerResolver(nil)
	header := http.Header{}
	header.Set(nekomcp.HeaderKey, "panel-0123456789abcdefghij")
	principal, err := resolver.Resolve(context.Background(), header)
	if err != nil {
		t.Fatalf("panel 应通过: %v", err)
	}
	if principal.Peer != "面板" {
		t.Fatalf("Peer = %q，应为 面板（不能存明钥）", principal.Peer)
	}
	if !principal.Allows("engine") || principal.Allows("pipeline") {
		t.Fatalf("Scopes 没生效: %v", principal.Scopes)
	}
}

// TestResolverRejectsUnknownKey 固定「配了 principals 后未注册 key 被拒」。
//
// 这条最要紧：如果未注册 key 放行，漏配一把变成万能钥匙。
func TestResolverRejectsUnknownKey(t *testing.T) {
	cfg := config.Default()
	cfg.Principals = []config.PrincipalRule{{Key: "known-0123456789abcdefghij", Name: "已知"}}
	if err := config.Set(cfg); err != nil {
		t.Fatalf("config.Set: %v", err)
	}
	t.Cleanup(func() { _ = config.Set(config.Default()) })

	header := http.Header{}
	header.Set(nekomcp.HeaderKey, "没配过的")
	if _, err := headerResolver(nil).Resolve(context.Background(), header); err == nil {
		t.Fatal("未注册的 key 应被拒绝")
	}
}

// TestResolverFallsBackWithoutPrincipals 固定未配 principals 时的历史行为。
func TestResolverFallsBackWithoutPrincipals(t *testing.T) {
	cfg := config.Default()
	cfg.HttpToken = "single-token-0123456789abcdefghij"
	cfg.Principals = nil
	if err := config.Set(cfg); err != nil {
		t.Fatalf("config.Set: %v", err)
	}
	t.Cleanup(func() { _ = config.Set(config.Default()) })

	header := http.Header{}
	header.Set(nekomcp.HeaderKey, "single-token-0123456789abcdefghij")
	if _, err := headerResolver(nil).Resolve(context.Background(), header); err != nil {
		t.Fatalf("单 token 模式应通过: %v", err)
	}
	bad := http.Header{}
	bad.Set(nekomcp.HeaderKey, "错的")
	if _, err := headerResolver(nil).Resolve(context.Background(), bad); err == nil {
		t.Fatal("单 token 模式下错 key 应被拒绝")
	}
}
