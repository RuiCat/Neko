// 实体库模板跟随 world.db 同步。
//
// 背景：实体库的 template 表是建库那一刻的快照。内核后来加字段、加模板，
// 老库不会自动跟 —— 症状是「脚本 apply 了但实体上看不到那个字段」。
// attachExistingStores 现在每次挂库都会 syncTemplates（只补/改、不删）。
package bootstrap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RuiCat/Neko/store/sqlite"
)

// TestEntityTemplateFollowsGlobal 验证：老实体库缺模板 / 模板过时，重启后补齐。
func TestEntityTemplateFollowsGlobal(t *testing.T) {
	dataDir := t.TempDir()
	rt, err := New(Options{
		DataDir:    dataDir,
		ScriptsDir: filepath.Join("..", "..", "scripts"),
		StoreKind:  "sqlite",
	})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if _, err := rt.Store.CreateWithTypes("角色:猫猫", []string{"角色基础"}, map[string]any{
		"基础": map[string]any{"名字": "猫猫"},
	}, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := rt.Store.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	_ = rt.Close()

	// 找到实体库文件，人为把它弄旧：删掉「器官内核」模板 + 把「行为内核」改小。
	dir := filepath.Join(dataDir, entityStoreDir)
	entries, _ := os.ReadDir(dir)
	var dbPath string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".db") {
			dbPath = filepath.Join(dir, e.Name())
		}
	}
	if dbPath == "" {
		t.Fatal("没有实体库文件")
	}
	own, err := sqlite.Open(dbPath)
	if err != nil {
		t.Fatalf("open entity db: %v", err)
	}
	if !own.HasTemplate("器官内核") {
		t.Fatal("刚建好的实体库应该已经有 器官内核")
	}
	own.RemoveTemplate("器官内核")
	own.AddTemplate("行为内核", map[string]any{"行为": map[string]any{"类型": "无"}})
	_ = own.Close()

	// 重启：attachExistingStores 应把二者同步回来。
	rt2, err := New(Options{
		DataDir:    dataDir,
		ScriptsDir: filepath.Join("..", "..", "scripts"),
		StoreKind:  "sqlite",
	})
	if err != nil {
		t.Fatalf("rebootstrap: %v", err)
	}
	defer func() { _ = rt2.Close() }()

	own2, err := sqlite.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = own2.Close() }()

	if !own2.HasTemplate("器官内核") {
		t.Fatal("重启后 器官内核 应该被补回来")
	}
	tpl := own2.GetTemplate("行为内核")
	if tpl == nil {
		t.Fatal("行为内核 丢了")
	}
	行为, _ := tpl["行为"].(map[string]any)
	if _, ok := 行为["唤起"]; !ok {
		t.Fatalf("行为内核 还是旧的那份（缺 唤起），模板没同步: %v", 行为)
	}
}
