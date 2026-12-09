// 推送装配测试：走真实的 HTTP + WebSocket 路径，断言 tick 帧能到达订阅者。
package push

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/runtime/bootstrap"
	"github.com/RuiCat/Neko/runtime/mcpserver"
	"github.com/coder/websocket"
)

// TestTickReachesSubscribedPartition 是这次接线的核心断言：
// 订阅了自己分区的连接必须收到 tick 帧，即使这个 tick 没有任何状态转移
// （心跳语义，不是变更通知）。
func TestTickReachesSubscribedPartition(t *testing.T) {
	runtime, ent := newPushFixture(t)
	server := runtime.NewMCPServer()
	pusher := New(runtime, server, Options{Version: "test"})
	pusher.Wire()
	defer pusher.CloseAll()

	// 显式给一个静态 token。
	//
	// 原来这里是 `Handler("")` —— 空 token 曾经等于「不校验」，这条测试
	// 因此能在无凭据的情况下连上。那个行为已经被当成漏洞修掉了
	// （见 handshakeAuth_test.go），现在空 token 是拒绝连接。
	//
	// 测试仍然应该走「配置了凭据」这条真实路径，而不是依赖「不配就等于放开」。
	const token = "test-token"
	httpServer := httptest.NewServer(pusher.Handler(token))
	defer httpServer.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	url := "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/?partition=" + "角色:咪咪"
	// 命令行客户端用 X-Auth-Token 传凭据。
	headers := http.Header{}
	headers.Set("X-Auth-Token", token)
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: headers})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.CloseNow()

	// 读掉 hello 与初始快照。
	frames := make(chan string, 64)
	go func() {
		for {
			_, data, readErr := conn.Read(ctx)
			if readErr != nil {
				close(frames)
				return
			}
			var frame map[string]any
			_ = json.Unmarshal(data, &frame)
			kind, _ := frame["type"].(string)
			frames <- kind
		}
	}()

	_ = ent.Set("代谢.流逝分钟", 60)
	if _, err := server.RunTick("", mcpserver.TickOptions{SkipJournal: true}); err != nil {
		t.Fatalf("tick: %v", err)
	}

	deadline := time.After(5 * time.Second)
	got := []string{}
	for {
		select {
		case kind, ok := <-frames:
			if !ok {
				t.Fatalf("连接断开，已收到 %v", got)
			}
			got = append(got, kind)
			if kind == "tick" {
				return
			}
			if len(got) > 200 {
				t.Fatalf("帧太多，没等到 tick: %v", got[:5])
			}
		case <-deadline:
			t.Fatalf("5 秒内没收到 tick 帧，收到 %v", got)
		}
	}
}

// newPushFixture 建一个带一个角色的运行时。
func newPushFixture(t *testing.T) (*bootstrap.Runtime, *entity.Entity) {
	t.Helper()
	runtime, err := bootstrap.New(bootstrap.Options{
		DataDir: t.TempDir(), ScriptsDir: t.TempDir(), StoreKind: "sqlite",
	})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	if _, err := runtime.Store.CreateWithTypes("角色:咪咪", []string{"角色基础"}, map[string]any{
		"基础": map[string]any{"名字": "角色:咪咪"},
	}, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	return runtime, runtime.Store.Get("角色:咪咪")
}

var _ = http.MethodGet
