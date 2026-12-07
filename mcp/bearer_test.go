// Bearer 头解析测试：标准位置优先，回落自定义头。
package mcp

import (
	"net/http"
	"testing"
)

// TestTokenFromHeader 固定凭据的读取顺序。
func TestTokenFromHeader(t *testing.T) {
	cases := []struct {
		name   string
		auth   string
		key    string
		expect string
	}{
		{"标准 Bearer", "Bearer abc123", "", "abc123"},
		{"小写 bearer", "bearer abc123", "", "abc123"},
		{"自定义头回落", "", "abc123", "abc123"},
		{"两者都有时标准优先", "Bearer standard", "custom", "standard"},
		{"都没有", "", "", ""},
		// 格式不对的 Authorization 不该被当成凭据，回落自定义头。
		{"多段 Authorization", "Bearer a b", "custom", "custom"},
		{"非 Bearer 方案", "Basic xyz", "custom", "custom"},
	}
	for _, testCase := range cases {
		header := http.Header{}
		if testCase.auth != "" {
			header.Set("Authorization", testCase.auth)
		}
		if testCase.key != "" {
			header.Set(HeaderKey, testCase.key)
		}
		if got := TokenFromHeader(header); got != testCase.expect {
			t.Fatalf("%s: TokenFromHeader = %q，期望 %q", testCase.name, got, testCase.expect)
		}
	}
}

// TestHeaderPrincipalReadsBearer 固定 HeaderPrincipal 走同一条路径。
func TestHeaderPrincipalReadsBearer(t *testing.T) {
	header := http.Header{}
	header.Set("Authorization", "Bearer cat-full")
	principal, _ := HeaderPrincipal(nil, header)
	if principal.Peer != "cat-full" {
		t.Fatalf("Peer = %q", principal.Peer)
	}
}
