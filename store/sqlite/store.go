// store.go implements entity.Store on top of a SQLite database.
//
// 设计要点：
//   - 内存里保留一份 *entity.Entity 缓存，读写都先过它。引擎的 Tick 是热路径，
//     每次字段读写都打数据库会把一个 tick 变成上千次查询。
//   - 写操作同时改内存与数据库（同一事务里），Save() 因此可以只做 flush。
//   - 模板以 JSON 整块存：模板只在 apply 脚本时变化，不是热路径。
package sqlite

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"sort"
	"strings"
	"sync"

	"github.com/RuiCat/Neko/config"
	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/vfs"
)

// Store is one database holding entities and templates.
type Store struct {
	db *DB

	mu        sync.RWMutex
	entities  map[string]*entity.Entity
	templates map[string]map[string]any
	parents   map[string][]string
	order     map[string][]string
	loaded    bool

	onCreate func(*entity.Entity)
	// fs is the file-system scope this store lives in. The database backend has
	// no files, so it hands back a read-only empty tree; callers that need real
	// files pass their own.
	fs vfs.FS
}

// Open opens (or creates) one database file and loads it.
func Open(path string) (*Store, error) {
	db, err := openDB(path)
	if err != nil {
		return nil, err
	}
	store := &Store{
		db:        db,
		entities:  map[string]*entity.Entity{},
		templates: map[string]map[string]any{},
		parents:   map[string][]string{},
		order:     map[string][]string{},
	}
	if err := store.seedDomainCatalog(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := store.Load(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

// Close releases the database handle.
func (s *Store) Close() error { return s.db.Close() }

// Path reports the database file.
func (s *Store) Path() string { return s.db.Path() }

// Load reads templates and entities into memory.
func (s *Store) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return err
	}
	// 碎片整理放在加载之后、业务开跑之前。
	//
	// Save 是全量重写（DELETE 全部 + INSERT），而 sqlite 的 DELETE 只把页
	// 放进 freelist、不还给操作系统。一次大字段被清掉之后，那个空洞会
	// 一直占着文件——实测一个角色库 7.4 MB 里只有 1.1 MB 是真实数据
	// （freelist 1520/1801 页，84%），源头是曾经涨到 5 MB 的肠道内容列表。
	//
	// 放在启动时而不是运行中：VACUUM 要独占数据库并重写整个文件，
	// 在 tick 里做会卡住几十秒。启动时做一次，代价可以接受。
	s.vacuumIfFragmentedLocked()
	return nil
}

// vacuumIfFragmentedLocked 在空闲页占比过高时整理数据库。
//
// 阈值 30%：正常运行时 Save 的「全删再插」也会产生一些空闲页（因为各实体的
// 字段数在变），30% 以下不值得付一次全文件重写的代价。
// 库小于 1 MB 也不做——省下的空间不值那个时间。
func (s *Store) vacuumIfFragmentedLocked() {
	if s.db == nil || s.db.sql == nil {
		return
	}
	var pageCount, freeCount, pageSize int64
	if err := s.db.sql.QueryRow(`PRAGMA page_count`).Scan(&pageCount); err != nil {
		return
	}
	if err := s.db.sql.QueryRow(`PRAGMA freelist_count`).Scan(&freeCount); err != nil {
		return
	}
	if err := s.db.sql.QueryRow(`PRAGMA page_size`).Scan(&pageSize); err != nil {
		return
	}
	if pageCount == 0 {
		return
	}
	sizeBytes := pageCount * pageSize
	freeRatio := float64(freeCount) / float64(pageCount)
	if sizeBytes < 1<<20 || freeRatio < 0.3 {
		return
	}
	before := sizeBytes
	if _, err := s.db.sql.Exec(`VACUUM`); err != nil {
		log.Printf("astrbox: 数据库整理失败（继续运行）: %v", err)
		return
	}
	if err := s.db.sql.QueryRow(`PRAGMA page_count`).Scan(&pageCount); err != nil {
		return
	}
	after := pageCount * pageSize
	log.Printf("astrbox: 数据库整理 %d KB → %d KB（空闲页 %.0f%%）",
		before/1024, after/1024, freeRatio*100)
}

func (s *Store) loadLocked() error {
	s.entities = map[string]*entity.Entity{}
	s.templates = map[string]map[string]any{}
	s.parents = map[string][]string{}
	s.order = map[string][]string{}

	if err := s.loadTemplatesLocked(); err != nil {
		return err
	}
	if err := s.loadEntitiesLocked(); err != nil {
		return err
	}
	s.loaded = true
	return nil
}

func (s *Store) loadTemplatesLocked() error {
	rows, err := s.db.sql.Query(`SELECT name, data, parents FROM template`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name, data, parents string
		if err := rows.Scan(&name, &data, &parents); err != nil {
			return err
		}
		var template map[string]any
		if err := json.Unmarshal([]byte(data), &template); err != nil {
			continue
		}
		s.templates[name] = template
		var parentList []string
		if err := json.Unmarshal([]byte(parents), &parentList); err == nil && len(parentList) > 0 {
			s.parents[name] = parentList
		}
	}
	return rows.Err()
}

func (s *Store) loadEntitiesLocked() error {
	rows, err := s.db.sql.Query(`SELECT id, type, types FROM entity`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type row struct{ id, typeName, types string }
	var list []row
	for rows.Next() {
		var item row
		if err := rows.Scan(&item.id, &item.typeName, &item.types); err != nil {
			return err
		}
		list = append(list, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, item := range list {
		var types []string
		if item.types != "" {
			_ = json.Unmarshal([]byte(item.types), &types)
		}
		ent, err := entity.CreateEntityWithTypes(item.id, types, s.templates, s.parents, nil, nil)
		if err != nil {
			// 类型链缺失（模板还没入库）时不阻塞加载：实体仍然存在，只是没有模板默认值。
			//
			// Data 必须初始化成空 map 而不是留 nil：紧接着的
			// attachFieldsLocked 会把库里的字段写回这个实体，nil map 写不进去
			// （会 panic）。这也是「一个模板缺失不该让整个服务起不来」的底线。
			ent = &entity.Entity{ID: item.id, Type: item.typeName, Data: map[string]any{}}
		}
		if err := s.attachFieldsLocked(ent); err != nil {
			return err
		}
		s.entities[item.id] = ent
	}
	return nil
}

// attachFieldsLocked overlays stored field values onto an entity by walking every
// domain sub-table. 拆表后没有「一张表查全部」的捷径，但域的数量是十几个、
// 每个域的查询走本表主键，比在大表上按 entity_id 扫更快。
func (s *Store) attachFieldsLocked(ent *entity.Entity) error {
	tables, err := fieldTableNames(s.db)
	if err != nil {
		return err
	}
	for _, table := range tables {
		if err := s.attachOneTable(ent, table); err != nil {
			return err
		}
	}
	return nil
}

// attachOneTable reads one domain sub-table for one entity.
func (s *Store) attachOneTable(ent *entity.Entity, table string) error {
	rows, err := s.db.sql.Query(
		`SELECT path, value FROM `+table+` WHERE entity_id = ?`, ent.ID,
	)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var path, raw string
		if err := rows.Scan(&path, &raw); err != nil {
			return err
		}
		var value any
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			continue
		}
		_ = ent.Set(path, value)
	}
	return rows.Err()
}

// Save flushes in-memory state to the database in one transaction.
//
// 内存是权威副本（引擎每 tick 改它），所以这里做的是整体覆盖而不是增量比对：
// 一次 tick 的写入量远大于一次全量落盘的成本，且覆盖写法不会漏掉任何字段。
func (s *Store) Save() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	return s.db.InTx(func(tx *sql.Tx) error {
		// 清空所有已登记的域子表。注意走 tx 版本：事务占着唯一连接，
		// 用 db 会自锁。
		tables, err := fieldTableNamesQuery(tx)
		if err != nil {
			return err
		}
		// 域目录一次读全，交给 insertFields 查表。
		//
		// 这原本是个 N+1：`insertFields` 对**每一个字段**调一次
		// `ensureDomain`（一次 SELECT），而一个角色有一千多个叶子字段 ——
		// 一次 tick 就是上千次查询。实测单次 tick 22 秒，几乎全花在这里。
		domains, err := loadDomainCatalog(tx)
		if err != nil {
			return err
		}
		for _, table := range tables {
			if _, err := tx.Exec(`DELETE FROM ` + table); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`DELETE FROM entity_key`); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM entity`); err != nil {
			return err
		}
		for id, ent := range s.entities {
			types, _ := json.Marshal(ent.Types)
			if _, err := tx.Exec(
				`INSERT INTO entity(id, type, types) VALUES(?, ?, ?)`,
				id, ent.Type, string(types),
			); err != nil {
				return err
			}
			if err := insertFields(tx, id, "", ent.Snapshot(), domains); err != nil {
				return err
			}
			for key, value := range ent.Keys {
				if _, err := tx.Exec(
					`INSERT INTO entity_key(entity_id, key, value) VALUES(?, ?, ?)`,
					id, key, value,
				); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// insertFields writes one entity's leaf values. Nested maps are flattened to
// dotted paths so a single field can be read or written without rewriting the
// whole document.
func insertFields(tx *sql.Tx, entityID, prefix string, data map[string]any, domains map[string]string) error {
	paths := make([]string, 0, len(data))
	for key := range data {
		paths = append(paths, key)
	}
	sort.Strings(paths)
	for _, key := range paths {
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}
		if key == "__annotations__" {
			continue
		}
		value := data[key]
		if child, ok := value.(map[string]any); ok && !isLeafMap(child) {
			if err := insertFields(tx, entityID, path, child, domains); err != nil {
				return err
			}
			continue
		}
		raw, err := json.Marshal(value)
		if err != nil {
			continue
		}
		// 按顶层域路由到自己的子表：表名来自域目录，不在代码里写死。
		// 目录里没有的域说明这张表还没登记过（模板没声明它），就地登记并建表——
		// 仍然是「由数据推导」，不是代码常量。
		domain := domainOf(path)
		table, known := domains[domain]
		if !known {
			// 只有真没登记过的域才走建表（每个域最多一次，不是每个字段一次）。
			var err error
			table, err = ensureDomain(tx, domain)
			if err != nil {
				return err
			}
			domains[domain] = table
		}
		if _, err := tx.Exec(
			`INSERT INTO `+table+`(entity_id, path, value) VALUES(?, ?, ?)
			 ON CONFLICT(entity_id, path) DO UPDATE SET value=excluded.value`,
			entityID, path, string(raw),
		); err != nil {
			return err
		}
	}
	return nil
}

// isLeafMap reports whether a map should be stored as one JSON value rather than
// flattened. 内容条目这类「列表里的映射」不属于这个分支（它们在 list 里），
// 这里只处理纯 map；空 map 当叶子，避免丢字段。
func isLeafMap(data map[string]any) bool { return len(data) == 0 }

// --- entity.Store 的读取面 ---

// Get returns one entity by id.
func (s *Store) Get(id string) *entity.Entity {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.entities[id]
}

// GetOrRaise returns one entity or fs.ErrNotExist.
func (s *Store) GetOrRaise(id string) (*entity.Entity, error) {
	ent := s.Get(id)
	if ent == nil {
		return nil, fmt.Errorf("%w: 实体 '%s'", fs.ErrNotExist, id)
	}
	return ent, nil
}

// ListAll returns every entity, sorted by id.
func (s *Store) ListAll() []*entity.Entity {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*entity.Entity, 0, len(s.entities))
	for _, ent := range s.entities {
		out = append(out, ent)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Count reports how many entities exist.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.entities)
}

// QuerySelector returns the entities matching one selector.
func (s *Store) QuerySelector(sel entity.Selector) []*entity.Entity {
	var out []*entity.Entity
	for _, ent := range s.ListAll() {
		if s.EntityMatches(sel, ent) {
			out = append(out, ent)
		}
	}
	return out
}

// EntityMatches reports whether an entity satisfies a selector. 分类 与祖先链
// 都参与匹配，所以 $[基础内核] 能命中任何组合了它的实体。
func (s *Store) EntityMatches(sel entity.Selector, ent *entity.Entity) bool {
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
	if sel.Kind == entity.SelectorTypeWildcard || sel.Kind == entity.SelectorByType {
		if sel.MatchesIDPath(ent.ID) || sel.MatchesPrefixedID(ent.ID) {
			return true
		}
	}
	return false
}

// Query supports id / type wildcard / key: / field=value queries.
func (s *Store) Query(query string) ([]*entity.Entity, error) {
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
		var out []*entity.Entity
		for _, ent := range s.ListAll() {
			if fmt.Sprint(ent.GetOrNone(path)) == value {
				out = append(out, ent)
			}
		}
		return out, nil
	}
	if sel, err := entity.ParseEntityRef(query); err == nil {
		return s.QuerySelector(sel), nil
	}
	matched := []*entity.Entity{}
	for _, ent := range s.ListAll() {
		if strings.Contains(ent.ID, query) {
			matched = append(matched, ent)
		}
	}
	return matched, nil
}

// QueryByKey returns entities whose key matches (empty value means "has key").
func (s *Store) QueryByKey(key, value string) []*entity.Entity {
	var out []*entity.Entity
	for _, ent := range s.ListAll() {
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

var _ entity.Store = (*Store)(nil)
var _ = errors.Is

// 编译期确认：sqlite.Store 满足注册表要求的组合接口。
var _ interface {
	entity.Store
	entity.TemplatePersister
	entity.TemplateLister
} = (*Store)(nil)
