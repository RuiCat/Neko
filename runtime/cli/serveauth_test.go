// HTTP 层凭据头的兼容测试。
package cli

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestLegacyKeyHeaderIsPromoted 固定「X-Neko-Key 会被补成标准 Bearer」。
//
// 这条不是可有可无的兼容：SDK 的 Bearer 中间件只读 Authorization，
// 自定义头在它之前就 401 了，根本到不了 verifier。清理旧实现时
// 差点把这条路径一起删掉。
func TestLegacyKeyHeaderIsPromoted(t *testing.T) {
	var seen string
	handler := acceptLegacyKeyHeader(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))

	request := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	request.Header.Set("X-Neko-Key", "my-token")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if seen != "Bearer my-token" {
		t.Fatalf("Authorization = %q，期望 Bearer my-token", seen)
	}
}

// TestStandardHeaderWins 固定「两者都给时以标准头为准」。
func TestStandardHeaderWins(t *testing.T) {
	var seen string
	handler := acceptLegacyKeyHeader(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("Authorization")
	}))

	request := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	request.Header.Set("Authorization", "Bearer standard")
	request.Header.Set("X-Neko-Key", "legacy")
	handler.ServeHTTP(httptest.NewRecorder(), request)

	if seen != "Bearer standard" {
		t.Fatalf("Authorization = %q，标准头应优先", seen)
	}
}

// TestNoLegacyHeaderLeavesRequestAlone 固定「没有自定义头时不动请求」。
func TestNoLegacyHeaderLeavesRequestAlone(t *testing.T) {
	var seen string
	handler := acceptLegacyKeyHeader(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("Authorization")
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if seen != "" {
		t.Fatalf("不该凭空加 Authorization: %q", seen)
	}
}
