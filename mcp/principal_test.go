// 头解析测试：凭据只从 Authorization / X-Neko-Key 来，实体不再走请求头。
package mcp

import (
	"context"
	"net/http"
	"testing"
)

// TestHeaderPrincipalReadsOnlyToken 固定「请求头只提供凭据」。
//
// 之前这里还测过「百分号编码的中文实体能从头上解析出来」——那条路径已经
// 整体移除了：实体只来自凭据记录，请求头带 X-Neko-Entity 不再有任何作用。
func TestHeaderPrincipalReadsOnlyToken(t *testing.T) {
	header := http.Header{}
	header.Set(HeaderKey, "some-token")
	principal, err := HeaderPrincipal(context.Background(), header)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if principal.Peer != "some-token" {
		t.Fatalf("Peer = %q", principal.Peer)
	}
	if principal.Entity != "" {
		t.Fatalf("实体不该从请求头来，实际 %q", principal.Entity)
	}
}

// TestHeaderPrincipalIgnoresEntityHeader 固定「伪造实体头没有效果」。
func TestHeaderPrincipalIgnoresEntityHeader(t *testing.T) {
	header := http.Header{}
	header.Set(HeaderKey, "some-token")
	// 这个头曾经能覆盖绑定实体，现在应该被完全忽略。
	header.Set("X-Neko-Entity", "角色:梦梦")
	principal, _ := HeaderPrincipal(context.Background(), header)
	if principal.Entity != "" {
		t.Fatalf("X-Neko-Entity 不该再生效，实际 %q", principal.Entity)
	}
}
