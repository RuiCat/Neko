package registry

import (
	"fmt"
	"sort"
	"strings"

	"github.com/RuiCat/Neko/vfs"
)

// MAX_SCRIPT_BYTES bounds one script source read or written through MCP.
const MAX_SCRIPT_BYTES = 256 * 1024

// ScriptView is one script source plus its registration metadata.
type ScriptView struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Source     string `json:"source"`
	Hash       string `json:"hash"`
	ActualHash string `json:"actual_hash"`
	Entry      *Entry `json:"entry,omitempty"`
}

// ScriptInfo is one row of the script inventory.
type ScriptInfo struct {
	// Name 是注册表键：全局脚本是裸名，实体脚本是 `实体/名`。
	Name string `json:"name"`
	// Owner 是归属：空表示全局。
	Owner     string `json:"owner,omitempty"`
	Path      string `json:"path"`
	Hash      string `json:"hash"`
	Rules     int    `json:"rules"`
	Templates int    `json:"templates"`
	Funcs     int    `json:"funcs"`
	Events    int    `json:"events"`
}

// ValidateResult is the side-effect-free result of compiling one script.
type ValidateResult struct {
	OK        bool         `json:"ok"`
	Errors    []ApplyError `json:"errors"`
	Warnings  []ApplyError `json:"warnings"`
	Templates []string     `json:"templates"`
	Rules     []string     `json:"rules"`
	Funcs     []string     `json:"funcs"`
	Events    []string     `json:"events"`
}

// ReadScript returns one script source without mutating the registry.
func (r *Registry) ReadScript(owner, name string) (ScriptView, error) {
	path, err := r.safeSourcePath(owner, name)
	if err != nil {
		return ScriptView{}, err
	}
	// 虚拟树没有符号链接，历史上那段 symlink 拒绝逻辑随之删除；
	// 越界防护在 safeSourcePath 里由 vfs 的 ErrInvalidPath 承担。
	readFS, _ := r.sourceFSFor(owner)
	info, err := readFS.Stat(path)
	if err != nil {
		return ScriptView{}, fmt.Errorf("读取脚本 '%s' 失败: %w", name, err)
	}
	if info.Size > MAX_SCRIPT_BYTES {
		return ScriptView{}, fmt.Errorf("脚本 '%s' 超过 %d 字节上限", name, MAX_SCRIPT_BYTES)
	}
	raw, err := readFS.ReadFile(path)
	if err != nil {
		return ScriptView{}, fmt.Errorf("读取脚本 '%s' 失败: %w", name, err)
	}
	r.mu.Lock()
	entry := r.entries[qualifyKey(owner, name)]
	r.mu.Unlock()
	view := ScriptView{
		Name: name, Source: string(raw), ActualHash: textHash(string(raw)),
		Path: trimScope(r.scriptsDir, path),
	}
	if entry != nil {
		view.Hash = entry.Hash
		view.Entry = entry
	}
	return view, nil
}

// ListScripts returns registration metadata for every registered script.
func (r *Registry) ListScripts() []ScriptInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.entries))
	for name := range r.entries {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]ScriptInfo, 0, len(names))
	for _, name := range names {
		entry := r.entries[name]
		owner, bare := splitKey(name)
		info := ScriptInfo{Name: name, Owner: owner, Path: trimScope(r.scriptsDir, r.sourcePath(owner, bare))}
		if entry != nil {
			info.Hash = entry.Hash
			info.Rules = len(entry.Rules)
			info.Templates = len(entry.Templates)
			info.Funcs = len(entry.Funcs)
			info.Events = len(entry.Events)
		}
		out = append(out, info)
	}
	return out
}

// ValidateScript parses and compiles text without registering it.
func (r *Registry) ValidateScript(owner, name, text string) *ValidateResult {
	result := &ValidateResult{OK: true, Errors: []ApplyError{}, Warnings: []ApplyError{}}
	if name != "" {
		if message := validateName(name); message != "" {
			result.OK = false
			result.Errors = append(result.Errors, ApplyError{Severity: "error", Block: "安全校验", Message: message})
			return result
		}
	}
	prepared := r.prepareScript(qualifyKey(owner, name), owner, name, text)
	result.Warnings = append(result.Warnings, prepared.Warnings...)
	if len(prepared.Errors) > 0 {
		result.OK = false
		result.Errors = append(result.Errors, prepared.Errors...)
		return result
	}
	for typeName := range prepared.Compiled.Templates {
		result.Templates = append(result.Templates, typeName)
	}
	for _, rule := range prepared.Compiled.Rules {
		result.Rules = append(result.Rules, rule.ID)
	}
	for _, def := range prepared.Compiled.Funcs {
		result.Funcs = append(result.Funcs, def.Name)
	}
	for _, def := range prepared.Compiled.Events {
		result.Events = append(result.Events, def.Name)
	}
	sort.Strings(result.Templates)
	sort.Strings(result.Rules)
	sort.Strings(result.Funcs)
	sort.Strings(result.Events)
	return result
}

// WriteScript applies text only when expectedHash matches the registered hash.
// It is the transactional script-file entry point used by MCP clients.
func (r *Registry) WriteScript(owner, name, text, expectedHash string) (result *ApplyResult) {
	owner = strings.TrimSpace(owner)
	result = newApplyResult(qualifyKey(owner, name))
	result.Owner = owner
	defer func() {
		if recovered := recover(); recovered != nil {
			result.OK = false
			result.Errors = append(result.Errors, ApplyError{Severity: "error", Message: fmt.Sprintf("写入脚本时 panic: %v", recovered)})
		}
		r.recordApplyResult(result, true)
	}()
	if message := validateName(name); message != "" {
		result.OK = false
		result.Errors = append(result.Errors, ApplyError{Severity: "error", Block: "安全校验", Message: message})
		return result
	}
	if path, err := r.safeSourcePath(owner, name); err != nil {
		result.OK = false
		result.Errors = append(result.Errors, ApplyError{Severity: "error", Message: err.Error()})
		return result
	} else if info, statErr := r.safeStat(owner, path); statErr == nil && info.Mode == vfs.ModeDir {
		result.OK = false
		result.Errors = append(result.Errors, ApplyError{Severity: "error", Message: "拒绝写入符号链接脚本: " + name})
		return result
	}
	newHash := textHash(text)
	prepared := r.prepareScript(qualifyKey(owner, name), owner, name, text)
	result.Warnings = append(result.Warnings, prepared.Warnings...)
	if len(prepared.Errors) > 0 {
		result.OK = false
		result.Errors = append(result.Errors, prepared.Errors...)
		return result
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := qualifyKey(owner, name)
	old := r.entries[key]
	switch {
	case old == nil && expectedHash != "":
		result.OK = false
		result.Errors = append(result.Errors, ApplyError{Severity: "error", Message: "脚本不存在，不能提供 expected_hash"})
		return result
	case old == nil:
		// New script: continue.
	case expectedHash == "":
		result.OK = false
		result.Errors = append(result.Errors, ApplyError{Severity: "error", Message: "脚本已存在，必须提供 expected_hash（当前 " + old.Hash + "）"})
		return result
	case expectedHash != old.Hash:
		result.OK = false
		result.Errors = append(result.Errors, ApplyError{Severity: "error", Message: "expected_hash 不匹配（当前 " + old.Hash + "）", Hint: "重新读取脚本后重试"})
		return result
	case old.Hash == newHash:
		result.Noop = true
		return result
	}
	r.commitLocked(result, ApplyOptions{Owner: owner, Name: name, Text: text}, key, newHash, prepared, true)
	return result
}

// safeSourcePath resolves a validated name and rejects paths outside scriptsDir.
//
// The historical version compared filepath.Abs/Rel to prove the file stayed
// inside the scripts root. In a virtual tree there is no "outside": '..' is
// rejected by the file-system implementation itself, so the only thing left to
// check is that the resolved path still starts with the scripts directory.
func (r *Registry) safeSourcePath(owner, name string) (string, error) {
	if message := validateName(name); message != "" {
		return "", fmt.Errorf("%s", message)
	}
	if message := validateOwner(owner); message != "" {
		return "", fmt.Errorf("%s", message)
	}
	// 越界检查要对**这个归属自己的根**做。实体脚本住在
	// entities/<id>/scripts/ 下，拿全局的 scriptsDir 比一定会误判成越界。
	_, dir := r.sourceFSFor(owner)
	if dir == "" {
		return "", fmt.Errorf("未配置脚本目录")
	}
	path := r.sourcePath(owner, name)
	if !scopeContains(dir, path) {
		return "", fmt.Errorf("脚本路径越界: %s", name)
	}
	return path, nil
}

// scopeContains reports whether path is inside dir (both scope-relative).
func scopeContains(dir, path string) bool {
	dir = strings.TrimSuffix(dir, "/")
	return path == dir || strings.HasPrefix(path, dir+"/")
}

// trimScope renders path relative to the scripts root.
func trimScope(root, path string) string {
	root = strings.TrimSuffix(root, "/")
	trimmed := strings.TrimPrefix(path, root+"/")
	if trimmed == "" {
		return path
	}
	return trimmed
}
