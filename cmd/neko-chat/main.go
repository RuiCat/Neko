// Command neko-chat 是 neko-mcp chat 的薄包装。
//
// 保留这个名字是为了不破坏已有部署（cron、systemd、脚本）。逻辑全在
// runtime/cli/chat。
package main

import (
	"os"

	"github.com/RuiCat/Neko/runtime/cli/chat"
)

func main() { os.Exit(chat.Run(os.Args[1:])) }
