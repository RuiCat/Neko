// Command neko-context 是 neko-mcp context 的薄包装。
//
// 保留这个名字是为了不破坏已有部署（cron、systemd、脚本）。逻辑全在
// runtime/cli/context。
package main

import (
	"os"

	"github.com/RuiCat/Neko/runtime/cli/context"
)

func main() { os.Exit(context.Run(os.Args[1:])) }
