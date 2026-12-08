// lint.go 静态检查一条规则引用到的字段与函数，在没有真实实体的前提下。
//
// 为什么需要它：这个项目里最难查的一类 bug 是「规则条件成立却不触发」——
// 函数名拼错、字段路径写错、模板里没有那个域，全都表现为「什么都不发生」，
// 日志一片干净。实测排查过三轮：
//
//	关系规则被自己的清理规则挡住（段位）
//	auEat 多了一个永远为假的子条件
//	函数体解析失败被静默吞掉
//
// 那些都是运行时才发现。这里的目标是**启动时就把可判定的错报出来**。
//
// 做法：用一个「记录型 resolver」跑一遍条件与动作值。
// 它不返回真实值（返回零值让条件继续往下走），只把问到的路径和函数
// 记下来。跑完之后对着模板表检查这些名字存不存在。
//
// 比正则扫文本可靠：`{e}.关系.对象` 与 `关系累计(...)` 这种混合表达式
// 用正则拆容易错，而 resolver 拿到的是引擎自己解析出来的**规范形式**。
package engine

import (
	"sort"
	"strings"
)

// RuleLint 是一条规则的静态检查结果。
type RuleLint struct {
	RuleID string
	// MissingPaths 是条件/动作里问到、但模板里没有的字段路径。
	MissingPaths []string
	// MissingFuncs 是调用到、但函数表里没有的函数名。
	MissingFuncs []string
	// ParseError 是条件表达式本身编译不过时的原因。
	ParseError string
}

// Empty 报告这条规则没有发现问题。
func (l RuleLint) Empty() bool {
	return len(l.MissingPaths) == 0 && len(l.MissingFuncs) == 0 && l.ParseError == ""
}

// ConditionLinter 提供「这个名字存在吗」的答案。
//
// 引擎不认识函数表（那是 registry / function 包的事），所以用接口问。
type ConditionLinter interface {
	// HasFunc 报告函数名是否已注册。
	HasFunc(name string) bool
}

// LintRules 静态检查一批规则，返回所有非空结果。
//
// resolve 把路径映射到「这个实体上有没有这个字段」——由调用方提供，
// 因为不同规则的 Match 不同（角色基础 / 场景 / 素材）。
func LintRules(rules []Rule, linter ConditionLinter, hasPath func(path string) bool) []RuleLint {
	out := make([]RuleLint, 0, len(rules))
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		result := RuleLint{RuleID: rule.ID}
		seen := map[string]bool{}
		for _, path := range collectRulePaths(rule) {
			if seen[path] {
				continue
			}
			seen[path] = true
			if !hasPath(path) {
				result.MissingPaths = append(result.MissingPaths, path)
			}
		}
		if linter != nil {
			for _, name := range collectRuleFuncs(rule) {
				if !linter.HasFunc(name) {
					result.MissingFuncs = append(result.MissingFuncs, name)
				}
			}
		}
		if when := rule.When; when != nil && strings.TrimSpace(*when) != "" {
			if _, err := CompileCondition(*when); err != nil {
				result.ParseError = err.Error()
			}
		}
		sort.Strings(result.MissingPaths)
		sort.Strings(result.MissingFuncs)
		if !result.Empty() {
			out = append(out, result)
		}
	}
	return out
}

// collectRulePaths 从一条规则里抽出所有字段路径。
//
// 只看条件（when / branch.if）与动作目标的路径部分，不看动作的值——
// 值可能是任意文本（含路径形态的字面量），扫它会产生大量假阳性。
func collectRulePaths(rule Rule) []string {
	var paths []string
	if when := rule.When; when != nil {
		paths = append(paths, PathsInExpression(*when)...)
	}
	for _, branch := range rule.Branches {
		if branch.If != nil {
			paths = append(paths, PathsInExpression(*branch.If)...)
		}
		for _, op := range branch.Then {
			if path := strings.TrimSpace(op.Path); path != "" {
				paths = append(paths, normalizePath(path))
			}
		}
	}
	return paths
}

// collectRuleFuncs 从条件和动作值里抽出所有函数调用名。
func collectRuleFuncs(rule Rule) []string {
	var names []string
	if when := rule.When; when != nil {
		names = append(names, FuncsInExpression(*when)...)
	}
	for _, branch := range rule.Branches {
		if branch.If != nil {
			names = append(names, FuncsInExpression(*branch.If)...)
		}
		for _, op := range branch.Then {
			if raw, ok := op.Value.(string); ok {
				names = append(names, FuncsInExpression(raw)...)
			}
		}
	}
	return names
}

// PathsInExpression 抽出一个表达式里出现的字段路径。
//
// 词法扫描而不是正则：表达式是 `$.关系.对象 != "" ∧ 关系累计({e}.关系.对象, ...)`
// 这种混合形态，正则很难把「路径」和「函数实参里的路径」分开。
// 这里按字符走一遍，遇到 `{e}.` / `$.` / `$N.` 就吃掉后面的标识符链。
func PathsInExpression(expr string) []string {
	runes := []rune(expr)
	out := make([]string, 0, 8)
	seen := map[string]bool{}
	for index := 0; index < len(runes); index++ {
		prefix, width := pathPrefixAt(runes, index)
		if width == 0 {
			continue
		}
		index += width - 1
		path := prefix + readDottedChain(runes, index+1)
		if path == "" || strings.HasSuffix(path, ".") {
			continue
		}
		if !seen[path] {
			seen[path] = true
			out = append(out, normalizePath(path))
		}
	}
	return out
}

// pathPrefixAt 报告这里是不是一个路径前缀（`{e}.` / `$.` / `$1.`）。
// 返回前缀文本与它消耗的字符数；不是前缀时 width 为 0。
func pathPrefixAt(runes []rune, index int) (string, int) {
	rest := string(runes[index:])
	switch {
	case strings.HasPrefix(rest, "{e}."):
		return "{e}.", 4
	case strings.HasPrefix(rest, "$."):
		return "$.", 2
	case strings.HasPrefix(rest, "$"):
		// $1. / $2. 这种多主体引用
		width := 1
		for width < len(rest) && rest[width] >= '0' && rest[width] <= '9' {
			width++
		}
		if width > 1 && width < len(rest) && rest[width] == '.' {
			return rest[:width+1], width + 1
		}
	}
	return "", 0
}

// readDottedChain 从 index 开始读「标识符.标识符.标识符」。
func readDottedChain(runes []rune, index int) string {
	var builder strings.Builder
	for index < len(runes) {
		ch := runes[index]
		if !isPathRune(ch) {
			break
		}
		builder.WriteRune(ch)
		index++
	}
	return builder.String()
}

// isPathRune 判断字符能否出现在路径里（中文、字母、数字、下划线、点）。
func isPathRune(ch rune) bool {
	switch {
	case ch == '.' || ch == '_':
		return true
	case ch >= '0' && ch <= '9':
		return true
	case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z':
		return true
	case ch >= 0x4E00 && ch <= 0x9FFF:
		// 常用汉字区（**两端都包含**）。脚本里的字段名基本都是中文。
		//
		// 写成 `> 0x4E00` 会把「一」（U+4E00）排除在外，
		// 于是 `生活清洁下一步()` 被截成 `步`——下一个字符正好是「一」。
		// 实测这一处让 205 条规则被误报「引用了未注册的函数 step」。
		return true
	}
	return false
}

// normalizePath 把 `{e}.` / `$.` / `$1.` 前缀去掉，只留下实例内的路径。
//
// 检查的粒度是「这个实体上有这个字段吗」，前缀只说明「谁」，不影响判断。
func normalizePath(path string) string {
	path = strings.TrimSpace(path)
	for _, prefix := range []string{"{e}.", "$."} {
		if strings.HasPrefix(path, prefix) {
			return strings.TrimPrefix(path, prefix)
		}
	}
	if strings.HasPrefix(path, "$") {
		if index := strings.Index(path, "."); index >= 0 {
			return path[index+1:]
		}
	}
	return path
}

// FuncsInExpression 抽出一个表达式里出现的函数调用名。
//
// 判据是「标识符紧跟左括号」，且这个标识符不在关键字表里。
// 内置函数（str / len / int …）也算函数——调用方要能回答它们，
// 否则每次检查都会报一堆假阳性。
func FuncsInExpression(expr string) []string {
	runes := []rune(expr)
	out := make([]string, 0, 4)
	seen := map[string]bool{}
	index := 0
	for index < len(runes) {
		ch := runes[index]
		if !isNameStart(ch) {
			index++
			continue
		}
		start := index
		for index < len(runes) && (isPathRune(runes[index]) && runes[index] != '.') {
			index++
		}
		name := string(runes[start:index])
		// 跳过空白找左括号
		probe := index
		for probe < len(runes) && (runes[probe] == ' ' || runes[probe] == '\t') {
			probe++
		}
		if probe < len(runes) && runes[probe] == '(' && !keywordNames[name] && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// isNameStart 判断能否作为标识符开头。
func isNameStart(ch rune) bool {
	switch {
	case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z':
		return true
	case ch >= 0x4E00 && ch <= 0x9FFF:
		return true
	}
	return false
}

// keywordNames 是表达式里的关键字，不是函数。
var keywordNames = map[string]bool{
	"and": true, "or": true, "not": true, "in": true,
	"true": true, "false": true, "null": true,
}

// NormalizePathPublic 是 normalizePath 的公开版本（给外部包用）。
func NormalizePathPublic(path string) string { return normalizePath(path) }
