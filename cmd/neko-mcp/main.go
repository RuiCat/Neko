// Command neko-mcp 是统一主程序：所有旧入口都是它的子命令。
//
// 10 个独立二进制在功能上归成三类：
//
//	服务类  serve     MCP 服务（stdio / http）+ 可选控制面与监控
//	数据类  data      内容层导入与核对（apply / audit / validate / create / delete）
//	工具类  chat emote metrics nightly replay train context
//
// 保留旧二进制名（astrbox-mcp / neko-data / …）是为了不破坏已有部署：
// 它们是这里同名子命令的薄包装，行为完全一致。
package main

import (
	"fmt"
	"os"
	"sort"

	"github.com/RuiCat/Neko/runtime/cli"
	"github.com/RuiCat/Neko/runtime/cli/data"
)

// subcommand 是一个子命令。
type subcommand struct {
	// Name 是子命令名。
	Name string
	// Summary 是一句话说明。
	Summary string
	// Run 执行子命令；args 是子命令自己的参数。
	Run func(args []string) error
}

// commands 注册全部子命令。新增入口只需往这里加一项。
var commands = []subcommand{
	{Name: "serve", Summary: "MCP 服务（stdio / http）", Run: cli.RunServe},
	{Name: "data", Summary: "内容层：apply / audit / validate / create / delete", Run: data.Run},
}

// pending 是尚未迁进来的旧入口。它们的二进制仍然可用，
// 只是还没有 neko-mcp 子命令——列在这里是为了让人知道去哪找。
var pending = []struct{ Name, Binary, Summary string }{
	{"chat", "neko-chat", "本地对话循环"},
	{"context", "neko-context", "多角色上下文投递"},
	{"emote", "astrbox-emote", "表情库构建与检索"},
	{"metrics", "astrbox-metrics", "离线指标报告"},
	{"nightly", "astrbox-nightly", "夜间衰减 + 分类 + 修复"},
	{"replay", "astrbox-replay", "审计交互日志里的补偿包"},
	{"train", "astrbox-train", "门控模型训练"},
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	name := os.Args[1]
	if name == "-h" || name == "--help" || name == "help" {
		usage()
	}
	for _, command := range commands {
		if command.Name != name {
			continue
		}
		if err := command.Run(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "❌ %s: %v\n", name, err)
			os.Exit(1)
		}
		return
	}
	fmt.Fprintf(os.Stderr, "❌ 未知子命令 %q\n\n", name)
	usage()
}

// usage 列出全部子命令。
func usage() {
	fmt.Fprintln(os.Stderr, "neko-mcp —— 猫娘引擎主程序")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "用法: neko-mcp <子命令> [参数]")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "子命令:")
	names := make([]string, 0, len(commands))
	byName := map[string]subcommand{}
	for _, command := range commands {
		names = append(names, command.Name)
		byName[command.Name] = command
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintf(os.Stderr, "  %-10s %s\n", name, byName[name].Summary)
	}
	if len(pending) > 0 {
		fmt.Fprintln(os.Stderr)
		fmt.Fprintln(os.Stderr, "尚未并入的子命令（用对应的旧二进制）:")
		for _, item := range pending {
			fmt.Fprintf(os.Stderr, "  %-10s bin/%-16s %s\n", item.Name, item.Binary, item.Summary)
		}
	}
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "每个子命令支持 -h 查看自己的参数。")
	os.Exit(2)
}
