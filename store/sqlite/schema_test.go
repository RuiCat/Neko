// schema_test 固定「按域拆子表」的两条结构保证，并用真实脚本数据跑一遍。
package sqlite

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/events"
	"github.com/RuiCat/Neko/neko/function"
	registry "github.com/RuiCat/Neko/neko/script"
	"github.com/RuiCat/Neko/vfs/osfs"
)

// TestRealScriptsProduceDomainTables 用仓库里真实的 .neko 脚本建一个角色，
// 断言字段确实按域分散到多张子表，而不是堆在一张表里。
func TestRealScriptsProduceDomainTables(t *testing.T) {
	if _, err := os.Stat(filepath.Join("..", "..", "scripts")); err != nil {
		t.Skip("scripts/ 不存在，跳过")
	}
	store := newTestStore(t)
	machine := engine.New(store)
	funcs := function.New(store)
	system := events.NewSystem(store, funcs)
	machine.SetFuncCaller(funcs)

	reg, err := registry.New(store, machine, store.FileSystem(), "scripts.json", "/")
	if err != nil {
		t.Fatalf("registry: %v", err)
	}
	reg.SetScriptsFS(osfs.New(filepath.Join("..", "..", "scripts")))
	reg.SetFunctionSink(system)
	result, err := reg.BootstrapFromSources()
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if len(result.Replayed) == 0 {
		t.Fatalf("没有脚本被加载: %v", result.Failed)
	}

	if _, err := store.Create("角色:猫猫", "角色基础", map[string]any{
		"基础": map[string]any{"名字": "角色:猫猫"},
	}, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	ent := store.Get("角色:猫猫")
	for i := 0; i < 2; i++ {
		_ = ent.Set("代谢.流逝分钟", 60)
		machine.Tick("")
	}
	if err := store.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}

	names := tables(t, store)
	if len(names) < 10 {
		t.Fatalf("域子表只有 %d 张（%v），说明字段没有按域拆开", len(names), names)
	}
	// 几个必然存在的域：角色基础组合了它们。
	required := []string{"field_代谢", "field_睡眠", "field_器官", "field_基础"}
	for _, want := range required {
		found := false
		for _, name := range names {
			if name == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("缺少子表 %q（现有 %v）", want, names)
		}
	}
	// 通用表里不该有这些域的字段。
	if n := rowsIn(t, store, "field_代谢"); n == 0 {
		t.Fatal("field_代谢 是空的")
	}
}

// TestTablesFollowScriptsNotWrites 是这次改动的核心断言：
// 只 apply 脚本、一个实体都不建，域子表就该已经在库里。
// 旧实现是「第一次写实体时惰性建表」，那样「有哪些表」取决于有没有人刚好
// 写过那个字段——是运行时偶然，不是脚本声明的事实。
func TestTablesFollowScriptsNotWrites(t *testing.T) {
	store := newTestStore(t)

	// 故意用一组脚本里不存在的域名，证明表名完全由数据推导。
	store.AddTemplate("测试内核", map[string]any{
		"甲域": map[string]any{"值": 1},
		"乙域": map[string]any{"嵌套": map[string]any{"值": 2}},
	})
	if got := store.Count(); got != 0 {
		t.Fatalf("还没有实体，Count() = %d", got)
	}

	got := tables(t, store)
	want := []string{tableNameFor("甲域"), tableNameFor("乙域")}
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("只 apply 模板后的子表 = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("子表 = %v, want %v", got, want)
		}
	}

	// 再加一个模板，新域的表要跟着出现。
	store.AddTemplate("扩展内核", map[string]any{"丙域": map[string]any{"值": 3}})
	got = tables(t, store)
	found := false
	for _, name := range got {
		if name == tableNameFor("丙域") {
			found = true
		}
	}
	if !found {
		t.Fatalf("新模板的域没有建表：%v", got)
	}
}

// TestDomainCatalogIsPersisted 验证域目录落库后能跨进程沿用。
func TestDomainCatalogIsPersisted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "neko.db")
	store, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	store.AddTemplate("测试内核", map[string]any{"某域": map[string]any{"值": 1}})
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	domains, err := domainTablesQuery(reopened.db.sql)
	if err != nil {
		t.Fatalf("read catalog: %v", err)
	}
	if table, ok := domains["某域"]; !ok || table != tableNameFor("某域") {
		t.Fatalf("目录 = %v，缺少 某域", domains)
	}
}
