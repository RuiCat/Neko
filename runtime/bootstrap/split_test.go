// 每实体一库的端到端断言：sqlite 后端下角色各有一个 .db，场景/世界留全局库。
package bootstrap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPerEntityDatabases 用真实脚本启动 sqlite 后端，创建两个角色，
// 断言 dataDir/entities/ 下出现两个库，且全局库仍持有场景。
func TestPerEntityDatabases(t *testing.T) {
	dataDir := t.TempDir()
	runtime, err := New(Options{
		DataDir:    dataDir,
		ScriptsDir: filepath.Join("..", "..", "scripts"),
		StoreKind:  "sqlite",
	})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	defer func() { _ = runtime.Close() }()

	for _, id := range []string{"角色:猫猫", "角色:梦梦"} {
		if _, err := runtime.Store.CreateWithTypes(id, []string{"角色基础"}, map[string]any{
			"基础": map[string]any{"名字": id},
		}, nil); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
	if err := runtime.Store.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}

	// 各角色的库文件应存在。
	dir := filepath.Join(dataDir, entityStoreDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读实体库目录失败（说明没有分库）: %v", err)
	}
	var databases []string
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".db") {
			databases = append(databases, entry.Name())
		}
	}
	if len(databases) != 2 {
		t.Fatalf("实体库 = %v, want 2 个", databases)
	}

	// 全局库仍在。
	if _, err := os.Stat(filepath.Join(dataDir, "world.db")); err != nil {
		t.Fatalf("world.db 不存在: %v", err)
	}
	// 场景留在全局库，角色不在全局库。
	if runtime.Store.Get("客厅") == nil {
		t.Fatal("场景丢失")
	}
	for _, id := range []string{"角色:猫猫", "角色:梦梦"} {
		if runtime.Store.Get(id) == nil {
			t.Fatalf("%s 从并集视图里消失", id)
		}
	}
}

// TestJSONBackendDoesNotSplit 验证 JSON 后端不做拆分（它的双文件布局已经分开）。
func TestJSONBackendDoesNotSplit(t *testing.T) {
	dataDir := t.TempDir()
	runtime, err := New(Options{
		DataDir:    dataDir,
		ScriptsDir: filepath.Join("..", "..", "scripts"),
	})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	defer func() { _ = runtime.Close() }()
	if _, err := os.Stat(filepath.Join(dataDir, entityStoreDir)); err == nil {
		t.Fatal("JSON 后端不该建 entities/ 目录")
	}
}
