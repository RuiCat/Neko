// mutate.go implements the entity mutation half of entity.Store.
package sqlite

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/vfs"
	"github.com/RuiCat/Neko/vfs/osfs"
)

// Create builds and stores one entity from a single template chain.
func (s *Store) Create(id, typeName string, data map[string]any, keys map[string]string) (*entity.Entity, error) {
	return s.CreateWithTypes(id, []string{typeName}, data, keys)
}

// CreateWithTypes builds and stores one entity from its bracket type list.
func (s *Store) CreateWithTypes(id string, types []string, data map[string]any, keys map[string]string) (*entity.Entity, error) {
	if len(types) == 0 {
		return nil, fmt.Errorf("实体类型列表不能为空")
	}
	s.mu.Lock()
	if _, exists := s.entities[id]; exists {
		s.mu.Unlock()
		return nil, fmt.Errorf("实体 '%s' 已存在", id)
	}
	ent, err := entity.CreateEntityWithTypes(id, types, s.templates, s.parents, data, keys)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	s.entities[id] = ent
	onCreate := s.onCreate
	s.mu.Unlock()

	// 内存已就位，立刻落盘：数据库后端没有「稍后 Save」的余量——进程退出就是丢数据。
	if err := s.Save(); err != nil {
		return nil, err
	}
	if onCreate != nil {
		onCreate(ent)
	}
	return ent, nil
}

// Delete removes one entity. Reports whether it existed.
func (s *Store) Delete(id string) bool {
	s.mu.Lock()
	if _, ok := s.entities[id]; !ok {
		s.mu.Unlock()
		return false
	}
	delete(s.entities, id)
	s.mu.Unlock()
	_ = s.Save()
	return true
}

// FileSystem reports the file-system scope this store lives in.
//
// 数据库里装的是实体与模板，但上层还要写一些**伴随文件**：scripts.json
// （派生索引）、logs/、archives/。它们不是实体数据，硬塞进库里只会让
// 「数据」和「索引」混在一起，所以库里不放，改放在数据库文件旁边的
// <db>.files/ 目录。
//
// 这是有意的取舍：业务数据在库里（可事务、可迁移、可按实体分库），
// 派生物留在盘上（可随时删、删了能重建）。
func (s *Store) FileSystem() vfs.FS {
	if s.fs != nil {
		return s.fs
	}
	return osfs.New(s.sidecarDir())
}

// sidecarDir is the directory that holds this database's companion files.
func (s *Store) sidecarDir() string {
	return strings.TrimSuffix(s.db.Path(), filepath.Ext(s.db.Path())) + ".files"
}

// SetOnCreate installs the creation hook.
func (s *Store) SetOnCreate(hook func(*entity.Entity)) {
	s.mu.Lock()
	s.onCreate = hook
	s.mu.Unlock()
}

// OnCreate returns the current creation hook.
func (s *Store) OnCreate() func(*entity.Entity) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.onCreate
}

// SetFileSystem overrides the companion file tree (tests and embedders).
func (s *Store) SetFileSystem(fs vfs.FS) { s.fs = fs }
