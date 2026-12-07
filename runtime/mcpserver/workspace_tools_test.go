// 工作区工具的端到端测试：走真实的 MCP 调用路径，断言隔离与四类功能。
package mcpserver

import (
	"context"
	"encoding/json"
	"testing"

	nekomcp "github.com/RuiCat/Neko/mcp"
	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
	registry "github.com/RuiCat/Neko/neko/script"
	"github.com/RuiCat/Neko/vfs/osfs"
	"github.com/RuiCat/Neko/workspace"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// workspaceFixture 建一个带工作区的服务器。
func workspaceFixture(t *testing.T) (*sdk.ClientSession, *workspace.Manager) {
	t.Helper()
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
	manager := workspace.NewManager(osfs.New(dir), "workspaces")
	server.SetWorkspaces(manager)

	ctx := context.Background()
	clientTransport, serverTransport := sdk.NewInMemoryTransports()
	serverSession, err := server.MCPServer().Connect(ctx, serverTransport, nil)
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
	return clientSession, manager
}

// callTool 调一个工具并把 JSON 结果解出来。
func callTool(t *testing.T, session *sdk.ClientSession, name string, args map[string]any) map[string]any {
	t.Helper()
	result, err := session.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(result.Content) == 0 {
		return nil
	}
	text, ok := result.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("%s: 非文本结果", name)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text.Text), &out); err != nil {
		t.Fatalf("%s: 结果不是 JSON: %s", name, text.Text)
	}
	return out
}

// TestWorkspaceToolsRequireBinding 固定「没绑实体就不能用工作区工具」。
//
// 猜一个默认实体会写进别人的目录，所以这里必须报错而不是兜底。
func TestWorkspaceToolsRequireBinding(t *testing.T) {
	session, _ := workspaceFixture(t)
	result, err := session.CallTool(context.Background(), &sdk.CallToolParams{
		Name: "fs_list", Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if !result.IsError {
		t.Fatal("没有绑定实体时应返回错误")
	}
}

// withEntity 用给定实体 id 的 Principal 构造一个调用上下文。
//
// 真实路径里 Principal 由认证中间件写进 ctx；这里直接把中间件装上，
// 这样测的就是「工具如何读绑定信息」，而不是绕过它。
func boundSession(t *testing.T, entityID string) *sdk.ClientSession {
	t.Helper()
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
	server.SetWorkspaces(workspace.NewManager(osfs.New(dir), "workspaces"))
	// 装一个认证中间件：把 Principal{Entity: entityID} 写进 ctx。
	server.Use(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			return next(nekomcp.WithPrincipal(ctx, nekomcp.Principal{Entity: entityID, Peer: entityID}), method, req)
		}
	})

	ctx := context.Background()
	clientTransport, serverTransport := sdk.NewInMemoryTransports()
	serverSession, err := server.MCPServer().Connect(ctx, serverTransport, nil)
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

// TestFileToolsRoundTrip 固定文件读写删。
func TestFileToolsRoundTrip(t *testing.T) {
	session := boundSession(t, "角色:猫猫")
	callTool(t, session, "fs_write", map[string]any{"path": "notes/a.txt", "content": "第一行"})
	callTool(t, session, "fs_write", map[string]any{"path": "notes/a.txt", "content": "第二行", "append": true})

	read := callTool(t, session, "fs_read", map[string]any{"path": "notes/a.txt"})
	if read["content"] != "第一行第二行" {
		t.Fatalf("读回 = %q", read["content"])
	}
	list := callTool(t, session, "fs_list", map[string]any{"dir": "notes"})
	entries, _ := list["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("目录项 = %v", list["entries"])
	}
	callTool(t, session, "fs_delete", map[string]any{"path": "notes/a.txt"})
	after := callTool(t, session, "fs_list", map[string]any{"dir": "notes"})
	if entries, _ := after["entries"].([]any); len(entries) != 0 {
		t.Fatalf("删除后仍有 %d 项", len(entries))
	}
}

// TestMemoryTools 固定记忆写入与检索。
func TestMemoryTools(t *testing.T) {
	session := boundSession(t, "角色:猫猫")
	callTool(t, session, "memory_save", map[string]any{
		"summary": "主人喜欢苹果", "tags": []any{"饮食"}, "importance": 5,
	})
	callTool(t, session, "memory_save", map[string]any{
		"summary": "今天下雨", "tags": []any{"天气"}, "importance": 2,
	})
	recall := callTool(t, session, "memory_recall", map[string]any{"query": "苹果"})
	items, _ := recall["memories"].([]any)
	if len(items) != 1 {
		t.Fatalf("命中 %d 条", len(items))
	}
	first, _ := items[0].(map[string]any)
	if first["summary"] != "主人喜欢苹果" {
		t.Fatalf("命中内容 = %v", first["summary"])
	}
	list := callTool(t, session, "memory_list", map[string]any{})
	if count, _ := list["count"].(float64); count != 2 {
		t.Fatalf("总数 = %v", list["count"])
	}
}

// TestTaskTools 固定任务新建、更新、列举。
func TestTaskTools(t *testing.T) {
	session := boundSession(t, "角色:猫猫")
	created := callTool(t, session, "task_add", map[string]any{"title": "买菜", "priority": 7})
	id, _ := created["id"].(string)
	if id == "" {
		t.Fatal("没拿到任务 id")
	}
	updated := callTool(t, session, "task_update", map[string]any{
		"id": id, "status": "doing", "note": "出门了",
	})
	if status, _ := updated["status"].(string); status != "doing" {
		t.Fatalf("状态 = %v", updated["status"])
	}
	listed := callTool(t, session, "task_list", map[string]any{"status": "doing"})
	tasks, _ := listed["tasks"].([]any)
	if len(tasks) != 1 {
		t.Fatalf("doing 任务数 = %d", len(tasks))
	}
}

// TestTalkTools 固定跨实体消息投递。
func TestTalkTools(t *testing.T) {
	dir := t.TempDir()
	manager := workspace.NewManager(osfs.New(dir), "workspaces")
	sent, err := manager.Send("角色:猫猫", "角色:梦梦", "晚上吃鱼吗", "闲聊")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	// 梦梦的连接读自己的收件箱
	session := boundSessionAt(t, dir, "角色:梦梦", manager)
	inbox := callTool(t, session, "talk_inbox", map[string]any{})
	messages, _ := inbox["messages"].([]any)
	if len(messages) != 1 {
		t.Fatalf("收件箱 %d 条", len(messages))
	}
	first, _ := messages[0].(map[string]any)
	if first["id"] != sent.ID || first["body"] != "晚上吃鱼吗" {
		t.Fatalf("消息 = %v", first)
	}
}

// boundSessionAt 在指定数据目录上建会话（用于跨实体测试共享工作区根）。
func boundSessionAt(t *testing.T, dir, entityID string, manager *workspace.Manager) *sdk.ClientSession {
	t.Helper()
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
	server.SetWorkspaces(manager)
	server.Use(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			return next(nekomcp.WithPrincipal(ctx, nekomcp.Principal{Entity: entityID, Peer: entityID}), method, req)
		}
	})
	ctx := context.Background()
	clientTransport, serverTransport := sdk.NewInMemoryTransports()
	serverSession, err := server.MCPServer().Connect(ctx, serverTransport, nil)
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

// TestWorkspaceIsolationBetweenEntities 是最要紧的一条：
// 猫猫写的文件，梦梦看不到。
func TestWorkspaceIsolationBetweenEntities(t *testing.T) {
	dir := t.TempDir()
	manager := workspace.NewManager(osfs.New(dir), "workspaces")
	cat := boundSessionAt(t, dir, "角色:猫猫", manager)
	dream := boundSessionAt(t, dir, "角色:梦梦", manager)

	callTool(t, cat, "fs_write", map[string]any{"path": "secret.txt", "content": "只有猫猫知道"})

	result, err := dream.CallTool(context.Background(), &sdk.CallToolParams{
		Name: "fs_read", Arguments: map[string]any{"path": "secret.txt"},
	})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if !result.IsError {
		t.Fatal("梦梦不该读到猫猫的文件")
	}
}
