// task.go 是实体自己的任务清单：一条一个 .json。
package workspace

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/RuiCat/Neko/vfs"
)

// 任务状态。
const (
	TaskTodo      = "todo"
	TaskDoing     = "doing"
	TaskDone      = "done"
	TaskBlocked   = "blocked"
	TaskCancelled = "cancelled"
)

// VALID_TASK_STATUS 是允许的状态集合。
var VALID_TASK_STATUS = []string{TaskTodo, TaskDoing, TaskDone, TaskBlocked, TaskCancelled}

// TaskEvent 是任务时间线上的一条。
type TaskEvent struct {
	At     time.Time `json:"at"`
	Status string    `json:"status"`
	Note   string    `json:"note,omitempty"`
}

// Task 是一条任务。
type Task struct {
	ID        string      `json:"id"`
	Title     string      `json:"title"`
	Status    string      `json:"status"`
	Priority  int         `json:"priority"` // 0..9，越大越急
	Due       string      `json:"due,omitempty"`
	Notes     string      `json:"notes,omitempty"`
	Evidence  string      `json:"evidence,omitempty"`
	Blocked   string      `json:"blocked,omitempty"`
	Tags      []string    `json:"tags,omitempty"`
	History   []TaskEvent `json:"history,omitempty"`
	CreatedAt time.Time   `json:"created_at"`
	UpdatedAt time.Time   `json:"updated_at"`
}

// TaskStore 管一个实体任务目录里的条目。
type TaskStore struct{ fs vfs.FS }

// Add 新建一条任务。
func (s *TaskStore) Add(task Task) (string, error) {
	if strings.TrimSpace(task.Title) == "" {
		return "", fmt.Errorf("任务缺少 title")
	}
	if task.Status == "" {
		task.Status = TaskTodo
	}
	if !validStatus(task.Status) {
		return "", fmt.Errorf("状态 %q 不合法（可用：%s）", task.Status, strings.Join(VALID_TASK_STATUS, " / "))
	}
	now := time.Now().UTC()
	id, err := newID("task")
	if err != nil {
		return "", err
	}
	task.ID = id
	task.CreatedAt = now
	task.UpdatedAt = now
	task.History = []TaskEvent{{At: now, Status: task.Status, Note: "创建"}}
	if err := s.write(task); err != nil {
		return "", err
	}
	return id, nil
}

// Update 改一条任务的状态或备注。只传想改的部分。
//
// status 为空表示不改状态；note 非空时追加一条时间线。
func (s *TaskStore) Update(id string, status, note, evidence string) (Task, error) {
	task, err := s.Get(id)
	if err != nil {
		return Task{}, err
	}
	now := time.Now().UTC()
	if status != "" {
		if !validStatus(status) {
			return Task{}, fmt.Errorf("状态 %q 不合法（可用：%s）", status, strings.Join(VALID_TASK_STATUS, " / "))
		}
		if status != task.Status {
			task.Status = status
			task.History = append(task.History, TaskEvent{At: now, Status: status, Note: note})
		}
	}
	if evidence != "" {
		task.Evidence = evidence
	}
	// 状态没变但有 note：仍记一笔，便于回溯
	if status == "" && note != "" {
		task.History = append(task.History, TaskEvent{At: now, Status: task.Status, Note: note})
	}
	task.UpdatedAt = now
	if err := s.write(task); err != nil {
		return Task{}, err
	}
	return task, nil
}

// Get 按 id 取一条。
func (s *TaskStore) Get(id string) (Task, error) {
	raw, err := s.fs.ReadFile(taskFile(id))
	if err != nil {
		return Task{}, err
	}
	var task Task
	if err := json.Unmarshal(raw, &task); err != nil {
		return Task{}, fmt.Errorf("任务 %s 损坏: %w", id, err)
	}
	return task, nil
}

// Remove 删一条任务。
func (s *TaskStore) Remove(id string) error { return s.fs.Remove(taskFile(id)) }

// List 列出任务。status 为空表示全部；limit 0 表示不限。
//
// 排序：未完成的在前（doing > todo > blocked），再按优先级降序、创建时间升序。
func (s *TaskStore) List(status string, limit int) ([]Task, error) {
	all, err := s.loadAll()
	if err != nil {
		return nil, err
	}
	status = strings.TrimSpace(status)
	if status != "" {
		filtered := all[:0]
		for _, task := range all {
			if task.Status == status {
				filtered = append(filtered, task)
			}
		}
		all = filtered
	}
	sortTasks(all)
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

// loadAll 读出全部任务，坏文件跳过。
func (s *TaskStore) loadAll() ([]Task, error) {
	infos, err := s.fs.List(".")
	if err != nil {
		if isNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]Task, 0, len(infos))
	for _, info := range infos {
		if info.IsDir() || !strings.HasSuffix(info.Name, ".json") {
			continue
		}
		raw, readErr := s.fs.ReadFile(info.Name)
		if readErr != nil {
			continue
		}
		var task Task
		if json.Unmarshal(raw, &task) != nil {
			continue
		}
		if task.ID == "" {
			task.ID = strings.TrimSuffix(info.Name, ".json")
		}
		out = append(out, task)
	}
	return out, nil
}

// write 落盘一条任务。
func (s *TaskStore) write(task Task) error {
	raw, err := json.MarshalIndent(task, "", "  ")
	if err != nil {
		return err
	}
	return s.fs.WriteFile(taskFile(task.ID), raw, vfs.WriteOptions{})
}

// sortTasks 让「还活着、更急」的排前面。
func sortTasks(items []Task) {
	rank := map[string]int{TaskDoing: 0, TaskTodo: 1, TaskBlocked: 2, TaskDone: 3, TaskCancelled: 4}
	sort.SliceStable(items, func(i, j int) bool {
		ri, rj := rank[items[i].Status], rank[items[j].Status]
		if ri != rj {
			return ri < rj
		}
		if items[i].Priority != items[j].Priority {
			return items[i].Priority > items[j].Priority
		}
		return items[i].CreatedAt.Before(items[j].CreatedAt)
	})
}

// validStatus 判断状态是否在白名单里。
func validStatus(status string) bool {
	for _, item := range VALID_TASK_STATUS {
		if item == status {
			return true
		}
	}
	return false
}

// taskFile 把 id 变成文件名。
func taskFile(id string) string { return EscapeID(strings.TrimSpace(id)) + ".json" }
