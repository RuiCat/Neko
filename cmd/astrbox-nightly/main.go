// Command astrbox-nightly 是 neko-mcp nightly 的薄包装。
//
// 保留这个名字是为了不破坏已有部署（cron、systemd、脚本）。逻辑全在
// runtime/cli/nightly。
package main

import (
	"os"

	"github.com/RuiCat/Neko/runtime/cli/nightly"
)

func main() { os.Exit(nightly.Run(os.Args[1:])) }
