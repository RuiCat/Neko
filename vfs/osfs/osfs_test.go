// osfs 的契约测试：这组用例同时是 vfs.FS 的行为规范，
// 数据库后端实现 vfs.FS 时应当能跑同一组（把 New 换成 DB 工厂）。
package osfs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RuiCat/Neko/vfs"
)

func newTestFS(t *testing.T) (vfs.FS, string) {
	t.Helper()
	dir := t.TempDir()
	return New(dir), dir
}

func TestWriteReadRoundTrip(t *testing.T) {
	f, _ := newTestFS(t)
	if err := f.WriteFile("scripts/a.neko", []byte("内容"), vfs.WriteOptions{CreateParents: true}); err != nil {
		t.Fatalf("write: %v", err)
	}
	raw, err := f.ReadFile("scripts/a.neko")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(raw) != "内容" {
		t.Fatalf("content = %q", raw)
	}
}

func TestAbsoluteAndRelativeAreTheSame(t *testing.T) {
	f, _ := newTestFS(t)
	if err := f.WriteFile("x.txt", []byte("v"), vfs.WriteOptions{}); err != nil {
		t.Fatalf("write: %v", err)
	}
	for _, name := range []string{"x.txt", "/x.txt", "./x.txt"} {
		raw, err := f.ReadFile(name)
		if err != nil {
			t.Fatalf("read %q: %v", name, err)
		}
		if string(raw) != "v" {
			t.Fatalf("read %q = %q", name, raw)
		}
	}
}

func TestDotDotIsRejected(t *testing.T) {
	f, _ := newTestFS(t)
	for _, name := range []string{"../outside", "a/../../b", "a/../.."} {
		if _, err := f.ReadFile(name); !errors.Is(err, vfs.ErrInvalidPath) {
			t.Fatalf("%q 应被拒绝为非法路径，得到 %v", name, err)
		}
		if err := f.WriteFile(name, []byte("x"), vfs.WriteOptions{}); !errors.Is(err, vfs.ErrInvalidPath) {
			t.Fatalf("写 %q 应被拒绝，得到 %v", name, err)
		}
	}
}

func TestMissingFileWrapsNotExist(t *testing.T) {
	f, _ := newTestFS(t)
	if _, err := f.ReadFile("nope.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("读缺失文件应包 fs.ErrNotExist，得到 %v", err)
	}
	if _, err := f.Stat("nope.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Stat 缺失文件应包 fs.ErrNotExist，得到 %v", err)
	}
	if _, err := f.List("nope"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("List 缺失目录应包 fs.ErrNotExist，得到 %v", err)
	}
}

func TestRemoveIsIdempotent(t *testing.T) {
	f, _ := newTestFS(t)
	if err := f.Remove("never-existed.txt"); err != nil {
		t.Fatalf("删除不存在的文件不应报错，得到 %v", err)
	}
	if err := f.WriteFile("y.txt", []byte("v"), vfs.WriteOptions{}); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := f.Remove("y.txt"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := f.ReadFile("y.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("删除后应读不到，得到 %v", err)
	}
}

func TestListIsSortedAndDirectOnly(t *testing.T) {
	f, _ := newTestFS(t)
	for _, name := range []string{"b.txt", "a.txt", "c/d.txt"} {
		if err := f.WriteFile(name, []byte("v"), vfs.WriteOptions{CreateParents: true}); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	entries, err := f.List(".")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name)
	}
	want := "a.txt,b.txt,c"
	if strings.Join(names, ",") != want {
		t.Fatalf("list = %v, want %s（按名排序且只列一级）", names, want)
	}
	for _, entry := range entries {
		if entry.Name == "c" && !entry.IsDir() {
			t.Fatal("c 应是目录")
		}
	}
}

func TestMkdirAllAndStat(t *testing.T) {
	f, root := newTestFS(t)
	if err := f.MkdirAll("deep/nested/dir"); err != nil {
		t.Fatalf("mkdirall: %v", err)
	}
	if info, err := os.Stat(filepath.Join(root, "deep/nested/dir")); err != nil || !info.IsDir() {
		t.Fatalf("磁盘上应存在目录: %v", err)
	}
	info, err := f.Stat("deep")
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if !info.IsDir() || info.Name != "deep" {
		t.Fatalf("stat = %+v", info)
	}
}

func TestWriteReplacesContent(t *testing.T) {
	f, _ := newTestFS(t)
	if err := f.WriteFile("z.txt", []byte("long content"), vfs.WriteOptions{}); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := f.WriteFile("z.txt", []byte("短"), vfs.WriteOptions{}); err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	raw, _ := f.ReadFile("z.txt")
	if string(raw) != "短" {
		t.Fatalf("重写应完全替换内容，得到 %q", raw)
	}
}

// TestWriteIsAtomic proves WriteFile never exposes a partial file. The check is
// indirect: a failed write (parent is a file, not a directory) must leave the
// previous content intact rather than truncating it.
func TestWriteLeavesOldContentOnFailure(t *testing.T) {
	f, root := newTestFS(t)
	if err := f.WriteFile("keep.txt", []byte("original"), vfs.WriteOptions{}); err != nil {
		t.Fatalf("write: %v", err)
	}
	// 把父路径占成文件，让下一次写必然失败。
	if err := os.WriteFile(filepath.Join(root, "blocker"), []byte("x"), 0o644); err != nil {
		t.Fatalf("block: %v", err)
	}
	if err := f.WriteFile("blocker/child.txt", []byte("new"), vfs.WriteOptions{CreateParents: true}); err == nil {
		t.Fatal("父路径是文件时写入应当失败")
	}
	raw, err := f.ReadFile("keep.txt")
	if err != nil || string(raw) != "original" {
		t.Fatalf("失败写入不应影响其它文件：%q, %v", raw, err)
	}
}

// TestAppendFileAppends covers the append path the engine's logs use.
func TestAppendFileAppends(t *testing.T) {
	f, _ := newTestFS(t)
	if err := f.AppendFile("logs/a.log", []byte("1\n"), vfs.WriteOptions{CreateParents: true}); err != nil {
		t.Fatalf("append 1: %v", err)
	}
	if err := f.AppendFile("logs/a.log", []byte("2\n"), vfs.WriteOptions{}); err != nil {
		t.Fatalf("append 2: %v", err)
	}
	raw, err := f.ReadFile("logs/a.log")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(raw) != "1\n2\n" {
		t.Fatalf("追加后内容 = %q, want %q", raw, "1\n2\n")
	}
}

// TestSymlinkCannotEscapeRoot pins the real escape vector: ".." is rejected
// lexically, but a symlink planted inside the scope would otherwise let a read
// and a write reach anywhere on the host. The os backend follows symlinks, so it
// must verify the resolved path is still under root.
func TestSymlinkCannotEscapeRoot(t *testing.T) {
	root := t.TempDir()
	outsideDir := t.TempDir()
	secret := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(secret, []byte("TOPSECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "link.txt")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(root, "linkdir")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	f := New(root)
	if _, err := f.ReadFile("link.txt"); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("经符号链接读取应被拒绝，得到 %v", err)
	}
	if _, err := f.ReadFile("linkdir/secret.txt"); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("经符号链接目录读取应被拒绝，得到 %v", err)
	}
	if _, err := f.Stat("link.txt"); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("Stat 经符号链接应被拒绝，得到 %v", err)
	}
	if _, err := f.List("linkdir"); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("List 经符号链接目录应被拒绝，得到 %v", err)
	}
	if err := f.WriteFile("linkdir/new.txt", []byte("x"), vfs.WriteOptions{}); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("经符号链接目录写入应被拒绝，得到 %v", err)
	}
	// 外部文件必须原封不动。
	raw, err := os.ReadFile(secret)
	if err != nil || string(raw) != "TOPSECRET" {
		t.Fatalf("外部文件被改动：%q, %v", raw, err)
	}
}

// TestAbsolutePathIsScopeRelative pins that "/x" means "x under the root", not
// the host's /x.
func TestAbsolutePathIsScopeRelative(t *testing.T) {
	f, root := newTestFS(t)
	if err := f.WriteFile("/a.txt", []byte("v"), vfs.WriteOptions{}); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); err != nil {
		t.Fatalf("'/a.txt' 应落在作用域根内: %v", err)
	}
	if _, err := os.Stat("/a.txt"); err == nil {
		t.Fatal("'/a.txt' 不应写到宿主根目录")
	}
}
