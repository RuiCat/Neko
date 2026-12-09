// observation_get 的多实体 / 路径过滤 / 游标便利性测试。
//
// 这三条都是「只拿变更」真正好用起来的前提：
// 单实体要调 N 次、不过滤会看不到想看字段、游标要自己管 N 个。
package mcpserver

import (
	"context"
	"testing"

	nekomcp "github.com/RuiCat/Neko/mcp"
	"github.com/RuiCat/Neko/neko/observation"
)

// obsServer 建一个带观察流与策略的 server。
func obsServer(t *testing.T) *Server {
	t.Helper()
	s := newBatchServer(t)
	s.observations = observation.NewBus()
	// 策略留空即回落内置默认（ObservationPolicy 会兜住 nil），
	// 这里不需要额外设置。
	return s
}

func TestObservationScopeNormalization(t *testing.T) {
	s := obsServer(t)
	args := observationArgs{Entities: []string{"角色:猫猫", "角色:梦梦"}, Entity: "角色:猫猫"}
	scopes, err := args.scopes(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	if len(scopes) != 2 {
		t.Fatalf("应归一化成 2 个 scope（去重），实际 %v", scopes)
	}
	if scopes[0] != "entity:角色:猫猫" {
		t.Fatalf("scope 应带 entity: 前缀，实际 %q", scopes[0])
	}
}

// scope 已经带前缀时不要重复加。
func TestObservationScopeAlreadyPrefixed(t *testing.T) {
	s := obsServer(t)
	args := observationArgs{Scope: "entity:角色:猫猫"}
	scopes, err := args.scopes(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	if len(scopes) != 1 || scopes[0] != "entity:角色:猫猫" {
		t.Fatalf("带前缀的 scope 应原样保留，实际 %v", scopes)
	}
}

// 游标取值：since_by_scope 优先于 since，两种 key 写法都认。
func TestObservationSinceFor(t *testing.T) {
	args := observationArgs{
		Since: 7,
		SinceByScope: map[string]int64{
			"entity:角色:猫猫": 42,
			"角色:梦梦":        88,
		},
	}
	if got := args.sinceFor("entity:角色:猫猫"); got != 42 {
		t.Fatalf("带前缀的 key 应命中，实际 %d", got)
	}
	if got := args.sinceFor("entity:角色:梦梦"); got != 88 {
		t.Fatalf("不带前缀的 key 也应命中，实际 %d", got)
	}
	if got := args.sinceFor("entity:角色:其它"); got != 7 {
		t.Fatalf("没给的 scope 应回落到 since，实际 %d", got)
	}
}

// state 投影也要能按路径过滤。
func TestObservationStateFilter(t *testing.T) {
	entries := []observation.StateEntry{
		{Path: "角色状态.体力", Value: 100},
		{Path: "行为.强度", Value: 3},
		{Path: "角色状态.情绪", Value: "平静"},
	}
	kept := filterEntries(entries, []string{"角色状态"})
	if len(kept) != 2 {
		t.Fatalf("应保留 2 条角色状态，实际 %d", len(kept))
	}
	for _, entry := range kept {
		if entry.Path == "行为.强度" {
			t.Fatal("不该保留行为字段")
		}
	}
}

// 没有实体参数要报错，而不是默默返回空。
func TestObservationRequiresTarget(t *testing.T) {
	s := obsServer(t)
	if _, err := (observationArgs{}).scopes(context.Background(), s); err == nil {
		t.Fatal("既没 entity 也没 entities/scope 应报错")
	}
}

// 越权的实体要报错，不能返回空结果冒充「没有变化」。
func TestObservationRejectsForeignEntity(t *testing.T) {
	s := obsServer(t)
	// 装一个只绑定猫猫的 principal。
	ctx := nekomcp.WithPrincipal(context.Background(), nekomcp.Principal{Entity: "角色:猫猫"})
	s.router = nil // 没有 router 时 checkEntityAccess 只按绑定判定
	if _, err := (observationArgs{Entities: []string{"角色:猫猫", "角色:别人"}}).scopes(ctx, s); err == nil {
		t.Fatal("查别人的变化应报错")
	}
}
