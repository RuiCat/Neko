//go:build windows

package bootstrap

import "os"

// Windows 上 flock 不可用。这里退化成「不锁」并返回 nil，
// 让程序照常跑——但启动时会打一行告警由调用方决定是否接受。
//
// 真要支持 Windows 的多实例保护，需要换 LockFileEx；当前部署目标是
// Linux（引擎本身也只支持 Linux），所以这条路径只保证能编译、能跑。
func tryLockFile(file *os.File) error { return nil }

func unlockFile(file *os.File) error { return nil }
