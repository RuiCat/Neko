// storeapi.go defines the storage interface the rest of the engine programs
// against. The concrete *Store implements it; a database-backed implementation
// (see docs/architecture/architecture-restructure.md §6) implements the same interface.
//
// Why one interface rather than several small ones: every caller that needs the
// store at all needs the same three things — read an entity, enumerate
// entities, mutate state. Splitting further produced 8 interfaces with one user
// each, which is more ceremony than it is worth. When the database work lands,
// the pieces that genuinely differ (template persistence, VFS-backed script
// files) get their own interfaces.
package entity

import "github.com/RuiCat/Neko/vfs"

// Store is everything the engine, the function interpreter, the event bridge
// and the script registry need from storage.
//
// Not included on purpose: Load/MigrateUserEntities (lifecycle, owned by the
// process that opened the store). Template *file* helpers are also excluded —
// SaveTemplateFile/DeleteTemplateFile are JSON-backend details, so a database
// backend will not have them; callers that need them ask for TemplatePersister.
type Store interface {
	// Read
	Get(id string) *Entity
	GetOrRaise(id string) (*Entity, error)
	ListAll() []*Entity
	Count() int
	QuerySelector(sel Selector) []*Entity
	Query(query string) ([]*Entity, error)
	QueryByKey(key, value string) []*Entity
	EntityMatches(sel Selector, ent *Entity) bool

	// Mutate
	Create(id, typeName string, data map[string]any, keys map[string]string) (*Entity, error)
	CreateWithTypes(id string, types []string, data map[string]any, keys map[string]string) (*Entity, error)
	Delete(id string) bool

	// Templates
	AddTemplate(typeName string, data map[string]any)
	GetTemplate(typeName string) map[string]any
	WithTemplate(typeName string, fn func(map[string]any)) bool
	HasTemplate(typeName string) bool
	ListTemplates() []string
	RemoveTemplate(typeName string) bool
	SetTemplateParents(typeName string, parents []string)
	GetTemplateParents(typeName string) []string
	TemplateParentsSnapshot() map[string][]string
	ResolveOrder(typeName string) []string
	// Ancestors is the composition chain without re-resolving; used by content
	// import to decide whether a type already carries a template.
	Ancestors(typeName string) []string
	// ComposeDefaults merges a type chain onto a body (used by content import).
	ComposeDefaults(typeNames []string, body map[string]any) map[string]any

	// Persistence the engine triggers after a mutation.
	Save() error

	// FileSystem is the scope this store lives in, so callers that need to write
	// alongside it (logs, snapshots) use the same tree.
	FileSystem() vfs.FS

	// Creation hook. It is a method rather than an exported field so the whole
	// surface stays one interface: the event bridge, the monitor and the
	// fallback-room placer each chain onto it at wiring time.
	SetOnCreate(hook func(*Entity))
	OnCreate() func(*Entity)
}

// TemplatePersister is the JSON-backend template sidecar writer. Kept separate
// because a database backend stores templates in the database and cannot
// implement it; code that must work with both asks for Store only.
type TemplatePersister interface {
	SaveTemplateFile(typeName string) error
	DeleteTemplateFile(typeName string) error
}

// TemplateLister exposes the whole template map. Separate from Store because it
// hands out the backing map — only consistency scans need that.
type TemplateLister interface {
	Templates() map[string]map[string]any
	TemplateParentsSnapshot() map[string][]string
}

// MemStore must always satisfy Store. A compile-time assertion here means the
// interface cannot drift from the implementation silently — for example when
// someone adds a method to the interface but forgets MemStore, or changes a
// signature.
var _ Store = (*MemStore)(nil)
