// leanRecord.go 给 state 日志用的精简投影。
//
// state 日志是**纯写入、无读取方**的调试产物：仓库里没有任何代码解析它，
// 它的用途是人事后 grep「什么时候谁触发了哪条规则」。
//
// 但它原本写的是完整 TickResult —— 一次 tick 实测 16 KB 到 948 KB 不等，
// 一天 1440 次就是几十 MB，而且里面的值（食物列表、浮点全精度）对
// 「谁动了哪个字段」这个问题毫无帮助。具体值随时可以查实体，而且是结算后的真值。
//
// 所以日志写这条精简记录：谁、哪条规则、动了哪些路径、状态怎么变。
package engine

// LeanTransition 是一条转换的精简形态。
type LeanTransition struct {
	EntityID    string   `json:"entity_id"`
	RuleID      string   `json:"rule_id"`
	Paths       []string `json:"paths,omitempty"`
	StateChange string   `json:"state_change,omitempty"`
}

// LeanTickRecord 是 state 日志的一行。
type LeanTickRecord struct {
	TickID         string           `json:"tick_id"`
	Status         string           `json:"status"`
	Scope          string           `json:"scope"`
	RulesEvaluated int              `json:"rules_evaluated,omitempty"`
	Transitions    []LeanTransition `json:"transitions"`
	Conflicts      []Conflict       `json:"conflicts"`
	Errors         []string         `json:"errors,omitempty"`
	Hint           string           `json:"hint,omitempty"`
	// WriteCount 只给计数：完整写入列表对排查「谁动了什么」没有增量信息，
	// 真正要看的是哪条规则碰了哪个路径（在 transitions 里）。
	WriteCount int `json:"write_count,omitempty"`
}

// Lean 把一次 tick 投影成日志记录。
//
// 与 tick 的工具响应（mcpserver.summarizeTick）语义一致：都只给
// 「谁 / 哪条规则 / 哪些路径」，不给具体值。两处独立实现是有意的——
// 日志和对外响应是不同关注点，将来各自的取舍可能不同。
func (r TickResult) Lean(scope string) LeanTickRecord {
	record := LeanTickRecord{
		TickID:         r.TickID,
		Status:         r.Status,
		Scope:          scope,
		RulesEvaluated: r.RulesEvaluated,
		Conflicts:      r.Conflicts,
		Errors:         r.Errors,
		Hint:           r.ReplyHint,
		WriteCount:     len(r.Writes),
	}
	if record.Transitions == nil {
		record.Transitions = []LeanTransition{}
	}
	for _, transition := range r.Transitions {
		lean := LeanTransition{EntityID: transition.EntityID, RuleID: transition.RuleID}
		seen := make(map[string]bool, len(transition.Operations))
		for _, operation := range transition.Operations {
			path, _ := operation["path"].(string)
			if path == "" || seen[path] {
				continue
			}
			seen[path] = true
			lean.Paths = append(lean.Paths, path)
		}
		if from, to := stateLabel(transition.FromState), stateLabel(transition.ToState); from != "" && to != "" && from != to {
			lean.StateChange = from + "→" + to
		}
		record.Transitions = append(record.Transitions, lean)
	}
	return record
}

// stateLabel 从 状态 组快照里取一个可读标签。
func stateLabel(snapshot map[string]any) string {
	if len(snapshot) == 0 {
		return ""
	}
	if value, ok := snapshot["身体"].(string); ok {
		return value
	}
	for _, value := range snapshot {
		if text, ok := value.(string); ok && text != "" {
			return text
		}
	}
	return ""
}
