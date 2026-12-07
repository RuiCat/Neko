// workspace.go 定义「一个实体的工作区」以及按实体 id 取工作区的管理器。
package workspace

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/RuiCat/Neko/vfs"
)

// 目录名。改这里要同步改 docs/workspace-plan.md。
const (
	// DIR_FILES 是自由文件的根，fs_* 工具只能在这里面走。
	DIR_FILES = "files"
	// DIR_MEMORY 存放记忆条目。
	DIR_MEMORY = "memory"
	// DIR_TASKS 存放任务条目。
	DIR_TASKS = "tasks"
	// DIR_TALK 存放对话的收发两个方向。
	DIR_TALK = "talk"
	// DIR_INBOX 是收到的消息。
	DIR_INBOX = "inbox"
	// DIR_OUTBOX 是发出的消息。
	DIR_OUTBOX = "outbox"
	// DIR_LOGS 是工作区内的操作记录。
	DIR_LOGS = "logs"
	// FILE_META 是工作区元信息。
	FILE_META = "meta.json"
)

// SCHEMA_VERSION 是 meta.json 的版本。
const SCHEMA_VERSION = 1

// Manager 按实体 id 给出工作区。
//
// 底层只有一个数据目录 FS：工作区是它下面的一棵子树。这样不管存储后端
// 是目录还是数据库，隔离语义都由 vfs 的路径校验统一保证。
type Manager struct {
	fs   vfs.FS
	root string
}

// NewManager 在 fs 的 root 目录下管理工作区。
func NewManager(fs vfs.FS, root string) *Manager {
	return &Manager{fs: fs, root: strings.Trim(strings.TrimSpace(root), "/")}
}

// Root 返回工作区根目录（相对数据目录）。
func (m *Manager) Root() string { return m.root }

// Meta 是工作区的元信息。
type Meta struct {
	EntityID  string    `json:"entity_id"`
	CreatedAt time.Time `json:"created_at"`
	Version   int       `json:"version"`
}

// Workspace 是一个实体的工作区。
type Workspace struct {
	entityID string
	fs       vfs.FS
}

// For 返回实体的工作区。目录不存在时会在第一次 Ensure 时创建。
func (m *Manager) For(entityID string) *Workspace {
	entityID = strings.TrimSpace(entityID)
	path := EscapeID(entityID)
	if m.root != "" {
		path = m.root + "/" + path
	}
	return &Workspace{entityID: entityID, fs: vfs.Sub(m.fs, path)}
}

// Exists 报告该实体的工作区是否已建。
func (m *Manager) Exists(entityID string) bool {
	_, err := m.For(entityID).fs.Stat(FILE_META)
	return err == nil
}

// Entities 列出已经有工作区的实体 id。
func (m *Manager) Entities() ([]string, error) {
	infos, err := m.fs.List(m.root)
	if err != nil {
		return nil, nil // 根还不存在 = 没有任何工作区
	}
	out := make([]string, 0, len(infos))
	for _, info := range infos {
		if !info.IsDir() {
			continue
		}
		// 目录名是转义过的，meta.json 里存着原始 id。
		raw, readErr := m.fs.ReadFile(joinPath(m.root, info.Name, FILE_META))
		if readErr != nil {
			continue
		}
		var meta Meta
		if json.Unmarshal(raw, &meta) != nil || meta.EntityID == "" {
			continue
		}
		out = append(out, meta.EntityID)
	}
	return out, nil
}

// EntityID 返回工作区所属的实体。
func (w *Workspace) EntityID() string { return w.entityID }

// FS 返回工作区根（相对该工作区）。一般不要直接用，走 Files/Memory/Tasks/Talk。
func (w *Workspace) FS() vfs.FS { return w.fs }

// Files 返回 files/ 子树 —— fs_* 工具的根。
func (w *Workspace) Files() vfs.FS { return vfs.Sub(w.fs, DIR_FILES) }

// Memory 返回记忆存储。
func (w *Workspace) Memory() *MemoryStore { return &MemoryStore{fs: vfs.Sub(w.fs, DIR_MEMORY)} }

// Tasks 返回任务存储。
func (w *Workspace) Tasks() *TaskStore { return &TaskStore{fs: vfs.Sub(w.fs, DIR_TASKS)} }

// Talk 返回对话目录（自己的 inbox/outbox）。
func (w *Workspace) Talk() *Talk { return &Talk{fs: w.fs, self: w.entityID} }

// Ensure 建好目录结构与 meta.json（幂等，懒创建）。
func (w *Workspace) Ensure() error {
	if strings.TrimSpace(w.entityID) == "" {
		return fmt.Errorf("工作区缺少实体 id")
	}
	for _, dir := range []string{DIR_FILES, DIR_MEMORY, DIR_TASKS, DIR_TALK + "/" + DIR_INBOX, DIR_TALK + "/" + DIR_OUTBOX, DIR_LOGS} {
		if err := w.fs.MkdirAll(dir); err != nil {
			return fmt.Errorf("建目录 %s 失败: %w", dir, err)
		}
	}
	if _, err := w.fs.Stat(FILE_META); err == nil {
		return nil
	}
	meta := Meta{EntityID: w.entityID, CreatedAt: time.Now().UTC(), Version: SCHEMA_VERSION}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return w.fs.WriteFile(FILE_META, raw, vfs.WriteOptions{})
}

// EscapeID 把实体 id 转成安全的目录名。
//
// `角色:猫猫` → `角色_x003a_猫猫`。规则和 store/router 里给数据库文件起名
// 的一致：只保留字母数字与 _ -，其余转 _x<hex>_。中文直接保留（文件名
// 支持 UTF-8，且可读性更好），只有真正危险的字符才转义。
func EscapeID(id string) string {
	var out strings.Builder
	for _, r := range id {
		switch {
		case r == '_' || r == '-' || r == ' ',
			r >= '0' && r <= '9',
			r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r > 127:
			out.WriteRune(r)
		default:
			fmt.Fprintf(&out, "_x%04x_", r)
		}
	}
	name := out.String()
	if name == "" {
		return "_empty_"
	}
	// 点号已经被转义成 _x002e_，不会拼出 "." 或 ".."，不用额外判断。
	return name
}

// joinPath 拼路径，不消费 ".."（与 vfs.Sub 同一口径）。
func joinPath(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.Trim(part, "/")
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "/")
}
