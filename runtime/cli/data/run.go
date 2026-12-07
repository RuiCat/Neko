// run.go 是 data 子命令的入口：解析参数、装配运行时、分发动作。
package data

import (
	"flag"
	"fmt"
	"os"

	"github.com/RuiCat/Neko/runtime/bootstrap"
)

// Options 是 data 子命令的全局参数。
type Options struct {
	DataDir    string
	ScriptsDir string
	ConfigPath string
	StoreKind  string
}

// Run 执行 `data <action> [子参数]`。
func Run(args []string) error {
	fs := flag.NewFlagSet("data", flag.ContinueOnError)
	dataDir := fs.String("data-dir", "data", "数据目录")
	scriptsDir := fs.String("scripts-dir", "scripts", "脚本目录")
	configPath := fs.String("config", "", "配置 JSON（可空）")
	storeKind := fs.String("store", "", "存储后端：json（默认）或 sqlite")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rest := fs.Args()
	if len(rest) == 0 {
		return fmt.Errorf("用法: data [-data-dir …] <audit|create|delete|validate|apply|sync> [子参数]")
	}

	runtime, err := bootstrap.New(bootstrap.Options{
		DataDir: *dataDir, StoreKind: *storeKind,
		ScriptsDir: *scriptsDir, ConfigPath: *configPath,
	})
	if err != nil {
		return fmt.Errorf("装配运行时失败: %w", err)
	}
	defer func() { _ = runtime.Close() }()

	switch rest[0] {
	case "audit":
		return runAudit(runtime)
	case "create":
		return runCreate(runtime, rest[1:])
	case "validate":
		return runValidate(runtime)
	case "delete":
		return runDelete(runtime, rest[1:])
	case "apply":
		return runApply(runtime, rest[1:])
	case "sync":
		return runSync(runtime, rest[1:])
	}
	return fmt.Errorf("未知动作 %q", rest[0])
}

var _ = os.Stdout
