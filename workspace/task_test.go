// 任务存储测试。
package workspace_test

import (
	"testing"

	"github.com/RuiCat/Neko/workspace"
)

func taskStore(t *testing.T) *workspace.TaskStore {
	t.Helper()
	manager, _ := newManager(t)
	ws := manager.For("猫猫")
	if err := ws.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	return ws.Tasks()
}

// TestTaskAddAndGet 固定新建与读取。
func TestTaskAddAndGet(t *testing.T) {
	store := taskStore(t)
	id, err := store.Add(workspace.Task{Title: "买菜", Priority: 5})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	task, err := store.Get(id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if task.Title != "买菜" || task.Status != workspace.TaskTodo {
		t.Fatalf("初始状态不对: %+v", task)
	}
	if len(task.History) != 1 || task.History[0].Note != "创建" {
		t.Fatalf("时间线不对: %+v", task.History)
	}
}

// TestTaskRejectsBadStatus 固定状态白名单。
func TestTaskRejectsBadStatus(t *testing.T) {
	store := taskStore(t)
	if _, err := store.Add(workspace.Task{Title: "x", Status: "乱写"}); err == nil {
		t.Fatal("非法状态应报错")
	}
	if _, err := store.Add(workspace.Task{}); err == nil {
		t.Fatal("空标题应报错")
	}
}

// TestTaskUpdateRecordsHistory 固定状态变化会留痕。
func TestTaskUpdateRecordsHistory(t *testing.T) {
	store := taskStore(t)
	id, _ := store.Add(workspace.Task{Title: "写文档"})
	task, err := store.Update(id, workspace.TaskDoing, "开始做", "")
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if task.Status != workspace.TaskDoing {
		t.Fatalf("状态没变: %q", task.Status)
	}
	if len(task.History) != 2 {
		t.Fatalf("时间线应有 2 条: %+v", task.History)
	}
	task, err = store.Update(id, workspace.TaskDone, "完成", "commit abc123")
	if err != nil {
		t.Fatalf("Update done: %v", err)
	}
	if task.Evidence != "commit abc123" {
		t.Fatalf("证据没记下: %q", task.Evidence)
	}
}

// TestTaskUpdateSameStatusStillNotes 固定「状态没变但有备注」也留痕。
func TestTaskUpdateSameStatusStillNotes(t *testing.T) {
	store := taskStore(t)
	id, _ := store.Add(workspace.Task{Title: "查资料"})
	task, err := store.Update(id, "", "找到一半", "")
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if len(task.History) != 2 {
		t.Fatalf("应有一条备注: %+v", task.History)
	}
}

// TestTaskListOrdering 固定「还活着、更急」的排前面。
func TestTaskListOrdering(t *testing.T) {
	store := taskStore(t)
	doneID, _ := store.Add(workspace.Task{Title: "已完成的", Priority: 9})
	_, _ = store.Update(doneID, workspace.TaskDone, "", "")
	_, _ = store.Add(workspace.Task{Title: "待办低", Priority: 1})
	_, _ = store.Add(workspace.Task{Title: "待办高", Priority: 8})
	doingID, _ := store.Add(workspace.Task{Title: "在做", Priority: 2})
	_, _ = store.Update(doingID, workspace.TaskDoing, "", "")

	tasks, err := store.List("", 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(tasks) != 4 {
		t.Fatalf("任务数 = %d", len(tasks))
	}
	if tasks[0].Title != "在做" {
		t.Fatalf("doing 应排第一，实际 %q", tasks[0].Title)
	}
	if tasks[1].Title != "待办高" {
		t.Fatalf("todo 里优先级高的应在前，实际 %q", tasks[1].Title)
	}
	if tasks[len(tasks)-1].Title != "已完成的" {
		t.Fatalf("done 应排最后，实际 %q", tasks[len(tasks)-1].Title)
	}
}

// TestTaskListFiltersStatus 固定按状态筛选。
func TestTaskListFiltersStatus(t *testing.T) {
	store := taskStore(t)
	id, _ := store.Add(workspace.Task{Title: "A"})
	_, _ = store.Add(workspace.Task{Title: "B"})
	_, _ = store.Update(id, workspace.TaskDoing, "", "")
	doing, _ := store.List(workspace.TaskDoing, 0)
	if len(doing) != 1 || doing[0].Title != "A" {
		t.Fatalf("筛选结果不对: %+v", doing)
	}
}
