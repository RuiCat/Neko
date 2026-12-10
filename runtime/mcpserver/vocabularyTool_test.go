package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/RuiCat/Neko/neko/engine"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// seedBehaviorRules 往测试状态机里塞一组最小行为规则。
//
// newTestServer 只建了空状态机（不引导脚本目录），规则为空时词表工具
// 什么也返回不了。这里注入的几条刻意覆盖两种条件写法与一条兜底规则，
// 正好是工具需要正解的形态。
func seedBehaviorRules(t *testing.T, server *Server) {
	t.Helper()
	when := func(s string) *string { return &s }
	mk := func(id string, priority int, cond, result string) engine.Rule {
		branch := engine.Branch{Then: []engine.Op{}}
		if result != "" {
			branch.Then = append(branch.Then, engine.Op{
				Op: "set", Path: "{e}.行动.结果", Value: result,
			})
		}
		return engine.Rule{
			ID: id, Priority: priority, When: when(cond),
			Enabled: true, Branches: []engine.Branch{branch},
		}
	}
	server.machine.AddRules([]engine.Rule{
		mk("bfWash", 8950, `{e}.行为.主动 in {洗澡, 洗漱, 泡澡}`, "干净了"),
		mk("bfSleep", 8920, `{e}.行为.主动 = "睡觉"`, "睡着了"),
		mk("bfEat", 8900, `{e}.行为.主动 in {吃饭, 吃晚饭}`, "吃饱了"),
		mk("bfUnknown", 8990, `{e}.行为.主动 != ""`, "未知动作说明()"),
	})
}

// TestVocabularyToolRegistered verifies behavior_vocabulary shows up with the
// documented arguments — 没有它，调用方只能靠读四个脚本文件猜词表。
func TestVocabularyToolRegistered(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	seedBehaviorRules(t, server)
	session, cancel := connect(t, server)
	defer cancel()
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()

	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	found := false
	for i := range tools.Tools {
		if tools.Tools[i].Name == "behavior_vocabulary" {
			found = true
		}
	}
	if !found {
		t.Fatal("behavior_vocabulary 没有注册")
	}
}

// TestVocabularyToolReturnsWords 验证真实引擎里的词表能反解出来。
//
// 断言用实时规则里确实存在的几个词（洗澡来自 bfWash，睡觉来自 bfSleep）：
// 这条用例的价值不在「有词」，而在「bfWash/bfSleep 的 in{}/="..." 两种写法
// 都能被解析」——历史上词写错被 bfUnknown 静默清掉过四次。
func TestVocabularyToolReturnsWords(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	seedBehaviorRules(t, server)
	session, cancel := connect(t, server)
	defer cancel()
	ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "behavior_vocabulary",
		Arguments: map[string]any{"explain": true},
	})
	if err != nil {
		t.Fatalf("call behavior_vocabulary: %v", err)
	}
	text := result.Content[0].(*mcp.TextContent).Text

	var payload struct {
		Field string `json:"field"`
		Count int    `json:"count"`
		Words []struct {
			Word   string   `json:"word"`
			Rules  []string `json:"rules"`
			Result string   `json:"result"`
		} `json:"words"`
		Fallback string `json:"fallback"`
	}
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("输出不是 JSON: %v\n%s", err, text)
	}
	if payload.Field != "行为.主动" {
		t.Fatalf("field 应为 行为.主动，实际 %q", payload.Field)
	}
	if payload.Count == 0 {
		t.Fatal("词表是空的：规则里的动作词没被解析出来")
	}
	if payload.Fallback != "bfUnknown" {
		t.Fatalf("兜底规则应为 bfUnknown，实际 %q", payload.Fallback)
	}

	byWord := map[string]string{}
	for _, word := range payload.Words {
		byWord[word.Word] = word.Result
	}
	// in {...} 形式
	if result, ok := byWord["洗澡"]; !ok {
		t.Fatal("词表里没有「洗澡」（bfWash 的 in 集合没被解析）")
	} else if result != "干净了" {
		t.Fatalf("「洗澡」的结果文案应为「干净了」，实际 %q", result)
	}
	// = "..." 形式
	if _, ok := byWord["睡觉"]; !ok {
		t.Fatal("词表里没有「睡觉」（bfSleep 的 = 形式没被解析）")
	}
}

// TestVocabularyToolQuery 验证 query 过滤，也验证查不到时给出提示而不是空表。
func TestVocabularyToolQuery(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	seedBehaviorRules(t, server)
	session, cancel := connect(t, server)
	defer cancel()
	ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "behavior_vocabulary",
		Arguments: map[string]any{"query": "洗"},
	})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	text := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "洗澡") {
		t.Fatalf("query=洗 应命中「洗澡」: %s", text)
	}
	if strings.Contains(text, "吃饭") {
		t.Fatalf("query=洗 不该命中「吃饭」: %s", text)
	}

	result, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "behavior_vocabulary",
		Arguments: map[string]any{"query": "绝不可能存在的动作"},
	})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	text = result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "没有匹配") {
		t.Fatalf("查不到时应给出提示: %s", text)
	}
}

// TestVocabularyToolRejectsOtherPath 别的字段没有兜底清理规则，反解没有意义。
func TestVocabularyToolRejectsOtherPath(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	seedBehaviorRules(t, server)
	session, cancel := connect(t, server)
	defer cancel()
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "behavior_vocabulary",
		Arguments: map[string]any{"path": "行为.类型"},
	})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	text := result.Content[0].(*mcp.TextContent).Text
	if !strings.HasPrefix(text, "❌") {
		t.Fatalf("非 行为.主动 应明确拒绝，实际: %s", text)
	}
}
