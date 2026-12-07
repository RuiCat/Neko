// stateless 选项的回归测试：带旧 session id 的请求不该被拒。
//
// 这条来自真实故障：服务重启后客户端仍带旧 Mcp-Session-Id，有状态模式返回
// "session not found"，而 ktor/OkHttp 系客户端不会自动重新 initialize——
// 用户看到的是「服务起着但连不上」。
package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// newStatelessHandler 建一个 stateless 的 HTTP handler。
func newStatelessHandler(t *testing.T) http.Handler {
	t.Helper()
	server := sdk.NewServer(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	return sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server {
		return server
	}, &sdk.StreamableHTTPOptions{Stateless: true})
}

// TestStatelessIgnoresStaleSessionID 固定「旧 session id 不会导致失败」。
func TestStatelessIgnoresStaleSessionID(t *testing.T) {
	handler := newStatelessHandler(t)

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":` +
		`{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"c","version":"1"}}}`
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	// 模拟「服务重启前拿到的 session id」
	request.Header.Set("Mcp-Session-Id", "早就失效的会话")
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code == http.StatusNotFound {
		t.Fatalf("stateless 不该校验 session id，得到 %d: %s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "session not found") {
		t.Fatalf("出现了 session not found: %s", recorder.Body.String())
	}
}
