// BearerAuthFromDB 的端到端测试：两种凭据头都必须能通过。
//
// 单独写这个文件是因为第一次实现把包装顺序写反了——单测「转换函数」是过的，
// 但整条链上认证先跑，自定义头根本到不了转换。只有跑完整 handler 才暴露。
package cli

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/RuiCat/Neko/store/sqlite"
)

const E2E_KEY = "serve-auth-token-0123456789abcde"

// newAuthHandler 建一个带一把凭据的鉴权 handler。
func newAuthHandler(t *testing.T) http.Handler {
	t.Helper()
	keys, err := sqlite.Open(filepath.Join(t.TempDir(), "world.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := keys.AddAPIKey(sqlite.APIKey{Name: "e2e", Enabled: true}, E2E_KEY); err != nil {
		t.Fatalf("add: %v", err)
	}
	return BearerAuthFromDB(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("passed"))
	}), keys)
}

// post 发一次请求，返回状态码。
func post(t *testing.T, handler http.Handler, headers map[string]string) int {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder.Code
}

// TestStandardBearerPasses 固定标准头通过。
func TestStandardBearerPasses(t *testing.T) {
	handler := newAuthHandler(t)
	if code := post(t, handler, map[string]string{"Authorization": "Bearer " + E2E_KEY}); code != http.StatusOK {
		t.Fatalf("标准 Bearer 应通过，得到 %d", code)
	}
}

// TestLegacyKeyHeaderPasses 固定自定义头通过——这是包装顺序的回归测试。
func TestLegacyKeyHeaderPasses(t *testing.T) {
	handler := newAuthHandler(t)
	if code := post(t, handler, map[string]string{"X-Neko-Key": E2E_KEY}); code != http.StatusOK {
		t.Fatalf("X-Neko-Key 应通过（检查 acceptLegacyKeyHeader 是否包在外层），得到 %d", code)
	}
}

// TestWrongKeyRejected 固定错凭据被拒。
func TestWrongKeyRejected(t *testing.T) {
	handler := newAuthHandler(t)
	for _, headers := range []map[string]string{
		{"Authorization": "Bearer 错的"},
		{"X-Neko-Key": "错的"},
		{},
	} {
		if code := post(t, handler, headers); code != http.StatusUnauthorized {
			t.Fatalf("%v 应 401，得到 %d", headers, code)
		}
	}
}
