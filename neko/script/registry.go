// Package registry applies, removes and replays .neko scripts with reference
// counting, persisting entries in scripts.json.
//
// 脚本分两层：全局脚本（scripts/，所有实体共享）与实体脚本（数据目录下，
// 单个实体私有）。隔离规则见 ownership.go，路径规则见 sourceScope.go。
//
// 这个文件只剩装配与查询：结构体、构造、列表、开关。
package registry

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/RuiCat/Neko/neko/diagnostics"
	"github.com/RuiCat/Neko/vfs"
)

// Registry owns the script entries and the source directory.
type Registry struct {
	mu        sync.Mutex
	sourcesMu sync.RWMutex
	store     RegistryStore
	engine    RegistryEngine
	// funcExistence 回答「这个函数名注册了吗」，供 apply 时的规则静态检查用。
	// 与 sink 分开：sink 是写入口，这里只需要读。
	funcExistence FuncExistence
	// fs is the scope scripts.json lives in.
	fs vfs.FS
	// scriptsFS is the scope script sources live in. Nil means "same as fs",
	// which is the common case; separating them lets the registry file stay in
	// the data directory while sources come from somewhere else.
	scriptsFS vfs.FS
	// registryPath is the scripts.json location within fs.
	registryPath string
	// scriptsDir is the source directory within fs ("" disables source writes).
	scriptsDir string
	// entityScriptsFS / entityScriptsRoot 决定实体脚本源落在哪。
	//
	// 实体脚本不进 scripts/（那是版本化的内核目录），而是跟实体库并列放在
	// 数据目录里：data/entities/<转义 id>/scripts/。这样删工作区、备份数据
	// 都不会误碰内核，实体脚本也不会被当成内核内容发布出去。
	//
	// 为 nil 时退回 scriptsDir 下的 entities/<id>/，单机与测试够用。
	entityScriptsFS   vfs.FS
	entityScriptsRoot string
	entries           map[string]*Entry
	order             []string
	sources           map[string]string
	sink              FunctionSink
	diagnostics       diagnostics.StoreAPI
}

var scriptNamePattern = regexp.MustCompile(`^[\p{L}\p{N}_-]+$`)

// New loads scripts.json and returns a registry.
func New(store RegistryStore, machine RegistryEngine, fs vfs.FS, registryPath, scriptsDir string) (*Registry, error) {
	reg := &Registry{
		store: store, engine: machine, fs: fs, scriptsFS: fs,
		registryPath: registryPath, scriptsDir: scriptsDir,
		entries: map[string]*Entry{},
	}
	if err := reg.load(); err != nil {
		return nil, err
	}
	reg.indexSources()
	return reg, nil
}

// List returns the sorted script names.
func (r *Registry) List() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.entries))
	for name := range r.entries {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Get returns one entry.
func (r *Registry) Get(name string) *Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.entries[name]
}

// SetFunctionSink wires @函数/@事件 registration (optional).
func (r *Registry) SetFunctionSink(sink FunctionSink) { r.sink = sink }

// SetFuncExistence wires the function table the rule linter asks about.
//
// 和 SetFunctionSink 分开：sink 是写入口（注册/注销函数），
// 这里只需要读（「这个函数名存在吗」）。混在一起会让测试很难只装一半。
func (r *Registry) SetFuncExistence(funcs FuncExistence) { r.funcExistence = funcs }

// SetDiagnostics wires the shared diagnostic store (optional).
func (r *Registry) SetDiagnostics(store diagnostics.StoreAPI) { r.diagnostics = store }

// SetScriptsFS points script source reads and writes at a different file-system
// scope than scripts.json. Call it right after New, before ReplayAll or
// BootstrapFromSources, when the sources do not live under the registry scope.
func (r *Registry) SetScriptsFS(fs vfs.FS) {
	r.mu.Lock()
	r.scriptsFS = fs
	r.mu.Unlock()
	// 源索引是按旧作用域建的，换作用域后必须重建，否则 ReplayAll 会按旧路径读。
	r.indexSources()
}

func validateName(name string) string {
	if strings.TrimSpace(name) == "" {
		return "脚本名不能为空"
	}
	if !scriptNamePattern.MatchString(name) {
		return fmt.Sprintf("非法脚本名 '%s'：仅允许字母数字下划线、中文与连字符", name)
	}
	return ""
}
