// 中间件链测试：注册顺序、ctx 传递、框架不解释作用域值。
package mcp

import (
	"context"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// chainFixture builds a registry with one tool that reports what it saw.
func chainFixture(t *testing.T, observed *[]string) *Registry {
	t.Helper()
	reg := NewRegistry()
	reg.AddGroup(GroupEngine, "probe", func(server *sdk.Server) {
		sdk.AddTool(server, &sdk.Tool{Name: "probe"}, func(ctx context.Context, req *sdk.CallToolRequest, in struct{}) (*sdk.CallToolResult, any, error) {
			if principal, ok := PrincipalFrom(ctx); ok {
				*observed = append(*observed, "principal="+principal.Entity)
			} else {
				*observed = append(*observed, "principal=<none>")
			}
			if scope, ok := ScopeFrom(ctx); ok {
				*observed = append(*observed, "scope="+scope.(string))
			} else {
				*observed = append(*observed, "scope=<none>")
			}
			return Text("ok")
		})
	})
	return reg
}

// callTool drives one tools/call through an in-memory session.
func callTool(t *testing.T, reg *Registry) {
	t.Helper()
	server, err := reg.Bind(nil, GroupEngine)
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	ctx := context.Background()
	clientTransport, serverTransport := sdk.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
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
	if _, err := clientSession.CallTool(ctx, &sdk.CallToolParams{Name: "probe", Arguments: map[string]any{}}); err != nil {
		t.Fatalf("call: %v", err)
	}
}

// TestMiddlewareChainOrder 验证「先注册的先执行」，且 ctx 能一路传下去。
func TestMiddlewareChainOrder(t *testing.T) {
	var observed []string
	reg := chainFixture(t, &observed)
	// 第一段：冒充认证，塞 Principal。
	// 第二段：冒充作用域，读 Principal 并塞 scope —— 证明顺序正确。
	reg.Use(
		func(next sdk.MethodHandler) sdk.MethodHandler {
			return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
				ctx = WithPrincipal(ctx, Principal{Peer: "k", Entity: "猫猫"})
				return next(ctx, method, req)
			}
		},
		func(next sdk.MethodHandler) sdk.MethodHandler {
			return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
				principal, ok := PrincipalFrom(ctx)
				if !ok {
					t.Error("第二段中间件看不到第一段塞的 Principal")
				}
				ctx = WithScope(ctx, "view:"+principal.Entity)
				return next(ctx, method, req)
			}
		},
	)
	callTool(t, reg)

	if len(observed) != 2 {
		t.Fatalf("工具观测 = %v", observed)
	}
	if observed[0] != "principal=猫猫" || observed[1] != "scope=view:猫猫" {
		t.Fatalf("工具观测 = %v，说明链没按顺序传 ctx", observed)
	}
}

// TestNoMiddlewareMeansNoPrincipal 验证不注册时工具看到的是空的。
func TestNoMiddlewareMeansNoPrincipal(t *testing.T) {
	var observed []string
	reg := chainFixture(t, &observed)
	callTool(t, reg)
	if len(observed) != 2 || observed[0] != "principal=<none>" || observed[1] != "scope=<none>" {
		t.Fatalf("工具观测 = %v", observed)
	}
}

// TestScopeMiddlewareRejectsForeignGroup 验证 Scopes 真的拦住跨组调用。
//
// 认证只回答「你是谁」；没有这一步，一把只读 key 也能调 entity_delete。
func TestScopeMiddlewareRejectsForeignGroup(t *testing.T) {
	reg := NewRegistry()
	reg.AddGroup(GroupEngine, "engine", func(server *sdk.Server) {
		sdk.AddTool(server, &sdk.Tool{Name: "entity_state_get"}, func(ctx context.Context, req *sdk.CallToolRequest, in struct{}) (*sdk.CallToolResult, any, error) {
			return Text("ok")
		})
		sdk.AddTool(server, &sdk.Tool{Name: "entity_delete"}, func(ctx context.Context, req *sdk.CallToolRequest, in struct{}) (*sdk.CallToolResult, any, error) {
			return Text("deleted")
		})
	})
	reg.AddGroup(GroupPipeline, "pipeline", func(server *sdk.Server) {
		sdk.AddTool(server, &sdk.Tool{Name: "nightly_run"}, func(ctx context.Context, req *sdk.CallToolRequest, in struct{}) (*sdk.CallToolResult, any, error) {
			return Text("ran")
		})
	})
	// 认证：固定给出只允许 engine 组的主体。
	reg.Use(
		func(next sdk.MethodHandler) sdk.MethodHandler {
			return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
				ctx = WithPrincipal(ctx, Principal{Peer: "k", Entity: "猫猫", Scopes: []string{"engine"}})
				return next(ctx, method, req)
			}
		},
		ScopeMiddleware(func(toolName string) Group {
			switch {
			case toolName == "nightly_run":
				return GroupPipeline
			case len(toolName) > 7 && toolName[:7] == "entity_":
				return GroupEngine
			}
			return ""
		}),
	)
	client := newMemSession(t, reg)

	// engine 组的工具：放行。
	if _, err := client.CallTool(context.Background(), &sdk.CallToolParams{Name: "entity_state_get", Arguments: map[string]any{}}); err != nil {
		t.Fatalf("允许的工具被拒: %v", err)
	}
	// pipeline 组的工具：必须被拒。
	if _, err := client.CallTool(context.Background(), &sdk.CallToolParams{Name: "nightly_run", Arguments: map[string]any{}}); err == nil {
		t.Fatal("不在 Scopes 里的工具应被拒绝")
	}
}

// TestScopeMiddlewareEmptyScopesAllowsAll 验证不设 Scopes 时不限制。
func TestScopeMiddlewareEmptyScopesAllowsAll(t *testing.T) {
	reg := NewRegistry()
	reg.AddGroup(GroupPipeline, "pipeline", func(server *sdk.Server) {
		sdk.AddTool(server, &sdk.Tool{Name: "nightly_run"}, func(ctx context.Context, req *sdk.CallToolRequest, in struct{}) (*sdk.CallToolResult, any, error) {
			return Text("ran")
		})
	})
	reg.Use(ScopeMiddleware(func(string) Group { return GroupPipeline }))
	client := newMemSession(t, reg)
	if _, err := client.CallTool(context.Background(), &sdk.CallToolParams{Name: "nightly_run", Arguments: map[string]any{}}); err != nil {
		t.Fatalf("空 Scopes 不该限制: %v", err)
	}
}

// newMemSession 建一个连到 registry 的客户端会话。
func newMemSession(t *testing.T, reg *Registry) *sdk.ClientSession {
	t.Helper()
	server, err := reg.Bind(nil)
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	ctx := context.Background()
	clientTransport, serverTransport := sdk.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("connect server: %v", err)
	}
	t.Cleanup(func() { serverSession.Close() })
	client := sdk.NewClient(&sdk.Implementation{Name: "test"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("connect client: %v", err)
	}
	t.Cleanup(func() { clientSession.Close() })
	return clientSession
}
