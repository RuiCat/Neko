// Command astrbox-replay 是 neko-mcp replay 的薄包装。
//
// 保留这个名字是为了不破坏已有部署（cron、systemd、脚本）。逻辑全在
// runtime/cli/replay。
package main

import (
	"os"

	"github.com/RuiCat/Neko/runtime/cli/replay"
)

func main() { os.Exit(replay.Run(os.Args[1:])) }
