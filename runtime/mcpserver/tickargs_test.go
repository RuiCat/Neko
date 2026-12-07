// 工具注册测试：所有工具的 schema 必须能被 SDK 接受。
//
// 这组断言来自两次真实的崩溃：jsonschema tag 里写了「（0=不推进时钟）」、
// 「（留空=files/ 根）」，SDK 把 `x=` 当成表达式，AddTool 直接 panic。
//
// 而且 panic 发生在**请求到达时**（Bind 是懒加载的），服务看着启动成功，
// 一调工具就空响应——比启动失败更难查。
package mcpserver

import (
	"testing"

	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
	registry "github.com/RuiCat/Neko/neko/script"
	"github.com/RuiCat/Neko/vfs/osfs"
	"github.com/RuiCat/Neko/workspace"
)

// TestEveryToolHasValidSchema 把全部能力组注册一遍。
//
// 走真实注册路径而不是扫描源码：Bind 会遍历每个组、执行每个 AddTool，
// 任何一个参数类型的 tag 有问题都会在这里 panic。新增工具自动被覆盖，
// 不需要维护类型清单。
func TestEveryToolHasValidSchema(t *testing.T) {
	dir := t.TempDir()
	store := entity.NewStore(dir)
	if err := store.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	machine := engine.New(store)
	reg, err := registry.New(store, machine, store.FileSystem(), "scripts.json", "/")
	if err != nil {
		t.Fatalf("registry: %v", err)
	}
	server := New(store, machine, reg)
	// 打开可选能力组，让它们也参与注册校验。
	server.EnableContextTools()
	server.SetWorkspaces(workspace.NewManager(osfs.New(dir), "workspaces"))

	defer func() {
		if recovered := recover(); recovered != nil {
			t.Fatalf("注册工具时 panic（多半是某个 jsonschema tag 里写了「x=值」）:\n%v", recovered)
		}
	}()
	// MCPServer() 会走 Registry().Bind()，遍历全部已注册的组；
	// 任何 AddTool 出错都在这里暴露。
	if server.MCPServer() == nil {
		t.Fatal("没有建出 MCP server")
	}
}
