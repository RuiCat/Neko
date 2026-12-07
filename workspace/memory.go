// memory.go 是实体自己的长期记忆：一条一个 .json。
package workspace

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"github.com/RuiCat/Neko/vfs"
)

// Memory 是一条记忆。
type Memory struct {
	ID         string    `json:"id"`
	Summary    string    `json:"summary"`
	Body       string    `json:"body,omitempty"`
	Tags       []string  `json:"tags,omitempty"`
	Importance int       `json:"importance"` // 1..5，越大越重要
	Source     string    `json:"source,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// MIN_IMPORTANCE / MAX_IMPORTANCE 是重要度的取值范围。
const (
	MIN_IMPORTANCE = 1
	MAX_IMPORTANCE = 5
)

// MemoryStore 管一个实体记忆目录里的条目。
type MemoryStore struct{ fs vfs.FS }

// Save 写入一条记忆。ID 为空时自动生成。
//
// 返回最终 id。写入是原子的（底层 WriteFile 保证 temp+rename），
// 所以并发写同一个 id 不会产生半个文件。
func (s *MemoryStore) Save(m Memory) (string, error) {
	if strings.TrimSpace(m.Summary) == "" {
		return "", fmt.Errorf("记忆缺少 summary")
	}
	if m.Importance == 0 {
		m.Importance = 3
	}
	if m.Importance < MIN_IMPORTANCE || m.Importance > MAX_IMPORTANCE {
		return "", fmt.Errorf("importance 必须在 %d..%d 之间", MIN_IMPORTANCE, MAX_IMPORTANCE)
	}
	now := time.Now().UTC()
	if m.ID == "" {
		id, err := newID("mem")
		if err != nil {
			return "", err
		}
		m.ID = id
		m.CreatedAt = now
	} else if existing, err := s.Get(m.ID); err == nil {
		// 覆盖已有条目：保留原始创建时间
		m.CreatedAt = existing.CreatedAt
	} else {
		m.CreatedAt = now
	}
	m.UpdatedAt = now
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	if err := s.fs.WriteFile(memoryFile(m.ID), raw, vfs.WriteOptions{}); err != nil {
		return "", err
	}
	return m.ID, nil
}

// Get 按 id 取一条。
func (s *MemoryStore) Get(id string) (Memory, error) {
	raw, err := s.fs.ReadFile(memoryFile(id))
	if err != nil {
		return Memory{}, err
	}
	var m Memory
	if err := json.Unmarshal(raw, &m); err != nil {
		return Memory{}, fmt.Errorf("记忆 %s 损坏: %w", id, err)
	}
	return m, nil
}

// Remove 删一条记忆。
func (s *MemoryStore) Remove(id string) error { return s.fs.Remove(memoryFile(id)) }

// List 按重要度与时间列出，最多 limit 条（0 = 全部）。
func (s *MemoryStore) List(limit int) ([]Memory, error) {
	all, err := s.loadAll()
	if err != nil {
		return nil, err
	}
	sortMemories(all, "")
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

// Recall 检索：query 在 summary/body 里做不区分大小写的子串匹配；
// tags 给出时要求至少命中一个。空 query 且空 tags 等价于 List。
func (s *MemoryStore) Recall(query string, tags []string, limit int) ([]Memory, error) {
	all, err := s.loadAll()
	if err != nil {
		return nil, err
	}
	query = strings.ToLower(strings.TrimSpace(query))
	wanted := map[string]bool{}
	for _, tag := range tags {
		if trimmed := strings.ToLower(strings.TrimSpace(tag)); trimmed != "" {
			wanted[trimmed] = true
		}
	}
	hits := make([]Memory, 0, len(all))
	for _, memory := range all {
		if query != "" && !strings.Contains(strings.ToLower(memory.Summary), query) &&
			!strings.Contains(strings.ToLower(memory.Body), query) {
			continue
		}
		if len(wanted) > 0 {
			matched := false
			for _, tag := range memory.Tags {
				if wanted[strings.ToLower(tag)] {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		hits = append(hits, memory)
	}
	sortMemories(hits, query)
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// loadAll 读出目录下全部记忆。损坏的条目跳过而不是整体失败——
// 一条坏 JSON 不该让整个记忆库不可用。
func (s *MemoryStore) loadAll() ([]Memory, error) {
	infos, err := s.fs.List(".")
	if err != nil {
		if isNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]Memory, 0, len(infos))
	for _, info := range infos {
		if info.IsDir() || !strings.HasSuffix(info.Name, ".json") {
			continue
		}
		raw, readErr := s.fs.ReadFile(info.Name)
		if readErr != nil {
			continue
		}
		var memory Memory
		if json.Unmarshal(raw, &memory) != nil {
			continue
		}
		if memory.ID == "" {
			memory.ID = strings.TrimSuffix(info.Name, ".json")
		}
		out = append(out, memory)
	}
	return out, nil
}

// sortMemories 的排序优先级：重要度 → 匹配位置 → 时间。
//
// 重要度放在最前面是有意的：一条「重要性 5」的记忆哪怕关键词出现在末尾，
// 也比一条「重要性 2」、开头就命中的更值得让模型看到。匹配位置只用来
// 打破同重要度的平局。
func sortMemories(items []Memory, query string) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Importance != items[j].Importance {
			return items[i].Importance > items[j].Importance
		}
		if query != "" {
			pi := strings.Index(strings.ToLower(items[i].Summary), query)
			pj := strings.Index(strings.ToLower(items[j].Summary), query)
			if pi != pj {
				if pi < 0 {
					return false
				}
				if pj < 0 {
					return true
				}
				return pi < pj
			}
		}
		return items[i].CreatedAt.After(items[j].CreatedAt)
	})
}

// memoryFile 把 id 变成文件名。id 自己也可能含非法字符，一并转义。
func memoryFile(id string) string { return EscapeID(strings.TrimSpace(id)) + ".json" }

// newID 生成短随机 id：前缀 + 8 字节 base64url。
func newID(prefix string) (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("读随机源失败: %w", err)
	}
	return prefix + "-" + base64.RawURLEncoding.EncodeToString(buf), nil
}

// isNotExist 报告错误是否为「不存在」。
func isNotExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }
