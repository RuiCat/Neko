package bootstrap

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
)

// TestSQLiteBackendBoots 用真实脚本在 sqlite 后端上跑一遍启动 + tick。
// 这是「数据库后端能不能替代 JSON」的端到端断言。
func TestSQLiteBackendBoots(t *testing.T) {
	dataDir := t.TempDir()
	runtime, err := New(Options{
		DataDir:    dataDir,
		ScriptsDir: filepath.Join("..", "..", "scripts"),
		StoreKind:  "sqlite",
	})
	if err != nil {
		t.Fatalf("bootstrap sqlite: %v", err)
	}
	defer func() { _ = runtime.Close() }()

	// 启动会建兜底房子（房子 + 4 间房），所以初始实体数不为 0；
	// 这里断言的是「脚本全加载 + 房子就位」。
	if got := runtime.Store.Count(); got < 5 {
		t.Fatalf("初始实体数 = %d，至少应有兜底房子的 5 个", got)
	}
	if runtime.Store.Get("房子") == nil {
		t.Fatal("兜底房子没建出来")
	}
	if len(runtime.Machine.Rules()) == 0 {
		t.Fatal("规则没加载")
	}

	if _, err := runtime.Store.CreateWithTypes("角色:猫猫", []string{"角色基础"}, map[string]any{
		"基础": map[string]any{"名字": "角色:猫猫"},
	}, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	_ = runtime.Store.Get("角色:猫猫").Set("代谢.流逝分钟", 60)
	runtime.Machine.Tick("")
	if err := runtime.Store.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}

	// 数据库文件应该已经存在。
	if _, err := os.Stat(filepath.Join(dataDir, "world.db")); err != nil {
		t.Fatalf("world.db 不存在: %v", err)
	}
	if runtime.Store.Get("角色:猫猫") == nil {
		t.Fatal("实体丢失")
	}
}

// TestUnknownStoreKindFails 验证未知后端会报错而不是悄悄退回 JSON。
func TestUnknownStoreKindFails(t *testing.T) {
	_, err := New(Options{DataDir: t.TempDir(), StoreKind: "rocksdb"})
	if err == nil {
		t.Fatal("未知后端应当报错")
	}
}

var _ = entity.Store(nil)
