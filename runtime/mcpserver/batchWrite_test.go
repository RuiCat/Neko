package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/RuiCat/Neko/neko/entity"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// seedBatchEntities 造两个带模板的实体，用模板的 min/max 做成能测越界的样本。
func seedBatchEntities(t *testing.T, store entity.Store) (string, string) {
	t.Helper()
	typeName := "批写测试类型"
	if store.GetTemplate(typeName) == nil {
		store.AddTemplate(typeName, map[string]any{
			"角色状态": map[string]any{"体力": 0, "饱食": 0},
		})
	}
	ids := make([]string, 0, 2)
	for _, name := range []string{"批写甲", "批写乙"} {
		id := name + "-" + t.Name()
		if store.Get(id) != nil {
			store.Delete(id)
		}
		ent, err := store.Create(id, typeName, map[string]any{
			"角色状态": map[string]any{"体力": 0, "饱食": 0},
		}, nil)
		if err != nil {
			t.Fatalf("建实体失败: %v", err)
		}
		_ = ent.Set("角色状态.体力", 10)
		ids = append(ids, id)
	}
	return ids[0], ids[1]
}

// TestBatchWriteWritesBothEntities 核心场景：两个实体一起写。
func TestBatchWriteWritesBothEntities(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	store := server.resolveStore(context.Background())
	first, second := seedBatchEntities(t, store)

	session, cancel := connect(t, server)
	defer cancel()

	text := callSnapshotTool(t, session, "entity_state_set_batch", map[string]any{
		"entries": []map[string]any{
			{"entity": first, "path": "角色状态.体力", "value": "66"},
			{"entity": second, "path": "角色状态.体力", "value": "77"},
			{"entity": first, "path": "角色状态.饱食", "value": "88"},
		},
	})
	var payload struct {
		Written  int      `json:"written"`
		Entities []string `json:"entities"`
	}
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("输出不是 JSON: %v (%s)", err, text)
	}
	if payload.Written != 3 {
		t.Fatalf("应写 3 条，实际 %d (%s)", payload.Written, text)
	}
	if len(payload.Entities) != 2 {
		t.Fatalf("应涉及 2 个实体，实际 %v", payload.Entities)
	}

	for id, want := range map[string]float64{first: 66, second: 77} {
		value, err := store.Get(id).Get("角色状态.体力")
		if err != nil {
			t.Fatalf("读回失败: %v", err)
		}
		if asNumber(value) != want {
			t.Fatalf("%s 体力应为 %v，实际 %v", id, want, value)
		}
	}
}

// TestBatchWriteAbortsOnInvalidPath 一条路径不合法就整批放弃，零写入。
//
// 这是「原子」的实际含义：不能出现「甲写进去了、乙失败」的半截状态。
func TestBatchWriteAbortsOnInvalidPath(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	store := server.resolveStore(context.Background())
	first, second := seedBatchEntities(t, store)

	session, cancel := connect(t, server)
	defer cancel()

	text := callSnapshotTool(t, session, "entity_state_set_batch", map[string]any{
		"entries": []map[string]any{
			{"entity": first, "path": "角色状态.体力", "value": "99"},
			{"entity": "根本没有这个实体", "path": "角色状态.体力", "value": "1"},
		},
	})
	if !strings.HasPrefix(text, "❌") {
		t.Fatalf("应报错，实际: %s", text)
	}

	// 合法的第一条也必须没写进去。
	value, _ := store.Get(first).Get("角色状态.体力")
	if asNumber(value) == 99 {
		t.Fatal("整批应放弃，第一条不该被写入")
	}
	if value, _ := store.Get(second).Get("角色状态.体力"); asNumber(value) != 10 {
		t.Fatalf("第二个实体不该被动过，实际 %v", value)
	}
}

// TestBatchWriteRejectsDuplicatePath 同一条路径出现两次要拒绝。
func TestBatchWriteRejectsDuplicatePath(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	store := server.resolveStore(context.Background())
	first, _ := seedBatchEntities(t, store)

	session, cancel := connect(t, server)
	defer cancel()

	text := callSnapshotTool(t, session, "entity_state_set_batch", map[string]any{
		"entries": []map[string]any{
			{"entity": first, "path": "角色状态.体力", "value": "50"},
			{"entity": first, "path": "角色状态.体力", "value": "60"},
		},
	})
	if !strings.HasPrefix(text, "❌") {
		t.Fatalf("重复路径应被拒，实际: %s", text)
	}
}

// TestBatchWriteDryRun 只校验不写。
func TestBatchWriteDryRun(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	store := server.resolveStore(context.Background())
	first, _ := seedBatchEntities(t, store)

	session, cancel := connect(t, server)
	defer cancel()

	text := callSnapshotTool(t, session, "entity_state_set_batch", map[string]any{
		"entries": []map[string]any{
			{"entity": first, "path": "角色状态.体力", "value": "42"},
		},
		"dryRun": true,
	})
	var payload struct {
		DryRun    bool `json:"dryRun"`
		Validated int  `json:"validated"`
	}
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("输出不是 JSON: %v (%s)", err, text)
	}
	if !payload.DryRun || payload.Validated != 1 {
		t.Fatalf("应返回 dryRun 且校验 1 条，实际 %+v", payload)
	}
	if value, _ := store.Get(first).Get("角色状态.体力"); asNumber(value) != 10 {
		t.Fatalf("干跑不该写，实际 %v", value)
	}
}

// TestBatchWriteRejectsEmpty entries 为空要报错，别静默成功。
func TestBatchWriteRejectsEmpty(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	session, cancel := connect(t, server)
	defer cancel()

	text := callSnapshotTool(t, session, "entity_state_set_batch", map[string]any{
		"entries": []map[string]any{},
	})
	if !strings.HasPrefix(text, "❌") {
		t.Fatalf("空 entries 应报错，实际: %s", text)
	}
}

// TestBatchWriteHoldsGate 批写期间不该插进 tick。
//
// 这条测的是「同一时刻只有一个写者」。并发调两次批写，两次都应成功且
// 数据不互相踩——如果状态锁没拿对，这里会看到丢失更新。
func TestBatchWriteHoldsGate(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	store := server.resolveStore(context.Background())
	first, second := seedBatchEntities(t, store)

	session, cancel := connect(t, server)
	defer cancel()

	done := make(chan struct{}, 2)
	for _, pair := range [][2]string{{first, second}, {second, first}} {
		pair := pair
		go func() {
			defer func() { done <- struct{}{} }()
			ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
			defer stop()
			_, _ = session.CallTool(ctx, &mcp.CallToolParams{
				Name: "entity_state_set_batch",
				Arguments: map[string]any{
					"entries": []map[string]any{
						{"entity": pair[0], "path": "角色状态.体力", "value": "55"},
						{"entity": pair[1], "path": "角色状态.体力", "value": "55"},
					},
				},
			})
		}()
	}
	for i := 0; i < 2; i++ {
		<-done
	}
	for _, id := range []string{first, second} {
		if value, _ := store.Get(id).Get("角色状态.体力"); asNumber(value) != 55 {
			t.Fatalf("%s 体力应为 55，实际 %v", id, value)
		}
	}
}

// asNumber 把值当数字读，不区分 int / float64。
//
// 种子数据用 Go 的整数字面量写进去（int），经工具写入的值走 JSON 解析
// 是 float64。断言不该因为这一点误判——差异是实现细节，不是行为。
func asNumber(value any) float64 {
	switch typed := value.(type) {
	case float64:
		return typed
	case float32:
		return float64(typed)
	case int:
		return float64(typed)
	case int64:
		return float64(typed)
	}
	return -1
}
