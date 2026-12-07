// Command astrbox-train 是 neko-mcp train 的薄包装。
//
// 保留这个名字是为了不破坏已有部署（cron、systemd、脚本）。逻辑全在
// runtime/cli/train。
package main

import (
	"os"

	"github.com/RuiCat/Neko/runtime/cli/train"
)

func main() { os.Exit(train.Run(os.Args[1:])) }
