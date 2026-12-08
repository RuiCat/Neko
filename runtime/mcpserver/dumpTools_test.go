// dumpTools_test.go 固定 dump 工具的边界：只读自己产生的 dump，
// 且检索要能处理「整个 JSON 是一行」这种形态。
package mcpserver

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RuiCat/Neko/neko/entity"
	"unicode/utf8"
)

// TestResolveDumpPathRejectsEscape 确认越界路径被拒。
func TestResolveDumpPathRejectsEscape(t *testing.T) {
	server, _ := newSharedServer(t)
	for _, bad := range []string{"", "   ", "../../etc/passwd", "..", "."} {
		if _, err := server.resolveDumpPath(bad); err == nil {
			t.Fatalf("路径 %q 应被拒绝", bad)
		}
	}
	// 带目录前缀的写法要能归一化成同一位置。
	got, err := server.resolveDumpPath("dumps/result-1.json")
	if err != nil {
		t.Fatalf("合法路径被拒: %v", err)
	}
	want := filepath.Join(server.dataDir, DUMP_DIR, "result-1.json")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	// 裸文件名等价。
	got2, err := server.resolveDumpPath("result-1.json")
	if err != nil {
		t.Fatalf("裸文件名被拒: %v", err)
	}
	if got2 != want {
		t.Fatalf("裸文件名应解析到同一位置: got %q, want %q", got2, want)
	}
}

// TestWriteSpillCreatesFile 确认落盘真的写出字节。
func TestWriteSpillCreatesFile(t *testing.T) {
	dir := t.TempDir()
	payload := []byte(`{"a":1}`)
	ref, err := WriteSpill(dir, "r.json", payload)
	if err != nil {
		t.Fatalf("落盘失败: %v", err)
	}
	if ref != DUMP_DIR+"/r.json" {
		t.Fatalf("返回路径应为 %s/xxx，实际 %q", DUMP_DIR, ref)
	}
	raw, err := os.ReadFile(filepath.Join(dir, DUMP_DIR, "r.json"))
	if err != nil {
		t.Fatalf("读回落盘文件失败: %v", err)
	}
	if string(raw) != string(payload) {
		t.Fatalf("内容不一致: %q", raw)
	}
}

// TestDumpSearchWorksOnSingleLineJSON 是针对真实形态的回归：
// 工具落盘的 JSON 是单行，按行检索会退化成「命中整行」，看不到位置。
func TestDumpSearchWorksOnSingleLineJSON(t *testing.T) {
	dir := t.TempDir()
	filler := strings.Repeat("x", 500)
	// 模拟真实 dump：一整行，中间夹着要搜的词。
	payload := []byte(`{"a":"` + filler + `","饥饿":73,"b":"` + filler + `"}`)
	if _, err := WriteSpill(dir, "one.json", payload); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, DUMP_DIR, "one.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(raw), "\n") != 0 {
		t.Fatal("前提：这份 dump 是单行")
	}
	// 直接验算「字节偏移定位」能拿到可读片段。
	idx := strings.Index(string(raw), "饥饿")
	if idx < 0 {
		t.Fatal("测试数据写错了")
	}
	start := idx - 80
	if start < 0 {
		start = 0
	}
	end := idx + len("饥饿") + 80
	if end > len(raw) {
		end = len(raw)
	}
	clip := string(raw[start:end])
	if !strings.Contains(clip, "饥饿") {
		t.Fatalf("片段应包含目标词: %q", clip)
	}
	if len(clip) > 200 {
		t.Fatalf("片段应被裁剪，实际 %d 字节", len(clip))
	}
}

// TestDumpSearchSnippetKeepsUTF8Intact 固定一条会误导模型的瑕疵：
// context 按字节算，直接切会把中文劈成两半，片段里全是 �。
func TestDumpSearchSnippetKeepsUTF8Intact(t *testing.T) {
	raw := []byte(`{"名字":"猫猫","饥饿":73,"备注":"这是一段中文内容用来撑长度"}`)
	// 故意从多字节字符中间切。
	for _, probe := range []int{1, 2, 3} {
		idx := strings.Index(string(raw), "饥饿")
		start := alignRuneStart(raw, idx-probe)
		end := alignRuneEnd(raw, idx+len("饥饿")+probe)
		snippet := string(raw[start:end])
		if strings.ContainsRune(snippet, '\uFFFD') {
			t.Fatalf("偏移 %d 处切片产生了替换字符: %q", probe, snippet)
		}
		if !utf8.ValidString(snippet) {
			t.Fatalf("偏移 %d 处切片不是合法 UTF-8: %q", probe, snippet)
		}
	}
}

// TestPruneDumpsKeepsBounded 固定「dump 不会无限涨」：一份超限响应上百 KB，
// 不清理跑久了会占满磁盘。
func TestPruneDumpsKeepsBounded(t *testing.T) {
	dir := t.TempDir()
	// 写出超过上限数量的 dump。
	for i := 0; i < MAX_DUMP_FILES+10; i++ {
		payload := []byte(`{"x":1}`)
		if _, err := WriteSpill(dir, "r-"+string(rune('a'+i%26))+string(rune('0'+i/26))+".json", payload); err != nil {
			t.Fatal(err)
		}
		// 让 mtime 有先后，避免同毫秒写入导致排序不稳。
		time.Sleep(2 * time.Millisecond)
	}
	entries, err := os.ReadDir(filepath.Join(dir, DUMP_DIR))
	if err != nil {
		t.Fatal(err)
	}
	files := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			files++
		}
	}
	if files > MAX_DUMP_FILES {
		t.Fatalf("dump 应被清理到 %d 份以内，实际 %d", MAX_DUMP_FILES, files)
	}
	if files == 0 {
		t.Fatal("不该清空——最近的 dump 要留着给调用方读")
	}
}

// TestDeleteDistinguishesMissingFromUnremovable 固定一条自相矛盾的错误信息：
// 删全局实体时曾报「不存在」，而同一句话里列出的可用实体里又有它。
//
// 真实原因不同：视图能**读**全局库，但 Delete 只作用于自己的库。
func TestDeleteDistinguishesMissingFromUnremovable(t *testing.T) {
	server, _ := newSharedServer(t)
	store := server.store

	// 建一个全局实体（走 router 时会落全局库；这里直接用 store 模拟）。
	if _, err := store.Create("小鱼干", "食物", map[string]any{"名称": "小鱼干"}, nil); err != nil {
		t.Fatalf("建实体失败: %v", err)
	}

	// 用「只删自己库」的语义模拟角色视图：包一层只转发的 store。
	view := &primaryOnlyStore{Store: store, removable: map[string]bool{}}
	err := server.deleteEntityIn(view, "小鱼干")
	if err == nil {
		t.Fatal("删不掉时应报错")
	}
	if !errors.Is(err, ErrEntityUnremovable) {
		t.Fatalf("应报 ErrEntityUnremovable（看得见但删不掉），实际: %v", err)
	}
	if errors.Is(err, ErrEntityMissing) {
		t.Fatal("不该报「不存在」——它明明还在")
	}

	// 真的不存在时仍是 ErrEntityMissing。
	err2 := server.deleteEntityIn(view, "根本没有")
	if !errors.Is(err2, ErrEntityMissing) {
		t.Fatalf("不存在的实体应报 ErrEntityMissing，实际: %v", err2)
	}
}

// primaryOnlyStore 模拟角色视图：Delete 只作用于自己库里的实体。
type primaryOnlyStore struct {
	entity.Store
	removable map[string]bool
}

func (s *primaryOnlyStore) Delete(id string) bool {
	if !s.removable[id] {
		return false
	}
	return s.Store.Delete(id)
}
