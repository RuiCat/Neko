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
	"path/filepath"
	"testing"

	"github.com/RuiCat/Neko/store/sqlite"
)

// newTestKeyStore 建一个临时凭据库（测试用，落盘在 t.TempDir）。
func newTestKeyStore(t *testing.T) *sqlite.Store {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "keys.db"))
	if err != nil {
		t.Fatalf("打开凭据库失败: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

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

// TestHandshakeMultiEntityKey 是一把凭据绑多个实体的核心断言：
// 握手返回整组分区，指定其中一个子集也可以，集合外仍然被拒。
func TestHandshakeMultiEntityKey(t *testing.T) {
	keys := newTestKeyStore(t)
	const token = "nk_multi_entity_token"
	if _, err := keys.AddAPIKey(sqlite.APIKey{
		Name: "multi", Entity: "角色:猫猫", Entities: []string{"角色:梦梦"},
		Enabled: true,
	}, token); err != nil {
		t.Fatalf("建凭据失败: %v", err)
	}

	p := &Pusher{keys: keys}

	// 不指定分区：拿到整组。
	req := httptest.NewRequest("GET", "/ws", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	got, err := p.handshake("", req).Authorize(req)
	if err != nil {
		t.Fatalf("多实体凭据应能连: %v", err)
	}
	if len(got) != 2 || got[0] != "角色:猫猫" || got[1] != "角色:梦梦" {
		t.Fatalf("应返回两个分区（主实体在前），实际 %v", got)
	}

	// 指定其中一个：只订那个。
	req = httptest.NewRequest("GET", "/ws?partition=角色:梦梦", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	got, err = p.handshake("", req).Authorize(req)
	if err != nil || len(got) != 1 || got[0] != "角色:梦梦" {
		t.Fatalf("应能只订绑定集合里的一个，实际 %v err=%v", got, err)
	}

	// 集合外：拒绝。
	req = httptest.NewRequest("GET", "/ws?partition=角色:路人", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	if _, err := p.handshake("", req).Authorize(req); err == nil {
		t.Fatal("绑定集合外的分区必须拒绝")
	}

	// 非 admin 要聚合分区：拒绝。
	req = httptest.NewRequest("GET", "/ws?partition=*", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	if _, err := p.handshake("", req).Authorize(req); err == nil {
		t.Fatal("非 admin 不该能订聚合分区")
	}
}

// TestHandshakeAdminCanAggregate 验证 admin 仍可订聚合分区。
func TestHandshakeAdminCanAggregate(t *testing.T) {
	keys := newTestKeyStore(t)
	const token = "nk_admin_token"
	if _, err := keys.AddAPIKey(sqlite.APIKey{
		Name: "admin", Entity: "角色:猫猫", Admin: true, Enabled: true,
	}, token); err != nil {
		t.Fatalf("建凭据失败: %v", err)
	}

	p := &Pusher{keys: keys}
	req := httptest.NewRequest("GET", "/ws?partition=*", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	got, err := p.handshake("", req).Authorize(req)
	if err != nil || len(got) != 1 || got[0] != "*" {
		t.Fatalf("admin 应能订聚合分区，实际 %v err=%v", got, err)
	}
}
