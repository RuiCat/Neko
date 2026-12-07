// 表情库测试：加/删/列/统计，以及「加完必须重建」这条约束。
package workspace_test

import (
	"testing"

	"github.com/RuiCat/Neko/vfs/osfs"
	"github.com/RuiCat/Neko/workspace"
)

func newLibrary(t *testing.T) *workspace.EmoteLibrary {
	t.Helper()
	roots := &workspace.Roots{Shared: osfs.New(t.TempDir())}
	library := roots.Emotes("")
	if library == nil {
		t.Fatal("Emotes 返回 nil")
	}
	return library
}

// TestEmoteAddAndGet 固定写入与读取。
func TestEmoteAddAndGet(t *testing.T) {
	library := newLibrary(t)
	info, err := library.Add("cat_happy.png", []byte("PNG-DATA"), workspace.EmoteEntry{
		Desc: "猫猫开心地笑", Categories: []string{"开心"}, Keywords: []string{"笑", "happy"},
	})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if info.Size != 8 || !info.Indexed {
		t.Fatalf("info = %+v", info)
	}
	got, err := library.Get("cat_happy.png")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Desc != "猫猫开心地笑" || len(got.Cats) != 1 {
		t.Fatalf("读回 = %+v", got)
	}
	// 刚加的还没进向量库
	if got.Vectorized {
		t.Fatal("新加的条目不该已在向量库里")
	}
}

// TestEmoteAddRequiresDesc 固定「没描述不让加」。
//
// 没有描述的表情 emote_find 永远检索不到，等于加了个摆设——
// 与其让它静默失效，不如当场拒绝。
func TestEmoteAddRequiresDesc(t *testing.T) {
	library := newLibrary(t)
	if _, err := library.Add("x.png", []byte("d"), workspace.EmoteEntry{}); err == nil {
		t.Fatal("缺 desc 应报错")
	}
}

// TestEmoteAddRejectsBadName 固定文件名不能带路径。
func TestEmoteAddRejectsBadName(t *testing.T) {
	library := newLibrary(t)
	for _, name := range []string{"../逃逸.png", "a/b.png", ".."} {
		if _, err := library.Add(name, []byte("d"), workspace.EmoteEntry{Desc: "x"}); err == nil {
			t.Fatalf("%q 应被拒绝", name)
		}
	}
}

// TestEmoteListFilters 固定分类与关键词过滤。
func TestEmoteListFilters(t *testing.T) {
	library := newLibrary(t)
	mustAdd(t, library, "happy.png", "开心地笑", []string{"开心"}, []string{"笑"})
	mustAdd(t, library, "sad.png", "难过地哭", []string{"难过"}, []string{"哭"})

	all, err := library.List("", "", 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("all = %d", len(all))
	}
	happy, _ := library.List("开心", "", 0)
	if len(happy) != 1 || happy[0].Name != "happy.png" {
		t.Fatalf("分类过滤 = %+v", happy)
	}
	byWord, _ := library.List("", "哭", 0)
	if len(byWord) != 1 || byWord[0].Name != "sad.png" {
		t.Fatalf("关键词过滤 = %+v", byWord)
	}
}

// TestEmoteRemove 固定删除会同时清索引。
func TestEmoteRemove(t *testing.T) {
	library := newLibrary(t)
	mustAdd(t, library, "a.png", "某个表情", nil, nil)
	if err := library.Remove("a.png"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := library.Get("a.png"); err == nil {
		t.Fatal("删除后仍能取到")
	}
	if err := library.Remove("a.png"); err == nil {
		t.Fatal("重复删除应报错")
	}
}

// TestEmoteStatsReportsDrift 固定「索引与图片不一致时能看出来」。
func TestEmoteStatsReportsDrift(t *testing.T) {
	library := newLibrary(t)
	mustAdd(t, library, "a.png", "有图有索引", nil, nil)
	stats, err := library.Stats()
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats["images"] != 1 || stats["indexed"] != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	// 加了但没重建 → needs_rebuild 为 true
	if ready, _ := stats["needs_rebuild"].(bool); !ready {
		t.Fatalf("needs_rebuild 应为 true: %+v", stats)
	}
}

// TestEmoteScopeSeparation 固定「表情在共享区，不在某个实体的工作区」。
func TestEmoteScopeSeparation(t *testing.T) {
	shared := osfs.New(t.TempDir())
	roots := &workspace.Roots{
		Shared:  shared,
		Manager: workspace.NewManager(shared, "workspaces"),
	}
	library := roots.Emotes("emotes")
	if _, err := library.Add("a.png", []byte("d"), workspace.EmoteEntry{Desc: "x"}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	// 共享区里有
	if _, err := shared.ReadFile("emotes/img/a.png"); err != nil {
		t.Fatalf("共享区没写入: %v", err)
	}
	// 实体工作区里没有
	ws := roots.Manager.For("猫猫")
	if err := ws.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if _, err := ws.Files().ReadFile("a.png"); err == nil {
		t.Fatal("表情不该出现在实体工作区")
	}
}

func mustAdd(t *testing.T, library *workspace.EmoteLibrary, name, desc string, cats, keys []string) {
	t.Helper()
	if _, err := library.Add(name, []byte("data"), workspace.EmoteEntry{
		Desc: desc, Categories: cats, Keywords: keys,
	}); err != nil {
		t.Fatalf("Add(%s): %v", name, err)
	}
}
