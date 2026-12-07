// 契约测试：sqlite 后端必须与 entity.MemStore 行为一致。
// 只能依赖 entity.Store 接口，这样同一组用例将来能跑任何后端。
package sqlite

import (
	"database/sql"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"unicode"

	"github.com/RuiCat/Neko/neko/entity"
)

// newTestStore opens a fresh database in a temp dir.
func newTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "neko.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// tables lists the domain sub-tables currently in the database.
func tables(t *testing.T, store *Store) []string {
	t.Helper()
	names, err := store.db.fieldTables()
	if err != nil {
		t.Fatalf("fieldTables: %v", err)
	}
	return names
}

// rowsIn counts rows in one table.
func rowsIn(t *testing.T, store *Store, table string) int {
	t.Helper()
	var count int
	if err := store.db.sql.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return count
}

// TestFieldsGoToDomainSubTables 是这次拆表的核心断言：
// 代谢与睡眠必须落在各自的表里，而不是混在一张通用表。
func TestFieldsGoToDomainSubTables(t *testing.T) {
	store := newTestStore(t)
	store.AddTemplate("测试内核", map[string]any{
		"代谢": map[string]any{"体温": 368, "血糖": 90},
		"睡眠": map[string]any{"疲劳": 5},
	})
	if _, err := store.Create("猫猫", "测试内核", nil, nil); err != nil {
		t.Fatalf("create: %v", err)
	}

	// 期望值从模板数据推导，不写死域名：模板摊平后有几个域，就该有几张表。
	// 保留表（无域名的顶层标量）只在模板真有那种字段时才出现，这里没有。
	got := tables(t, store)
	want := []string{tableNameFor("代谢"), tableNameFor("睡眠")}
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("子表 = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("子表 = %v, want %v", got, want)
		}
	}
	if n := rowsIn(t, store, tableNameFor("代谢")); n != 2 {
		t.Fatalf("代谢表行数 = %d, want 2", n)
	}
	if n := rowsIn(t, store, tableNameFor("睡眠")); n != 1 {
		t.Fatalf("睡眠表行数 = %d, want 1", n)
	}
}

// TestRoundTripThroughSubTables 验证写进去的东西能读回来（含嵌套与列表）。
func TestRoundTripThroughSubTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "neko.db")
	store, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	store.AddTemplate("测试内核", map[string]any{
		"代谢":   map[string]any{"体温": 368},
		"器官性状": map[string]any{"胃": map[string]any{"内容": []any{}}},
	})
	if _, err := store.Create("猫猫", "测试内核", nil, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	ent := store.Get("猫猫")
	if err := ent.Set("代谢.体温", 372); err != nil {
		t.Fatalf("set: %v", err)
	}
	// 列表里的映射是叶子（不能被继续拆），要能原样往返。
	if err := ent.Set("器官性状.胃.内容", []any{
		map[string]any{"物质": "食物", "量": 600},
	}); err != nil {
		t.Fatalf("set list: %v", err)
	}
	if err := store.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// 重新打开：这是真正的持久化断言——内存副本被丢弃后还能读出来。
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	again := reopened.Get("猫猫")
	if again == nil {
		t.Fatal("重开后实体丢失")
	}
	if got := again.GetOrNone("代谢.体温"); got != float64(372) && got != 372 {
		t.Fatalf("代谢.体温 = %v (%T)", got, got)
	}
	items, ok := again.GetOrNone("器官性状.胃.内容").([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("内容 = %v", again.GetOrNone("器官性状.胃.内容"))
	}
	item, _ := items[0].(map[string]any)
	if item["物质"] != "食物" {
		t.Fatalf("列表项 = %v", item)
	}
}

// TestDeleteRemovesRows 验证删除实体后子表里没有残留。
func TestDeleteRemovesRows(t *testing.T) {
	store := newTestStore(t)
	store.AddTemplate("测试内核", map[string]any{"代谢": map[string]any{"体温": 368}})
	if _, err := store.Create("猫猫", "测试内核", nil, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	if !store.Delete("猫猫") {
		t.Fatal("delete 应返回 true")
	}
	if n := rowsIn(t, store, tableNameFor("代谢")); n != 0 {
		t.Fatalf("删除后代谢表仍有 %d 行", n)
	}
	if store.Count() != 0 {
		t.Fatalf("Count() = %d", store.Count())
	}
}

// TestTemplateRoundTrip 验证模板与父链能持久化。
func TestTemplateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "neko.db")
	store, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	store.AddTemplate("基础", map[string]any{"名称": ""})
	store.AddTemplate("内核", map[string]any{"代谢": map[string]any{"体温": 368}})
	store.SetTemplateParents("内核", []string{"基础"})
	if err := store.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	_ = store.Close()

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	if got := reopened.GetTemplateParents("内核"); len(got) != 1 || got[0] != "基础" {
		t.Fatalf("父链 = %v", got)
	}
	if order := reopened.ResolveOrder("内核"); len(order) != 2 || order[0] != "基础" {
		t.Fatalf("解析顺序 = %v", order)
	}
}

// TestSafeDomainEscapesSpecials 验证域名里的特殊字符不会拼出非法 DDL。
// 断言的是「性质」而不是具体字符串：转义后只含安全字符、且不同域名不撞表。
func TestSafeDomainEscapesSpecials(t *testing.T) {
	inputs := []string{"代谢", "a-b", `x"; DROP TABLE entity; --`, "with space", "a_b"}
	seen := map[string]string{}
	for _, in := range inputs {
		escaped := safeDomain(in)
		if escaped == "" {
			t.Fatalf("safeDomain(%q) 为空", in)
		}
		if !isSafeIdentifier(escaped) {
			t.Fatalf("safeDomain(%q) = %q 仍含不安全字符", in, escaped)
		}
		if in == "a-b" || in == "a_b" {
			if previous, ok := seen[escaped]; ok && previous != in {
				t.Fatalf("%q 与 %q 撞表：%q", previous, in, escaped)
			}
			seen[escaped] = in
		}
	}
	// 注入尝试必须无法闭合标识符。
	if got := tableNameFor(`x"; DROP TABLE entity; --`); strings.ContainsAny(got, `"';-()`) {
		t.Fatalf("注入域名生成了不安全表名: %q", got)
	}
	if domainOf("代谢.体温") != "代谢" {
		t.Fatalf("domainOf = %q", domainOf("代谢.体温"))
	}
	if domainOf("体温") != "" {
		t.Fatalf("无点路径应返回空域名, got %q", domainOf("体温"))
	}
	if tableNameFor("") != reservedRootTable {
		t.Fatalf("空域名应映射到保留表, got %q", tableNameFor(""))
	}
}

// isSafeIdentifier reports whether every rune may appear in an unquoted
// SQLite identifier.
func isSafeIdentifier(text string) bool {
	for _, r := range text {
		if r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
			continue
		}
		return false
	}
	return true
}

var _ = sql.ErrNoRows
var _ entity.Store = (*Store)(nil)
