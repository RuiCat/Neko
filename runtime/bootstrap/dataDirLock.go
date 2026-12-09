// dataDirLock.go 保证「一个数据目录同时只有一个进程在写」。
//
// 为什么必须有这把锁：
//
// 每个 neko-mcp 进程把整个数据集读进内存，写入时 Save() 全量覆盖
// （DELETE 全部 + INSERT）。两个进程指向同一个 data 目录时，各自持有
// 一份互不相干的内存副本，后写的那次会把先写的改动**整体冲掉**。
//
// 实测（两个实例，9233 与 9234，同一个 data 目录）：
//
//	A 写 生活.清洁 = 100  → 库 100
//	B 写 身体.体力 = 22   → 库 清洁 = 82、体力 = 22    ← A 的 100 被冲掉
//
// B 内存里 清洁 还是启动时的 82，它的 Save 把 A 的结果盖了回去。
// 没有任何报错、没有任何诊断，只是数据悄悄变回旧值——典型的静默失效。
//
// SQLite 自己在事务层是安全的（不会写坏文件），所以损坏的不是文件，
// 而是「应用层的内存副本 ↔ 数据库」这个映射。只有一个写者时它才成立。
package bootstrap

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// errAlreadyLocked 表示数据目录已被别的进程占用。
var errAlreadyLocked = errors.New("数据目录已被占用")

// dataDirLockFile 是数据目录里那把锁的文件名。
//
// 用点开头：它不是数据，不该出现在 ls data/ 的结果里。
const dataDirLockFile = ".neko-writer.lock"

// lockDataDir 对数据目录取一把独占锁，拿不到就返回错误。
//
// 返回的 Closer 关闭即解锁（进程退出时操作系统也会释放，不会留下死锁）。
func lockDataDir(dir string) (*dataDirLock, error) {
	if dir == "" {
		return &dataDirLock{}, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("创建数据目录 %s 失败: %w", dir, err)
	}
	path := filepath.Join(dir, dataDirLockFile)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("打开锁文件 %s 失败: %w", path, err)
	}
	if err := tryLockFile(file); err != nil {
		holder := readLockHolder(file)
		file.Close()
		if holder != "" {
			return nil, fmt.Errorf(
				"数据目录 %s 正被另一个 neko-mcp 进程占用（%s）。"+
					"同一份数据只能有一个进程在写——两个进程各自在内存里持有全量副本，"+
					"后写的那次会静默覆盖先写的结果。请先停掉那个进程，或给本实例换一个 --data-dir",
				dir, holder)
		}
		return nil, fmt.Errorf(
			"数据目录 %s 正被另一个 neko-mcp 进程占用。请先停掉那个进程，或给本实例换一个 --data-dir", dir)
	}
	// 记下持有者，让「谁占着」这件事在报错里说清楚。
	_ = file.Truncate(0)
	_, _ = file.WriteAt([]byte(fmt.Sprintf("pid=%d\n", os.Getpid())), 0)
	return &dataDirLock{file: file, path: path}, nil
}

// dataDirLock 持有独占锁期间必须一直活着。
type dataDirLock struct {
	file *os.File
	path string
}

// Close 释放锁。可以重复调用。
func (l *dataDirLock) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	err := unlockFile(l.file)
	closeErr := l.file.Close()
	l.file = nil
	if err != nil {
		return err
	}
	return closeErr
}

// readLockHolder 读出锁文件里记的持有者信息，纯粹为了报错更好读。
func readLockHolder(file *os.File) string {
	if file == nil {
		return ""
	}
	buf := make([]byte, 128)
	n, _ := file.ReadAt(buf, 0)
	if n <= 0 {
		return ""
	}
	text := string(buf[:n])
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			text = text[:i]
			break
		}
	}
	if text == "" {
		return ""
	}
	return text
}
