// 头值解码测试：HTTP 头只能是 ASCII，中文实体 id 必须能被还原。
//
// 这条不是理论问题：Android 的 OkHttp 在构造请求时就拒绝非 ASCII 头值
// （java.lang.IllegalArgumentException: Unexpected char 0x89d2），
// 所以「客户端能发中文头」这个假设从一开始就不成立。
package mcp

import (
	"context"
	"net/http"
	"testing"
)

// TestDecodeHeaderValue 固定三种输入的处理。
func TestDecodeHeaderValue(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"maomao", "maomao"},
		{"", ""},
		// %E8%A7%92%E8%89%B2%3A%E7%8C%AB%E7%8C%AB = 角色:猫猫
		{"%E8%A7%92%E8%89%B2%3A%E7%8C%AB%E7%8C%AB", "角色:猫猫"},
		{"%E4%B8%96%E7%95%8C", "世界"},
		// 坏编码不炸，原样返回（后续会报「实体不存在」，比打死请求好）。
		{"%ZZ", "%ZZ"},
	}
	for _, testCase := range cases {
		if got := DecodeHeaderValue(testCase.raw); got != testCase.want {
			t.Fatalf("DecodeHeaderValue(%q) = %q，期望 %q", testCase.raw, got, testCase.want)
		}
	}
}

// TestHeaderPrincipalDecodesEntity 固定「编码过的中文头能解析出中文实体」。
func TestHeaderPrincipalDecodesEntity(t *testing.T) {
	header := http.Header{}
	header.Set(HeaderKey, "cat-full")
	header.Set(HeaderEntity, "%E8%A7%92%E8%89%B2%3A%E7%8C%AB%E7%8C%AB")
	principal, err := HeaderPrincipal(context.Background(), header)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if principal.Entity != "角色:猫猫" {
		t.Fatalf("Entity = %q，期望 角色:猫猫", principal.Entity)
	}
	if principal.Peer != "cat-full" {
		t.Fatalf("Peer = %q", principal.Peer)
	}
}

// TestHeaderPrincipalKeepsAscii 固定 ASCII 头不被改动。
func TestHeaderPrincipalKeepsAscii(t *testing.T) {
	header := http.Header{}
	header.Set(HeaderEntity, "maomao")
	principal, _ := HeaderPrincipal(context.Background(), header)
	if principal.Entity != "maomao" {
		t.Fatalf("Entity = %q，ASCII 值不该被改", principal.Entity)
	}
}
