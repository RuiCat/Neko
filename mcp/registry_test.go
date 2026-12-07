// 框架层自身的测试：分组、开关、未知组报错。
// 不依赖任何领域包——这本身就是「框架不 import 业务」的证据。
package mcp

import (
	"context"
	"strconv"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// registerN returns a RegisterFunc that adds n dummy tools named <prefix><i>.
// The prefix must differ per group: the SDK keys tools by name, so two groups
// emitting the same names would silently collapse into one.
func registerN(prefix string, n int) RegisterFunc {
	return func(server *sdk.Server) {
		for i := 0; i < n; i++ {
			name := prefix + strconv.Itoa(i)
			sdk.AddTool(server, &sdk.Tool{Name: name}, func(ctx context.Context, req *sdk.CallToolRequest, in struct{}) (*sdk.CallToolResult, any, error) {
				return Text("ok")
			})
		}
	}
}

// countTools binds the given groups and counts the tools a client sees.
func countTools(t *testing.T, reg *Registry, groups ...Group) int {
	t.Helper()
	server, err := reg.Bind(nil, groups...)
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

	tools, err := clientSession.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	return len(tools.Tools)
}

func TestRegistryGroupsAreSwitchable(t *testing.T) {
	reg := NewRegistry()
	reg.AddGroup(GroupEngine, "a", registerN("a", 2))
	reg.AddGroup(GroupScript, "b", registerN("b", 3))

	if got := countTools(t, reg); got != 5 {
		t.Fatalf("全部已注册工具 = %d, want 5", got)
	}
	if got := countTools(t, reg, GroupEngine); got != 2 {
		t.Fatalf("只装 engine = %d, want 2", got)
	}
	if got := countTools(t, reg, GroupScript); got != 3 {
		t.Fatalf("只装 script = %d, want 3", got)
	}
	if got := countTools(t, reg, GroupEngine, GroupScript); got != 5 {
		t.Fatalf("engine+script = %d, want 5", got)
	}
}

func TestRegistryRejectsUnknownGroup(t *testing.T) {
	reg := NewRegistry()
	reg.AddGroup(GroupEngine, "a", registerN("c", 1))
	if _, err := reg.Bind(nil, Group("不存在的组")); err == nil {
		t.Fatal("未知能力组应当报错，而不是静默少装")
	}
}

func TestRegistryReplacesDuplicate(t *testing.T) {
	reg := NewRegistry()
	reg.AddGroup(GroupEngine, "a", registerN("c", 1))
	reg.AddGroup(GroupEngine, "a", registerN("d", 4))
	if got := countTools(t, reg, GroupEngine); got != 4 {
		t.Fatalf("同名同组应替换：%d, want 4", got)
	}
}

func TestRegistryGroupsAndNames(t *testing.T) {
	reg := NewRegistry()
	reg.AddGroup(GroupScript, "b", registerN("c", 1))
	reg.AddGroup(GroupEngine, "a", registerN("c", 1))
	groups := reg.Groups()
	if len(groups) != 2 || groups[0] != GroupEngine || groups[1] != GroupScript {
		t.Fatalf("Groups() = %v, want [engine script]（应排序）", groups)
	}
	names := reg.Names()
	if len(names) != 2 || names[0] != "engine/a" {
		t.Fatalf("Names() = %v", names)
	}
}

func TestTextAndJSONAndFail(t *testing.T) {
	if _, _, err := Text("x"); err != nil {
		t.Fatalf("Text: %v", err)
	}
	result, _, err := JSON(map[string]any{"a": 1})
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if text := result.Content[0].(*sdk.TextContent).Text; text != `{"a":1}` {
		t.Fatalf("JSON 渲染 = %q", text)
	}
	result, _, err = Fail("实体 %s 不存在", "猫猫")
	if err != nil {
		t.Fatalf("Fail: %v", err)
	}
	if text := result.Content[0].(*sdk.TextContent).Text; text != "❌ 实体 猫猫 不存在" {
		t.Fatalf("Fail 渲染 = %q", text)
	}
}
