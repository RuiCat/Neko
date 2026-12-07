// schema_test 固定「按域拆子表」的两条结构保证，并用真实脚本数据跑一遍。
package sqlite

import (
	"os"
	"path/filepath"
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
