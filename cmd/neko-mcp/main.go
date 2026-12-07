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
	"errors"
	"fmt"
	"os"
	"sort"

	"github.com/RuiCat/Neko/runtime/cli"
	"github.com/RuiCat/Neko/runtime/cli/chat"
	"github.com/RuiCat/Neko/runtime/cli/context"
	"github.com/RuiCat/Neko/runtime/cli/data"
	"github.com/RuiCat/Neko/runtime/cli/emote"
	"github.com/RuiCat/Neko/runtime/cli/metrics"
	"github.com/RuiCat/Neko/runtime/cli/nightly"
	"github.com/RuiCat/Neko/runtime/cli/replay"
	"github.com/RuiCat/Neko/runtime/cli/train"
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
	{Name: "serve", Summary: "MCP 服务（stdio / http），可选 WS 推送", Run: cli.RunServe},
	{Name: "data", Summary: "内容层：apply / audit / validate / create / delete", Run: data.Run},
	{Name: "chat", Summary: "本地对话循环（stdin 一行一轮）", Run: exitCode(chat.Run)},
	{Name: "context", Summary: "多角色上下文之间投递事件", Run: exitCode(context.Run)},
	{Name: "emote", Summary: "表情库构建与检索", Run: exitCode(emote.Run)},
	{Name: "metrics", Summary: "从交互日志算离线指标报告", Run: exitCode(metrics.Run)},
	{Name: "nightly", Summary: "离线流水线：夜间衰减 + 分类 + 修复", Run: exitCode(nightly.Run)},
	{Name: "replay", Summary: "审计交互日志里的补偿包", Run: exitCode(replay.Run)},
	{Name: "train", Summary: "门控模型训练", Run: exitCode(train.Run)},
	{Name: "keygen", Summary: "生成随机凭据（别手写 token）", Run: cli.RunKeygen},
	{Name: "key", Summary: "直接管理凭据库：add / list / disable / delete", Run: cli.RunKey},
}

// exitCode 把「返回退出码」的老式入口适配成 error。
//
// 这些命令自己把错误打到 stderr 并返回非零码，所以这里只需要一个
// 非 nil 的哨兵让 main 也跟着退出——不再重复打印一遍。
func exitCode(run func([]string) int) func([]string) error {
	return func(args []string) error {
		if code := run(args); code != 0 {
			return errAlreadyReported
		}
		return nil
	}
}

// errAlreadyReported 表示错误已经由子命令自己打印过了。
var errAlreadyReported = errors.New("命令失败（原因见上）")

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
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "每个子命令支持 -h 查看自己的参数。")
	os.Exit(2)
}
