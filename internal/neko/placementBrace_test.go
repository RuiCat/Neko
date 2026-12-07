// 回归：条件里的 `{e}` 不能被当成动作块起点。
//
// findActionBrace / parseMultiIf 原先只跳过**行首**的 `{e}`，于是
//
//	$.行动.当前 = "移动" ∧ 点位可去({e}.行动.目标) == false {
//
// 会在 `(` 后面的 `{` 处切断，条件被截成 `点位可去(`，规则照常注册、条件恒坏，
// 且没有任何报错——这是最难查的一类静默失败。
package neko

import (
	"strings"
	"testing"
)

// TestEntityPlaceholderInsideParensKeepsCondition pins the rewrite.
func TestEntityPlaceholderInsideParensKeepsCondition(t *testing.T) {
	source := `@规则[$[位置内核]] {
  优先级: 7960
  id: lcValidate
  $.行动.当前 = "移动" ∧ 点位可去({e}.行动.目标) == false {
    $.行动.阶段 = "中断"
  }
}
`
	ast := Parse(source)
	if len(ast.Errors) > 0 {
		t.Fatalf("解析报错: %v", ast.Errors)
	}
	if len(ast.RuleDefs) != 1 {
		t.Fatalf("规则数 = %d, want 1", len(ast.RuleDefs))
	}
	rule := ast.RuleDefs[0]
	cond := ""
	if len(rule.Conditions) > 0 {
		cond = rule.Conditions[0]
	} else if len(rule.Branches) > 0 && rule.Branches[0].Condition != nil {
		cond = *rule.Branches[0].Condition
	}
	if !strings.Contains(cond, "点位可去({e}.行动.目标)") {
		t.Fatalf("条件被截断: %q", cond)
	}
	if len(rule.Actions) != 1 || rule.Actions[0].Target != "$.行动.阶段" && rule.Actions[0].Target != "行动.阶段" {
		t.Fatalf("动作解析异常: %+v", rule.Actions)
	}
}

// TestActionBlockStartingWithEntityRefStillParses guards the other direction:
// a `{` that really does start an action block must not be eaten by the
// placeholder skip. `{e}.x = 1` has `{` + `e` + `.`, not `{e}`.
func TestActionBlockStartingWithEntityRefStillParses(t *testing.T) {
	source := `@规则[$[测试内核]] {
  优先级: 1
  id: t
  $.甲 = 1 {
    {e}.乙 = 2
  }
}
`
	ast := Parse(source)
	if len(ast.RuleDefs) != 1 {
		t.Fatalf("规则数 = %d, want 1", len(ast.RuleDefs))
	}
	if len(ast.RuleDefs[0].Actions) == 0 {
		t.Fatal("动作块没有被解析出来")
	}
}
