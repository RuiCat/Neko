// writeValue_test.go 固定写入记录的体积上限与两条语义约束。
package engine

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// TestCapKeepsSmallValuesUntouched 小值必须原样保留——限幅只在必要时动手。
func TestCapKeepsSmallValuesUntouched(t *testing.T) {
	cases := []any{42, "正常", 3.14, true, nil, []any{1, 2}, map[string]any{"a": 1}}
	for _, value := range cases {
		// 切片/map 不能直接用 != 比（会 panic），统一走 equalValues。
		if got := capWriteValue(value); !equalValues(got, value) {
			t.Fatalf("%#v 不该被改写，得到 %#v", value, got)
		}
	}
}

// TestCapTruncatesHugeList 是这次修复的主因：190 KB 的食物列表要变成计数预览。
func TestCapTruncatesHugeList(t *testing.T) {
	items := make([]any, 200)
	for i := range items {
		items[i] = map[string]any{
			"水分": 0.07019933149499061, "温度": 370, "物质": "食物",
			"能量": 0.15794849586372897, "量": 0.10529899724248591,
		}
	}
	raw, _ := json.Marshal(items)
	if len(raw) < 10000 {
		t.Fatalf("前提：这个列表应当很大，实际 %d 字节", len(raw))
	}

	got := capWriteValue(items)
	marker, ok := got.(map[string]any)
	if !ok {
		t.Fatalf("大列表应换成标记 map，得到 %T", got)
	}
	if marker["__truncated__"] != true {
		t.Fatalf("标记应可识别: %#v", marker)
	}
	if marker["items"] != 200 {
		t.Fatalf("应保留原始项数，得到 %#v", marker["items"])
	}
	if marker["bytes"] != len(raw) {
		t.Fatalf("应保留原始字节数，得到 %#v", marker["bytes"])
	}
	preview, _ := marker["preview"].([]any)
	if len(preview) != 2 {
		t.Fatalf("预览应取头两项，得到 %d", len(preview))
	}
	// 限幅后的体积必须真的小下来。
	capped, _ := json.Marshal(got)
	if len(capped) > 4096 {
		t.Fatalf("限幅后仍有 %d 字节", len(capped))
	}
}

// TestCapKeepsStringType 是最关键的一条约束：
// publishTick 对「推送消息」路径做 change.To.(string) 断言，
// 换成 map 会让推送静默失效。
func TestCapKeepsStringType(t *testing.T) {
	huge := strings.Repeat("这是一条很长的推送消息。", 2000)
	got := capWriteValue(huge)
	text, ok := got.(string)
	if !ok {
		t.Fatalf("大字符串必须仍是 string，得到 %T", got)
	}
	if len(text) > MAX_WRITE_VALUE_BYTES {
		t.Fatalf("截断后仍超过上限: %d 字节", len(text))
	}
	if !strings.Contains(text, "已截断") {
		t.Fatalf("应标注已截断: %q", text[len(text)-40:])
	}
}

// TestCapTruncatesHugeMap 大字典同样要压成计数。
func TestCapTruncatesHugeMap(t *testing.T) {
	big := map[string]any{}
	// 键必须各不相同，否则 map 会覆盖掉，实际大小上不去。
	for i := 0; i < 500; i++ {
		big[fmt.Sprintf("%s-%04d", strings.Repeat("k", 20), i)] = strings.Repeat("v", 100)
	}
	marker, ok := capWriteValue(big).(map[string]any)
	if !ok || marker["__truncated__"] != true {
		t.Fatalf("大字典应换成标记: %#v", marker)
	}
	if marker["type"] != "map" {
		t.Fatalf("type 应为 map: %#v", marker)
	}
}

// TestCapOperationValueKeepsOtherFields 限幅只动 value，op/path 必须保留。
func TestCapOperationValueKeepsOtherFields(t *testing.T) {
	items := make([]any, 300)
	for i := range items {
		items[i] = strings.Repeat("x", 100)
	}
	operation := map[string]any{"op": "set", "path": "器官性状.胃.内容", "value": items}
	capped := capOperationValue(operation)
	if capped["op"] != "set" || capped["path"] != "器官性状.胃.内容" {
		t.Fatalf("op/path 被改动了: %#v", capped)
	}
	if _, isMarker := capped["value"].(map[string]any); !isMarker {
		t.Fatalf("value 应为标记: %#v", capped["value"])
	}
	// 原 map 不能被就地改写（调用方可能还要用完整值）。
	if _, stillList := operation["value"].([]any); !stillList {
		t.Fatal("不该就地修改传入的 operation")
	}
}
