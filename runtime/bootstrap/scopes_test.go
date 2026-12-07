// 作用域映射测试：每个真实工具都必须能映射到组。
//
// 没有这条断言的话，新增一个工具忘了加前缀规则 → 它不属于任何组 →
// ScopeMiddleware 放行 → 一把只读 key 也能调它。这是个静默的权限洞。
package bootstrap

import (
	"context"
	"sort"
	"testing"

	nekomcp "github.com/RuiCat/Neko/mcp"
	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
	registry "github.com/RuiCat/Neko/neko/script"
	"github.com/RuiCat/Neko/runtime/mcpserver"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestEveryToolMapsToAGroup 列出真实注册的全部工具，逐个断言有组。
func TestEveryToolMapsToAGroup(t *testing.T) {
	names := registeredToolNames(t)
	if len(names) == 0 {
		t.Fatal("没有注册任何工具")
	}
	var unmapped []string
	for _, name := range names {
		if toolGroup(name) == "" {
			unmapped = append(unmapped, name)
		}
	}
	if len(unmapped) > 0 {
		sort.Strings(unmapped)
		t.Fatalf("%d 个工具没有分组（Scopes 会对它们失效）: %v", len(unmapped), unmapped)
	}
}

// TestGroupedToolsCoverAllGroups 验证每个能力组都有工具，避免规则写错把
// 整组漏掉（例如所有前缀都打成同一组）。
func TestGroupedToolsCoverAllGroups(t *testing.T) {
	seen := map[nekomcp.Group]bool{}
	for _, name := range registeredToolNames(t) {
		seen[toolGroup(name)] = true
	}
	for _, group := range nekomcp.ALL_GROUPS {
		if !seen[group] {
			t.Fatalf("能力组 %q 没有任何工具映射到它", group)
		}
	}
}

// registeredToolNames 用内存传输连一次列工具。
func registeredToolNames(t *testing.T) []string {
	t.Helper()
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	machine := engine.New(store)
	reg, err := registry.New(store, machine, store.FileSystem(), "scripts.json", "/")
	if err != nil {
		t.Fatalf("registry: %v", err)
	}
	server := mcpserver.New(store, machine, reg)
	server.EnableContextTools()

	sdkServer := server.MCPServer()
	ctx := context.Background()
	clientTransport, serverTransport := sdk.NewInMemoryTransports()
	serverSession, err := sdkServer.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("connect server: %v", err)
	}
	defer serverSession.Close()
	client := sdk.NewClient(&sdk.Implementation{Name: "test"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("connect client: %v", err)
	}
	defer clientSession.Close()
	tools, err := clientSession.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	names := make([]string, 0, len(tools.Tools))
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	return names
}
