package router

import (
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"sync"

	"github.com/RuiCat/Neko/neko/entity"
)

// ErrCrossEntityRead marks a read of another entity's own store. 按实体隔离的
// 意义就在这里：猫猫不该能翻梦梦的身体数据。跨实体可见的只有全局库里的东西
// （场景、世界、物品账本）。
var ErrCrossEntityRead = errors.New("router: 跨实体读取被拒绝")

// Router resolves entityID → the two stores that make up its view.
type Router struct {
	mu       sync.RWMutex
	world    entity.Store
	own      map[string]entity.Store
	pick     CreateIn
	open     func(entityID string) (entity.Store, error)
	onCreate func(*entity.Entity)
}

// New builds a router over one global store.
func New(world entity.Store) *Router {
	return &Router{world: world, own: map[string]entity.Store{}}
}

// Attach registers (or replaces) one entity's own store.
func (r *Router) Attach(entityID string, store entity.Store) {
	r.mu.Lock()
	r.own[entityID] = store
	r.mu.Unlock()
	r.attachHook(store)
}

// entityNotFound is the shared not-found error.
func entityNotFound(id string) error {
	return fmt.Errorf("%w: 实体 '%s'", fs.ErrNotExist, id)
}

// Detach removes one entity's store.
func (r *Router) Detach(entityID string) {
	r.mu.Lock()
	delete(r.own, entityID)
	r.mu.Unlock()
}

// World returns the global store.
func (r *Router) World() entity.Store { return r.world }

// OwnOf returns the entity's own store, or nil when it has none.
func (r *Router) OwnOf(entityID string) entity.Store {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.own[entityID]
}

// Entities returns the ids that have their own store, sorted.
func (r *Router) Entities() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.own))
	for id := range r.own {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// View returns the merged store one entity sees: its own first, then the global
// store for anything it does not define.
func (r *Router) View(entityID string) entity.Store {
	r.mu.RLock()
	own, hasOwn := r.own[entityID]
	r.mu.RUnlock()
	if !hasOwn {
		// 没有自己的库时只能看全局库——新角色、还没物化数据的场景都走这条。
		return &view{primary: r.world, secondary: nil, entityID: entityID, router: r}
	}
	return &view{primary: own, secondary: r.world, entityID: entityID, router: r}
}

// Resolve reports which store owns one entity from the given viewpoint: "own",
// "world", or "" when neither has it.
func (r *Router) Resolve(viewpoint, lookup string) (string, entity.Store) {
	if own := r.OwnOf(viewpoint); own != nil {
		if own.Get(lookup) != nil {
			return "own", own
		}
	}
	if r.world != nil && r.world.Get(lookup) != nil {
		return "world", r.world
	}
	return "", nil
}

// SaveAll flushes every store once: the global store, then each entity store.
func (r *Router) SaveAll() error {
	if r.world != nil {
		if err := r.world.Save(); err != nil {
			return fmt.Errorf("全局库保存失败: %w", err)
		}
	}
	r.mu.RLock()
	ids := make([]string, 0, len(r.own))
	for id := range r.own {
		ids = append(ids, id)
	}
	r.mu.RUnlock()
	sort.Strings(ids)
	for _, id := range ids {
		store := r.OwnOf(id)
		if store == nil {
			continue
		}
		if err := store.Save(); err != nil {
			return fmt.Errorf("实体库 %q 保存失败: %w", id, err)
		}
	}
	return nil
}
