package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/RuiCat/Neko/runtime/bootstrap"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	dataDir, _ := os.MkdirTemp("", "split-*")
	defer os.RemoveAll(dataDir)
	rt, err := bootstrap.New(bootstrap.Options{
		DataDir: dataDir, ScriptsDir: "scripts", StoreKind: "sqlite",
	})
	if err != nil {
		panic(err)
	}
	defer rt.Close()

	for _, id := range []string{"角色:猫猫", "角色:梦梦"} {
		_, err := rt.Store.CreateWithTypes(id, []string{"角色基础"}, map[string]any{
			"基础": map[string]any{"名字": id},
		}, nil)
		if err != nil {
			fmt.Println("create", id, "失败:", err)
		}
	}
	if err := rt.Store.Save(); err != nil {
		fmt.Println("save:", err)
	}

	fmt.Println("=== 数据目录 ===")
	filepath.Walk(dataDir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && (filepath.Ext(p) == ".db") {
			fmt.Printf("  %s (%d KB)\n", filepath.ToSlash(p), info.Size()/1024)
		}
		return nil
	})
	fmt.Println("=== 并集视图 ===")
	for _, ent := range rt.Store.ListAll() {
		fmt.Printf("  %-14s type=%s\n", ent.ID, ent.Type)
	}
	_ = sdk.NewClient
	_ = context.Background
}
