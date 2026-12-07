// Command astrbox-metrics 是 neko-mcp metrics 的薄包装。
//
// 保留这个名字是为了不破坏已有部署（cron、systemd、脚本）。逻辑全在
// runtime/cli/metrics。
package main

import (
	"os"

	"github.com/RuiCat/Neko/runtime/cli/metrics"
)

func main() { os.Exit(metrics.Run(os.Args[1:])) }
