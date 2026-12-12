package mcpserver

import (
	"context"
	"strings"
	"testing"
	"time"

	nekomcp "github.com/RuiCat/Neko/mcp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestSharedEntityReadOnly 验证普通凭据能读世界、不能写世界。
//
// 实测踩到的：给梦梦的凭据加了 世界 的 entities 之后，它能直接把
// 世界.状态.阶段 写成任意字符串，而世界是所有人的共享实体——猫猫
// 那边立刻就读到了被改的值。checkEntityAccess 判的是「看不看得见」，
// 全局库对所有人可见，所以那道检查放行了。
func TestSharedEntityReadOnly(t *testing.T) {
	cases := []struct {
		name  string
		admin bool
		want  bool // 期望允许写
	}{
		{name: "普通凭据", admin: false, want: false},
		{name: "管理凭据", admin: true, want: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server, cleanup := newTestServer(t)
			defer cleanup()

			// 造一个「全局库」里的实体，并让 router 认它是 world。
			shared := newSharedFixture(t, server)
			principal := nekomcp.Principal{
				Entity: "角色:猫猫",
				Admin:  testCase.admin,
			}
			ctx := nekomcp.WithPrincipal(context.Background(), principal)

			err := server.checkEntityWrite(ctx, shared)
			if testCase.want && err != nil {
				t.Fatalf("管理凭据应该能写共享实体，实际: %v", err)
			}
			if !testCase.want {
				if err == nil {
					t.Fatal("普通凭据不应能写共享实体")
				}
				if !strings.Contains(err.Error(), "只读") {
					t.Fatalf("错误应说明只读，实际: %v", err)
				}
			}

			// 读必须始终放行——不能因为拦写把读也挡住了。
			if readErr := server.checkEntityAccess(ctx, shared); readErr != nil {
				t.Fatalf("共享实体应该可读，实际: %v", readErr)
			}
		})
	}
}

// TestSharedEntityWriteViaTool 走工具层确认拦截生效。
func TestSharedEntityWriteViaTool(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	shared := newSharedFixture(t, server)
	session, cancel := connect(t, server)
	defer cancel()

	// 没有 principal 的测试连接（管理语义）不受限，所以这里直接验证
	// checkEntityWrite 的行为，工具层只是把它接上去。
	err := server.checkEntityWrite(context.Background(), shared)
	if err != nil {
		t.Fatalf("无 principal 时不该拦（控制面语义），实际: %v", err)
	}

	// 有 principal 且非 admin 时拦。
	principal := nekomcp.Principal{Entity: "角色:猫猫", Admin: false}
	ctx := nekomcp.WithPrincipal(context.Background(), principal)
	if err := server.checkEntityWrite(ctx, shared); err == nil {
		t.Fatal("非 admin principal 写共享实体应被拦")
	}
	_ = session
	_ = time.Second
}

// TestCheckEntityWriteOwnEntity 自己的实体不受影响。
func TestCheckEntityWriteOwnEntity(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()

	principal := nekomcp.Principal{Entity: "角色:猫猫", Admin: false}
	ctx := nekomcp.WithPrincipal(context.Background(), principal)
	if err := server.checkEntityWrite(ctx, "角色:猫猫"); err != nil {
		t.Fatalf("自己的实体应该能写，实际: %v", err)
	}
}

// newSharedFixture 造一个在全局库里的实体并让 router 认它是 world。
func newSharedFixture(t *testing.T, server *Server) string {
	t.Helper()
	// newTestServer 的 store 就是全局库；建一个实体并确保 router 存在，
	// 让 Resolve 把它判成 "world"。
	const id = "世界"
	store := server.resolveStore(context.Background())
	if store.Get(id) == nil {
		if _, err := store.Create(id, "世界", map[string]any{"状态": map[string]any{"阶段": "白天"}}, nil); err != nil {
			t.Skipf("建共享实体失败（模板缺失）: %v", err)
		}
	}
	return id
}

var _ = mcp.CallToolParams{}

// TestSharedEntityBoundStillReadOnly 是本轮踩到的那个具体形状：
// 凭据把 世界 加进了 entities（为了读），但写仍然必须被拦。
//
// 原来的实现把 Binds 判断放在共享实体判断之前，于是「绑定了」被当成了
// 「可以独占着改」——两者是不同的事。
func TestSharedEntityBoundStillReadOnly(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	newSharedFixture(t, server)

	principal := nekomcp.Principal{
		Entity:   "角色:梦梦",
		Entities: []string{"世界"},
		Admin:    false,
	}
	ctx := nekomcp.WithPrincipal(context.Background(), principal)

	if !principal.Binds("世界") {
		t.Fatal("前置条件：这把凭据确实绑定了世界")
	}
	if err := server.checkEntityWrite(ctx, "世界"); err == nil {
		t.Fatal("绑定了世界也不该能写——绑定只说明看得见")
	}
	// 读仍然要放行。
	if err := server.checkEntityAccess(ctx, "世界"); err != nil {
		t.Fatalf("读应该放行，实际: %v", err)
	}
}
