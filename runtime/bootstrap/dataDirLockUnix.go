//go:build unix

package bootstrap

import (
	"errors"
	"os"
	"syscall"
)

// tryLockFile 用 flock 取非阻塞独占锁。
//
// LOCK_NB 很关键：拿不到要立刻报错退出，而不是卡在那里等——
// 运维看到「启动卡住」比看到「端口/目录被占用」难排查得多。
func tryLockFile(file *os.File) error {
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return errAlreadyLocked
		}
		return err
	}
	return nil
}

// unlockFile 释放 flock。进程退出时操作系统也会释放。
func unlockFile(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
}
