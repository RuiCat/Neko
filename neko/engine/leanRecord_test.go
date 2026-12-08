// leanRecord_test.go 固定「日志只记谁动了什么，不记值」。
package engine

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestLeanDropsValuesKeepsPaths 是这次修复的核心契约。
//
// 日志的价值是「什么时候谁触发了哪条规则、动了哪些字段」；
// 具体值随时可以查实体，而且是结算后的真值。
func TestLeanDropsValuesKeepsPaths(t *testing.T) {
	items := make([]any, 200)
	for i := range items {
		items[i] = map[string]any{"水分": 0.07019933149499061, "能量": 0.15794849586372897}
	}
	result := TickResult{
		TickID: "t1", Status: "ok", RulesEvaluated: 42,
		Transitions: []Transition{{
			EntityID: "角色:猫猫", RuleID: "l2TraitDerive",
			FromState: map[string]any{"身体": "正常"},
			ToState:   map[string]any{"身体": "饥饿"},
			Operations: []map[string]any{
				{"op": "set", "path": "器官性状.胃.内容", "value": items},
				{"op": "set", "path": "器官性状.胃.内容量", "value": 233},
			},
		}},
		Writes: []EntityWrite{
			{EntityID: "角色:猫猫", Path: "器官性状.胃.内容", From: items, To: items},
		},
	}

	lean := result.Lean("角色基础[*]")
	if len(lean.Transitions) != 1 {
		t.Fatalf("应保留 1 条转换，得到 %d", len(lean.Transitions))
	}
	transition := lean.Transitions[0]
	if transition.EntityID != "角色:猫猫" || transition.RuleID != "l2TraitDerive" {
		t.Fatalf("实体/规则名丢失: %+v", transition)
	}
	if len(transition.Paths) != 2 {
		t.Fatalf("应保留两条路径（同路径去重前只有一条），得到 %v", transition.Paths)
	}
	if transition.StateChange != "正常→饥饿" {
		t.Fatalf("状态变化应可读，得到 %q", transition.StateChange)
	}
	if lean.WriteCount != 1 {
		t.Fatalf("写入计数丢了: %d", lean.WriteCount)
	}

	raw, err := json.Marshal(lean)
	if err != nil {
		t.Fatal(err)
	}
	// 关键断言：日志记录里不能出现那些大值。
	if strings.Contains(string(raw), "0.070199331") {
		t.Fatalf("日志不该携带具体值: %s", string(raw[:200]))
	}
	if len(raw) > 1024 {
		t.Fatalf("一条日志记录应远小于 1 KB，实际 %d 字节", len(raw))
	}
}

// TestLeanMarksNoStateChangeWhenUnchanged 状态没变时不该编出「正常→正常」。
func TestLeanMarksNoStateChangeWhenUnchanged(t *testing.T) {
	result := TickResult{
		TickID: "t2", Status: "ok",
		Transitions: []Transition{{
			EntityID: "角色:猫猫", RuleID: "bAgeMinutes",
			FromState:  map[string]any{"身体": "正常"},
			ToState:    map[string]any{"身体": "正常"},
			Operations: []map[string]any{{"op": "set", "path": "基础.年龄分钟", "value": 100}},
		}},
	}
	lean := result.Lean("")
	if got := lean.Transitions[0].StateChange; got != "" {
		t.Fatalf("状态没变就不该标注，得到 %q", got)
	}
}
