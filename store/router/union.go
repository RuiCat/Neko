// union.go makes the Router itself an entity.Store: the union of every attached
// store plus the global one.
//
// 这样引擎与脚本不需要任何改动——它们要的只是「能看到所有实体的一个 Store」，
// 而写操作天然落在正确的库：Entity.Set 是直接在对象上改，对象属于哪个库，
// 保存时就写回哪个库。所以「每实体一库」的隔离不需要引擎感知。
//
// 模板的权威位置是全局库：模板是脚本层的共享定义，不属于任何角色。
package router

import (
	"sort"
	"sync"

	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/vfs"
)

// CreateIn selects which store receives a newly created entity. 空串表示全局库。
//
// 策略由装配方给，因为「谁该有独立的库」是业务判断，不是存储层的属性。
type CreateIn func(id, typeName string) string

// SetCreateIn installs the placement policy. 默认全放全局库（等价单库）。
func (r *Router) SetCreateIn(pick CreateIn) {
	r.mu.Lock()
	r.pick = pick
	r.mu.Unlock()
}

// SetOpenStore installs the on-demand opener. 策略指定了一个还没有库的实体时，
// Router 用它建库并挂上——「按需分库」靠这个闭环，否则新角色会掉回全局库。
func (r *Router) SetOpenStore(open func(entityID string) (entity.Store, error)) {
	r.mu.Lock()
	r.open = open
	r.mu.Unlock()
}

// storeFor returns (or lazily creates) the store for one entity.
func (r *Router) storeFor(entityID string) entity.Store {
	if store := r.OwnOf(entityID); store != nil {
		return store
	}
	r.mu.RLock()
	open := r.open
	r.mu.RUnlock()
	if open == nil {
		return nil
	}
	store, err := open(entityID)
	if err != nil {
		return nil
	}
	r.Attach(entityID, store)
	return store
}

// EnsureStore creates (and attaches) the store for one entity when missing.
//
// 这是「按需分库」的入口：装配方在启动时给每个角色调一次，角色的数据就从
// 全局库搬到自己库里；没调过的实体仍然只有一个库，行为与单库一致。
func (r *Router) EnsureStore(entityID string, open func() (entity.Store, error)) (entity.Store, error) {
	if store := r.OwnOf(entityID); store != nil {
		return store, nil
	}
	store, err := open()
	if err != nil {
		return nil, err
	}
	r.Attach(entityID, store)
	return store, nil
}

// --- entity.Store：并集视图 ---

// Get finds the entity in whichever store has it. 实体库优先于全局库：
// 同一个 id 两边都有时以实体库为准（那说明数据有问题，但读不该炸）。
func (r *Router) Get(id string) *entity.Entity {
	r.mu.RLock()
	ids := make([]string, 0, len(r.own))
	for entityID := range r.own {
		ids = append(ids, entityID)
	}
	r.mu.RUnlock()
	sort.Strings(ids)
	for _, entityID := range ids {
		store := r.OwnOf(entityID)
		if store == nil {
			continue
		}
		if ent := store.Get(id); ent != nil {
			return ent
		}
	}
	if r.world != nil {
		return r.world.Get(id)
	}
	return nil
}

// GetOrRaise is Get with an error.
func (r *Router) GetOrRaise(id string) (*entity.Entity, error) {
	if ent := r.Get(id); ent != nil {
		return ent, nil
	}
	return nil, entityNotFound(id)
}

// ListAll returns every entity from every store, de-duplicated by id.
func (r *Router) ListAll() []*entity.Entity {
	seen := map[string]bool{}
	out := []*entity.Entity{}
	appendFrom := func(store entity.Store) {
		if store == nil {
			return
		}
		for _, ent := range store.ListAll() {
			if seen[ent.ID] {
				continue
			}
			seen[ent.ID] = true
			out = append(out, ent)
		}
	}
	r.mu.RLock()
	ids := make([]string, 0, len(r.own))
	for entityID := range r.own {
		ids = append(ids, entityID)
	}
	r.mu.RUnlock()
	sort.Strings(ids)
	for _, entityID := range ids {
		appendFrom(r.OwnOf(entityID))
	}
	appendFrom(r.world)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Count reports the union size.
func (r *Router) Count() int { return len(r.ListAll()) }

// QuerySelector filters the union.
func (r *Router) QuerySelector(sel entity.Selector) []*entity.Entity {
	var out []*entity.Entity
	for _, ent := range r.ListAll() {
		if r.EntityMatches(sel, ent) {
			out = append(out, ent)
		}
	}
	return out
}

// Query delegates to the global store; 跨库的自由文本查询没有统一语义。
func (r *Router) Query(query string) ([]*entity.Entity, error) {
	if r.world == nil {
		return nil, nil
	}
	return r.world.Query(query)
}

// QueryByKey unions the results.
func (r *Router) QueryByKey(key, value string) []*entity.Entity {
	seen := map[string]bool{}
	var out []*entity.Entity
	for _, ent := range r.ListAll() {
		if seen[ent.ID] {
			continue
		}
		seen[ent.ID] = true
		current, ok := ent.Keys[key]
		if !ok {
			continue
		}
		if value == "" || current == value {
			out = append(out, ent)
		}
	}
	return out
}

// EntityMatches uses the global store's template graph, 因为模板在那里。
func (r *Router) EntityMatches(sel entity.Selector, ent *entity.Entity) bool {
	if r.world != nil {
		return r.world.EntityMatches(sel, ent)
	}
	return sel.Matches(ent.Type, ent.ID, ent.Types)
}

// Create places the new entity according to the policy.
func (r *Router) Create(id, typeName string, data map[string]any, keys map[string]string) (*entity.Entity, error) {
	return r.createIn(r.target(id, typeName)).Create(id, typeName, data, keys)
}

// CreateWithTypes is Create with a bracket type list.
func (r *Router) CreateWithTypes(id string, types []string, data map[string]any, keys map[string]string) (*entity.Entity, error) {
	return r.createIn(r.target(id, first(types))).CreateWithTypes(id, types, data, keys)
}

// createIn picks the store to create in, falling back to the global one.
func (r *Router) createIn(store entity.Store) entity.Store {
	if store != nil {
		return store
	}
	return r.world
}

// target resolves the placement policy to a store.
func (r *Router) target(id, typeName string) entity.Store {
	r.mu.RLock()
	pick := r.pick
	r.mu.RUnlock()
	if pick == nil {
		return nil
	}
	owner := pick(id, typeName)
	if owner == "" {
		return nil
	}
	return r.storeFor(owner)
}

// Delete removes the entity from whichever store has it.
func (r *Router) Delete(id string) bool {
	for _, entityID := range r.Entities() {
		store := r.OwnOf(entityID)
		if store != nil && store.Get(id) != nil {
			return store.Delete(id)
		}
	}
	if r.world != nil {
		return r.world.Delete(id)
	}
	return false
}

// AddTemplate writes to the global store: 模板是共享定义。
func (r *Router) AddTemplate(typeName string, data map[string]any) {
	if r.world != nil {
		r.world.AddTemplate(typeName, data)
	}
}

// GetTemplate reads from the global store.
func (r *Router) GetTemplate(typeName string) map[string]any {
	if r.world == nil {
		return nil
	}
	return r.world.GetTemplate(typeName)
}

// WithTemplate runs fn on the global store's template.
func (r *Router) WithTemplate(typeName string, fn func(map[string]any)) bool {
	if r.world == nil {
		return false
	}
	return r.world.WithTemplate(typeName, fn)
}

// HasTemplate reads from the global store.
func (r *Router) HasTemplate(typeName string) bool {
	return r.world != nil && r.world.HasTemplate(typeName)
}

// ListTemplates reads from the global store.
func (r *Router) ListTemplates() []string {
	if r.world == nil {
		return nil
	}
	return r.world.ListTemplates()
}

// RemoveTemplate removes from the global store.
func (r *Router) RemoveTemplate(typeName string) bool {
	return r.world != nil && r.world.RemoveTemplate(typeName)
}

// SetTemplateParents writes to the global store.
func (r *Router) SetTemplateParents(typeName string, parents []string) {
	if r.world != nil {
		r.world.SetTemplateParents(typeName, parents)
	}
}

// GetTemplateParents reads from the global store.
func (r *Router) GetTemplateParents(typeName string) []string {
	if r.world == nil {
		return nil
	}
	return r.world.GetTemplateParents(typeName)
}

// TemplateParentsSnapshot reads from the global store.
func (r *Router) TemplateParentsSnapshot() map[string][]string {
	if r.world == nil {
		return nil
	}
	return r.world.TemplateParentsSnapshot()
}

// ResolveOrder reads from the global store.
func (r *Router) ResolveOrder(typeName string) []string {
	if r.world == nil {
		return []string{typeName}
	}
	return r.world.ResolveOrder(typeName)
}

// Ancestors reads from the global store.
func (r *Router) Ancestors(typeName string) []string {
	order := r.ResolveOrder(typeName)
	if len(order) <= 1 {
		return nil
	}
	return order[:len(order)-1]
}

// ComposeDefaults merges over the global store's templates.
func (r *Router) ComposeDefaults(typeNames []string, body map[string]any) map[string]any {
	if r.world == nil {
		return body
	}
	return r.world.ComposeDefaults(typeNames, body)
}

// Save flushes every store: 每实体一库之后，Save 就是「全部落盘」。
func (r *Router) Save() error { return r.SaveAll() }

// FileSystem is the global store's scope; 侧车文件跟着全局库走。
func (r *Router) FileSystem() vfs.FS {
	if r.world == nil {
		return nil
	}
	return r.world.FileSystem()
}

// SetOnCreate chains the hook onto every store, 因为新建可能落在任意一个库。
func (r *Router) SetOnCreate(hook func(*entity.Entity)) {
	r.mu.Lock()
	r.onCreate = hook
	ids := make([]string, 0, len(r.own))
	for entityID := range r.own {
		ids = append(ids, entityID)
	}
	r.mu.Unlock()
	if r.world != nil {
		r.world.SetOnCreate(hook)
	}
	sort.Strings(ids)
	for _, entityID := range ids {
		if store := r.OwnOf(entityID); store != nil {
			store.SetOnCreate(hook)
		}
	}
}

// OnCreate reports the hook installed through SetOnCreate.
func (r *Router) OnCreate() func(*entity.Entity) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.onCreate
}

// Attach also chains the current creation hook onto the new store.
func (r *Router) attachHook(store entity.Store) {
	r.mu.RLock()
	hook := r.onCreate
	r.mu.RUnlock()
	if hook != nil && store != nil {
		store.SetOnCreate(hook)
	}
}

// first returns the first element or "".
func first(items []string) string {
	if len(items) == 0 {
		return ""
	}
	return items[0]
}

var _ entity.Store = (*Router)(nil)
var _ = sync.Mutex{}

// SaveTemplateFile forwards to the global store: 模板的 sidecar 文件属于全局库。
func (r *Router) SaveTemplateFile(typeName string) error {
	if persister, ok := r.world.(entity.TemplatePersister); ok {
		return persister.SaveTemplateFile(typeName)
	}
	return nil
}

// DeleteTemplateFile forwards to the global store.
func (r *Router) DeleteTemplateFile(typeName string) error {
	if persister, ok := r.world.(entity.TemplatePersister); ok {
		return persister.DeleteTemplateFile(typeName)
	}
	return nil
}

// Templates forwards to the global store's template map.
func (r *Router) Templates() map[string]map[string]any {
	if lister, ok := r.world.(entity.TemplateLister); ok {
		return lister.Templates()
	}
	return nil
}
