// emote_rebuild 的路径白名单测试。
//
// RunBuild 直接写 OS 文件（vfs 只有 []byte，装不下 .npz 二进制），所以
// 把路径交给它之前必须证明那个目录确实在共享区内——否则一个配置错误
// 就能让重建覆盖掉任意目录。
package mcpserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RuiCat/Neko/vfs/osfs"
	"github.com/RuiCat/Neko/workspace"
)

// newSharedServer 建一个带共享区的 server。
func newSharedServer(t *testing.T) (*Server, string) {
	t.Helper()
	server, cleanup := newTestServer(t)
	t.Cleanup(cleanup)

	dataDir := t.TempDir()
	shared := filepath.Join(dataDir, "world.files", "shared")
	if err := os.MkdirAll(filepath.Join(shared, "emotes"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	server.SetDataDir(dataDir)
	server.SetRoots(&workspace.Roots{
		Manager: workspace.NewManager(osfs.New(dataDir), "workspaces"),
		Shared:  osfs.New(shared),
	})
	return server, shared
}

// TestEmoteDirOnDiskResolvesShared 固定正常路径解析。
func TestEmoteDirOnDiskResolvesShared(t *testing.T) {
	server, shared := newSharedServer(t)
	got, err := server.emoteDirOnDisk()
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	want, _ := filepath.Abs(filepath.Join(shared, "emotes"))
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TestEmoteDirOnDiskRejectsEscape 是关键一条：子目录不能跳出共享区。
func TestEmoteDirOnDiskRejectsEscape(t *testing.T) {
	server, _ := newSharedServer(t)
	for _, subdir := range []string{"../outside", "../../etc", "/etc/passwd"} {
		server.SetEmoteSubdir(subdir)
		got, err := server.emoteDirOnDisk()
		if err == nil {
			t.Fatalf("子目录 %q 应被拒绝，却解析成 %q", subdir, got)
		}
		// 两种拒绝原因都对：绝对路径、越界。只要明确报错并说清是什么问题。
		message := err.Error()
		if !strings.Contains(message, "不在共享区") && !strings.Contains(message, "绝对路径") {
			t.Fatalf("错误信息应说明原因: %v", err)
		}
	}
}

// TestEmoteDirOnDiskRequiresShared 固定「没有共享区就不给路径」。
func TestEmoteDirOnDiskRequiresShared(t *testing.T) {
	server, _ := newSharedServer(t)
	server.SetRoots(&workspace.Roots{Manager: workspace.NewManager(osfs.New(t.TempDir()), "workspaces")})
	if _, err := server.emoteDirOnDisk(); err == nil {
		t.Fatal("没有共享区时应报错")
	}
}

// TestEmoteDirOnDiskRequiresDataDir 固定「不知道数据目录就不给路径」。
func TestEmoteDirOnDiskRequiresDataDir(t *testing.T) {
	server, _ := newSharedServer(t)
	server.SetDataDir("")
	if _, err := server.emoteDirOnDisk(); err == nil {
		t.Fatal("没有数据目录时应报错")
	}
}
