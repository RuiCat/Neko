// 契约测试：sqlite 后端必须与 entity.MemStore 行为一致。
// 只能依赖 entity.Store 接口，这样同一组用例将来能跑任何后端。
package sqlite

import (
	"database/sql"
	"path/filepath"
	"sort"
	"testing"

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

	// 模板里只有两个域，所以只有两张子表——misc 表按需创建，不会凭空出现。
	got := tables(t, store)
	want := []string{"field_睡眠", "field_代谢"}
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("子表 = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("子表 = %v, want %v", got, want)
		}
	}
	if n := rowsIn(t, store, "field_代谢"); n != 2 {
		t.Fatalf("field_代谢 行数 = %d, want 2", n)
	}
	if n := rowsIn(t, store, "field_睡眠"); n != 1 {
		t.Fatalf("field_睡眠 行数 = %d, want 1", n)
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
	if n := rowsIn(t, store, "field_代谢"); n != 0 {
		t.Fatalf("删除后 field_代谢 仍有 %d 行", n)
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
func TestSafeDomainEscapesSpecials(t *testing.T) {
	cases := map[string]string{
		"代谢":       "代谢",
		"a-b":      "a_x002d_b",
		`x"; DROP`: "x_x0022__x003b__x0020_DROP",
		"":         "misc",
	}
	for in, want := range cases {
		if got := safeDomain(in); got != want {
			t.Fatalf("safeDomain(%q) = %q, want %q", in, got, want)
		}
	}
	if tableFor("代谢") != "field_代谢" {
		t.Fatalf("tableFor = %q", tableFor("代谢"))
	}
	if domainOf("代谢.体温") != "代谢" {
		t.Fatalf("domainOf = %q", domainOf("代谢.体温"))
	}
	if domainOf("体温") != miscDomain {
		t.Fatalf("无点路径应归 misc, got %q", domainOf("体温"))
	}
}

var _ = sql.ErrNoRows
var _ entity.Store = (*Store)(nil)
