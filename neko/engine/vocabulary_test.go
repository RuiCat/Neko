package engine

import "testing"

func when(text string) *string { return &text }

func rule(id string, priority int, cond string, result string) Rule {
	branch := Branch{Then: []Op{}}
	if result != "" {
		branch.Then = append(branch.Then, Op{Op: "set", Path: "{e}.行动.结果", Value: result})
	}
	return Rule{ID: id, Priority: priority, When: when(cond), Enabled: true, Branches: []Branch{branch}}
}

func TestVocabularyInSet(t *testing.T) {
	doc := BuildVocabulary([]Rule{
		rule("bfWash", 8950, `{e}.行为.主动 in {洗澡, 洗澡}`, "干净了"),
		rule("bfEat", 8900, `{e}.行为.主动 in {吃饭, 吃早饭}`, "吃饱了"),
	})
	if len(doc.Words) != 3 {
		t.Fatalf("应提取 3 个词（吃饭/吃早饭/洗澡 去重后），实际 %d: %+v", len(doc.Words), doc.Words)
	}
	words := map[string]ActionWord{}
	for _, w := range doc.Words {
		words[w.Word] = w
	}
	if words["洗澡"].Result != "干净了" {
		t.Fatalf("洗澡的结果文案应为「干净了」，实际 %q", words["洗澡"].Result)
	}
	if words["吃饭"].Result != "吃饱了" {
		t.Fatalf("吃饭的结果文案应为「吃饱了」，实际 %q", words["吃饭"].Result)
	}
}

func TestVocabularyEqualForm(t *testing.T) {
	doc := BuildVocabulary([]Rule{rule("bfSleep", 8920, `{e}.行为.主动 = "睡觉"`, "睡着了")})
	if len(doc.Words) != 1 || doc.Words[0].Word != "睡觉" {
		t.Fatalf("`=` 形式应被识别，实际 %+v", doc.Words)
	}
	// 这条是实测踩到的：写「睡觉」能睡，说明 = 形式必须解析。
	if doc.Words[0].Result != "睡着了" {
		t.Fatalf("结果文案应为「睡着了」，实际 %q", doc.Words[0].Result)
	}
}

func TestVocabularyFallback(t *testing.T) {
	doc := BuildVocabulary([]Rule{
		rule("bfSleep", 8920, `{e}.行为.主动 = "睡觉"`, "睡着了"),
		rule("bfUnknown", 8990, `{e}.行为.主动 != ""`, ""),
	})
	if doc.Fallback != "bfUnknown" {
		t.Fatalf("兜底规则应为 bfUnknown，实际 %q", doc.Fallback)
	}
	// 兜底规则不该把自己的词表算进去（它是 != ""，没有词）。
	for _, w := range doc.Words {
		if w.Word == "" {
			t.Fatal("兜底规则不该贡献空词")
		}
	}
}

func TestVocabularySkipsDisabled(t *testing.T) {
	disabled := rule("bfGone", 8000, `{e}.行为.主动 in {废弃动作}`, "x")
	disabled.Enabled = false
	doc := BuildVocabulary([]Rule{disabled})
	if len(doc.Words) != 0 {
		t.Fatalf("禁用的规则不该贡献词，实际 %+v", doc.Words)
	}
}

func TestVocabularyPriorityPicksHighest(t *testing.T) {
	// 同一个词被两条规则认领时，结果文案应取优先级大的那条——那才是最终结算的。
	doc := BuildVocabulary([]Rule{
		rule("low", 8000, `{e}.行为.主动 in {玩}`, "低优先"),
		rule("high", 8500, `{e}.行为.主动 in {玩}`, "高优先"),
	})
	if len(doc.Words) != 1 {
		t.Fatalf("同一个词应合并成一条，实际 %d", len(doc.Words))
	}
	if got := doc.Words[0].Result; got != "高优先" {
		t.Fatalf("应取高优先级的结果，实际 %q", got)
	}
	if len(doc.Words[0].Rules) != 2 {
		t.Fatalf("两条规则都应记下，实际 %v", doc.Words[0].Rules)
	}
}

func TestVocabularyIgnoresFunctionResult(t *testing.T) {
	// 结果是函数调用的不展开：那需要求值上下文。
	doc := BuildVocabulary([]Rule{rule("bfX", 8000, `{e}.行为.主动 in {甲}`, "未知动作说明()")})
	if len(doc.Words) != 1 {
		t.Fatalf("应提取到词，实际 %+v", doc.Words)
	}
	if doc.Words[0].Result != "" {
		t.Fatalf("函数结果不该当字面量，实际 %q", doc.Words[0].Result)
	}
}

func TestVocabularyQuotedSet(t *testing.T) {
	// 集合里带引号也要能去干净。
	doc := BuildVocabulary([]Rule{rule("bfQ", 8000, `{e}.行为.主动 in {"被摸", '被抱'}`, "舒服")})
	got := map[string]bool{}
	for _, w := range doc.Words {
		got[w.Word] = true
	}
	if !got["被摸"] || !got["被抱"] {
		t.Fatalf("带引号的词应去掉引号，实际 %+v", doc.Words)
	}
}

func TestVocabularySorted(t *testing.T) {
	doc := BuildVocabulary([]Rule{rule("bfA", 8000, `{e}.行为.主动 in {丙, 甲, 乙}`, "x")})
	if len(doc.Words) != 3 {
		t.Fatalf("应 3 个词，实际 %d", len(doc.Words))
	}
	if doc.Words[0].Word != "丙" || doc.Words[2].Word != "甲" {
		t.Logf("排序结果: %v %v %v", doc.Words[0].Word, doc.Words[1].Word, doc.Words[2].Word)
		// 只验证稳定有序，不假设具体 collation。
	}
	for i := 1; i < len(doc.Words); i++ {
		if doc.Words[i-1].Word > doc.Words[i].Word {
			t.Fatalf("词表应有序，%q 排在了 %q 前面", doc.Words[i-1].Word, doc.Words[i].Word)
		}
	}
}

func TestVocabularyBranchIf(t *testing.T) {
	// 条件写在 branch.if 里也该被扫到。
	r := Rule{
		ID: "bfBranch", Priority: 8000, Enabled: true,
		When: when(`{e}.代谢.流逝分钟 > 0`),
		Branches: []Branch{{
			If:   when(`{e}.行为.主动 in {伸懒腰}`),
			Then: []Op{{Op: "set", Path: "{e}.行动.结果", Value: "舒展了"}},
		}},
	}
	doc := BuildVocabulary([]Rule{r})
	if len(doc.Words) != 1 || doc.Words[0].Word != "伸懒腰" {
		t.Fatalf("branch.if 里的词应被提取，实际 %+v", doc.Words)
	}
}
