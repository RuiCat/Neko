// 记忆存储测试。
package workspace_test

import (
	"testing"

	"github.com/RuiCat/Neko/workspace"
)

func memoryStore(t *testing.T) *workspace.MemoryStore {
	t.Helper()
	manager, _ := newManager(t)
	ws := manager.For("猫猫")
	if err := ws.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	return ws.Memory()
}

// TestMemorySaveAndGet 固定写入与读取。
func TestMemorySaveAndGet(t *testing.T) {
	store := memoryStore(t)
	id, err := store.Save(workspace.Memory{
		Summary: "主人喜欢吃苹果", Body: "详细：每周买两次", Tags: []string{"饮食"},
		Importance: 4, Source: "对话",
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := store.Get(id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Summary != "主人喜欢吃苹果" || got.Importance != 4 {
		t.Fatalf("读回不一致: %+v", got)
	}
	if got.CreatedAt.IsZero() {
		t.Fatal("创建时间未设置")
	}
}

// TestMemoryRejectsBadInput 固定参数校验。
func TestMemoryRejectsBadInput(t *testing.T) {
	store := memoryStore(t)
	if _, err := store.Save(workspace.Memory{}); err == nil {
		t.Fatal("空 summary 应报错")
	}
	if _, err := store.Save(workspace.Memory{Summary: "x", Importance: 99}); err == nil {
		t.Fatal("越界 importance 应报错")
	}
}

// TestMemoryRecall 固定检索：关键词与标签。
func TestMemoryRecall(t *testing.T) {
	store := memoryStore(t)
	mustSave(t, store, "主人喜欢吃苹果", []string{"饮食"}, 4)
	mustSave(t, store, "主人今天心情不好", []string{"情绪"}, 5)
	mustSave(t, store, "苹果派的做法", []string{"饮食", "烹饪"}, 2)

	hits, err := store.Recall("苹果", nil, 0)
	if err != nil {
		t.Fatalf("Recall: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("关键词命中数 = %d，期望 2", len(hits))
	}
	// 重要度高的排前面
	if hits[0].Summary != "主人喜欢吃苹果" {
		t.Fatalf("排序不对，首条是 %q", hits[0].Summary)
	}

	tagged, err := store.Recall("", []string{"烹饪"}, 0)
	if err != nil {
		t.Fatalf("Recall by tag: %v", err)
	}
	if len(tagged) != 1 || tagged[0].Summary != "苹果派的做法" {
		t.Fatalf("标签命中不对: %+v", tagged)
	}
}

// TestMemoryOverwriteKeepsCreatedAt 固定覆盖时不丢原始创建时间。
func TestMemoryOverwriteKeepsCreatedAt(t *testing.T) {
	store := memoryStore(t)
	id, err := store.Save(workspace.Memory{Summary: "第一版", Importance: 3})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	before, _ := store.Get(id)
	if _, err := store.Save(workspace.Memory{ID: id, Summary: "第二版", Importance: 3}); err != nil {
		t.Fatalf("覆盖: %v", err)
	}
	after, _ := store.Get(id)
	if !after.CreatedAt.Equal(before.CreatedAt) {
		t.Fatal("覆盖后创建时间变了")
	}
	if after.Summary != "第二版" {
		t.Fatalf("内容没更新: %q", after.Summary)
	}
}

// TestMemoryRemove 固定删除。
func TestMemoryRemove(t *testing.T) {
	store := memoryStore(t)
	id, _ := store.Save(workspace.Memory{Summary: "临时", Importance: 1})
	if err := store.Remove(id); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := store.Get(id); err == nil {
		t.Fatal("删除后仍能读到")
	}
}

func mustSave(t *testing.T, store *workspace.MemoryStore, summary string, tags []string, importance int) string {
	t.Helper()
	id, err := store.Save(workspace.Memory{Summary: summary, Tags: tags, Importance: importance})
	if err != nil {
		t.Fatalf("Save(%q): %v", summary, err)
	}
	return id
}
