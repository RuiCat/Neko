// 表情开关测试：关掉时 emote_* 一个都不注册。
//
// 为什么要有这个开关：emote_find 与 emote_rebuild 都依赖 embedding 后端
// （Ollama）。没装的时候注册出来只会让调用方每次调用都失败、反复重试。
// 关掉比「注册了但必坏」诚实。
package mcpserver

import (
	"context"
	"testing"

	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
	registry "github.com/RuiCat/Neko/neko/script"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// emoteToolNames 建一个短生命周期的会话，列出工具名。
func emoteToolNames(t *testing.T, enabled bool) map[string]bool {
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
	server.SetEmotesEnabled(enabled)

	ctx := context.Background()
	clientTransport, serverTransport := sdk.NewInMemoryTransports()
	serverSession, err := server.MCPServer().Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer serverSession.Close()
	client := sdk.NewClient(&sdk.Implementation{Name: "test"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	defer clientSession.Close()

	tools, err := clientSession.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = true
	}
	return names
}

// TestEmoteToolsAbsentWhenDisabled 固定「关掉时一个 emote 工具都没有」。
func TestEmoteToolsAbsentWhenDisabled(t *testing.T) {
	names := emoteToolNames(t, false)
	for name := range names {
		if len(name) >= 6 && name[:6] == "emote_" {
			t.Fatalf("关闭状态下不该注册 %s", name)
		}
	}
	// 其他工具不受影响
	if !names["fs_list"] || !names["entity_state_get"] {
		t.Fatal("关闭表情不该影响其他工具")
	}
}

// TestEmoteToolsPresentWhenEnabled 固定「打开时全都在」。
func TestEmoteToolsPresentWhenEnabled(t *testing.T) {
	names := emoteToolNames(t, true)
	for _, want := range []string{
		"emote_find", "emote_list", "emote_get", "emote_stats",
		"emote_add", "emote_remove",
	} {
		if !names[want] {
			t.Fatalf("打开状态下缺 %s", want)
		}
	}
}
