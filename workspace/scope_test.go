// 作用域路径解析测试：只认 shared:/ 与 self:/。
package workspace_test

import (
	"testing"

	"github.com/RuiCat/Neko/vfs"
	"github.com/RuiCat/Neko/vfs/osfs"
	"github.com/RuiCat/Neko/workspace"
)

func newRoots(t *testing.T) *workspace.Roots {
	t.Helper()
	shared := osfs.New(t.TempDir())
	return &workspace.Roots{
		Shared:  shared,
		Manager: workspace.NewManager(shared, "workspaces"),
	}
}

// TestResolveScopes 固定两种前缀。
func TestResolveScopes(t *testing.T) {
	roots := newRoots(t)
	for _, raw := range []string{"shared:/docs/a.md", "shared/docs/a.md"} {
		target, path, err := roots.Resolve("猫猫", raw)
		if err != nil {
			t.Fatalf("%q 应解析成功: %v", raw, err)
		}
		if target == nil || path != "docs/a.md" {
			t.Fatalf("%q → path=%q", raw, path)
		}
	}
	target, path, err := roots.Resolve("猫猫", "self:/notes/a.md")
	if err != nil {
		t.Fatalf("self 解析失败: %v", err)
	}
	if target == nil || path != "notes/a.md" {
		t.Fatalf("path = %q", path)
	}
}

// TestResolveDefaultsToSelf 固定不加前缀时按自己的工作区。
func TestResolveDefaultsToSelf(t *testing.T) {
	roots := newRoots(t)
	if _, path, err := roots.Resolve("猫猫", "notes/a.md"); err != nil || path != "notes/a.md" {
		t.Fatalf("path=%q err=%v", path, err)
	}
}

// TestResolveRejectsOtherScopes 固定「除两种根之外一律拒绝」。
func TestResolveRejectsOtherScopes(t *testing.T) {
	roots := newRoots(t)
	for _, raw := range []string{"data:/world.db", "entities:/x", "..:/x"} {
		if _, _, err := roots.Resolve("猫猫", raw); err == nil {
			t.Fatalf("%q 应被拒绝", raw)
		}
	}
}

// TestResolveSelfRequiresEntity 固定 self 必须有绑定实体。
func TestResolveSelfRequiresEntity(t *testing.T) {
	roots := newRoots(t)
	if _, _, err := roots.Resolve("", "self:/a.md"); err == nil {
		t.Fatal("没有实体时 self 应报错")
	}
	// 共享区不需要实体
	if _, _, err := roots.Resolve("", "shared:/a.md"); err != nil {
		t.Fatalf("共享区不该要求实体: %v", err)
	}
}

// TestResolveIsolatesEntities 固定两个实体的 self 互不可见。
func TestResolveIsolatesEntities(t *testing.T) {
	roots := newRoots(t)
	cat, catPath, _ := roots.Resolve("角色:猫猫", "secret.txt")
	if err := cat.WriteFile(catPath, []byte("猫猫的"), vfs.WriteOptions{}); err != nil {
		t.Fatalf("write: %v", err)
	}
	dream, dreamPath, _ := roots.Resolve("角色:梦梦", "secret.txt")
	if _, err := dream.ReadFile(dreamPath); err == nil {
		t.Fatal("梦梦不该读到猫猫的文件")
	}
}

// TestResolveEscapeRejected 固定越界被 vfs 拦住。
func TestResolveEscapeRejected(t *testing.T) {
	roots := newRoots(t)
	target, path, err := roots.Resolve("猫猫", "self:/../../etc/passwd")
	if err != nil {
		return // 解析阶段就拒绝也行
	}
	if _, err := target.ReadFile(path); err == nil {
		t.Fatal("越界读取应被拒绝")
	}
}
