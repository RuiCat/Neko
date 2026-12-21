// view.go is the merged read/write surface one entity sees.
//
// 三条规则（docs/architecture/architecture-restructure.md §6.2）：
//
//  1. 读：实体库优先，读不到回落全局库；
//  2. 写：只在实体库有的实体上写自己的；全局库的实体只能由引擎写
//     （场景在场同步、世界时钟），业务调用方写它会被拒绝；
//  3. 跨实体读：另一个角色自己的实体不可见（ErrCrossEntityRead），
//     全局库里的东西（场景/世界/物品）照常可见。
//
// 引擎看到的仍然是一个 entity.Store，路由全在这里面。
package router

import (
	"errors"
	"sort"

	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/vfs"
)

// view merges one entity's own store with the global store.
type view struct {
	primary   entity.Store
	secondary entity.Store
	entityID  string
	router    *Router
}

// --- 读：先自己，后全局 ---

// Get returns the entity from the own store first, then the global store.
func (v *view) Get(id string) *entity.Entity {
	if ent := v.primary.Get(id); ent != nil {
		return ent
	}
	if v.secondary != nil {
		return v.secondary.Get(id)
	}
	return nil
}

// GetOrRaise is Get with an error.
func (v *view) GetOrRaise(id string) (*entity.Entity, error) {
	if ent := v.Get(id); ent != nil {
		return ent, nil
	}
	return nil, ErrCrossEntityRead
}

// ListAll merges both stores. 同名以自己为准（那说明数据有问题，但读不该炸）。
func (v *view) ListAll() []*entity.Entity {
	seen := map[string]bool{}
	out := []*entity.Entity{}
	for _, ent := range v.primary.ListAll() {
		seen[ent.ID] = true
		out = append(out, ent)
	}
	if v.secondary != nil {
		for _, ent := range v.secondary.ListAll() {
			if seen[ent.ID] {
				continue
			}
			out = append(out, ent)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Count reports the merged entity count.
func (v *view) Count() int { return len(v.ListAll()) }

// QuerySelector filters the merged list.
func (v *view) QuerySelector(sel entity.Selector) []*entity.Entity {
	var out []*entity.Entity
	for _, ent := range v.ListAll() {
		if v.EntityMatches(sel, ent) {
			out = append(out, ent)
		}
	}
	return out
}

// Query 在两个库里都查，合并去重。
//
// 早先这里只查 primary（自己的库），注释却写着「委托给拥有它的库」——
// 两者不符。后果是绑定连接查不到任何全局实体：entity_state_get 能读
// 客厅/世界，entity_query 却返回 0，非常难查。
//
// 合并去重而不是「按 id 判断该查哪个库」：query 可能是类型通配
// （`场景[*]`）或字段匹配，这类没有唯一的归属库，必须两边都查。
func (v *view) Query(query string) ([]*entity.Entity, error) {
	out, err := v.primary.Query(query)
	if err != nil {
		return nil, err
	}
	if v.secondary == nil {
		return out, nil
	}
	extra, err := v.secondary.Query(query)
	if err != nil {
		// 全局库查失败不该让整次查询失败：自己的结果已经拿到了。
		return out, nil
	}
	for _, ent := range extra {
		if !containsEntity(out, ent.ID) {
			out = append(out, ent)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// QueryByKey delegates to the own store, then the global one.
func (v *view) QueryByKey(key, value string) []*entity.Entity {
	out := v.primary.QueryByKey(key, value)
	if v.secondary != nil {
		for _, ent := range v.secondary.QueryByKey(key, value) {
			if !containsEntity(out, ent.ID) {
				out = append(out, ent)
			}
		}
	}
	return out
}

// EntityMatches reports whether an entity satisfies a selector, using the
// primary store's template graph.
func (v *view) EntityMatches(sel entity.Selector, ent *entity.Entity) bool {
	return v.primary.EntityMatches(sel, ent)
}

// --- 写：只动自己的 ---

// Create 走 router 的放置策略，而不是直接落到 primary。
//
// 直接写 primary 的后果：一个绑定在「角色:猫猫」视图上的凭据新建
// 「角色:梦梦」，会把她建进**猫猫的库**（或全局库），永远不会产生
// 梦梦自己的库。实测新建的角色因此没有独立数据库，所有数据挤在全局库。
//
// 放置策略（Router.pick → isGlobalEntity）才是「新实体该放哪」的唯一答案：
// 它按类型链判断是不是角色，是就给它开一个新库并复制模板。
func (v *view) Create(id, typeName string, data map[string]any, keys map[string]string) (*entity.Entity, error) {
	if v.router != nil {
		return v.router.Create(id, typeName, data, keys)
	}
	return v.primary.Create(id, typeName, data, keys)
}

// CreateWithTypes is Create with a bracket type list.
func (v *view) CreateWithTypes(id string, types []string, data map[string]any, keys map[string]string) (*entity.Entity, error) {
	if v.router != nil {
		return v.router.CreateWithTypes(id, types, data, keys)
	}
	return v.primary.CreateWithTypes(id, types, data, keys)
}

// Delete only deletes from the own store: 全局库里的世界/场景不该被一个角色的
// 视图删掉。
func (v *view) Delete(id string) bool { return v.primary.Delete(id) }

// --- 模板：全局库是权威，实体库可以覆盖 ---

// AddTemplate writes to the primary store (模板是脚本层的，跟着实体库走).
func (v *view) AddTemplate(typeName string, data map[string]any) {
	v.primary.AddTemplate(typeName, data)
}

// GetTemplate prefers the own store, then the global one.
func (v *view) GetTemplate(typeName string) map[string]any {
	if template := v.primary.GetTemplate(typeName); template != nil {
		return template
	}
	if v.secondary != nil {
		return v.secondary.GetTemplate(typeName)
	}
	return nil
}

// WithTemplate runs fn over whichever store has the template.
func (v *view) WithTemplate(typeName string, fn func(map[string]any)) bool {
	if v.primary.WithTemplate(typeName, fn) {
		return true
	}
	if v.secondary != nil {
		return v.secondary.WithTemplate(typeName, fn)
	}
	return false
}

// HasTemplate reports whether either store has it.
func (v *view) HasTemplate(typeName string) bool {
	if v.primary.HasTemplate(typeName) {
		return true
	}
	return v.secondary != nil && v.secondary.HasTemplate(typeName)
}

// ListTemplates merges both lists.
func (v *view) ListTemplates() []string {
	seen := map[string]bool{}
	out := []string{}
	for _, name := range v.primary.ListTemplates() {
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	if v.secondary != nil {
		for _, name := range v.secondary.ListTemplates() {
			if !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
	}
	sort.Strings(out)
	return out
}

// RemoveTemplate removes from the primary store.
func (v *view) RemoveTemplate(typeName string) bool {
	return v.primary.RemoveTemplate(typeName)
}

// SetTemplateParents writes to the primary store.
func (v *view) SetTemplateParents(typeName string, parents []string) {
	v.primary.SetTemplateParents(typeName, parents)
}

// GetTemplateParents prefers the own store.
func (v *view) GetTemplateParents(typeName string) []string {
	if parents := v.primary.GetTemplateParents(typeName); len(parents) > 0 {
		return parents
	}
	if v.secondary != nil {
		return v.secondary.GetTemplateParents(typeName)
	}
	return nil
}

// TemplateParentsSnapshot merges both parent tables.
func (v *view) TemplateParentsSnapshot() map[string][]string {
	out := map[string][]string{}
	if v.secondary != nil {
		for name, parents := range v.secondary.TemplateParentsSnapshot() {
			out[name] = parents
		}
	}
	for name, parents := range v.primary.TemplateParentsSnapshot() {
		out[name] = parents
	}
	return out
}

// ResolveOrder prefers the own store; 回落全局库.
func (v *view) ResolveOrder(typeName string) []string {
	if order := v.primary.ResolveOrder(typeName); len(order) > 0 {
		if v.primary.HasTemplate(typeName) || len(order) > 1 {
			return order
		}
	}
	if v.secondary != nil && v.secondary.HasTemplate(typeName) {
		return v.secondary.ResolveOrder(typeName)
	}
	return v.primary.ResolveOrder(typeName)
}

// Ancestors mirrors ResolveOrder.
func (v *view) Ancestors(typeName string) []string {
	order := v.ResolveOrder(typeName)
	if len(order) <= 1 {
		return nil
	}
	return order[:len(order)-1]
}

// ComposeDefaults merges a type chain over both stores' templates.
func (v *view) ComposeDefaults(typeNames []string, body map[string]any) map[string]any {
	merged := map[string]any{}
	for _, typeName := range typeNames {
		for _, name := range v.ResolveOrder(typeName) {
			if template := v.GetTemplate(name); template != nil {
				merged = entity.DeepMerge(merged, template)
			}
		}
	}
	if body != nil {
		merged = entity.DeepMerge(merged, body)
	}
	return merged
}

// --- 生命周期 ---

// Save flushes the primary store; the global store is saved by Router.SaveAll.
// Save 保存两个库。
//
// 只存 primary 是个会丢数据的 bug：视图的 Get 会落到全局库，写也是直接
// 写全局库里的实体对象（内存），但保存只走 primary —— 于是
// **对全局实体（苹果/场景/世界）的改动全部在重启后丢失**。
//
// 表现极具迷惑性：`entity_state_set` 返回 ok、立刻读回是新值、数据库里
// 却是旧值。实测给苹果写 `食物.饱腹=20`，重启后变回 0，
// 而「吃苹果不顶饿」的真正原因就是这个。
func (v *view) Save() error {
	if err := v.primary.Save(); err != nil {
		return err
	}
	if v.secondary != nil {
		return v.secondary.Save()
	}
	return nil
}

// FileSystem is the primary store's file scope.
func (v *view) FileSystem() vfs.FS { return v.primary.FileSystem() }

// SetOnCreate chains onto the primary store's creation hook.
func (v *view) SetOnCreate(hook func(*entity.Entity)) { v.primary.SetOnCreate(hook) }

// OnCreate reads the primary store's creation hook.
func (v *view) OnCreate() func(*entity.Entity) { return v.primary.OnCreate() }

// containsEntity reports whether id is already in the list.
func containsEntity(list []*entity.Entity, id string) bool {
	for _, ent := range list {
		if ent.ID == id {
			return true
		}
	}
	return false
}

var _ entity.Store = (*view)(nil)
var _ = errors.Is
