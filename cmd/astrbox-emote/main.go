// Command astrbox-emote 是 neko-mcp emote 的薄包装。
//
// 保留这个名字是为了不破坏已有部署（cron、systemd、脚本）。逻辑全在
// runtime/cli/emote。
package main

import (
	"os"

	"github.com/RuiCat/Neko/runtime/cli/emote"
)

func main() { os.Exit(emote.Run(os.Args[1:])) }
