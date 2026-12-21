package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RuiCat/Neko/neko/entity"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// callTool 调一次工具并返回文本内容。
func callSnapshotTool(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	if len(result.Content) == 0 {
		t.Fatalf("%s 返回空内容", name)
	}
	return result.Content[0].(*mcp.TextContent).Text
}

// TestSnapshotRoundTrip 存 → 改 → 还原，验证真的写回去了。
//
// 这条用例是整件事的核心：entity_snapshot 一直只写不读，62 个快照躺在
// 磁盘上却没人读回去过。如果 round-trip 不成立，这套工具就是摆设。
func TestSnapshotRoundTrip(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	dataDir := t.TempDir()
	server.SetDataDir(dataDir)
	session, cancel := connect(t, server)
	defer cancel()

	store := server.resolveStore(context.Background())
	// 测试环境不引导 scripts/，所以没有任何内联模板可用（模板定义在
	// scripts/kernel/*Model.neko 里）。这里直接造一个带模板的实体，
	// 让合并模式能判断哪些路径是「模板认得的」。
	ent := seedEntityWithTemplate(t, store, entityIDFor(t))
	if err := ent.Set("基础.名字", "原来"); err != nil {
		t.Fatalf("set: %v", err)
	}

	// 1) 存
	text := callSnapshotTool(t, session, "entity_snapshot", map[string]any{"name": "rt"})
	var saved map[string]any
	if err := json.Unmarshal([]byte(text), &saved); err != nil {
		t.Fatalf("snapshot 输出不是 JSON: %v (%s)", err, text)
	}
	path, _ := saved["path"].(string)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("快照文件不存在: %v", err)
	}

	// 2) 改掉
	if err := ent.Set("基础.名字", "改过了"); err != nil {
		t.Fatalf("set: %v", err)
	}

	// 3) 还原（只还这一个实体）
	text = callSnapshotTool(t, session, "snapshot_restore", map[string]any{
		"name": "rt", "entity": entityIDFor(t),
	})
	var restored map[string]any
	if err := json.Unmarshal([]byte(text), &restored); err != nil {
		t.Fatalf("restore 输出不是 JSON: %v (%s)", err, text)
	}
	if written, _ := restored["written"].(float64); written < 1 {
		t.Fatalf("应该写了至少 1 条路径，实际 %v (%s)", restored["written"], text)
	}

	// 4) 确认值回来了
	got := store.Get(entityIDFor(t))
	if got == nil {
		t.Fatal("还原后实体不见了")
	}
	value, err := got.Get("基础.名字")
	if err != nil {
		t.Fatalf("读回失败: %v", err)
	}
	if value != "原来" {
		t.Fatalf("基础.名字 应还原为「原来」，实际 %v", value)
	}
}

// TestSnapshotRestoreDryRun 只算不写。
func TestSnapshotRestoreDryRun(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	server.SetDataDir(t.TempDir())
	session, cancel := connect(t, server)
	defer cancel()

	store := server.resolveStore(context.Background())
	ent := seedEntityWithTemplate(t, store, entityIDFor(t))
	_ = ent.Set("基础.名字", "原始")
	callSnapshotTool(t, session, "entity_snapshot", map[string]any{"name": "dry"})
	_ = ent.Set("基础.名字", "改动后")

	text := callSnapshotTool(t, session, "snapshot_restore", map[string]any{
		"name": "dry", "entity": entityIDFor(t), "dryRun": true,
	})
	if !strings.Contains(text, `"dryRun":true`) && !strings.Contains(text, `"dryRun": true`) {
		t.Fatalf("应标记 dryRun: %s", text)
	}
	// 干跑不该改数据
	value, _ := store.Get(entityIDFor(t)).Get("基础.名字")
	if value != "改动后" {
		t.Fatalf("干跑不该写数据，实际值 %v", value)
	}
}

// TestSnapshotRestoreMissing 快照不存在时给明确错误，并提示去看列表。
func TestSnapshotRestoreMissing(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	server.SetDataDir(t.TempDir())
	session, cancel := connect(t, server)
	defer cancel()

	text := callSnapshotTool(t, session, "snapshot_restore", map[string]any{"name": "根本没有"})
	if !strings.HasPrefix(text, "❌") || !strings.Contains(text, "snapshot_list") {
		t.Fatalf("应报错并指向 snapshot_list，实际: %s", text)
	}
}

// TestSnapshotRestoreBadMode 只接受 merge / replace。
func TestSnapshotRestoreBadMode(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	server.SetDataDir(t.TempDir())
	session, cancel := connect(t, server)
	defer cancel()

	callSnapshotTool(t, session, "entity_snapshot", map[string]any{"name": "modes"})
	text := callSnapshotTool(t, session, "snapshot_restore", map[string]any{
		"name": "modes", "mode": "覆盖",
	})
	if !strings.HasPrefix(text, "❌") || !strings.Contains(text, "merge") {
		t.Fatalf("非法 mode 应被拒，实际: %s", text)
	}
}

// TestSnapshotList 列出快照并按新到旧排，读不出来的文件也要出现。
func TestSnapshotList(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	dataDir := t.TempDir()
	server.SetDataDir(dataDir)
	session, cancel := connect(t, server)
	defer cancel()

	callSnapshotTool(t, session, "entity_snapshot", map[string]any{"name": "第一个"})
	callSnapshotTool(t, session, "entity_snapshot", map[string]any{"name": "第二个"})
	// 放一个坏文件：列表要能显示它，而不是静默跳过。
	dir := filepath.Join(dataDir, "archives")
	if err := os.WriteFile(filepath.Join(dir, "坏掉的.json"), []byte("{半截"), 0o644); err != nil {
		t.Fatal(err)
	}

	text := callSnapshotTool(t, session, "snapshot_list", map[string]any{})
	var payload struct {
		Count     int `json:"count"`
		Snapshots []struct {
			Name     string `json:"name"`
			Entities int    `json:"entities"`
			Error    string `json:"error"`
		} `json:"snapshots"`
	}
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("list 输出不是 JSON: %v (%s)", err, text)
	}
	if payload.Count != 3 {
		t.Fatalf("应有 3 个快照（含坏文件），实际 %d", payload.Count)
	}
	broken := false
	for _, snap := range payload.Snapshots {
		if snap.Name == "坏掉的" {
			broken = true
			if snap.Error == "" {
				t.Fatal("坏文件应标出错误")
			}
		}
	}
	if !broken {
		t.Fatal("坏文件应出现在列表里")
	}
}

// TestSnapshotListEmpty 目录不存在时给空列表而不是报错。
func TestSnapshotListEmpty(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	server.SetDataDir(filepath.Join(t.TempDir(), "从来没建过"))
	session, cancel := connect(t, server)
	defer cancel()

	text := callSnapshotTool(t, session, "snapshot_list", map[string]any{})
	if !strings.Contains(text, `"count":0`) && !strings.Contains(text, `"count": 0`) {
		t.Fatalf("空目录应返回 0 条，实际: %s", text)
	}
}

// TestSnapshotRestoreBacksUp 还原前默认存一份后路。
func TestSnapshotRestoreBacksUp(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	dataDir := t.TempDir()
	server.SetDataDir(dataDir)
	session, cancel := connect(t, server)
	defer cancel()

	store := server.resolveStore(context.Background())
	ent := seedEntityWithTemplate(t, store, entityIDFor(t))
	_ = ent.Set("基础.名字", "甲")
	callSnapshotTool(t, session, "entity_snapshot", map[string]any{"name": "源"})
	_ = ent.Set("基础.名字", "乙")

	text := callSnapshotTool(t, session, "snapshot_restore", map[string]any{
		"name": "源", "entity": entityIDFor(t),
	})
	var payload struct {
		Backup string `json:"backup"`
	}
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("解析失败: %v (%s)", err, text)
	}
	if payload.Backup == "" {
		t.Fatalf("应生成备份名，实际: %s", text)
	}
	backupPath := filepath.Join(dataDir, "archives", payload.Backup+".json")
	if _, err := os.Stat(backupPath); err != nil {
		t.Fatalf("备份文件应存在: %v", err)
	}
}

// seedEntityWithTemplate 造一个带骨架模板的实体。
//
// 测试环境不引导 scripts/，store 里没有任何模板，合并模式的
// templatePaths 会是 0、一条都不写（那是有意的安全行为，见
// entity.PlanRestore 的注释）。要让 round-trip 测到真实写入，
// 得给实体塞一份最小的模板。
func seedEntityWithTemplate(t *testing.T, store entity.Store, id string) *entity.Entity {
	t.Helper()
	// 上一轮跑测试会在 ../../data 里留下同名实体（newTestServer 不清理），
	// 这里先删掉自己再建，让用例可重复运行。
	if store.Get(id) != nil {
		store.Delete(id)
	}
	typeName := "还原测试类型" + filepath.Base(t.TempDir())
	if store.GetTemplate(typeName) == nil {
		store.AddTemplate(typeName, map[string]any{
			"基础": map[string]any{"名字": ""},
		})
	}
	ent, err := store.Create(id, typeName, map[string]any{
		"基础": map[string]any{"名字": ""},
	}, nil)
	if err != nil {
		t.Fatalf("建实体失败: %v", err)
	}
	return ent
}

func TestSnapshotRestoreClearsTransient(t *testing.T) {
	server, cleanup := newTestServer(t)
	defer cleanup()
	server.SetDataDir(t.TempDir())
	session, cancel := connect(t, server)
	defer cancel()

	store := server.resolveStore(context.Background())
	id := entityIDFor(t)
	typeName := "瞬态测试类型" + filepath.Base(t.TempDir())
	store.AddTemplate(typeName, map[string]any{
		"基础": map[string]any{"名字": ""},
		"行为": map[string]any{"主动": ""},
		"行动": map[string]any{"当前": ""},
		"交互": map[string]any{"动作": ""},
	})
	ent, err := store.Create(id, typeName, map[string]any{}, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := ent.Set("行为.主动", "吃饭"); err != nil {
		t.Fatalf("set: %v", err)
	}
	callSnapshotTool(t, session, "entity_snapshot", map[string]any{"name": "transient"})
	text := callSnapshotTool(t, session, "snapshot_restore", map[string]any{
		"name": "transient", "entity": id,
	})
	if !strings.Contains(text, `"clearTransient":true`) && !strings.Contains(text, `"clearTransient": true`) {
		t.Fatalf("restore should report clearTransient: %s", text)
	}
	value, err := store.Get(id).Get("行为.主动")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if value != "" {
		t.Fatalf("transient action = %v, want empty", value)
	}
}

// entityIDFor 生成用例独占的实体 id。
//
// newTestServer 每个用例都 Load 同一份 ../../data，实体是跨用例可见的：
// 用固定 id 会让第二个用例撞上「实体已存在」。
func entityIDFor(t *testing.T) string {
	return "还原测试-" + strings.ReplaceAll(t.Name(), "/", "-")
}
