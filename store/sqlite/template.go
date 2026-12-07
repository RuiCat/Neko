// template.go implements the template half of entity.Store.
//
// 模板用 JSON 整块存：它只在 apply 脚本时变化，不在 tick 热路径上，
// 所以不需要 field 表那种按路径拆分的粒度。
package sqlite

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/RuiCat/Neko/neko/entity"
)

// AddTemplate stores or replaces one template and materialises the domain
// sub-tables it declares.
//
// 建表在这里而不是「第一次写实体时」：脚本一 apply，schema 就该跟上。
// 否则「库里有哪些域」取决于有没有人刚好写过那个字段——那是运行时偶然，
// 不是脚本声明的事实。
func (s *Store) AddTemplate(typeName string, data map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.templates[typeName] = data
	s.order = map[string][]string{}
	raw, err := json.Marshal(data)
	if err != nil {
		return
	}
	parents, _ := json.Marshal(s.parents[typeName])
	_ = s.db.InTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(
			`INSERT INTO template(name, data, parents) VALUES(?, ?, ?)
			 ON CONFLICT(name) DO UPDATE SET data=excluded.data, parents=excluded.parents`,
			typeName, string(raw), string(parents),
		); err != nil {
			return err
		}
		return s.ensureDomainsOfTemplate(tx, data)
	})
}

// GetTemplate returns a deep copy, so a caller cannot mutate the store's copy.
func (s *Store) GetTemplate(typeName string) map[string]any {
	s.mu.RLock()
	template, ok := s.templates[typeName]
	s.mu.RUnlock()
	if !ok {
		return nil
	}
	return entity.DeepMerge(map[string]any{}, template)
}

// WithTemplate runs fn on the template without copying it. The callback must not
// retain the map.
func (s *Store) WithTemplate(typeName string, fn func(map[string]any)) bool {
	s.mu.RLock()
	template, ok := s.templates[typeName]
	s.mu.RUnlock()
	if !ok {
		return false
	}
	fn(template)
	return true
}

// HasTemplate reports whether a template exists.
func (s *Store) HasTemplate(typeName string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.templates[typeName]
	return ok
}

// ListTemplates returns template names, sorted.
func (s *Store) ListTemplates() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	names := make([]string, 0, len(s.templates))
	for name := range s.templates {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// RemoveTemplate deletes one template. Reports whether it existed.
func (s *Store) RemoveTemplate(typeName string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.templates[typeName]; !ok {
		return false
	}
	delete(s.templates, typeName)
	delete(s.parents, typeName)
	s.order = map[string][]string{}
	_, _ = s.db.sql.Exec(`DELETE FROM template WHERE name = ?`, typeName)
	return true
}

// SetTemplateParents stores the explicit parent list of one template.
func (s *Store) SetTemplateParents(typeName string, parents []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.order = map[string][]string{}
	if len(parents) == 0 {
		delete(s.parents, typeName)
	} else {
		s.parents[typeName] = append([]string(nil), parents...)
	}
	if template, ok := s.templates[typeName]; ok {
		raw, err := json.Marshal(template)
		if err == nil {
			encoded, _ := json.Marshal(s.parents[typeName])
			_, _ = s.db.sql.Exec(
				`UPDATE template SET data = ?, parents = ? WHERE name = ?`,
				string(raw), string(encoded), typeName,
			)
		}
	}
}

// GetTemplateParents returns a copy of one template's explicit parents.
func (s *Store) GetTemplateParents(typeName string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]string(nil), s.parents[typeName]...)
}

// TemplateParentsSnapshot returns a deep copy of the whole parent table.
func (s *Store) TemplateParentsSnapshot() map[string][]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string][]string, len(s.parents))
	for name, parents := range s.parents {
		out[name] = append([]string(nil), parents...)
	}
	return out
}

// Templates returns the template map. Same caveat as MemStore: the caller must
// not mutate it.
func (s *Store) Templates() map[string]map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.templates
}

// ResolveOrder returns the merge order (ancestors first) for one type.
func (s *Store) ResolveOrder(typeName string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cached, ok := s.order[typeName]; ok {
		return cached
	}
	order, err := entity.ResolveTemplateOrder(typeName, s.templates, s.parents)
	if err != nil {
		// 缺父模板时退回「只有自己」，与 MemStore 的容错口径一致：
		// 脚本还没导入完就查询不该炸。
		order = []string{typeName}
	}
	s.order[typeName] = order
	return order
}

// Ancestors returns the composition chain of one type without re-resolving.
func (s *Store) Ancestors(typeName string) []string {
	order := s.ResolveOrder(typeName)
	if len(order) <= 1 {
		return nil
	}
	return order[:len(order)-1]
}

// ComposeDefaults merges a type chain onto a body.
func (s *Store) ComposeDefaults(typeNames []string, body map[string]any) map[string]any {
	merged := map[string]any{}
	for _, typeName := range typeNames {
		for _, name := range s.ResolveOrder(typeName) {
			if template := s.GetTemplate(name); template != nil {
				merged = entity.DeepMerge(merged, template)
			}
		}
	}
	if body != nil {
		merged = entity.DeepMerge(merged, body)
	}
	return merged
}

// SaveTemplateFile is a no-op: a database backend has no per-template JSON file.
// It exists to satisfy entity.TemplatePersister so the registry's writer path
// compiles unchanged.
func (s *Store) SaveTemplateFile(typeName string) error { return nil }

// DeleteTemplateFile is a no-op for the same reason as SaveTemplateFile.
func (s *Store) DeleteTemplateFile(typeName string) error { return nil }

var _ = sql.ErrNoRows
var _ = fmt.Sprint
