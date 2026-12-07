// Package registry applies, removes and replays .neko scripts with reference
// counting, persisting entries in scripts.json.
package registry

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/RuiCat/Neko/neko/diagnostics"
	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/neko/lang"
	"github.com/RuiCat/Neko/vfs"
)

// Entry is one persisted script registration.
type Entry struct {
	// Owner 是脚本归属：空表示全局脚本，否则是实体 id。
	//
	// 存在注册表里，是因为重启重放需要知道脚本该以谁的身份生效——
	// 规则带着 Owner 才会只作用于属主。
	Owner     string          `json:"owner,omitempty"`
	Hash      string          `json:"hash"`
	Templates map[string]int  `json:"templates"`
	Rules     map[string]int  `json:"rules"`
	Funcs     []string        `json:"funcs"`
	Events    []string        `json:"events"`
	FuncDefs  []FuncDefRecord `json:"func_defs"`
	EventDefs []neko.EventDef `json:"event_defs"`
}

// FuncDefRecord is the persisted form of a function definition. Params use the
// Python-compatible [[name, type], ...] encoding.
type FuncDefRecord struct {
	Name       string     `json:"name"`
	Params     [][]string `json:"params"`
	ReturnType string     `json:"return_type,omitempty"`
	Body       string     `json:"body"`
}

// ApplyError is a JSON-friendly error report.
type ApplyError struct {
	Severity string `json:"severity"`
	Line     int    `json:"line,omitempty"`
	Block    string `json:"block,omitempty"`
	Message  string `json:"message"`
	Hint     string `json:"fix_hint,omitempty"`
}

// ApplyResult mirrors the Python registry result shape.
type ApplyResult struct {
	OK bool `json:"ok"`
	// Owner 是这次应用的归属（""=全局），回给调用方是为了让「我到底改到
	// 哪一层」在结果里看得见，而不是靠推断。
	Owner    string        `json:"owner,omitempty"`
	Script   string        `json:"script"`
	Applied  AppliedCounts `json:"applied"`
	Removed  AppliedCounts `json:"removed"`
	Errors   []ApplyError  `json:"errors"`
	Warnings []ApplyError  `json:"warnings"`
	Noop     bool          `json:"noop"`
}

// AppliedCounts lists the names touched by an apply or remove.
type AppliedCounts struct {
	Templates []string `json:"templates"`
	Rules     []string `json:"rules"`
	Funcs     []string `json:"funcs,omitempty"`
	Events    []string `json:"events,omitempty"`
}

// FunctionSink is the event/function subsystem the registry feeds.
type FunctionSink interface {
	RegisterFuncs(defs []neko.FuncDef)
	UnregisterFuncs(names []string)
	RegisterEvents(defs []neko.EventDef)
	UnregisterEvents(names []string)
	Refresh()
}

// Registry owns the script entries and the source directory.
type Registry struct {
	mu        sync.Mutex
	sourcesMu sync.RWMutex
	store     RegistryStore
	engine    RegistryEngine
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

// indexSources maps script names to their source path (scripts may be nested).
// Breadth-first so a top-level file always wins over a nested同名 file, which is
// the same precedence filepath.WalkDir's lexical order gave.
func (r *Registry) indexSources() {
	sources := map[string]string{}
	if r.scriptsDir == "" || r.scriptsFS == nil {
		r.sourcesMu.Lock()
		r.sources = sources
		r.sourcesMu.Unlock()
		return
	}
	queue := []string{r.scriptsDir}
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		entries, err := r.scriptsFS.List(dir)
		if err != nil {
			continue
		}
		// List 已按名排序；先处理文件再入队目录，避免子目录里的同名脚本
		// 抢在顶层文件之前被登记。
		for _, entry := range entries {
			path := dir + "/" + entry.Name
			if entry.IsDir() {
				queue = append(queue, path)
				continue
			}
			if !strings.HasSuffix(entry.Name, ".neko") {
				continue
			}
			// 键要带归属：scripts/entities/<实体>/a.neko 与 scripts/a.neko
			// 是两个不同的脚本，不能按裸名互相覆盖。
			owner := ownerFromSourcePath(r.scriptsDir, path)
			name := strings.TrimSuffix(entry.Name, ".neko")
			key := qualifyKey(owner, name)
			if _, exists := sources[key]; !exists {
				sources[key] = path
			}
		}
	}
	r.sourcesMu.Lock()
	r.sources = sources
	r.sourcesMu.Unlock()
}

func (r *Registry) load() error {
	raw, err := r.fs.ReadFile(r.registryPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	var payload struct {
		Scripts map[string]*Entry `json:"scripts"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return fmt.Errorf("scripts.json 解析失败（未修改原文件）: %w", err)
	}
	if payload.Scripts != nil {
		r.entries = payload.Scripts
	}
	r.order = scriptOrder(raw)
	return nil
}

// Save atomically writes scripts.json.
func (r *Registry) Save() error {
	raw, err := marshalScripts(r.order, r.entries)
	if err != nil {
		return err
	}
	return r.fs.WriteFile(r.registryPath, raw, vfs.WriteOptions{
		Author: "registry", CreateParents: true,
	})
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

// SetFunctionSink wires @函数/@事件 registration (optional).
func (r *Registry) SetFunctionSink(sink FunctionSink) { r.sink = sink }

// SetDiagnostics wires the shared diagnostic store (optional).
func (r *Registry) SetDiagnostics(store diagnostics.StoreAPI) { r.diagnostics = store }

// Get returns one entry.
func (r *Registry) Get(name string) *Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.entries[name]
}

// ApplyOptions 是一次脚本应用的全部输入。
//
// Owner 为空就是全局脚本——这是默认，也是历史上唯一存在的形态，所以
// 老调用方把 Owner 留空即可保持原有行为。
type ApplyOptions struct {
	// Owner 是脚本归属："" = 全局；否则是实体 id（如 `角色:猫猫`）。
	Owner string
	Name  string
	Text  string
	// Force 跳过「hash 没变就 noop」的短路。
	Force bool
}

// Apply parses and compiles a script, replacing any previous registration.
func (r *Registry) Apply(opts ApplyOptions) *ApplyResult {
	return r.applyScript(opts, true)
}

// ApplyGlobal 是全局脚本的简写，保留给不需要关心归属的调用方。
func (r *Registry) ApplyGlobal(name, text string, force bool) *ApplyResult {
	return r.Apply(ApplyOptions{Name: name, Text: text, Force: force})
}

// applyScript is the shared implementation; persist=false is used by replay so
// a read-only startup does not rewrite scripts.json.
func (r *Registry) applyScript(opts ApplyOptions, persist bool) (result *ApplyResult) {
	opts.Owner = strings.TrimSpace(opts.Owner)
	key := qualifyKey(opts.Owner, opts.Name)
	result = newApplyResult(key)
	result.Owner = opts.Owner
	defer func() {
		if recovered := recover(); recovered != nil {
			result.OK = false
			result.Errors = append(result.Errors, ApplyError{Severity: "error", Message: fmt.Sprintf("编译或应用脚本时 panic: %v", recovered)})
		}
		r.recordApplyResult(result, persist)
	}()
	if err := validateName(opts.Name); err != "" {
		result.OK = false
		result.Errors = append(result.Errors, ApplyError{Severity: "error", Block: "安全校验", Message: err})
		return result
	}
	if err := validateOwner(opts.Owner); err != "" {
		result.OK = false
		result.Errors = append(result.Errors, ApplyError{Severity: "error", Block: "安全校验", Message: err})
		return result
	}
	newHash := textHash(opts.Text)
	r.mu.Lock()
	old := r.entries[key]
	if old != nil && old.Hash == newHash && !opts.Force {
		r.mu.Unlock()
		result.Noop = true
		return result
	}
	r.mu.Unlock()
	prepared := r.prepareScript(key, opts.Owner, opts.Name, opts.Text)
	result.Warnings = append(result.Warnings, prepared.Warnings...)
	if len(prepared.Errors) > 0 {
		result.OK = false
		result.Errors = append(result.Errors, prepared.Errors...)
		return result
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if old := r.entries[key]; old != nil && old.Hash == newHash && !opts.Force {
		result.Noop = true
		return result
	}
	r.commitLocked(result, opts, key, newHash, prepared, persist)
	return result
}

// Remove drops a script and releases its templates and rules.
//
// owner 为空表示全局脚本；实体脚本必须给 owner，否则会去删同名的全局脚本。
func (r *Registry) Remove(owner, name string) *ApplyResult {
	owner = strings.TrimSpace(owner)
	key := qualifyKey(owner, name)
	result := &ApplyResult{OK: true, Owner: owner, Script: key, Errors: []ApplyError{}, Warnings: []ApplyError{}}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.entries[key]
	if !ok {
		return result
	}
	removed := map[string]bool{}
	for typeName := range entry.Templates {
		if r.refCountLocked("template", typeName) == 1 {
			removed[typeName] = true
		}
	}
	if conflicts := r.dependencyConflicts(removed); len(conflicts) > 0 {
		result.OK = false
		for _, message := range conflicts {
			result.Errors = append(result.Errors, ApplyError{
				Severity: "error", Block: "模板依赖", Message: message,
				Hint: "先修改依赖方的父列表或删除依赖方，再删除该脚本",
			})
		}
		return result
	}
	delete(r.entries, key)
	r.order = removeName(r.order, key)
	r.releaseLocked(entry, result, true)
	if r.diagnostics != nil {
		r.diagnostics.ClearByScript(key)
	}
	if r.sink != nil {
		r.sink.UnregisterFuncs(entry.Funcs)
		r.sink.UnregisterEvents(entry.Events)
		r.sink.Refresh()
	}
	if err := r.Save(); err != nil {
		result.Errors = append(result.Errors, ApplyError{Severity: "error", Message: "保存注册表失败: " + err.Error()})
		result.OK = false
	}
	if err := r.removeSource(owner, name); err != nil {
		result.Warnings = append(result.Warnings, ApplyError{Severity: "warning", Message: "源文件删除失败: " + err.Error()})
	}
	return result
}

func (r *Registry) releaseLocked(entry *Entry, result *ApplyResult, persist bool) {
	for typeName := range entry.Templates {
		if r.refCountLocked("template", typeName) == 0 {
			if r.store.RemoveTemplate(typeName) {
				if persist {
					_ = r.store.DeleteTemplateFile(typeName)
				}
				result.Removed.Templates = append(result.Removed.Templates, typeName)
				r.engine.InvalidateBounds()
			}
		}
	}
	for ruleID := range entry.Rules {
		if r.refCountLocked("rule", ruleID) == 0 {
			if r.engine.RemoveRule(ruleID) {
				result.Removed.Rules = append(result.Removed.Rules, ruleID)
			}
		}
	}
}

func (r *Registry) refCountLocked(kind, name string) int {
	count := 0
	for _, entry := range r.entries {
		if kind == "template" {
			count += entry.Templates[name]
		} else {
			count += entry.Rules[name]
		}
	}
	return count
}

func (r *Registry) writeSourceLocked(owner, name, text string) error {
	if r.scriptsDir == "" {
		return nil
	}
	if err := validateName(name); err != "" {
		return fmt.Errorf("%s", err)
	}
	if err := validateOwner(owner); err != "" {
		return fmt.Errorf("%s", err)
	}
	fs, dir := r.sourceFSFor(owner)
	if err := fs.MkdirAll(dir); err != nil {
		return err
	}
	// 虚拟树没有符号链接，所以历史上那段 symlink 拒绝逻辑没有意义；
	// 越界防护由 vfs 的 ErrInvalidPath 承担。
	return fs.WriteFile(r.sourcePath(owner, name), []byte(text), vfs.WriteOptions{
		Author: "registry", CreateParents: true,
	})
}

// BootstrapFromSources registers every top-level .neko source when the registry
// is empty (fresh clone: data/ is local-only, sources are versioned).
func (r *Registry) BootstrapFromSources() (ReplayResult, error) {
	out := ReplayResult{Replayed: []string{}, Skipped: []string{}, Failed: []string{}, Details: map[string][]string{}}
	r.indexSources()
	sources := make(map[string][]byte, len(r.sources))
	names := make([]string, 0, len(r.sources))
	for key := range r.sources {
		owner, name := splitKey(key)
		raw, err := r.readSource(owner, name)
		if err != nil {
			out.Failed = append(out.Failed, key)
			out.Details[key] = append(out.Details[key], err.Error())
			continue
		}
		sources[key] = raw
		names = append(names, key)
	}
	// 按依赖顺序应用：模板 → 组合（@实体）→ 函数 → 规则。
	// 只按名字排序时，先应用 @实体 组合会因父模板尚未注册而失败。
	sort.SliceStable(names, func(i, j int) bool {
		pi, pj := bootstrapPass(sources[names[i]]), bootstrapPass(sources[names[j]])
		if pi != pj {
			return pi < pj
		}
		return names[i] < names[j]
	})
	for _, key := range names {
		owner, scriptName := splitKey(key)
		raw := sources[key]
		result := r.Apply(ApplyOptions{Owner: owner, Name: scriptName, Text: string(raw), Force: true})
		if result.OK {
			out.Replayed = append(out.Replayed, key)
			continue
		}
		out.Failed = append(out.Failed, key)
		for _, item := range result.Errors {
			out.Details[key] = append(out.Details[key], item.Message)
		}
	}
	return out, nil
}

// ReplayResult reports a replay run.
type ReplayResult struct {
	Replayed []string            `json:"replayed"`
	Skipped  []string            `json:"skipped"`
	Failed   []string            `json:"failed"`
	Details  map[string][]string `json:"details,omitempty"`
}

// ReplayAll re-applies every registered script from its source file.
func (r *Registry) ReplayAll() ReplayResult {
	out := ReplayResult{Replayed: []string{}, Skipped: []string{}, Failed: []string{}, Details: map[string][]string{}}
	for _, key := range r.List() {
		owner, name := splitKey(key)
		if validateName(name) != "" {
			out.Failed = append(out.Failed, key)
			continue
		}
		path := r.sourcePath(owner, name)
		raw, err := r.scriptsFS.ReadFile(path)
		if err != nil {
			out.Skipped = append(out.Skipped, key)
			r.recordSkipped(key, err)
			continue
		}
		result := r.applyScript(ApplyOptions{Owner: owner, Name: name, Text: string(raw), Force: true}, false)
		if result.OK {
			out.Replayed = append(out.Replayed, key)
		} else {
			out.Failed = append(out.Failed, key)
			for _, item := range result.Errors {
				out.Details[key] = append(out.Details[key], item.Message)
			}
		}
	}
	return out
}

// scriptOrder extracts the top-level scripts key order from scripts.json.
func scriptOrder(raw []byte) []string {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if _, err := decoder.Token(); err != nil {
		return nil
	}
	order := []string{}
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return order
		}
		key, _ := keyToken.(string)
		if key != "scripts" {
			var skip any
			_ = decoder.Decode(&skip)
			continue
		}
		if _, err := decoder.Token(); err != nil {
			return order
		}
		for decoder.More() {
			nameToken, err := decoder.Token()
			if err != nil {
				return order
			}
			name, _ := nameToken.(string)
			order = append(order, name)
			var skip any
			_ = decoder.Decode(&skip)
		}
	}
	return order
}

// marshalScripts writes scripts.json while preserving the loaded key order.
func marshalScripts(order []string, entries map[string]*Entry) ([]byte, error) {
	names := make([]string, 0, len(entries))
	seen := map[string]bool{}
	for _, name := range order {
		if _, ok := entries[name]; ok && !seen[name] {
			names = append(names, name)
			seen[name] = true
		}
	}
	extras := make([]string, 0)
	for name := range entries {
		if !seen[name] {
			extras = append(extras, name)
		}
	}
	sort.Strings(extras)
	names = append(names, extras...)

	var builder bytes.Buffer
	builder.WriteString("{\n  \"version\": 1,\n  \"scripts\": {")
	for index, name := range names {
		raw, err := json.Marshal(entries[name])
		if err != nil {
			return nil, err
		}
		if index > 0 {
			builder.WriteString(",")
		}
		nameRaw, _ := json.Marshal(name)
		builder.WriteString("\n    ")
		builder.Write(nameRaw)
		builder.WriteString(": ")
		builder.Write(raw)
	}
	builder.WriteString("\n  }\n}\n")
	return builder.Bytes(), nil
}

func removeName(names []string, target string) []string {
	out := names[:0]
	for _, name := range names {
		if name != target {
			out = append(out, name)
		}
	}
	return out
}

func toFuncRecords(defs []neko.FuncDef) []FuncDefRecord {
	out := make([]FuncDefRecord, 0, len(defs))
	for _, def := range defs {
		params := make([][]string, 0, len(def.Params))
		for _, param := range def.Params {
			params = append(params, []string{param.Name, param.Type})
		}
		out = append(out, FuncDefRecord{Name: def.Name, Params: params, ReturnType: def.ReturnType, Body: def.Body})
	}
	return out
}

func textHash(text string) string {
	sum := sha1.Sum([]byte(text))
	return hex.EncodeToString(sum[:])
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

// bootstrapPass 决定引导顺序：模板先于组合，组合先于函数，函数先于规则。
func bootstrapPass(raw []byte) int {
	text := string(raw)
	switch {
	case strings.Contains(text, "@定义"):
		return 0
	case strings.Contains(text, "@实体"):
		return 1
	case strings.Contains(text, "@函数") || strings.Contains(text, "@func"):
		return 2
	default:
		return 3
	}
}

// RegistryStore is what the registry needs from storage: the generic engine
// surface plus the JSON-backend template sidecars it writes when a template
// changes. Declared here rather than on entity.Store so a database backend only
// has to satisfy this when it actually substitutes for the registry's writer.
type RegistryStore interface {
	entity.Store
	entity.TemplatePersister
	entity.TemplateLister
}

// RegistryEngine is what the registry needs from the rule engine: the generic
// Machine surface plus the clamp-cache invalidation it triggers right after a
// template change. Declared here so a backend without such a cache does not have
// to implement it.
type RegistryEngine interface {
	engine.Machine
	engine.BoundsInvalidator
}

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
