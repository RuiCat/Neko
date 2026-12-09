// bootstrapKey.go 负责「第一把凭据」：库里一把都没有时，用命令行创建。
//
// 为什么不靠 MCP 工具引导：调用 key_create 本身就需要 admin，而库里
// 没有凭据时谁也拿不到 admin——鸡生蛋。所以引导必须走命令行。
package cli

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/RuiCat/Neko/runtime/bootstrap"
	"github.com/RuiCat/Neko/store/sqlite"
)

// RunKeygen 生成随机凭据。
func RunKeygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	count := fs.Int("n", 1, "生成几个")
	quiet := fs.Bool("q", false, "只输出 key 本身（便于脚本取值）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *count < 1 || *count > 64 {
		return fmt.Errorf("-n 必须在 1..64 之间")
	}
	for index := 0; index < *count; index++ {
		token, err := NewToken()
		if err != nil {
			return err
		}
		if *quiet {
			fmt.Println(token)
			continue
		}
		fmt.Printf("%2d. %s  (%d 字符)\n", index+1, token, len(token))
	}
	if !*quiet {
		fmt.Fprintln(os.Stderr, "\n用 `neko-mcp key add` 把它写进凭据库，别手写配置。")
	}
	return nil
}

// RunKey 是 key 子命令：直接操作凭据库（引导与救援用）。
//
// 与 MCP 的 key_* 工具是同一张表，区别只是入口：工具需要 admin，
// 命令行需要能碰到数据库文件——后者在「一把凭据都没有」时是唯一的路。
func RunKey(args []string) error {
	fs := flag.NewFlagSet("key", flag.ContinueOnError)
	dataDir := fs.String("data-dir", DefaultDataDir(), "数据目录")
	storeKind := fs.String("store", "sqlite", "存储后端（凭据表只有 sqlite 支持）")
	scriptsDir := fs.String("scripts-dir", DefaultScriptsDir(), "脚本目录")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rest := fs.Args()
	if len(rest) == 0 {
		return fmt.Errorf("用法: key <add|list|disable|delete> [参数]")
	}
	if !strings.EqualFold(strings.TrimSpace(*storeKind), "sqlite") {
		return fmt.Errorf("凭据表需要 sqlite 后端（当前 %q）", *storeKind)
	}
	runtime, err := bootstrap.New(bootstrap.Options{
		DataDir: *dataDir, StoreKind: *storeKind, ScriptsDir: *scriptsDir,
	})
	if err != nil {
		return fmt.Errorf("装配运行时失败: %w", err)
	}
	defer func() { _ = runtime.Close() }()
	if runtime.Keys == nil {
		return fmt.Errorf("这个后端没有凭据表")
	}

	switch rest[0] {
	case "add":
		return keyAdd(runtime.Keys, rest[1:])
	case "list":
		return keyList(runtime.Keys)
	case "disable":
		return keyDisable(runtime.Keys, rest[1:])
	case "delete":
		return keyDelete(runtime.Keys, rest[1:])
	}
	return fmt.Errorf("未知子命令 %q", rest[0])
}

// keyAdd 创建一条凭据并打印明文。
func keyAdd(keys *sqlite.Store, args []string) error {
	fs := flag.NewFlagSet("key add", flag.ContinueOnError)
	name := fs.String("name", "", "凭据名字")
	entity := fs.String("entity", "", "主实体 id")
	entities := fs.String("entities", "", "额外绑定的实体 id，逗号分隔（看板同时看多个角色时用）")
	scopes := fs.String("scopes", "", "允许的工具组，逗号分隔")
	tools := fs.String("tools", "", "精确工具白名单，逗号分隔")
	admin := fs.Bool("admin", false, "授予管理权")
	note := fs.String("note", "", "备注")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*name) == "" {
		return fmt.Errorf("缺少 -name")
	}
	token, err := NewToken()
	if err != nil {
		return err
	}
	record, err := keys.AddAPIKey(sqlite.APIKey{
		Name: strings.TrimSpace(*name), Entity: strings.TrimSpace(*entity),
		Entities: splitList(*entities),
		Scopes:   splitList(*scopes), Tools: splitList(*tools),
		Admin: *admin, Enabled: true, Note: *note,
	}, token)
	if err != nil {
		return err
	}
	fmt.Printf("已创建凭据 %s（%s）\n", record.Name, record.ID)
	fmt.Printf("绑定实体: %s\n", orDash(record.Entity))
	if len(record.Entities) > 0 {
		fmt.Printf("附加实体: %s\n", strings.Join(record.Entities, "、"))
	}
	if len(record.Entities) > 0 {
		fmt.Printf("附加实体: %s\n", strings.Join(record.Entities, "、"))
	}
	fmt.Printf("工具组: %s\n", orDash(strings.Join(record.Scopes, ",")))
	if record.Admin {
		fmt.Println("管理权: 是")
	}
	fmt.Printf("\n明文（只显示这一次）:\n\n  %s\n\n", token)
	fmt.Println("请立刻保存。丢了用 `neko-mcp key rotate -id " + record.ID + "` 换一把。")
	return nil
}

// keyList 列出全部凭据。
func keyList(keys *sqlite.Store) error {
	records, err := keys.ListAPIKeys()
	if err != nil {
		return err
	}
	if len(records) == 0 {
		fmt.Println("还没有任何凭据。用 `neko-mcp key add -name 名字 -admin` 建第一把。")
		return nil
	}
	fmt.Printf("%-14s %-10s %-10s %-8s %-6s %-8s %s\n", "ID", "名字", "前缀", "admin", "启用", "绑定实体", "工具组")
	for _, record := range records {
		fmt.Printf("%-14s %-10s %-10s %-8v %-6v %-8s %s\n",
			record.ID, record.Name, record.Prefix, record.Admin, record.Enabled,
			orDash(record.Entity), orDash(strings.Join(record.Scopes, ",")))
	}
	return nil
}

// keyDisable 停用一条凭据。
func keyDisable(keys *sqlite.Store, args []string) error {
	fs := flag.NewFlagSet("key disable", flag.ContinueOnError)
	id := fs.String("id", "", "凭据 id")
	if err := fs.Parse(args); err != nil {
		return err
	}
	disabled := false
	record, err := keys.UpdateAPIKey(*id, sqlite.APIKeyPatch{Enabled: &disabled})
	if err != nil {
		return err
	}
	fmt.Printf("已停用 %s（%s）\n", record.Name, record.ID)
	return nil
}

// keyDelete 删除一条凭据。
func keyDelete(keys *sqlite.Store, args []string) error {
	fs := flag.NewFlagSet("key delete", flag.ContinueOnError)
	id := fs.String("id", "", "凭据 id")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*id) == "" {
		return fmt.Errorf("缺少 -id")
	}
	if err := keys.DeleteAPIKey(*id); err != nil {
		return err
	}
	fmt.Printf("已删除 %s\n", *id)
	return nil
}

// splitList 把逗号分隔的字符串切成列表，顺手丢掉空项。
func splitList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	out := []string{}
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// orDash 空值显示成 -。
func orDash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	return value
}
