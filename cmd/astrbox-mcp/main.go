// Command astrbox-mcp 是 neko-mcp serve 的薄包装。
//
// 保留这个二进制名是为了不破坏已有部署（DSH 插件的默认路径、
// 安装脚本、systemd 单元都指向它）。逻辑全在 runtime/cli。
package main

import (
	"fmt"
	"os"

	"github.com/RuiCat/Neko/runtime/cli"
)

func main() {
	if err := cli.RunServe(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "astrbox: %v\n", err)
		os.Exit(1)
	}
}
