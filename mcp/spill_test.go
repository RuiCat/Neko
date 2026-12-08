// spill_test.go 固定「大响应不整包返回」这条约定。
package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestJSONSpillsOversizedResponse 是最核心的一条：超过上限的响应必须
// 落盘并回路径，而不是把上百 KB 塞进调用方的上下文。
func TestJSONSpillsOversizedResponse(t *testing.T) {
	var spilled []byte
	previous := spillHook
	SetSpillHook(func(payload []byte) (string, error) {
		spilled = payload
		return "dumps/big.json", nil
	})
	t.Cleanup(func() { SetSpillHook(previous) })

	// 造一份明显超限的载荷。
	rows := make([]string, 0, 20000)
	for i := 0; i < 20000; i++ {
		rows = append(rows, strings.Repeat("x", 8))
	}
	result, _, _ := JSON(map[string]any{"rows": rows})

	got := textOf(t, result)
	if len(got) > MAX_RESULT_BYTES {
		t.Fatalf("返回体 %d 字节，仍超过上限 %d", len(got), MAX_RESULT_BYTES)
	}
	var notice SpillNotice
	if err := json.Unmarshal([]byte(got), &notice); err != nil {
		t.Fatalf("落盘提示不是合法 JSON: %v（%s）", err, got[:80])
	}
	if !notice.Truncated {
		t.Fatal("应标记 truncated")
	}
	if notice.File != "dumps/big.json" {
		t.Fatalf("file = %q，应把落盘路径回给调用方", notice.File)
	}
	if len(spilled) == 0 {
		t.Fatal("原始数据应当落盘，而不是丢弃")
	}
	if !strings.Contains(notice.Hint, "dump_search") {
		t.Fatalf("提示要指出下一步用什么工具: %q", notice.Hint)
	}
}

// TestJSONKeepsSmallResponseIntact 确认正常大小的响应不受影响。
func TestJSONKeepsSmallResponseIntact(t *testing.T) {
	previous := spillHook
	SetSpillHook(func(payload []byte) (string, error) {
		t.Fatal("小响应不该落盘")
		return "", nil
	})
	t.Cleanup(func() { SetSpillHook(previous) })

	result, _, _ := JSON(map[string]any{"ok": true})
	got := textOf(t, result)
	if !strings.Contains(got, `"ok":true`) {
		t.Fatalf("小响应应原样返回，实际 %q", got)
	}
}
