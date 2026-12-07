// Command neko-data 是 neko-mcp data 的薄包装。
//
// 保留这个二进制名是为了不破坏已有部署与脚本。逻辑全在 runtime/cli/data。
package main

import (
	"fmt"
	"os"

	"github.com/RuiCat/Neko/runtime/cli/data"
)

func main() {
	if err := data.Run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "失败: %v\n", err)
		os.Exit(1)
	}
}
