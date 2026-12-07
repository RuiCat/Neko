// 子树视图测试：路径落在子树内，越界仍被拒。
//
// 用 osfs 当后端：它是最严的实现（confine + 符号链接围栏），
// Sub 的行为在这个后端上成立，换任何后端都该一样。
package vfs_test

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/RuiCat/Neko/vfs"
	"github.com/RuiCat/Neko/vfs/osfs"
)

func newFS(t *testing.T) vfs.FS {
	t.Helper()
	return osfs.New(t.TempDir())
}

// TestSubPrefixesPaths 固定「子树内的路径挂到底层前缀下」。
func TestSubPrefixesPaths(t *testing.T) {
	base := newFS(t)
	if err := base.MkdirAll("ws/a/files"); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	sub := vfs.Sub(base, "ws/a/files")
	if err := sub.WriteFile("note.txt", []byte("hi"), vfs.WriteOptions{}); err != nil {
		t.Fatalf("write: %v", err)
	}
	// 底层用完整路径能读到
	if _, err := base.ReadFile("ws/a/files/note.txt"); err != nil {
		t.Fatalf("底层读不到: %v", err)
	}
	// 另一个子树看不到
	other := vfs.Sub(base, "ws/b/files")
	if _, err := other.ReadFile("note.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("不该看到别人的文件: %v", err)
	}
}

// TestSubRejectsEscape 固定越界读取被拒——这是隔离的底线。
func TestSubRejectsEscape(t *testing.T) {
	base := newFS(t)
	if err := base.WriteFile("secret.txt", []byte("x"), vfs.WriteOptions{}); err != nil {
		t.Fatalf("write: %v", err)
	}
	sub := vfs.Sub(base, "ws/a/files")
	if _, err := sub.ReadFile("../../../secret.txt"); err == nil {
		t.Fatal("越界读取应被拒绝")
	}
}

// TestSubEmptyRootIsIdentity 固定空 root 不做包装。
func TestSubEmptyRootIsIdentity(t *testing.T) {
	base := newFS(t)
	if vfs.Sub(base, "") != base {
		t.Fatal("空 root 应返回原 FS")
	}
}

// TestSubList 固定目录列举也在子树内。
func TestSubList(t *testing.T) {
	base := newFS(t)
	sub := vfs.Sub(base, "ws/a/files")
	if err := sub.WriteFile("one.txt", []byte("1"), vfs.WriteOptions{}); err != nil {
		t.Fatalf("write: %v", err)
	}
	infos, err := sub.List(".")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(infos) != 1 || infos[0].Name != "one.txt" {
		t.Fatalf("list = %v", infos)
	}
}
