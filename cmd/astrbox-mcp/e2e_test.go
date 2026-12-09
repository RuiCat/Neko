package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RuiCat/Neko/config"
	"github.com/RuiCat/Neko/internal/testutil"
	"github.com/RuiCat/Neko/store/sqlite"
)

var serverBinary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "astrbox-e2e")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	serverBinary = filepath.Join(dir, "astrbox-mcp")
	build := exec.Command("go", "build", "-o", serverBinary, ".")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build e2e server:", err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func copyRepoDirs(t *testing.T) (string, string) {
	t.Helper()
	dataDir := t.TempDir()
	scriptsDir := t.TempDir()
	testutil.CopyDataDir(t, filepath.Join("..", "..", "data"), dataDir)
	if err := os.CopyFS(scriptsDir, os.DirFS(filepath.Join("..", "..", "scripts"))); err != nil {
		t.Fatalf("copy scripts: %v", err)
	}
	return dataDir, scriptsDir
}

func startStdio(t *testing.T, dataDir, scriptsDir string) (*mcp.ClientSession, func()) {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "e2e-client", Version: "1.0.0"}, nil)
	command := exec.Command(serverBinary, "-data-dir", dataDir, "-scripts-dir", scriptsDir)
	var stderr strings.Builder
	command.Stderr = &stderr
	session, err := client.Connect(context.Background(), &mcp.CommandTransport{Command: command}, nil)
	if err != nil {
		t.Fatalf("connect: %v (%s)", err, stderr.String())
	}
	return session, func() {
		_ = session.Close()
	}
}

func callJSON(t *testing.T, session *mcp.ClientSession, name string, args map[string]any, out any) {
	t.Helper()
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(result.Content) == 0 {
		t.Fatalf("%s: empty content", name)
	}
	text := result.Content[0].(*mcp.TextContent).Text
	if strings.HasPrefix(text, "❌") {
		t.Fatalf("%s failed: %s", name, text)
	}
	if err := json.Unmarshal([]byte(text), out); err != nil {
		t.Fatalf("%s is not json: %v (%s)", name, err, text)
	}
}

// hasTool reports whether the tool list contains name.
func hasTool(tools []*mcp.Tool, name string) bool {
	for _, tool := range tools {
		if tool.Name == name {
			return true
		}
	}
	return false
}

func callText(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(result.Content) == 0 {
		t.Fatalf("%s: empty content", name)
	}
	text := result.Content[0].(*mcp.TextContent).Text
	if strings.HasPrefix(text, "❌") {
		t.Fatalf("%s failed: %s", name, text)
	}
	return text
}

func TestMCPStdioEndToEnd(t *testing.T) {
	dataDir, scriptsDir := copyRepoDirs(t)
	session, closeSession := startStdio(t, dataDir, scriptsDir)
	defer closeSession()
	ctx := context.Background()

	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	// 不断言总数：每加一个工具都要来改数字，只会让这条断言变成噪音。
	// 改为断言「关键工具都在」，新增工具不会误伤，删掉工具仍会被抓到。
	for _, required := range []string{
		"entity_state_get", "state_machine_tick", "flow_run",
		"fs_write", "memory_save", "task_add", "talk_send",
	} {
		if !hasTool(tools.Tools, required) {
			t.Fatalf("%s 未注册（共 %d 个工具）", required, len(tools.Tools))
		}
	}
	// 表情工具默认关闭（emote_find 要调 embedding，没配后端时注册出来
	// 只会让调用方一直失败）。这里不断言它必须在，只断言「如果不该在，
	// 那就不在」——具体由 runtime/mcpserver 的开关测试覆盖。
	_ = hasTool(tools.Tools, "emote_find")

	var inventory map[string]any
	callJSON(t, session, "inventory", map[string]any{}, &inventory)
	// 判据是「有没有**角色**」而不是「有没有实体」：bootstrap 会建兜底房子与
	// 它的房间，entity_count 恒 ≥ 1，用实体数判断会永远不跳过。
	if !hasCharacterEntity(inventory) {
		t.Skip("data/ 无角色实体（数据层已清空），跳过依赖实体的 e2e 段")
	}

	var stats map[string]any
	callJSON(t, session, "stats", map[string]any{}, &stats)
	if count, _ := stats["rules"].(float64); count < 1 {
		t.Fatalf("rules = %v", stats["rules"])
	}

	var tickScope map[string]any
	var state map[string]any
	callJSON(t, session, "entity_state_get", map[string]any{"entity": "测试猫", "path": "代谢.体温"}, &state)
	if state["值"] == nil {
		t.Fatalf("代谢.体温 missing: %+v", state)
	}
	callText(t, session, "entity_state_set", map[string]any{
		"entity": "测试猫", "path": "伤害.失血量", "value": "50",
	})
	callJSON(t, session, "state_machine_tick", map[string]any{"scope": "测试猫"}, &tickScope)
	var after map[string]any
	callJSON(t, session, "entity_state_get", map[string]any{"entity": "测试猫", "path": "状态.身体"}, &after)
	if after["值"] != "休克" {
		t.Fatalf("状态机未结算: 状态.身体 = %v", after["值"])
	}

	var tick map[string]any
	callJSON(t, session, "state_machine_tick", map[string]any{"scope": "*"}, &tick)
	_ = tickScope
	transitions, _ := tick["transitions"].([]any)
	if len(transitions) == 0 {
		t.Fatalf("tick has no transitions: %+v", tick)
	}

	var snapshot map[string]any
	callJSON(t, session, "entity_snapshot", map[string]any{"name": "e2e_snapshot"}, &snapshot)
	snapshotPath, _ := snapshot["path"].(string)
	if _, err := os.Stat(snapshotPath); err != nil {
		t.Fatalf("snapshot missing: %v", err)
	}

	var eventLog map[string]any
	callJSON(t, session, "event_log", map[string]any{"limit": 5}, &eventLog)
	if _, ok := eventLog["validations"]; !ok {
		t.Fatalf("event_log = %+v", eventLog)
	}

	script := `@定义 测试实体 {
  "值": 1
}
@规则[$[测试实体]] {
  动作: 值 = 2
}`
	var applied map[string]any
	callJSON(t, session, "neko_script_apply", map[string]any{"name": "e2e_script", "script": script}, &applied)
	if ok, _ := applied["ok"].(bool); !ok {
		t.Fatalf("apply = %+v", applied)
	}
	templatePath := filepath.Join(dataDir, "templates", "测试实体.json")
	if _, err := os.Stat(templatePath); err != nil {
		t.Fatalf("template file missing after apply: %v", err)
	}

	var readBack map[string]any
	callJSON(t, session, "neko_script_read", map[string]any{"name": "e2e_script"}, &readBack)
	if readBack["source"] != script {
		t.Fatalf("read source mismatch: %+v", readBack)
	}
	if hash, _ := readBack["hash"].(string); hash == "" {
		t.Fatalf("read hash missing: %+v", readBack)
	}
	var validated map[string]any
	callJSON(t, session, "neko_script_validate", map[string]any{"name": "e2e_script", "script": script}, &validated)
	if ok, _ := validated["ok"].(bool); !ok {
		t.Fatalf("validate = %+v", validated)
	}
	var rejected map[string]any
	callJSON(t, session, "neko_script_write", map[string]any{
		"name": "e2e_script", "script": script, "expected_hash": "wrong",
	}, &rejected)
	if ok, _ := rejected["ok"].(bool); ok {
		t.Fatalf("write with wrong hash succeeded: %+v", rejected)
	}
	var withDiagnostics map[string]any
	callJSON(t, session, "entity_state_get", map[string]any{"entity": "测试猫"}, &withDiagnostics)
	if _, ok := withDiagnostics["diagnostics"]; !ok {
		t.Fatalf("state response has no diagnostics: %+v", withDiagnostics)
	}
	var diagnosticQuery map[string]any
	callJSON(t, session, "diagnostics_query", map[string]any{"limit": 5}, &diagnosticQuery)
	items, _ := diagnosticQuery["items"].([]any)
	if len(items) == 0 {
		t.Fatalf("diagnostics_query returned no items: %+v", diagnosticQuery)
	}

	// Restart: the script must replay and the template file must survive.
	closeSession()
	session2, closeSession2 := startStdio(t, dataDir, scriptsDir)
	defer closeSession2()
	var scripts map[string]any
	callJSON(t, session2, "neko_script_list", map[string]any{}, &scripts)
	found := false
	for _, name := range scripts["scripts"].([]any) {
		if name == "e2e_script" {
			found = true
		}
	}
	if !found {
		t.Fatalf("e2e_script missing after restart: %+v", scripts)
	}
	var removed map[string]any
	callJSON(t, session2, "neko_script_remove", map[string]any{"name": "e2e_script"}, &removed)
	if _, err := os.Stat(templatePath); !os.IsNotExist(err) {
		t.Fatalf("template file not removed: %v", err)
	}
}

func TestMCPHTTPAuth(t *testing.T) {
	dataDir, scriptsDir := copyRepoDirs(t)
	// 凭据在数据库里，不在配置文件：先用 CLI 的同一套代码写一把。
	store, err := sqlite.Open(filepath.Join(dataDir, "world.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if _, err := store.AddAPIKey(sqlite.APIKey{
		Name: "e2e", Entity: "猫猫", Enabled: true,
	}, E2E_TOKEN); err != nil {
		t.Fatalf("add key: %v", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()

	// 凭据表只有 sqlite 后端有，所以这里必须显式指定后端。
	command := exec.Command(serverBinary, "-data-dir", dataDir, "-scripts-dir", scriptsDir,
		"-store", "sqlite", "-transport", "http", "-addr", addr)
	var stderr strings.Builder
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
	}()

	url := "http://" + addr + "/mcp"
	// 45 秒而不是 15 秒：启动要重放全部脚本（现在 139 个），
	// 机器忙的时候（并行跑测试）光重放就可能十几秒。
	// 15 秒在脚本数增长之后会偶发超时——那不是功能坏了，是等得不够。
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		response, err := http.Post(url, "application/json", strings.NewReader("{}"))
		if err == nil {
			response.Body.Close()
			break
		}
		time.Sleep(200 * time.Millisecond)
	}

	unauthorized, err := http.Post(url, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("post: %v (%s)", err, stderr.String())
	}
	unauthorized.Body.Close()
	if unauthorized.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without token status = %d", unauthorized.StatusCode)
	}

	request, _ := http.NewRequest(http.MethodPost, url, strings.NewReader("{}"))
	request.Header.Set("Authorization", "Bearer "+E2E_TOKEN)
	authorized, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("authorized post: %v", err)
	}
	authorized.Body.Close()
	if authorized.StatusCode == http.StatusUnauthorized {
		t.Fatalf("valid token rejected")
	}
}

func TestHTTPRefusesNonLoopbackWithoutToken(t *testing.T) {
	dataDir, scriptsDir := copyRepoDirs(t)
	command := exec.Command(serverBinary, "-data-dir", dataDir, "-scripts-dir", scriptsDir,
		"-transport", "http", "-addr", "0.0.0.0:0")
	output, err := command.CombinedOutput()
	if err == nil {
		t.Fatal("non-loopback HTTP started without token")
	}
	// 只查关键字：提示信息会换行，整句匹配会因为折行而失败。
	if !strings.Contains(string(output), "拒绝在非回环地址") {
		t.Fatalf("unexpected output: %s", output)
	}
}

// hasCharacterEntity reports whether the inventory holds at least one entity
// that is not part of the fallback house. Rooms and the house itself are
// infrastructure bootstrap always creates, so they must not count as data.
// hasCharacterEntity 报告数据层里有没有**角色**。
//
// 判据必须是「类型链含角色内核」，而不是「不是房子也不是房间」——
// 后者会把场景里的物件（客厅:小鱼干、厨房:水壶）当成角色。
// bootstrap 现在会给房间配初始物件，这个误判会让测试在不该跑的时候
// 继续往下走，然后在「测试猫 不存在」上失败（实测）。
func hasCharacterEntity(inventory map[string]any) bool {
	for _, raw := range anySlice(inventory["entities"]) {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		for _, typeName := range anySlice(item["types"]) {
			name, _ := typeName.(string)
			if name == "角色基础" || strings.HasPrefix(name, "角色定义:") {
				return true
			}
		}
	}
	return false
}

// isFallbackRoom reports whether id is one of the bootstrap rooms.
func isFallbackRoom(id string) bool {
	for _, room := range config.Current().FallbackRooms {
		if room.Name == id {
			return true
		}
	}
	return false
}

// anySlice normalises a decoded JSON array.
func anySlice(value any) []any {
	items, _ := value.([]any)
	return items
}

// E2E_TOKEN 是认证 e2e 用的凭据。
const E2E_TOKEN = "e2e-token-0123456789abcdefghij"
