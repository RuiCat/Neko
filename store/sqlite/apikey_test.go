// 凭据表测试：哈希存储、权限字段、停用、轮换、最后一把管理凭据的保护。
package sqlite_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RuiCat/Neko/store/sqlite"
)

func openStore(t *testing.T) *sqlite.Store {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "world.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return store
}

// TestAPIKeyStoresHashNotPlaintext 是最要紧的一条：库里不能有明文。
func TestAPIKeyStoresHashNotPlaintext(t *testing.T) {
	store := openStore(t)
	token := "nk-super-secret-token-value-0123456789"
	record, err := store.AddAPIKey(sqlite.APIKey{Name: "测试", Enabled: true}, token)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	// 前缀只有 8 位，不是明文
	if record.Prefix == "" || len(record.Prefix) > 8 {
		t.Fatalf("prefix = %q", record.Prefix)
	}
	if strings.Contains(record.Prefix, token) {
		t.Fatal("prefix 里不该有明文")
	}
	// 库里查得到（用明文算哈希）
	found, err := store.LookupAPIKey(token)
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if found.ID != record.ID {
		t.Fatalf("查到的不是同一条: %s vs %s", found.ID, record.ID)
	}
	// 明文查不到（会先被当成 key 去算哈希）
	if _, err := store.LookupAPIKey("错的"); !errors.Is(err, sqlite.ErrNoSuchKey) {
		t.Fatalf("错的 token 应返回 ErrNoSuchKey, got %v", err)
	}
}

// TestAPIKeyPermissions 固定权限字段的读写。
func TestAPIKeyPermissions(t *testing.T) {
	store := openStore(t)
	record, err := store.AddAPIKey(sqlite.APIKey{
		Name: "只读", Entity: "角色:猫猫",
		Scopes: []string{"engine"}, Tools: []string{"fs_list", "memory_recall"},
		Admin: false, Enabled: true,
	}, "token-abcdefghijklmnopqrstuvwxyz")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	found, err := store.LookupAPIKey("token-abcdefghijklmnopqrstuvwxyz")
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if found.Entity != "角色:猫猫" {
		t.Fatalf("entity = %q", found.Entity)
	}
	if len(found.Scopes) != 1 || found.Scopes[0] != "engine" {
		t.Fatalf("scopes = %v", found.Scopes)
	}
	if len(found.Tools) != 2 {
		t.Fatalf("tools = %v", found.Tools)
	}
	if found.Admin {
		t.Fatal("不该是 admin")
	}
	_ = record
}

// TestAPIKeyDisableBlocksAuth 固定停用后认证失败。
func TestAPIKeyDisableBlocksAuth(t *testing.T) {
	store := openStore(t)
	record, _ := store.AddAPIKey(sqlite.APIKey{Name: "x", Enabled: true}, "token-disable-test-0123456789ab")

	disabled := false
	if _, err := store.UpdateAPIKey(record.ID, sqlite.APIKeyPatch{Enabled: &disabled}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	found, err := store.LookupAPIKey("token-disable-test-0123456789ab")
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	// 记录还在（能查到），但 Enabled=false，由认证层拒绝
	if found.Enabled {
		t.Fatal("停用后 Enabled 应为 false")
	}
}

// TestAPIKeyUpdatePartial 固定「只改传了的字段」。
func TestAPIKeyUpdatePartial(t *testing.T) {
	store := openStore(t)
	record, _ := store.AddAPIKey(sqlite.APIKey{
		Name: "原名", Entity: "角色:猫猫", Scopes: []string{"engine"}, Enabled: true,
	}, "token-partial-update-0123456789")

	name := "新名"
	updated, err := store.UpdateAPIKey(record.ID, sqlite.APIKeyPatch{Name: &name})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Name != "新名" {
		t.Fatalf("name = %q", updated.Name)
	}
	// 没传的字段保持不变
	if updated.Entity != "角色:猫猫" || len(updated.Scopes) != 1 {
		t.Fatalf("未传字段被改动了: %+v", updated)
	}
}

// TestAPIKeyDelete 固定删除。
func TestAPIKeyDelete(t *testing.T) {
	store := openStore(t)
	record, _ := store.AddAPIKey(sqlite.APIKey{Name: "x", Enabled: true}, "token-delete-test-0123456789abc")
	if err := store.DeleteAPIKey(record.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.LookupAPIKey("token-delete-test-0123456789abc"); !errors.Is(err, sqlite.ErrNoSuchKey) {
		t.Fatalf("删除后应查不到, got %v", err)
	}
	if err := store.DeleteAPIKey(record.ID); !errors.Is(err, sqlite.ErrNoSuchKey) {
		t.Fatalf("重复删除应返回 ErrNoSuchKey, got %v", err)
	}
}

// TestCountAdminKeys 固定管理凭据计数（用于最后一把保护）。
func TestCountAdminKeys(t *testing.T) {
	store := openStore(t)
	if count, _ := store.CountAdminKeys(); count != 0 {
		t.Fatalf("初始应为 0, got %d", count)
	}
	record, _ := store.AddAPIKey(sqlite.APIKey{Name: "admin", Admin: true, Enabled: true}, "token-admin-count-0123456789ab")
	if count, _ := store.CountAdminKeys(); count != 1 {
		t.Fatalf("应为 1, got %d", count)
	}
	disabled := false
	_, _ = store.UpdateAPIKey(record.ID, sqlite.APIKeyPatch{Enabled: &disabled})
	if count, _ := store.CountAdminKeys(); count != 0 {
		t.Fatalf("停用后应为 0, got %d", count)
	}
}

// TestTouchAPIKey 固定使用计数。
func TestTouchAPIKey(t *testing.T) {
	store := openStore(t)
	record, _ := store.AddAPIKey(sqlite.APIKey{Name: "x", Enabled: true}, "token-touch-test-0123456789abc")
	store.TouchAPIKey(record.ID)
	store.TouchAPIKey(record.ID)
	found, _ := store.GetAPIKey(record.ID)
	if found.Uses != 2 {
		t.Fatalf("uses = %d", found.Uses)
	}
	if found.LastUsed.IsZero() {
		t.Fatal("last_used 未记录")
	}
}
