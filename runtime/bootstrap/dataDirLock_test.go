// dataDirLock_test.go 守「一个数据目录只能有一个写者」。
package bootstrap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSecondRuntimeOnSameDataDirFails 验证第二个实例拿不到锁。
//
// 这个场景实测会静默丢数据：两个进程各自持有全量内存副本，Save 是全量
// 覆盖（DELETE + INSERT），后写的把先写的整个冲掉，而且没有任何报错。
//
//	A 写 生活.清洁 = 100  → 库 100
//	B 写 身体.体力 = 22   → 库 清洁 = 82（回到 B 启动时的旧值）、体力 = 22
func TestSecondRuntimeOnSameDataDirFails(t *testing.T) {
	dir := t.TempDir()
	first, err := New(Options{DataDir: dir, ScriptsDir: "../../scripts", StoreKind: "sqlite"})
	if err != nil {
		t.Fatalf("第一个实例应该成功: %v", err)
	}
	defer first.Close()

	second, err := New(Options{DataDir: dir, ScriptsDir: "../../scripts", StoreKind: "sqlite"})
	if err == nil {
		second.Close()
		t.Fatal("第二个实例指向同一个 data 目录时应该失败，但它成功了 —— 这会静默丢数据")
	}
	if !strings.Contains(err.Error(), "正被另一个") {
		t.Errorf("错误信息要说清是「目录被占用」，实际: %v", err)
	}
	if !strings.Contains(err.Error(), "--data-dir") {
		t.Errorf("错误信息要给出怎么办（换目录），实际: %v", err)
	}
}

// TestLockReleasedOnClose 验证 Close 之后别的实例能接管。
//
// 没有这一条，一个正常退出的进程会把目录永久锁住，
// 用户除了重启机器没有别的办法。
func TestLockReleasedOnClose(t *testing.T) {
	dir := t.TempDir()
	first, err := New(Options{DataDir: dir, ScriptsDir: "../../scripts", StoreKind: "sqlite"})
	if err != nil {
		t.Fatalf("第一个实例: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("关闭第一个实例: %v", err)
	}
	second, err := New(Options{DataDir: dir, ScriptsDir: "../../scripts", StoreKind: "sqlite"})
	if err != nil {
		t.Fatalf("第一个实例关闭后，第二个应该能启动: %v", err)
	}
	second.Close()
}

// TestDifferentDataDirsCoexist 验证不同目录互不影响。
//
// 多环境部署靠的就是这个：两个世界各有各的数据。
func TestDifferentDataDirsCoexist(t *testing.T) {
	first, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts", StoreKind: "sqlite"})
	if err != nil {
		t.Fatalf("第一个: %v", err)
	}
	defer first.Close()
	second, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts", StoreKind: "sqlite"})
	if err != nil {
		t.Fatalf("不同目录的第二个实例不该互相阻塞: %v", err)
	}
	second.Close()
}

// TestLockFileIsHidden 验证锁文件是点开头的。
//
// 用户会 ls data/ 看自己的数据，不该被一个 .lock 干扰。
func TestLockFileIsHidden(t *testing.T) {
	dir := t.TempDir()
	rt, err := New(Options{DataDir: dir, ScriptsDir: "../../scripts", StoreKind: "sqlite"})
	if err != nil {
		t.Fatalf("启动: %v", err)
	}
	defer rt.Close()
	if !strings.HasPrefix(dataDirLockFile, ".") {
		t.Errorf("锁文件名该以点开头，实际 %q", dataDirLockFile)
	}
	if _, err := os.Stat(filepath.Join(dir, dataDirLockFile)); err != nil {
		t.Errorf("锁文件应该存在于数据目录: %v", err)
	}
}
