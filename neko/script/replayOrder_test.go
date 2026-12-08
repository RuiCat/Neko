// replayOrder_test.go 固定重放顺序：模板必须先于引用它的组合。
package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/vfs/osfs"
)

// TestReplayAllRespectsTemplateOrder 是这次修复的主因。
//
// ReplayAll 原本按注册表顺序（目录遍历顺序）重放。新加一个内核后，
// `@实体 角色基础 [... 自主内核 ...]` 可能排在 `@定义 自主内核` 之前，
// 于是每次启动都报「父模板不存在」，那个内核的规则一条不生效——
// 而首次引导（BootstrapFromSources，有排序）是成功的，
// 形成「第一次好、之后每次坏」这种最迷惑的形态。
func TestReplayAllRespectsTemplateOrder(t *testing.T) {
	dir := t.TempDir()
	store := entity.NewStore(dir)
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	scriptsDir := filepath.Join(dir, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 故意让「组合」的字母序排在「模板」前面：
	//   a_compose（组合） < z_kernel（模板）
	// 不排序就会先重放 a_compose，报父模板不存在。
	if err := os.WriteFile(filepath.Join(scriptsDir, "a_compose.neko"),
		[]byte(`@实体 角色基础 [子内核] {}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scriptsDir, "z_kernel.neko"),
		[]byte("@定义 子内核 {\n  \"值\": 1\n}"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg, err := New(store, engine.New(store), osfs.New(dir), "scripts.json", "/")
	if err != nil {
		t.Fatal(err)
	}
	reg.SetScriptsFS(osfs.New(scriptsDir))
	if _, err := reg.BootstrapFromSources(); err != nil {
		t.Fatal(err)
	}

	// 关键：再走一次 ReplayAll（模拟第二次启动）。
	result := reg.ReplayAll()
	if len(result.Failed) > 0 {
		t.Fatalf("ReplayAll 不该失败，实际 failed=%v details=%v", result.Failed, result.Details)
	}
	// 顺序上模板必须在组合之前。
	templateAt, composeAt := -1, -1
	for index, key := range result.Replayed {
		switch {
		case strings.Contains(key, "z_kernel"):
			templateAt = index
		case strings.Contains(key, "a_compose"):
			composeAt = index
		}
	}
	if templateAt < 0 || composeAt < 0 {
		t.Fatalf("两个脚本都该被重放，实际 %v", result.Replayed)
	}
	if templateAt > composeAt {
		t.Fatalf("模板应早于组合重放：模板在 %d、组合在 %d", templateAt, composeAt)
	}
}
