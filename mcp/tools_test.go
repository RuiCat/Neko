// 工具白名单与管理权测试。
package mcp_test

import (
	"context"
	"testing"

	nekomcp "github.com/RuiCat/Neko/mcp"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// newToolSession 建一个只注册一个 echo 工具的服务器。
func newToolSession(t *testing.T, principal *nekomcp.Principal) *sdk.ClientSession {
	t.Helper()
	reg := nekomcp.NewRegistry()
	reg.AddGroup(nekomcp.GroupEngine, "test", func(server *sdk.Server) {
		for _, name := range []string{"fs_list", "fs_read", "key_create"} {
			toolName := name
			sdk.AddTool(server, &sdk.Tool{Name: toolName}, func(ctx context.Context, req *sdk.CallToolRequest, in struct{}) (*sdk.CallToolResult, any, error) {
				return nekomcp.Text("ok")
			})
		}
	})
	// 顺序要紧：SDK 用 slices.Backward 包装，所以**注册序 = 执行序**。
	// 认证必须先跑，ScopeMiddleware 才能看到 Principal。
	if principal != nil {
		value := *principal
		reg.Use(func(next sdk.MethodHandler) sdk.MethodHandler {
			return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
				return next(nekomcp.WithPrincipal(ctx, value), method, req)
			}
		})
	}
	reg.Use(nekomcp.ScopeMiddleware(func(string) nekomcp.Group { return nekomcp.GroupEngine }))
	server, err := reg.Bind(nil)
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	ctx := context.Background()
	clientTransport, serverTransport := sdk.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { serverSession.Close() })
	client := sdk.NewClient(&sdk.Implementation{Name: "test"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	t.Cleanup(func() { clientSession.Close() })
	return clientSession
}

// TestToolsWhitelist 固定「给了白名单就只给这几个」。
func TestToolsWhitelist(t *testing.T) {
	session := newToolSession(t, &nekomcp.Principal{Peer: "受限", Tools: []string{"fs_list"}})

	if _, err := session.CallTool(context.Background(), &sdk.CallToolParams{
		Name: "fs_list", Arguments: map[string]any{},
	}); err != nil {
		t.Fatalf("白名单内的工具应可用: %v", err)
	}
	if _, err := session.CallTool(context.Background(), &sdk.CallToolParams{
		Name: "fs_read", Arguments: map[string]any{},
	}); err == nil {
		t.Fatal("白名单外的工具应被拒绝")
	}
}

// TestToolsWhitelistEmpty 固定「空白名单表示不限制」。
func TestToolsWhitelistEmpty(t *testing.T) {
	session := newToolSession(t, &nekomcp.Principal{Peer: "不限"})
	for _, name := range []string{"fs_list", "fs_read"} {
		if _, err := session.CallTool(context.Background(), &sdk.CallToolParams{
			Name: name, Arguments: map[string]any{},
		}); err != nil {
			t.Fatalf("%s 应可用: %v", name, err)
		}
	}
}

// TestAdminToolsRequireAdmin 是关键一条：管理工具必须显式授予 admin。
//
// 即便 Tools 白名单里列了 key_create，没有 Admin 也不能用——
// 「能管别人的凭据」和「能用某个工具」是两件事。
func TestAdminToolsRequireAdmin(t *testing.T) {
	// 白名单里明确给了 key_create，但没给 admin
	session := newToolSession(t, &nekomcp.Principal{
		Peer: "普通", Tools: []string{"fs_list", "key_create"},
	})
	if _, err := session.CallTool(context.Background(), &sdk.CallToolParams{
		Name: "key_create", Arguments: map[string]any{},
	}); err == nil {
		t.Fatal("没有 admin 不该能调 key_create")
	}

	// 给了 admin 才放行
	adminSession := newToolSession(t, &nekomcp.Principal{
		Peer: "管理员", Admin: true,
	})
	if _, err := adminSession.CallTool(context.Background(), &sdk.CallToolParams{
		Name: "key_create", Arguments: map[string]any{},
	}); err != nil {
		t.Fatalf("有 admin 应可用: %v", err)
	}
}

// TestIsAdminTool 固定管理工具的前缀判定。
func TestIsAdminTool(t *testing.T) {
	cases := map[string]bool{
		"key_create": true, "key_list": true, "key_rotate": true,
		"fs_list": false, "memory_save": false, "entity_state_get": false,
		"keys": false, // 没有下划线，不算
	}
	for name, want := range cases {
		if got := nekomcp.IsAdminTool(name); got != want {
			t.Fatalf("IsAdminTool(%q) = %v, want %v", name, got, want)
		}
	}
}
