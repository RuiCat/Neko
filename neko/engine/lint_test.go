// lint_test.go 固定「规则静态检查」的抽取能力。
package engine

import (
	"sort"
	"strings"
	"testing"
)

// TestPathsInExpression 覆盖脚本里真实出现的几种形态。
func TestPathsInExpression(t *testing.T) {
	cases := []struct {
		expr string
		want []string
	}{
		{"$.行为.主动 in {被摸, 摸头}", []string{"行为.主动"}},
		{"{e}.代谢.流逝分钟 > 0", []string{"代谢.流逝分钟"}},
		{"$.自主.状态 = \"无解\" ∧ $.自主.冷却 <= 0", []string{"自主.状态", "自主.冷却"}},
		{"关系取({e}.关系.对象, 目标, 1) < 0", []string{"关系.对象"}},
		{"$1.交互.动作 = \"吃\"", []string{"交互.动作"}},
	}
	for _, tc := range cases {
		got := PathsInExpression(tc.expr)
		sort.Strings(got)
		sort.Strings(tc.want)
		if len(got) != len(tc.want) {
			t.Errorf("%s\n  得到 %v\n  期望 %v", tc.expr, got, tc.want)
			continue
		}
		for index := range got {
			if got[index] != tc.want[index] {
				t.Errorf("%s\n  得到 %v\n  期望 %v", tc.expr, got, tc.want)
				break
			}
		}
	}
}

// TestFuncsInExpression 要能挑出真正的函数调用，且不把路径当函数。
func TestFuncsInExpression(t *testing.T) {
	cases := []struct {
		expr string
		want []string
	}{
		{"自主该吃饭() == true ∧ 可吃的东西() != \"\"", []string{"自主该吃饭", "可吃的东西"}},
		{"关系累计({e}.关系.对象, 目标, 5, 3)", []string{"关系累计"}},
		{"$.代谢.流逝分钟 > 0", nil},
		{"str({e}.基础.名字)", []string{"str"}},
		{"$.行为.主动 in {被摸}", nil},
	}
	for _, tc := range cases {
		got := FuncsInExpression(tc.expr)
		sort.Strings(got)
		want := append([]string{}, tc.want...)
		sort.Strings(want)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s\n  得到 %v\n  期望 %v", tc.expr, got, want)
		}
	}
}

// TestLintRulesReportsMissingFunc 是这次功能的核心：
// 引用了不存在的函数必须被报出来。
func TestLintRulesReportsMissingFunc(t *testing.T) {
	when := "不存在的函数() == true"
	rules := []Rule{{
		ID: "badRule", Enabled: true, Match: "角色基础[*]",
		When:     &when,
		Branches: []Branch{{Then: []Op{{Op: "set", Path: "行为.主动", Value: ""}}}},
	}}
	linter := stubLinter{"已知函数": true}
	got := LintRules(rules, linter, func(path string) bool { return true })
	if len(got) != 1 {
		t.Fatalf("应报 1 条，实际 %d 条: %+v", len(got), got)
	}
	if len(got[0].MissingFuncs) != 1 || got[0].MissingFuncs[0] != "不存在的函数" {
		t.Fatalf("应报缺函数「不存在的函数」，实际 %v", got[0].MissingFuncs)
	}
}

// TestLintRulesReportsMissingPath 字段路径写错也要报。
func TestLintRulesReportsMissingPath(t *testing.T) {
	when := "$.没有这个域.字段 > 0"
	rules := []Rule{{
		ID: "badPath", Enabled: true,
		When:     &when,
		Branches: []Branch{{Then: []Op{{Op: "set", Path: "也不存在.字段", Value: 1}}}},
	}}
	got := LintRules(rules, stubLinter{}, func(path string) bool {
		return strings.HasPrefix(path, "行为.")
	})
	if len(got) != 1 {
		t.Fatalf("应报 1 条，实际 %+v", got)
	}
	joined := strings.Join(got[0].MissingPaths, ",")
	for _, want := range []string{"没有这个域.字段", "也不存在.字段"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("应报缺路径 %q，实际 %v", want, got[0].MissingPaths)
		}
	}
}

// TestLintRulesReportsParseError 条件压根编译不过时也要报。
func TestLintRulesReportsParseError(t *testing.T) {
	when := "$.a > ( "
	rules := []Rule{{ID: "broken", Enabled: true, When: &when}}
	got := LintRules(rules, stubLinter{}, func(string) bool { return true })
	if len(got) != 1 || got[0].ParseError == "" {
		t.Fatalf("应报解析错误，实际 %+v", got)
	}
}

// TestLintRulesIgnoresCleanRules 干净的规则不该出现在结果里。
func TestLintRulesIgnoresCleanRules(t *testing.T) {
	when := "$.行为.主动 = \"吃饭\""
	rules := []Rule{{
		ID: "fine", Enabled: true,
		When:     &when,
		Branches: []Branch{{Then: []Op{{Op: "set", Path: "行为.主动", Value: ""}}}},
	}}
	if got := LintRules(rules, stubLinter{}, func(string) bool { return true }); len(got) != 0 {
		t.Fatalf("干净规则不该被报，实际 %+v", got)
	}
}

type stubLinter map[string]bool

func (s stubLinter) HasFunc(name string) bool { return s[name] }

// TestChineseNameBoundary 固定一个字符区间边界：
// 「一」是 U+4E00，写成 `> 0x4E00` 会把它排除，于是
// `生活清洁下一步()` 被截成 `步`——让 205 条规则被误报。
func TestChineseNameBoundary(t *testing.T) {
	got := FuncsInExpression("生活清洁下一步()")
	if len(got) != 1 || got[0] != "生活清洁下一步" {
		t.Fatalf("应解析出完整函数名，实际 %v（「一」被排除在汉字区间外？）", got)
	}
	// 路径里也有「一」的情况。
	paths := PathsInExpression("$.统一.值 > 0")
	if len(paths) != 1 || paths[0] != "统一.值" {
		t.Fatalf("应解析出完整路径，实际 %v", paths)
	}
}
