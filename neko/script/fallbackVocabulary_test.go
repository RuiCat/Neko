// 词表一致性：兜底请求卡片里「可选动作」必须与行为规则的 `in {…}` 词表一致。
//
// 为什么需要这条测试：模型是照着卡片里的词表回写的。卡片说了「洗澡」但规则里
// 没有这个词，模型写得再对也不会被结算，请求会一直待响应到超时——这是设计稿
// §9 点明的已知边界，靠人工维护两份词表迟早会漂移，所以在这里固化。
package registry

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// ruleVocabRe captures the value set of one `$.字段 in {a, b, c}` condition.
var ruleVocabRe = regexp.MustCompile(`\.行为\.主动\s+in\s+\{([^}]*)\}`)

// ruleSingleRe captures the single-value form `$.字段 = "x"` (bfSleep uses it).
var ruleSingleRe = regexp.MustCompile(`\.行为\.主动\s*=\s*"([^"]+)"`)

// cardVocabRe captures the action list of one `返回 "a / b / c"` line inside
// 兜底可选动作.
var cardVocabRe = regexp.MustCompile(`返回\s+"([^"]*)"`)

// ruleVocab returns every 行为.主动 value the behaviour rules accept.
func ruleVocab(t *testing.T) map[string]bool {
	t.Helper()
	vocab := map[string]bool{}
	for _, path := range []string{
		"../../scripts/rules/behavior/behaviorRules.neko",
		"../../scripts/rules/behavior/dailyRules.neko",
	} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		for _, match := range ruleVocabRe.FindAllStringSubmatch(string(raw), -1) {
			for _, item := range strings.Split(match[1], ",") {
				word := strings.TrimSpace(item)
				if word != "" {
					vocab[word] = true
				}
			}
		}
		for _, match := range ruleSingleRe.FindAllStringSubmatch(string(raw), -1) {
			if word := strings.TrimSpace(match[1]); word != "" {
				vocab[word] = true
			}
		}
	}
	if len(vocab) == 0 {
		t.Fatal("没有解析到任何 行为.主动 词表，正则可能已失效")
	}
	return vocab
}

// cardVocab returns the 行为.主动 words the request card offers. Only the
// branches that hand the model a 行为.主动 value count; the other branches
// return 行动.当前 instructions, which are prose.
func cardVocab(t *testing.T) map[string]bool {
	t.Helper()
	raw, err := os.ReadFile("../../scripts/kernel/request/requestFunctions.neko")
	if err != nil {
		t.Fatalf("read requestFunctions: %v", err)
	}
	source := string(raw)
	start := strings.Index(source, "@函数 兜底可选动作")
	if start < 0 {
		t.Fatal("找不到 兜底可选动作 函数")
	}
	body := source[start:]
	if end := strings.Index(body, "\n@函数"); end >= 0 {
		body = body[:end]
	}

	// Walk branch by branch so a 行动.当前 branch is not mistaken for a word list.
	vocab := map[string]bool{}
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.Contains(trimmed, "原因 ==") && !strings.Contains(trimmed, "返回") {
			continue
		}
		if strings.Contains(trimmed, "行动.当前") || strings.Contains(trimmed, "总分钟") {
			continue
		}
		match := cardVocabRe.FindStringSubmatch(trimmed)
		if match == nil {
			continue
		}
		for _, item := range strings.Split(match[1], "/") {
			word := strings.TrimSpace(item)
			if word != "" && word != "无" {
				vocab[word] = true
			}
		}
	}
	return vocab
}

// TestFallbackCardVocabularyMatchesRules enforces the direction that breaks the
// request loop: every word the card offers must be settled by a rule, otherwise
// the model writes a word nobody handles and the request waits until timeout.
//
// The other direction is deliberately NOT enforced. Rules may accept synonyms
// the card never advertises (洗手 / 舔毛 are valid but not worth spending card
// space on), so 卡片 ⊆ 规则 is the contract, not equality.
func TestFallbackCardVocabularyMatchesRules(t *testing.T) {
	accepted := ruleVocab(t)
	offered := cardVocab(t)

	var missing, extra []string
	for word := range offered {
		if !accepted[word] {
			missing = append(missing, word)
		}
	}
	for word := range accepted {
		if !offered[word] {
			extra = append(extra, word)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 {
		t.Fatalf("卡片提供了规则不认的词（模型写了会卡到超时）：%v", missing)
	}
	if len(extra) > 0 {
		t.Logf("规则接受但卡片不推荐（允许，同义词）：%v", extra)
	}
}
