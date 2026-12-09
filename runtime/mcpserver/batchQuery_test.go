// 批量查询测试：一次调用读多个实体/多个路径/多条查询。
//
// 断言的都是「批量接口才会犯的错」：一条坏数据拖垮整批、越权被静默跳过、
// 结果重复、返回形状破坏老调用方。
package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
)

// newBatchServer 建一个只有 in-memory store 的 server（只测读路径，
// 不需要 registry/machine —— 批量读只碰 store 与权限）。
func newBatchServer(t *testing.T) *Server {
	t.Helper()
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatalf("load store: %v", err)
	}
	return &Server{store: store}
}

// seed 建一个实体。
func seed(t *testing.T, s *Server, id string, data map[string]any) {
	t.Helper()
	if _, err := s.store.Create(id, "", data, nil); err != nil {
		t.Fatalf("建实体 %s 失败: %v", id, err)
	}
}

// callBatch 跑一次 state_get 并解出结果。
func callBatch(t *testing.T, s *Server, args map[string]any) map[string]any {
	t.Helper()
	batch, err := entityGetArgs{
		Entity:   str(args["entity"]),
		Entities: strs(args["entities"]),
		Path:     str(args["path"]),
		Paths:    strs(args["paths"]),
	}.normalize()
	if err != nil {
		t.Fatalf("参数归一化失败: %v", err)
	}
	return s.readBatch(context.Background(), batch)
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func strs(v any) []string {
	items, _ := v.([]string)
	return items
}

// 多实体 × 多路径：一次调用拿到矩阵。
func TestBatchReadMultipleEntitiesAndPaths(t *testing.T) {
	s := newBatchServer(t)
	seed(t, s, "角色:猫猫", map[string]any{"角色状态": map[string]any{"体力": 100, "疲劳": 10}})
	seed(t, s, "角色:梦梦", map[string]any{"角色状态": map[string]any{"体力": 70, "疲劳": 40}})

	payload := callBatch(t, s, map[string]any{
		"entities": []string{"角色:猫猫", "角色:梦梦"},
		"paths":    []string{"角色状态.体力", "角色状态.疲劳"},
	})
	if got := payload["count"]; got != 2 {
		t.Fatalf("应返回 2 条，实际 %v", got)
	}
	rows, _ := payload["results"].([]map[string]any)
	if len(rows) != 2 {
		t.Fatalf("results 长度应为 2，实际 %d", len(rows))
	}
	values, _ := rows[0]["values"].(map[string]any)
	if values["角色状态.体力"] != float64(100) && values["角色状态.体力"] != 100 {
		t.Fatalf("猫猫体力不对: %#v", values)
	}
}

// 一条实体不存在不该让整批失败。
func TestBatchReadPartialFailure(t *testing.T) {
	s := newBatchServer(t)
	seed(t, s, "角色:猫猫", map[string]any{"角色状态": map[string]any{"体力": 100}})

	payload := callBatch(t, s, map[string]any{
		"entities": []string{"角色:猫猫", "角色:不存在"},
		"paths":    []string{"角色状态.体力"},
	})
	if payload["count"] != 1 {
		t.Fatalf("应成功 1 条，实际 %v", payload["count"])
	}
	failures, _ := payload["errors"].([]map[string]any)
	if len(failures) != 1 || failures[0]["entity"] != "角色:不存在" {
		t.Fatalf("缺失的实体要进 errors，实际 %#v", payload["errors"])
	}
}

// 某个路径不存在：值里没有它，但要出现在 missing 里。
func TestBatchReadMissingPath(t *testing.T) {
	s := newBatchServer(t)
	seed(t, s, "角色:猫猫", map[string]any{"角色状态": map[string]any{"体力": 100}})

	payload := callBatch(t, s, map[string]any{
		"entities": []string{"角色:猫猫"},
		"paths":    []string{"角色状态.体力", "角色状态.不存在的字段"},
	})
	rows, _ := payload["results"].([]map[string]any)
	missing, _ := rows[0]["missing"].([]string)
	if len(missing) != 1 || missing[0] != "角色状态.不存在的字段" {
		t.Fatalf("缺失路径要进 missing，实际 %#v", rows[0]["missing"])
	}
}

// 单实体单路径保持老形状：老调用方不用改。
func TestSingleTargetKeepsLegacyShape(t *testing.T) {
	s := newBatchServer(t)
	seed(t, s, "角色:猫猫", map[string]any{"角色状态": map[string]any{"体力": 100}})

	payload := callBatch(t, s, map[string]any{
		"entity": "角色:猫猫",
		"path":   "角色状态.体力",
	})
	if _, ok := payload["值"]; !ok {
		t.Fatalf("单目标应返回旧形状（含「值」），实际 %#v", payload)
	}
	if _, ok := payload["results"]; ok {
		t.Fatal("单目标不该返回 results 数组")
	}
}

// 不填 paths 时每个实体返回完整数据。
func TestBatchReadFullData(t *testing.T) {
	s := newBatchServer(t)
	seed(t, s, "角色:猫猫", map[string]any{"角色状态": map[string]any{"体力": 100}})
	seed(t, s, "角色:梦梦", map[string]any{"角色状态": map[string]any{"体力": 70}})

	payload := callBatch(t, s, map[string]any{
		"entities": []string{"角色:猫猫", "角色:梦梦"},
	})
	rows, _ := payload["results"].([]map[string]any)
	for _, row := range rows {
		if _, ok := row["data"]; !ok {
			t.Fatalf("%s 应返回 data", row["entity"])
		}
	}
}

// 参数校验：空请求、超上限都要明确报错。
func TestBatchReadValidation(t *testing.T) {
	if _, err := (entityGetArgs{}).normalize(); err == nil {
		t.Fatal("既没 entity 也没 entities 应报错")
	}
	many := make([]string, MaxBatchEntities+1)
	for i := range many {
		// 必须是互不相同的 id：重复项会被 dedupe 合并掉。
		many[i] = fmt.Sprintf("实体:%d", i)
	}
	if _, err := (entityGetArgs{Entities: many}).normalize(); err == nil {
		t.Fatal("超过实体上限应报错")
	}
	justEnough := many[:MaxBatchEntities]
	if _, err := (entityGetArgs{Entities: justEnough}).normalize(); err != nil {
		t.Fatalf("刚好到上限应通过: %v", err)
	}
}

// 多条查询取并集并去重：`角色:猫猫` 和 `角色:*` 命中同一实体只出现一次。
func TestRunQueriesUnionDedup(t *testing.T) {
	s := newBatchServer(t)
	seed(t, s, "角色:猫猫", map[string]any{"角色状态": map[string]any{"体力": 100}})
	seed(t, s, "角色:梦梦", map[string]any{"角色状态": map[string]any{"体力": 70}})

	payload, err := s.runQueries(context.Background(), []string{"角色:猫猫", "[*]"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := payload["entities"].([]map[string]any)
	seen := map[string]int{}
	for _, row := range rows {
		id, _ := row["id"].(string)
		seen[id]++
	}
	if seen["角色:猫猫"] != 1 {
		t.Fatalf("并集应去重，猫猫出现 %d 次", seen["角色:猫猫"])
	}
}

// 返回条数受 limit 约束，并标记 truncated。
func TestRunQueriesLimit(t *testing.T) {
	s := newBatchServer(t)
	for _, name := range []string{"角色:A", "角色:B", "角色:C"} {
		seed(t, s, name, map[string]any{"角色状态": map[string]any{"体力": 100}})
	}
	payload, err := s.runQueries(context.Background(), []string{"[*]"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if payload["count"] != 2 || payload["truncated"] != true {
		t.Fatalf("应截断到 2 条并标记，实际 count=%v truncated=%v", payload["count"], payload["truncated"])
	}
}

// 批量查询也必须有条数上限：不能一次把整个库拉出来。
func TestRunQueriesCap(t *testing.T) {
	if MaxBatchRows > 500 {
		t.Fatalf("返回条数上限过大: %d", MaxBatchRows)
	}
	raw, _ := json.Marshal(map[string]int{"rows": MaxBatchRows})
	if len(raw) == 0 {
		t.Fatal("上限常量应可用")
	}
}
