// tickSummary.go 把 TickResult 压成「给调用方看的摘要」。
//
// 为什么需要：一次 tick 的完整结果实测 948 KB —— 其中 68% 是 `writes`
// （745 条，每条带 from/to 的完整嵌套值，单条 `器官性状.肠道.内容` 就有
// 190 KB），另有 30% 是 transitions 里 operation 的完整新值。
//
// 而调用方（模型）真正需要知道的只有三件事：
//
//	发生了没有       status / errors / conflicts
//	哪些规则动过谁   transitions 的 entity + rule + 路径
//	一共写了多少处   writes 的计数
//
// 具体值它随时可以用 entity_state_get 查——而且查到的才是**结算后**的真值，
// 摘要里的中间值反而可能误导。所以摘要里不带值。
package mcpserver

import (
	"sort"

	"github.com/RuiCat/Neko/neko/engine"
)

// MAX_TICK_TRANSITIONS 是摘要里最多列出的转换条数。
//
// 正常 tick 在 40 条量级；超过说明这一 tick 触发了大量规则，列全也没有
// 阅读价值——调用方看计数与规则分布更有用。
const MAX_TICK_TRANSITIONS = 60

// MAX_TICK_WRITE_PATHS 限制摘要里列出的写入路径数。
const MAX_TICK_WRITE_PATHS = 40

// tickSummary 是一份 tick 的响应视图。
type tickSummary struct {
	TickID         string                  `json:"tick_id"`
	Status         string                  `json:"status"`
	Hint           string                  `json:"hint,omitempty"`
	RulesEvaluated int                     `json:"rules_evaluated"`
	Transitions    []engine.LeanTransition `json:"transitions"`
	Conflicts      []engine.Conflict       `json:"conflicts"`
	Errors         []string                `json:"errors"`
	// Writes 只给计数与涉及路径的去重列表：完整值留在引擎里供观察流使用，
	// 没必要回给调用方再占一遍上下文。
	WriteCount int      `json:"write_count"`
	WritePaths []string `json:"write_paths,omitempty"`
	// Truncated 说明 transitions 是否被截断。
	Truncated bool   `json:"transitions_truncated,omitempty"`
	Note      string `json:"note,omitempty"`
}

// summarizeTick 把完整结果压成摘要。
//
// 转换的投影复用 engine 的 Lean：state 日志与工具响应都只要
// 「谁 / 哪条规则 / 哪些路径」，一份实现就够，避免两处将来漂移。
func summarizeTick(result engine.TickResult) tickSummary {
	lean := result.Lean("")
	summary := tickSummary{
		TickID:         lean.TickID,
		Status:         lean.Status,
		Hint:           lean.Hint,
		RulesEvaluated: lean.RulesEvaluated,
		Conflicts:      nonNilSlice(result.Conflicts),
		Errors:         nonNilSlice(result.Errors),
		WriteCount:     lean.WriteCount,
	}

	total := len(lean.Transitions)
	limit := total
	if limit > MAX_TICK_TRANSITIONS {
		limit = MAX_TICK_TRANSITIONS
		summary.Truncated = true
	}
	summary.Transitions = append([]engine.LeanTransition{}, lean.Transitions[:limit]...)
	if summary.Truncated {
		summary.Note = "transitions 只列了前若干条；要完整明细看 state 日志或分批 tick"
	}

	// 写入路径去重：748 条 writes 里实际涉及的路径往往只有几十条。
	if len(result.Writes) > 0 {
		seen := map[string]bool{}
		paths := make([]string, 0, len(result.Writes))
		for _, write := range result.Writes {
			if write.Path == "" || seen[write.Path] {
				continue
			}
			seen[write.Path] = true
			paths = append(paths, write.Path)
		}
		sort.Strings(paths)
		if len(paths) > MAX_TICK_WRITE_PATHS {
			paths = paths[:MAX_TICK_WRITE_PATHS]
		}
		summary.WritePaths = paths
	}
	return summary
}
