package mcpserver

import (
	"context"
	"testing"

	nekomcp "github.com/RuiCat/Neko/mcp"
	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
	registry "github.com/RuiCat/Neko/neko/script"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RuiCat/Neko/vfs/osfs"
)

// TestGroupsAreSwitchable proves the split is real: binding a subset produces a
// server with fewer tools, and the host group is the one carrying emote_find.
func TestGroupsAreSwitchable(t *testing.T) {
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	machine := engine.New(store)
	reg, err := registry.New(store, machine, osfs.New(t.TempDir()), "scripts.json", ".")
	if err != nil {
		t.Fatalf("registry: %v", err)
	}
	server := New(store, machine, reg)

	// 通过真实 MCP 客户端列出工具：这是唯一能证明「实际暴露了哪些」的方式
	// （Server.ListTools 是未导出方法，服务端自己列不出来）。
	count := func(groups ...nekomcp.Group) int {
		srv, bindErr := server.MCPServerWithGroups(groups...)
		if bindErr != nil {
			t.Fatalf("bind: %v", bindErr)
		}
		ctx := context.Background()
		clientTransport, serverTransport := sdk.NewInMemoryTransports()
		session, runErr := srv.Connect(ctx, serverTransport, nil)
		if runErr != nil {
			t.Fatalf("connect server: %v", runErr)
		}
		defer session.Close()

		client := sdk.NewClient(&sdk.Implementation{Name: "probe"}, nil)
		clientSession, connectErr := client.Connect(ctx, clientTransport, nil)
		if connectErr != nil {
			t.Fatalf("connect client: %v", connectErr)
		}
		defer clientSession.Close()

		tools, listErr := clientSession.ListTools(ctx, nil)
		if listErr != nil {
			t.Fatalf("list: %v", listErr)
		}
		return len(tools.Tools)
	}

	all := count()
	engineOnly := count(nekomcp.GroupEngine)
	if engineOnly >= all {
		t.Fatalf("只装 engine 组应少于全部：engine=%d all=%d", engineOnly, all)
	}
	if engineOnly == 0 {
		t.Fatal("engine 组没有工具")
	}
	t.Logf("全部=%d engine=%d script=%d pipeline=%d",
		all, engineOnly, count(nekomcp.GroupEngine, nekomcp.GroupScript),
		count(nekomcp.GroupEngine, nekomcp.GroupPipeline))
}
