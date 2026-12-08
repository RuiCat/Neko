// lintRules.go 在脚本重放之后静态检查每条规则引用到的字段与函数。
//
// 这是对一类「最难查的 bug」的兜底：规则注册了、tick 正常跑、日志干净，
// 只是条件永远不成立。实测踩过三次：
//
//	· 关系规则被自己的清理规则挡住（段位，静态检查查不出）
//	· auEat 多了一个永远为假的子条件（静态检查查不出）
//	· 函数体解析失败被静默吞掉（**查得出**：函数名不存在）
//	· 字段路径写错/拼错（**查得出**：模板里没有那个域）
//
// 查得出的部分在这里；查不出的（语义矛盾、段位顺序）仍要靠人。
// 但把「查得出」的那部分从「跑几天才发现」提前到「启动时就知道」，
// 已经是最大的一笔收益了。
package registry

import (
	"fmt"
	"sort"
	"strings"

	"github.com/RuiCat/Neko/neko/diagnostics"
	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
)

// FuncExistence 回答「这个函数名注册了吗」。
type FuncExistence interface {
	Has(name string) bool
}

// LintAllRules 检查注册表里的全部规则，把问题写进诊断。
//
// 两类检查：
//
//	· 引用完整性（函数/字段存不存在）—— engine.LintRules 自动扫
//	· 顺序契约（谁必须先跑）—— ORDER_CONTRACTS 声明式清单
//
// 只报告不阻断：脚本本身是合法的（编译过了），只是引用了不存在的东西。
// 打断启动会让一个小笔误变成整台服务起不来，代价太大。
func (r *Registry) LintAllRules(funcs FuncExistence) int {
	if r.diagnostics == nil {
		return 0
	}
	rules := r.allRules()
	if len(rules) == 0 {
		return 0
	}
	linter := engineLinter{funcs: funcs}
	reported := 0
	for _, result := range engine.LintRules(rules, linter, r.pathExists) {
		reported += r.reportLint(result)
	}
	// 顺序契约：声明式的「A 必须早于 B」。自动分析误报太多（见
	// orderContracts.go 的注释），所以靠这份手工清单。
	reported += r.reportOrderViolations()
	return reported
}

// engineLinter 把 FuncExistence 适配成 engine.ConditionLinter。
type engineLinter struct{ funcs FuncExistence }

// builtinFuncs 是语言内置函数，不在注册表里但能用。
//
// 少了这张表会把 str/len/int 这些全报成「未注册」——实测第一版报了
// 205 条假阳性里的绝大部分是别的 bug（汉字边界），但这张表也漏了。
// 内置清单来自 neko/function/valueOps.go 的 switch。
var builtinFuncs = map[string]bool{
	"abs": true, "contains": true, "enumerate": true, "float": true,
	"in": true, "int": true, "len": true, "min": true, "print": true,
	"range": true, "reversed": true, "round": true, "sorted": true,
	"str": true, "sum": true, "zip": true, "随机": true,
}

func (l engineLinter) HasFunc(name string) bool {
	if builtinFuncs[name] {
		return true
	}
	if l.funcs == nil {
		return true // 没接函数表就不判，免得全量报错
	}
	return l.funcs.Has(name)
}

// reportLint 把一条检查结果转成诊断记录。
//
// Script 字段填「规则 id」而不是脚本名：规则的归属脚本要从注册表反查，
// 而这里拿到的是引擎里的规则（只带 Owner，不带脚本名）。
//
// 这个选择有个副作用要注意：`applyScript` 会 `ClearByScript(脚本名)`，
// 如果某条规则的 id 恰好和脚本名相同，它的诊断会被下一次 apply 清掉。
// 实际不会撞（规则 id 是 camelCase、脚本名是中文），但值得记一笔。
func (r *Registry) reportLint(result engine.RuleLint) int {
	count := 0
	// 用独立的 Source，不能走 addConsistency 的 "consistency"。
	//
	// 那条路径会被 RecheckAllConsistency 整批清空（它每次重查前先
	// `ClearBySource("consistency")`），而静态检查跑在那之后——
	// 症状是启动日志报了「发现 N 个问题」，diagnostics_query 却查到 0 条。
	// 实测就是这样，白排查了一轮。
	emit := func(code string, severity diagnostics.Severity, message, hint string) {
		r.diagnostics.Add(diagnostics.Record{
			Code: code, Severity: severity, Source: "rule-lint",
			Script: result.RuleID, Message: message, Hint: hint,
		})
		count++
	}
	if result.ParseError != "" {
		emit("rule.condition.parse", diagnostics.SEVERITY_ERROR,
			fmt.Sprintf("条件表达式编译失败: %s", result.ParseError),
			"检查括号配对与运算符；这个规则永远不会触发")
	}
	for _, name := range result.MissingFuncs {
		emit("rule.func.missing", diagnostics.SEVERITY_ERROR,
			fmt.Sprintf("引用了未注册的函数 '%s'", name),
			"函数体可能解析失败（多行字典字面量是常见原因），或拼错了名字")
	}
	// 缺字段最多报三条：一条规则里路径写错通常是同一个原因（域名字拼错），
	// 全报出来会把诊断刷满。
	listed := result.MissingPaths
	if len(listed) > 3 {
		listed = listed[:3]
	}
	for _, path := range listed {
		emit("rule.path.missing", diagnostics.SEVERITY_WARNING,
			fmt.Sprintf("引用了模板里没有的字段 '%s'", path),
			"检查域名字（如 自主/信箱/关系）是否已在模板里声明")
	}
	if extra := len(result.MissingPaths) - len(listed); extra > 0 {
		emit("rule.path.missing", diagnostics.SEVERITY_WARNING,
			fmt.Sprintf("另有 %d 个字段不存在（已省略）", extra), "")
	}
	return count
}

// allRules 返回引擎里当前生效的全部规则。
//
// 从 engine 取而不是从注册表条目取：Entry 只记了 rule id → 计数，
// 规则本体在引擎里（那才是真正会被求值的东西）。
func (r *Registry) allRules() []engine.Rule {
	if r.engine == nil {
		return nil
	}
	rules := r.engine.Rules()
	out := make([]engine.Rule, 0, len(rules))
	for _, rule := range rules {
		if rule.ID == "" {
			continue
		}
		out = append(out, rule)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// pathExists 判断一个字段路径在**某个**模板里存在。
//
// 用「任意模板」而不是「规则 Match 的那个模板」：匹配要解析 Match
// （可能是组合、通配、多主体），而误报比漏报更让人厌烦——
// 一个字段只要在某个内核里声明过就算存在，宁可放过也不冤枉。
func (r *Registry) pathExists(path string) bool {
	path = strings.TrimSpace(path)
	if path == "" {
		return true
	}
	for _, typeName := range r.store.ListTemplates() {
		found := false
		r.store.WithTemplate(typeName, func(template map[string]any) {
			if templateHasPath(template, path) {
				found = true
			}
		})
		if found {
			return true
		}
	}
	return false
}

// templateHasPath 报告模板里有没有这个叶子路径。
//
// 按「路径的最后一段」匹配而不是完整路径：注解的键是定义时的相对路径
// （`社交.主人互动`），而规则里可能写成 `$.社交.主人互动`，
// 归一化之后一致；但组合模板展开后层级可能不同，所以叶子匹配更稳。
func templateHasPath(template map[string]any, path string) bool {
	leaf := path
	if index := strings.LastIndex(path, "."); index >= 0 {
		leaf = path[index+1:]
	}
	if leaf == "" {
		return false
	}
	// 注解表里查（`@定义` 编译后会带 __annotations__）。
	if annotations, ok := template["__annotations__"].(map[string]any); ok {
		for key := range annotations {
			if key == path || strings.HasSuffix(key, "."+leaf) || key == leaf {
				return true
			}
		}
	}
	// 实体读的是展开后的数据，所以模板正文也要查（有些字段没有注解）。
	return templateContainsLeaf(template, leaf, 0)
}

// templateContainsLeaf 在模板结构里找这个叶子名（限制递归深度防环）。
func templateContainsLeaf(node map[string]any, leaf string, depth int) bool {
	if depth > 6 {
		return false
	}
	for key, value := range node {
		if key == leaf || strings.HasPrefix(key, leaf+"[") {
			return true
		}
		child, ok := value.(map[string]any)
		if !ok {
			continue
		}
		if templateContainsLeaf(child, leaf, depth+1) {
			return true
		}
	}
	return false
}

// 让 entity 包被引用（templateHasPath 的参数类型来自它）。
var _ = entity.Store(nil)

// LintAllRulesDetail 是 LintAllRules 的明细版本（测试与排查用）。
func (r *Registry) LintAllRulesDetail(funcs FuncExistence) []engine.RuleLint {
	return engine.LintRules(r.allRules(), engineLinter{funcs: funcs}, r.pathExists)
}
