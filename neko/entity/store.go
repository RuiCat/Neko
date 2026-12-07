package entity

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/RuiCat/Neko/config"
	"github.com/RuiCat/Neko/vfs"
	"github.com/RuiCat/Neko/vfs/osfs"
)

// MemStore is the in-memory implementation of Store, backed by JSON files
// under dataDir. A database backend implements the same Store interface.
type MemStore struct {
	mu sync.RWMutex
	// fs is the scope the store reads and writes under. Everything that used to
	// be filepath.Join(dataDir, ...) is now a scope-relative path, so the same
	// code runs on the host file system or on a database-backed tree.
	fs        vfs.FS
	templates map[string]map[string]any
	parents   map[string][]string
	entities  map[string]*Entity
	loaded    bool
	// order caches ResolveOrder(typeName). The ancestor chain only changes when a
	// template or a parents sidecar changes, so every mutator clears it. Hot paths
	// (engine.clampValue, bridge.HandleChange) resolve it on every write.
	order map[string][]string
	// onCreate is called after a new entity is stored (event bridge, monitor,
	// fallback-room placer). Reach it through SetOnCreate/OnCreate.
	onCreate func(entity *Entity)
}

// NewStore creates an in-memory store rooted at dataDir on the host file system.
func NewStore(dataDir string) *MemStore { return NewStoreWithFS(osfs.New(dataDir)) }

// NewStoreWithFS creates an in-memory store over an arbitrary file-system
// implementation. A database backend passes its own tree here; nothing else in
// this package touches the host file system directly.
func NewStoreWithFS(fs vfs.FS) *MemStore {
	return &MemStore{
		fs:        fs,
		templates: map[string]map[string]any{},
		parents:   map[string][]string{}, entities: map[string]*Entity{}, order: map[string][]string{},
	}
}

// Load reads templates/*.json and entities.json.
func (s *MemStore) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.templates = map[string]map[string]any{}
	s.parents = map[string][]string{}
	s.entities = map[string]*Entity{}
	if err := s.loadTemplatesLocked(); err != nil {
		return err
	}
	if err := s.loadEntitiesLocked(); err != nil {
		return err
	}
	s.loaded = true
	return nil
}

func (s *MemStore) loadTemplatesLocked() error {
	const dir = "templates"
	entries, err := s.fs.List(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name, ".json") {
			continue
		}
		if strings.HasSuffix(entry.Name, ".parents.json") {
			s.loadParentsFileLocked(dir + "/" + entry.Name)
			continue
		}
		raw, err := s.fs.ReadFile(dir + "/" + entry.Name)
		if err != nil {
			log.Printf("entity: 读取模板 %s 失败，已跳过: %v", entry.Name, err)
			continue
		}
		var data map[string]any
		if err := json.Unmarshal(raw, &data); err != nil {
			log.Printf("entity: 模板 %s 解析失败，已跳过: %v", entry.Name, err)
			continue
		}
		name := strings.TrimSuffix(entry.Name, ".json")
		s.templates[strings.ReplaceAll(name, "_", ":")] = data
	}
	return nil
}

// loadParentsFileLocked reads one templates/<name>.parents.json sidecar.
func (s *MemStore) loadParentsFileLocked(path string) {
	raw, err := s.fs.ReadFile(path)
	if err != nil {
		return
	}
	var parents []string
	if err := json.Unmarshal(raw, &parents); err != nil {
		log.Printf("entity: 模板父列表 %s 解析失败，已跳过: %v", path, err)
		return
	}
	if len(parents) == 0 {
		return
	}
	name := strings.TrimSuffix(pathBase(path), ".parents.json")
	s.parents[strings.ReplaceAll(name, "_", ":")] = parents
}

func (s *MemStore) loadEntitiesLocked() error {
	if err := s.loadEntitiesFileLocked("entities.json"); err != nil {
		return err
	}
	return s.loadEntitiesFileLocked(s.userEntitiesPath())
}

// userEntitiesPath is the local-only 角色基础 entity store.
func (s *MemStore) userEntitiesPath() string { return "user/entities.json" }

// pathBase returns the last segment of a '/'-separated path.
func pathBase(path string) string {
	if index := strings.LastIndex(path, "/"); index >= 0 {
		return path[index+1:]
	}
	return path
}

func (s *MemStore) loadEntitiesFileLocked(path string) error {
	raw, err := s.fs.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	var payload struct {
		Entities map[string]struct {
			Type  string            `json:"type"`
			Types []string          `json:"types"`
			Data  map[string]any    `json:"data"`
			Keys  map[string]string `json:"keys"`
			Meta  map[string]any    `json:"_meta"`
		} `json:"entities"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		backup := path + ".broken.bak"
		if renameErr := os.Rename(path, backup); renameErr != nil {
			return fmt.Errorf("实体文件解析失败: %w（备份到 %s 也失败: %v）", err, backup, renameErr)
		}
		return fmt.Errorf("实体文件解析失败: %w（已备份到 %s，请人工检查/恢复）", err, backup)
	}
	for id, item := range payload.Entities {
		stripTemplateMetadata(item.Data)
		s.entities[id] = &Entity{
			ID: id, Type: item.Type, Types: item.Types, Data: item.Data, Keys: item.Keys,
			Meta: item.Meta, Templates: s.templates, Parents: s.parents,
		}
	}
	return nil
}

// isLocalEntity reports whether one entity belongs to the local-only store:
// driven role/user entities stay on this machine, plain content stays public.
// The id is also an access path (角色:猫猫), so it participates in the decision.
func isLocalEntity(ent *Entity) bool {
	if hasLocalPrefix(ent.Type) || hasLocalPrefix(ent.ID) {
		return true
	}
	for _, typeName := range ent.Types {
		if hasLocalPrefix(typeName) {
			return true
		}
	}
	return false
}

func hasLocalPrefix(name string) bool {
	for _, prefix := range []string{"角色", "用户"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// ComposeDefaults materializes an instance's field defaults: every listed type's
// template chain (ancestors first), then the instance body.
func (s *MemStore) ComposeDefaults(typeNames []string, body map[string]any) map[string]any {
	merged := map[string]any{}
	for _, name := range typeNames {
		for _, item := range s.ResolveOrder(name) {
			if template := s.GetTemplate(item); template != nil {
				merged = DeepMerge(merged, template)
			}
		}
	}
	if body != nil {
		merged = DeepMerge(merged, body)
	}
	stripTemplateMetadata(merged)
	return merged
}

// Save atomically writes public entities and local-only role entities.
func (s *MemStore) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

func (s *MemStore) saveLocked() error {
	public := map[string]any{}
	user := map[string]any{}
	for id, ent := range s.entities {
		record := map[string]any{
			"id": ent.ID, "type": ent.Type, "types": ent.Types, "keys": ent.Keys,
			"data": ent.Snapshot(), "_meta": ent.Meta,
		}
		if isLocalEntity(ent) {
			user[id] = record
		} else {
			public[id] = record
		}
	}
	// Marshal both files before writing either, so a serialization failure can
	// no longer leave only the public half updated. Each write is atomic on its
	// own (vfs.WriteFile contract); cross-file atomicity is not attempted.
	publicRaw, err := marshalEntitiesFile(public)
	if err != nil {
		return err
	}
	userRaw, err := marshalEntitiesFile(user)
	if err != nil {
		return err
	}
	if err := s.fs.WriteFile("entities.json", publicRaw, vfs.WriteOptions{Author: "entity"}); err != nil {
		return err
	}
	return s.fs.WriteFile(s.userEntitiesPath(), userRaw, vfs.WriteOptions{Author: "entity", CreateParents: true})
}

// marshalEntitiesFile renders one entities file payload as indented JSON.
func marshalEntitiesFile(entities map[string]any) ([]byte, error) {
	payload := map[string]any{"version": 1, "entities": entities}
	return json.MarshalIndent(payload, "", "  ")
}

// MigrateUserEntities splits a legacy combined entities.json when needed.
func (s *MemStore) MigrateUserEntities() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.fs.Stat(s.userEntitiesPath()); err == nil {
		return nil
	}
	hasRole := false
	for _, ent := range s.entities {
		if isLocalEntity(ent) {
			hasRole = true
			break
		}
	}
	if !hasRole {
		return nil
	}
	return s.saveLocked()
}

// GetTemplate returns a deep copy of a template.
func (s *MemStore) GetTemplate(typeName string) map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	template, ok := s.templates[typeName]
	if !ok {
		return nil
	}
	return deepCopyMap(template)
}

// WithTemplate runs fn on the template map without copying it. The map and its
// nested values are read-only for the duration of the call; fn must not retain
// them. Hot paths (engine.clampValue runs once per numeric write) use this
// instead of GetTemplate, whose deep copy dominated tick cost.
func (s *MemStore) WithTemplate(typeName string, fn func(template map[string]any)) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	template, ok := s.templates[typeName]
	if !ok {
		return false
	}
	fn(template)
	return true
}

// AddTemplate stores or deep-merges a template. Merging (instead of replacing)
// matches the Python store: later scripts may redefine a type without repeating
// every field or annotation.
func (s *MemStore) AddTemplate(typeName string, data map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.order = map[string][]string{}
	if existing, ok := s.templates[typeName]; ok {
		s.templates[typeName] = DeepMerge(existing, data)
		return
	}
	s.templates[typeName] = deepCopyMap(data)
}

// SaveTemplateFile persists one template to templates/<name>.json plus its
// parents sidecar when the template declares @实体 parents.
func (s *MemStore) SaveTemplateFile(typeName string) error {
	template := s.GetTemplate(typeName)
	if template == nil {
		return fmt.Errorf("模板 '%s' 不存在", typeName)
	}
	raw, err := json.MarshalIndent(template, "", "  ")
	if err != nil {
		return err
	}
	name := strings.ReplaceAll(typeName, ":", "_")
	if err := s.fs.WriteFile("templates/"+name+".json", raw, vfs.WriteOptions{Author: "entity", CreateParents: true}); err != nil {
		return err
	}
	return s.saveParentsFile(typeName)
}

// DeleteTemplateFile removes templates/<name>.json and its parents sidecar.
func (s *MemStore) DeleteTemplateFile(typeName string) error {
	name := strings.ReplaceAll(typeName, ":", "_")
	// Remove 是幂等的（缺文件不报错），所以两步都不用先探。
	if err := s.fs.Remove("templates/" + name + ".json"); err != nil {
		return err
	}
	return s.fs.Remove("templates/" + name + ".parents.json")
}

// RemoveTemplate deletes a template, its parents record and reports whether it
// existed.
func (s *MemStore) RemoveTemplate(typeName string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.templates[typeName]
	delete(s.templates, typeName)
	delete(s.parents, typeName)
	s.order = map[string][]string{}
	return ok
}

// HasTemplate reports whether a template exists.
func (s *MemStore) HasTemplate(typeName string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.templates[typeName]
	return ok
}

// ListTemplates returns sorted template names.
func (s *MemStore) ListTemplates() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	names := make([]string, 0, len(s.templates))
	for name := range s.templates {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Create builds and stores a new entity.
func (s *MemStore) Create(entityID, typeName string, data map[string]any, keys map[string]string) (*Entity, error) {
	s.mu.Lock()
	if _, exists := s.entities[entityID]; exists {
		s.mu.Unlock()
		return nil, &ValidationError{Message: fmt.Sprintf("实体 '%s' 已存在", entityID)}
	}
	ent, err := CreateEntityWithParents(entityID, typeName, s.templates, s.parents, data, keys)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	s.entities[entityID] = ent
	s.mu.Unlock()
	if s.onCreate != nil {
		s.onCreate(ent)
	}
	return ent, nil
}

// CreateWithTypes builds and stores a new instance from its bracket type list;
// the id is the instance access path (角色:猫猫) and no single Type is recorded.
func (s *MemStore) CreateWithTypes(entityID string, types []string, data map[string]any, keys map[string]string) (*Entity, error) {
	s.mu.Lock()
	if _, exists := s.entities[entityID]; exists {
		s.mu.Unlock()
		return nil, &ValidationError{Message: fmt.Sprintf("实体 '%s' 已存在", entityID)}
	}
	ent, err := CreateEntityWithTypes(entityID, types, s.templates, s.parents, data, keys)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	s.entities[entityID] = ent
	s.mu.Unlock()
	if s.onCreate != nil {
		s.onCreate(ent)
	}
	return ent, nil
}

// Get returns an entity by id.
func (s *MemStore) Get(entityID string) *Entity {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.entities[entityID]
}

// GetOrRaise returns an entity or an error.
func (s *MemStore) GetOrRaise(entityID string) (*Entity, error) {
	ent := s.Get(entityID)
	if ent == nil {
		return nil, &PathNotFoundError{Message: fmt.Sprintf("实体 '%s' 不存在", entityID)}
	}
	return ent, nil
}

// Delete removes an entity.
func (s *MemStore) Delete(entityID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.entities[entityID]; !ok {
		return false
	}
	delete(s.entities, entityID)
	return true
}

// ListAll returns all entities sorted by id.
func (s *MemStore) ListAll() []*Entity {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Entity, 0, len(s.entities))
	for _, ent := range s.entities {
		out = append(out, ent)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// EntityMatches reports whether an entity matches a selector.
func (s *MemStore) EntityMatches(sel Selector, ent *Entity) bool {
	var classifications []string
	if raw, ok := ent.GetOrNone(config.Current().ClassificationField).([]any); ok {
		for _, item := range raw {
			if label, ok := item.(string); ok {
				classifications = append(classifications, label)
			}
		}
	}
	if ent.Type != "" {
		classifications = append(classifications, s.Ancestors(ent.Type)...)
	}
	// An instance's access path (for example 角色:猫猫) is its identity; the
	// bracket type list carries the composition chain. Both participate in
	// matching so $[角色] and $[器官内核] can reach the same entity.
	for _, typeName := range ent.Types {
		if typeName == ent.Type {
			continue
		}
		classifications = append(classifications, typeName)
		classifications = append(classifications, s.Ancestors(typeName)...)
	}
	if sel.Matches(ent.Type, ent.ID, classifications) {
		return true
	}
	if sel.Kind == SelectorTypeWildcard || sel.Kind == SelectorByType {
		if sel.MatchesIDPath(ent.ID) || sel.MatchesPrefixedID(ent.ID) {
			return true
		}
	}
	return false
}

// QuerySelector returns all matching entities.
func (s *MemStore) QuerySelector(sel Selector) []*Entity {
	var out []*Entity
	for _, ent := range s.ListAll() {
		if s.EntityMatches(sel, ent) {
			out = append(out, ent)
		}
	}
	return out
}

// Query supports id / type wildcard / key: / field=value queries.
func (s *MemStore) Query(query string) ([]*Entity, error) {
	query = strings.TrimSpace(query)
	if strings.HasPrefix(query, "key:") {
		spec := query[4:]
		if index := strings.Index(spec, "="); index >= 0 {
			return s.QueryByKey(strings.TrimSpace(spec[:index]), strings.TrimSpace(spec[index+1:])), nil
		}
		return s.QueryByKey(strings.TrimSpace(spec), ""), nil
	}
	if index := strings.Index(query, "="); index >= 0 && strings.Contains(query[:index], ".") {
		path := strings.TrimSpace(query[:index])
		value := strings.Trim(strings.TrimSpace(query[index+1:]), `"'`)
		var out []*Entity
		for _, ent := range s.ListAll() {
			if fmt.Sprint(ent.GetOrNone(path)) == value {
				out = append(out, ent)
			}
		}
		return out, nil
	}
	sel, err := ParseEntityRef(query)
	if err != nil {
		return nil, err
	}
	return s.QuerySelector(sel), nil
}

// QueryByKey returns entities carrying a key (and matching value when given).
func (s *MemStore) QueryByKey(key, value string) []*Entity {
	var out []*Entity
	for _, ent := range s.ListAll() {
		actual, ok := ent.Keys[key]
		if !ok {
			continue
		}
		if value == "" || actual == value {
			out = append(out, ent)
		}
	}
	return out
}

// Resolve reads a path from an entity, falling back to templates.
func (s *MemStore) Resolve(entityID, path string) (any, error) {
	ent, err := s.GetOrRaise(entityID)
	if err != nil {
		return nil, err
	}
	return ent.Get(path)
}

// SetPath writes a path and persists the store.
func (s *MemStore) SetPath(entityID, path string, value any) error {
	ent, err := s.GetOrRaise(entityID)
	if err != nil {
		return err
	}
	if err := ent.Set(path, value); err != nil {
		return err
	}
	return s.Save()
}

// Count returns the number of entities.
func (s *MemStore) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.entities)
}

// Loaded reports whether Load completed.
func (s *MemStore) Loaded() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loaded
}

// Templates returns a deep copy of the template map.
func (s *MemStore) Templates() map[string]map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]map[string]any, len(s.templates))
	for name, template := range s.templates {
		out[name] = deepCopyMap(template)
	}
	return out
}

// SetOnCreate installs the creation hook.
func (s *MemStore) SetOnCreate(hook func(*Entity)) {
	s.mu.Lock()
	s.onCreate = hook
	s.mu.Unlock()
}

// OnCreate returns the current creation hook (nil when unset).
func (s *MemStore) OnCreate() func(*Entity) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.onCreate
}

// FileSystem exposes the file-system scope this store reads and writes under, so
// the runtime can put its logs on the same tree instead of reaching for disk.
func (s *MemStore) FileSystem() vfs.FS { return s.fs }
