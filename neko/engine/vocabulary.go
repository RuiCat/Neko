package engine

// 动作词表提取。
//
// 为什么需要它：`bfUnknown`（8990）是行为链的兜底规则，任何没被前面规则
// 认领的 `行为.主动` 都会被它清掉，只留一句「不知道怎么做「X」」。实测踩了
// 四次（「被抱着泡完澡」「被亲」「被顺毛」「被叫醒」），每次都是先看到行动
// 结果变了才知道——调用方**没有别的办法知道词表里有什么**。
//
// 这里不维护任何第二份词表：直接从已加载的规则里反解出来。规则即真相，
// 脚本改了词表，工具的输出跟着变，不需要同步两处。

import (
	"regexp"
	"sort"
	"strings"
)

// ActionPath 是行为动作字段的路径（不含实体前缀）。
const ActionPath = "行为.主动"

// reInSet 匹配 `行为.主动 in {甲, 乙, 丙}`。
//
// 集合里的词允许带引号（规则里手写时两种都见过），所以捕获后统一去引号。
var reInSet = regexp.MustCompile(`行为\.主动\s+in\s+\{([^}]*)\}`)

// reEqual 匹配 `行为.主动 = "甲"` 与 `行为.主动 == "甲"`。
var reEqual = regexp.MustCompile(`行为\.主动\s*==?\s*"([^"]*)"`)

// reNotEqualEmpty 匹配 `行为.主动 != ""`——兜底规则的形状。
var reNotEqualEmpty = regexp.MustCompile(`行为\.主动\s*!=\s*""`)

// ActionWord 是一个被认领的动作词。
type ActionWord struct {
	// Word 是词本身。
	Word string `json:"word"`
	// Rules 是认领它的规则 id（一条词可能被多条规则命中，取优先级最高的那条结算）。
	Rules []string `json:"rules"`
	// Result 是结算后写进 行动.结果 的文案（能取到的话）。
	//
	// 调用方最关心的是这个：写「洗澡」会发生什么？答案就是「干净了」。
	Result string `json:"result,omitempty"`
}

// ActionVocabulary 是从规则里反解出的动作词表。
type ActionVocabulary struct {
	// Words 是按词排序的条目。
	Words []ActionWord `json:"words"`
	// Fallback 是兜底规则 id（通常是 bfUnknown）；空表示没有兜底规则，
	// 那种情况下未登记的动作会永远卡在 行为.主动 上（历史上出过这个 bug）。
	Fallback string `json:"fallback,omitempty"`
	// FallbackNote 是兜底规则的行为说明。
	FallbackNote string `json:"fallbackNote,omitempty"`
}

// Vocabulary 扫描规则，提取所有认领 行为.主动 的词。
//
// 只看 enabled 的规则：禁用的规则不参与结算，它的词写进去照样会被 bfUnknown
// 清掉，列出来只会误导。
//
// 写不成 Machine 的方法：Machine 是接口，接口上不能挂实现（实测
// `invalid receiver type`）。所以这里收 []Rule 而不是收 machine。
func BuildVocabulary(rules []Rule) ActionVocabulary {
	type entry struct {
		rules  []string
		result string
		prio   int
	}
	seen := map[string]*entry{}
	var out ActionVocabulary

	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		// when 与每个 branch 的 if 都要扫：条件写在哪一层都合法。
		conditions := make([]string, 0, len(rule.Branches)+1)
		if rule.When != nil {
			conditions = append(conditions, *rule.When)
		}
		for _, branch := range rule.Branches {
			if branch.If != nil && *branch.If != "" {
				conditions = append(conditions, *branch.If)
			}
		}

		words := make([]string, 0, 4)
		fallback := false
		for _, cond := range conditions {
			words = append(words, actionWordsIn(cond)...)
			if reNotEqualEmpty.MatchString(cond) {
				fallback = true
			}
		}

		if fallback && out.Fallback == "" {
			out.Fallback = rule.ID
			out.FallbackNote = ruleNote(rule)
		}
		if len(words) == 0 {
			continue
		}

		result := actionResult(rule)
		for _, word := range words {
			slot, ok := seen[word]
			if !ok {
				slot = &entry{prio: rule.Priority}
				seen[word] = slot
			}
			slot.rules = append(slot.rules, rule.ID)
			// 多条规则命中同一个词时，优先级大的先结算，它的结果才是最终值。
			if result != "" && (slot.result == "" || rule.Priority >= slot.prio) {
				slot.result = result
				slot.prio = rule.Priority
			}
		}
	}

	out.Words = make([]ActionWord, 0, len(seen))
	for word, slot := range seen {
		sort.Strings(slot.rules)
		out.Words = append(out.Words, ActionWord{
			Word: word, Rules: slot.rules, Result: slot.result,
		})
	}
	sort.Slice(out.Words, func(i, j int) bool { return out.Words[i].Word < out.Words[j].Word })
	return out
}

// actionWordsIn 从一个条件串里取出 行为.主动 认领的全部字面量。
func actionWordsIn(cond string) []string {
	var words []string
	for _, match := range reInSet.FindAllStringSubmatch(cond, -1) {
		for _, piece := range strings.Split(match[1], ",") {
			word := strings.Trim(strings.TrimSpace(piece), `"'`)
			if word != "" {
				words = append(words, word)
			}
		}
	}
	for _, match := range reEqual.FindAllStringSubmatch(cond, -1) {
		if word := strings.TrimSpace(match[1]); word != "" {
			words = append(words, word)
		}
	}
	return words
}

// actionResult 取规则结算后写的 行动.结果 文案。
//
// 静态字符串直接给；写成函数调用的（如 `未知动作说明()`）不展开——那需要
// 求值上下文，在工具里硬算会把展示层和数据层搅在一起。
func actionResult(rule Rule) string {
	for _, branch := range rule.Branches {
		for _, op := range branch.Then {
			if op.Path != "{e}.行动.结果" && op.Path != "行动.结果" {
				continue
			}
			if text, ok := op.Value.(string); ok && !strings.HasSuffix(text, "()") {
				return text
			}
		}
	}
	return ""
}

// ruleNote 取规则的说明（judge/desc）。
func ruleNote(rule Rule) string {
	note := strings.TrimSpace(rule.Desc)
	if note == "" {
		return rule.ID
	}
	return note
}
