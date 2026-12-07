// 认证测试：身份只来自凭据库，请求头里的实体不再有任何作用。
package bootstrap

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	nekomcp "github.com/RuiCat/Neko/mcp"
	"github.com/RuiCat/Neko/store/sqlite"
)

// newKeyStore 建一个带凭据表的 store。
func newKeyStore(t *testing.T) *sqlite.Store {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "world.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return store
}

// TestResolverUsesKeyRecord 固定「实体与权限全部来自凭据记录」。
func TestResolverUsesKeyRecord(t *testing.T) {
	keys := newKeyStore(t)
	const token = "test-token-0123456789abcdefghij"
	if _, err := keys.AddAPIKey(sqlite.APIKey{
		Name: "面板", Entity: "角色:猫猫",
		Scopes: []string{"engine"}, Tools: []string{"fs_list"}, Enabled: true,
	}, token); err != nil {
		t.Fatalf("Add: %v", err)
	}

	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	principal, err := headerResolver(keys).Resolve(context.Background(), header)
	if err != nil {
		t.Fatalf("应通过: %v", err)
	}
	if principal.Entity != "角色:猫猫" {
		t.Fatalf("Entity = %q", principal.Entity)
	}
	if principal.Peer != "面板" {
		t.Fatalf("Peer = %q（应是名字，不是明钥）", principal.Peer)
	}
	if !principal.Allows("engine") || principal.Allows("pipeline") {
		t.Fatalf("Scopes 没生效: %v", principal.Scopes)
	}
	if !principal.AllowsTool("fs_list") || principal.AllowsTool("fs_write") {
		t.Fatalf("Tools 没生效: %v", principal.Tools)
	}
}

// TestResolverIgnoresEntityHeader 是关键一条：伪造实体头没有效果。
//
// 早先允许 X-Neko-Entity 覆盖 key 绑定的实体，等于一把只读 key 改个头
// 就能读别人的库。这条断言把那个入口永久堵死。
func TestResolverIgnoresEntityHeader(t *testing.T) {
	keys := newKeyStore(t)
	const token = "test-token-0123456789abcdefghij"
	if _, err := keys.AddAPIKey(sqlite.APIKey{
		Name: "猫猫", Entity: "角色:猫猫", Enabled: true,
	}, token); err != nil {
		t.Fatalf("Add: %v", err)
	}

	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	header.Set("X-Neko-Entity", "角色:梦梦") // 伪造
	principal, err := headerResolver(keys).Resolve(context.Background(), header)
	if err != nil {
		t.Fatalf("应通过: %v", err)
	}
	if principal.Entity != "角色:猫猫" {
		t.Fatalf("实体被请求头改掉了: %q", principal.Entity)
	}
}

// TestResolverRejectsUnknownToken 固定未注册凭据被拒。
func TestResolverRejectsUnknownToken(t *testing.T) {
	keys := newKeyStore(t)
	header := http.Header{}
	header.Set("Authorization", "Bearer 没注册的")
	if _, err := headerResolver(keys).Resolve(context.Background(), header); err == nil {
		t.Fatal("未注册的凭据应被拒绝")
	}
}

// TestResolverRejectsDisabledKey 固定停用的凭据被拒。
func TestResolverRejectsDisabledKey(t *testing.T) {
	keys := newKeyStore(t)
	const token = "test-token-0123456789abcdefghij"
	record, _ := keys.AddAPIKey(sqlite.APIKey{Name: "x", Enabled: true}, token)
	disabled := false
	if _, err := keys.UpdateAPIKey(record.ID, sqlite.APIKeyPatch{Enabled: &disabled}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	if _, err := headerResolver(keys).Resolve(context.Background(), header); err == nil {
		t.Fatal("停用的凭据应被拒绝")
	}
}

// TestResolverNoTokenNoBinding 固定「不带凭据就没有绑定」。
func TestResolverNoTokenNoBinding(t *testing.T) {
	keys := newKeyStore(t)
	principal, err := headerResolver(keys).Resolve(context.Background(), http.Header{})
	if err != nil {
		t.Fatalf("不带凭据不该报错: %v", err)
	}
	if principal.Entity != "" {
		t.Fatalf("不该有绑定: %q", principal.Entity)
	}
}

// TestResolverWithoutKeysRejects 固定「没有凭据表的部署拒绝带凭据的请求」。
//
// JSON 后端没有 api_key 表：这种部署要么是本机单机（不带凭据），
// 要么就是配错了——带凭据却被拒比「默默放行」好。
func TestResolverWithoutKeysRejects(t *testing.T) {
	header := http.Header{}
	header.Set("Authorization", "Bearer 随便什么")
	if _, err := headerResolver(nil).Resolve(context.Background(), header); err == nil {
		t.Fatal("没有凭据表时应拒绝带凭据的请求")
	}
}

var _ = nekomcp.Principal{}
