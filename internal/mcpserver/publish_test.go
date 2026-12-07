// publish_test.go covers the tick hook that forwards script push messages to
// the session board.
package mcpserver

import (
	"strings"
	"testing"

	"github.com/RuiCat/Neko/internal/diagnostics"
	"github.com/RuiCat/Neko/internal/engine"
	"github.com/RuiCat/Neko/internal/entity"
)

// TestPublishTickForwardsPushMessages proves only the push path is forwarded.
func TestPublishTickForwardsPushMessages(t *testing.T) {
	server := &Server{}
	type forwarded struct{ entity, text string }
	var got []forwarded
	server.SetBoardPublisher(func(entityID, text string) {
		got = append(got, forwarded{entityID, text})
	})
	server.publishTick(engine.TickResult{Writes: []engine.EntityWrite{
		{EntityID: "猫猫", Path: "交互.推送.消息", To: "猫猫想主人了"},
		{EntityID: "猫猫", Path: "交互.推送.版本", To: 1},
		{EntityID: "狗", Path: "交互.推送.消息", To: "  "},
	}})
	if len(got) != 1 || got[0].entity != "猫猫" || got[0].text != "猫猫想主人了" {
		t.Fatalf("forwarded = %+v", got)
	}
}

// TestPublishTickWithoutPublisher proves the hook is optional.
func TestPublishTickWithoutPublisher(t *testing.T) {
	server := &Server{}
	server.publishTick(engine.TickResult{})
}

// TestPublishTickEscalatesUnansweredRequest pins the upgrade hook of the
// fallback-completion kernel: only 请求.已发 reaching 2 hands the request card
// over, and the card is read from the store at that moment.
func TestPublishTickEscalatesUnansweredRequest(t *testing.T) {
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatalf("load store: %v", err)
	}
	if _, err := store.Create("角色:猫猫", "角色基础", map[string]any{
		"基础": map[string]any{"名字": "角色:猫猫"},
		"请求": map[string]any{
			"状态": "待响应",
			"已发": 2,
			"提示": "【neko 补全请求】entity=角色:猫猫 请求=饿",
		},
	}, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	server := &Server{store: store}
	type forwarded struct{ entity, text string }
	var got []forwarded
	server.SetEscalationPublisher(func(entityID, text string) {
		got = append(got, forwarded{entityID, text})
	})

	// 已发 = 1 is the first send: nothing to escalate yet.
	server.publishTick(engine.TickResult{Writes: []engine.EntityWrite{
		{EntityID: "角色:猫猫", Path: "请求.已发", To: int64(1)},
	}})
	if len(got) != 0 {
		t.Fatalf("已发=1 不应升级, got %+v", got)
	}

	// 已发 = 2 is the unanswered resend: hand the card over.
	server.publishTick(engine.TickResult{Writes: []engine.EntityWrite{
		{EntityID: "角色:猫猫", Path: "请求.已发", To: int64(2)},
	}})
	if len(got) != 1 {
		t.Fatalf("已发=2 应升级, got %+v", got)
	}
	if got[0].entity != "角色:猫猫" || !strings.Contains(got[0].text, "补全请求") {
		t.Fatalf("升级内容 = %+v", got[0])
	}
}

// TestPublishTickEscalationSkipsUnboundEntity proves an entity that never got a
// request card is skipped instead of escalating empty text.
func TestPublishTickEscalationSkipsUnboundEntity(t *testing.T) {
	server := &Server{}
	called := false
	server.SetEscalationPublisher(func(entityID, text string) { called = true })
	server.publishTick(engine.TickResult{Writes: []engine.EntityWrite{
		{EntityID: "不存在的实体", Path: "请求.已发", To: int64(2)},
	}})
	if called {
		t.Fatal("无实体/无卡片时不应调用升级发布")
	}
}

// TestPublishTickEscalationWithoutDriverRecordsDiagnostic pins the astrbox-mcp
// path: when no context driver is wired the escalation cannot start a turn, so
// it must at least surface on the diagnostics panel.
func TestPublishTickEscalationWithoutDriverRecordsDiagnostic(t *testing.T) {
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatalf("load store: %v", err)
	}
	diag := diagnostics.New(8)
	server := &Server{store: store, diagnostics: diag}

	server.publishTick(engine.TickResult{Writes: []engine.EntityWrite{
		{EntityID: "角色:猫猫", Path: "请求.已发", To: int64(2)},
	}})

	records := diag.Snapshot(diagnostics.Filter{}, 0)
	if len(records) != 1 {
		t.Fatalf("诊断条数 = %d, want 1", len(records))
	}
	if records[0].Code != "fallback.escalation" || records[0].Entity != "角色:猫猫" {
		t.Fatalf("诊断 = %+v", records[0])
	}
}
