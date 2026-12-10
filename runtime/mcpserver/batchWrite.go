package mcpserver

// 跨实体的原子批写。
//
// 为什么需要：`entity_state_set` 一次只认一个实体。要同时给猫猫和梦梦设值
// （比如「两人一起被叫醒」），只能调两次——两次之间引擎可能推进一次 tick，
// 第二个角色的写入就落在一个已经变过的状态上。观测流里看到的就是
// 「改了一半」的样子。
//
// 这里的口径是「先全部校验、再全部写入」：
//
//	pass 1  逐条校验（实体存在、路径合法、值在模板范围内）。任何一条不过，
//	        整批放弃，零写入。
//	pass 2  持着状态锁把全部条目写下去。
//
// **跨库不是磁盘级原子。** 多实体凭据下，不同实体可能住在不同的库
// （各自的工作区），Save 是逐库落盘的。能做到的是「校验全过才动手」，
// 以及「写入期间没有 tick 插进来」——后者是实际会出问题的那一半。

import (
	"fmt"
	"sort"
	"strings"

	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/neko/observation"
)

// BatchWriteEntry 是一条写入。
type BatchWriteEntry struct {
	// Entity 是目标实体 id。
	Entity string `json:"entity"`
	// Path 是点分路径。
	Path string `json:"path"`
	// Value 是值。
	Value any `json:"value"`
}

// BatchWritePlan 是校验通过后的写入计划（未执行）。
type BatchWritePlan struct {
	// Entries 是按 (entity, path) 排序后的写入。
	Entries []BatchWriteEntry
	// Stores 是这次要落盘的库（去重）。
	Stores []entity.Store
}

// ValidateBatch 只校验，不写。
//
// bound 是这条连接绑定的实体集合（nil 表示不限制，如管理凭据）。
//
// 返回的计划里已经把值按模板 clamp 过了——调用方拿到的就是**将要写入的
// 实际值**，dryRun 才有意义。
func (s *Server) ValidateBatch(entries []BatchWriteEntry, bound func(string) bool) (BatchWritePlan, error) {
	if len(entries) == 0 {
		return BatchWritePlan{}, fmt.Errorf("entries 为空")
	}
	if len(entries) > MAX_BATCH_WRITE {
		return BatchWritePlan{}, fmt.Errorf("一次最多写 %d 条，收到 %d 条", MAX_BATCH_WRITE, len(entries))
	}

	plan := BatchWritePlan{Entries: make([]BatchWriteEntry, 0, len(entries))}
	seen := map[string]bool{}
	// storeCache 按实体 id 记解析出来的库，顺带按库去重。
	storeCache := map[string]entity.Store{}
	stores := make([]entity.Store, 0, 2)

	for _, entry := range entries {
		id := strings.TrimSpace(entry.Entity)
		path := strings.TrimSpace(entry.Path)
		if id == "" {
			return BatchWritePlan{}, fmt.Errorf("有一条缺少 entity")
		}
		if path == "" {
			return BatchWritePlan{}, fmt.Errorf("%s: 有一条缺少 path", id)
		}
		// 同一条路径在一个批次里出现两次：后者覆盖前者只会让人困惑，
		// 直接拒掉，让调用方自己决定留哪条。
		key := id + "\x00" + path
		if seen[key] {
			return BatchWritePlan{}, fmt.Errorf("%s 的 %s 在同一批次里出现了两次", id, path)
		}
		seen[key] = true

		store, ok := storeCache[id]
		if !ok {
			store = s.storeForID(id)
			storeCache[id] = store
		}
		// 先判可见性：没绑定却存在的实体若走到下面，错误会说「实体不存在」，
		// 而调用方明明能读到它——自相矛盾，排查时极其误导（fileapi 那次
		// 就是这个坑）。绑定了才允许写。
		if bound != nil && !bound(id) {
			return BatchWritePlan{}, fmt.Errorf(
				"凭据没有绑定实体 '%s'：批写会落到本凭据的默认库上，拒绝执行。"+
					"要写它就把它加进凭据的 entities；只写自己的实体就去掉这一条", id)
		}
		ent := store.Get(id)
		if ent == nil {
			return BatchWritePlan{}, fmt.Errorf("%w: '%s'", ErrEntityMissing, id)
		}

		value := entry.Value
		if s.machine != nil {
			validated, err := s.machine.ValidateWrite(ent, path, value)
			if err != nil {
				return BatchWritePlan{}, fmt.Errorf("%w: %s: %s: %s", ErrPathInvalid, id, path, err)
			}
			value = validated
		}
		plan.Entries = append(plan.Entries, BatchWriteEntry{Entity: id, Path: path, Value: value})

		if !containsStore(stores, store) {
			stores = append(stores, store)
		}
	}
	sort.Slice(plan.Entries, func(i, j int) bool {
		if plan.Entries[i].Entity != plan.Entries[j].Entity {
			return plan.Entries[i].Entity < plan.Entries[j].Entity
		}
		return plan.Entries[i].Path < plan.Entries[j].Path
	})
	plan.Stores = stores
	return plan, nil
}

// ApplyBatch 执行一份已校验的计划。
//
// 持着状态锁把全部条目写完再落盘：写入期间 tick 进不来，这是「不被插队」
// 的实际含义。
func (s *Server) ApplyBatch(plan BatchWritePlan) ([]observation.Change, error) {
	changes := make([]observation.Change, 0, len(plan.Entries))
	err := s.WithStateWrite(func() error {
		for _, entry := range plan.Entries {
			store := s.storeForID(entry.Entity)
			ent := store.Get(entry.Entity)
			if ent == nil {
				return fmt.Errorf("%w: '%s'", ErrEntityMissing, entry.Entity)
			}
			from, _ := ent.Get(entry.Path)
			if err := ent.Set(entry.Path, entry.Value); err != nil {
				return fmt.Errorf("%w: %s: %s: %s", ErrPathInvalid, entry.Entity, entry.Path, err)
			}
			changes = append(changes, observation.Change{
				Path: entry.Path, From: from, To: entry.Value,
			})
		}
		for _, store := range plan.Stores {
			if err := store.Save(); err != nil {
				return fmt.Errorf("保存失败: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return changes, nil
}

// storeForID 是按实体 id 解析库。
//
// 与 storeFor(ctx, id) 的区别：这里不需要 ctx，因为批量工具在**校验阶段**
// 就得知道每条落在哪个库（要判断实体存不存在）。principal 的绑定关系在
// ctx 里，所以这个函数直接用 s.store 兜底并让调用方保证 id 可见——
// 真正的可见性检查在工具层用 storeFor 做一次。
func (s *Server) storeForID(id string) entity.Store {
	if s.router == nil {
		return s.store
	}
	return s.router.View(id)
}

// containsStore 判断库里是否已有这个库（Store 是接口，底层都是指针，可直接比）。
func containsStore(stores []entity.Store, want entity.Store) bool {
	for _, store := range stores {
		if store == want {
			return true
		}
	}
	return false
}

// MAX_BATCH_WRITE 是单次批写的条数上限。
//
// 一个角色完整快照有 1259 条路径，但那是还原（snapshot_restore）的活；
// 手写批写超过几百条基本是「本该用还原却在手搓」，设个上限拦住。
const MAX_BATCH_WRITE = 1000

// BatchResult 是批写的结果（工具层回显用）。
type BatchResult struct {
	Written  int              `json:"written"`
	Entities []string         `json:"entities"`
	Writes   []map[string]any `json:"writes"`
}
