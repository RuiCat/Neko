// handshakeAuth_test.go 守「WS 端点必须有凭据」。
//
// 缺陷形态（实测）：装配层调用的是 `pusher.Handler("")`——静态 token 是空串，
// 而 `SetKeys` 从来没被调用过。于是 `handshake()` 里两个分支都不成立：
//
//	p.keys == nil              → 不进凭据库分支
//	staticToken == ""          → 静态 token 分支的条件也是空
//	                             （旧代码是 `if staticToken != "" && given != staticToken`）
//
// 结果是**任何请求都能握手成功**：无凭据、错凭据、梦梦的凭据订猫猫的分区，
// 全部返回 101 Switching Protocols。
//
// 一个端口两种协议，HTTP 那边早就在按凭据库鉴权，WS 只做了一半。
package push

import (
	"net/http/httptest"
	"testing"
)

// TestHandshakeRejectsWhenNoCredentialsConfigured 验证「什么都没配」等于拒绝。
//
// 这是修复的核心：以前「未配置」被当成「不校验」，把默认值当成了授权。
func TestHandshakeRejectsWhenNoCredentialsConfigured(t *testing.T) {
	p := &Pusher{} // keys 为 nil，也没有静态 token
	req := httptest.NewRequest("GET", "/ws", nil)

	handshake := p.handshake("", req)
	if handshake.Authorize == nil {
		t.Fatal("Authorize 不该为 nil")
	}
	if _, err := handshake.Authorize(req); err == nil {
		t.Error("既无凭据库也无静态 token 时必须拒绝连接，实际放行了")
	}
}

// TestHandshakeStaticTokenRequiresMatch 验证静态 token 模式下必须匹配。
func TestHandshakeStaticTokenRequiresMatch(t *testing.T) {
	p := &Pusher{}
	const token = "secret-token"

	cases := []struct {
		name    string
		given   string
		wantErr bool
	}{
		{"无凭据", "", true},
		{"错凭据", "wrong", true},
		{"对凭据", token, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/ws", nil)
			if tc.given != "" {
				req.Header.Set("X-Auth-Token", tc.given)
			}
			handshake := p.handshake(token, req)
			_, err := handshake.Authorize(req)
			if tc.wantErr && err == nil {
				t.Errorf("%s：应当拒绝，实际放行", tc.name)
			}
			if !tc.wantErr && err != nil {
				t.Errorf("%s：应当放行，实际拒绝：%v", tc.name, err)
			}
		})
	}
}

// TestHandshakeNeverTrustsQueryPartition 验证分区不能由客户端指定。
//
// 静态 token 模式下 query 里的 partition 是「想订谁」（monitor 面板用它
// 选看哪个角色），但凭据库模式下它会被 partitionFromKey 拿 own 比对。
// 这里守的是：**没有凭据时，query 里的分区名不能换来订阅权**。
func TestHandshakeNeverTrustsQueryPartition(t *testing.T) {
	p := &Pusher{}
	req := httptest.NewRequest("GET", "/ws?partition=角色:猫猫", nil)

	handshake := p.handshake("", req)
	if _, err := handshake.Authorize(req); err == nil {
		t.Error("无凭据时 query 里的 partition 不该换来订阅权")
	}
}
