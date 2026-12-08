// lifecycle.go 是一个脚本的生死：编译、提交、移除、释放引用计数。
//
// 三条不变量：
//  1. 先编译成功再动状态——编译失败时 store/engine 一个字节都不能变。
//  2. 释放按引用计数走：两个脚本共用一个模板时，删掉一个不该把模板删掉。
//  3. 归属（owner）在这一层写进规则本体，引擎之后不再回头问注册表。
//
// prepareScript / commitLocked 是 Apply、WriteScript、ValidateScript 三条
// 入口共用的核心，放在这里是为了它们没法各自漂移。
package registry

import (
	"fmt"
	"github.com/RuiCat/Neko/neko/engine"
	"sort"
	"strings"

	"github.com/RuiCat/Neko/neko/compile"
	"github.com/RuiCat/Neko/neko/diagnostics"
	"github.com/RuiCat/Neko/neko/lang"
	"github.com/RuiCat/Neko/vfs"
)

// preparedScript is the side-effect-free result of parsing and compiling one
// script. It is shared by Apply, WriteScript and ValidateScript so the three
// paths cannot drift apart.
type preparedScript struct {
	Hash     string
	Compiled *compiler.Result
	Errors   []ApplyError
	Warnings []ApplyError
}

// newApplyResult builds an empty successful result for one script.
func newApplyResult(name string) *ApplyResult {
	return &ApplyResult{OK: true, Script: name, Errors: []ApplyError{}, Warnings: []ApplyError{}}
}

// prepareScript parses and compiles text without touching state.
func (r *Registry) prepareScript(key, owner, name, text string) *preparedScript {
	prepared := &preparedScript{Hash: textHash(text)}
	ast := neko.Parse(text)
	for _, err := range ast.Errors {
		// Mirrors the Python registry: a malformed data block is reported but does
		// not stop the rules in the same script from being applied.
		prepared.Warnings = append(prepared.Warnings, ApplyError{Severity: "warning", Message: err.Error()})
	}
	compiled := compiler.CompileScript(ast)
	if len(compiled.Errors) > 0 {
		for _, err := range compiled.Errors {
			prepared.Errors = append(prepared.Errors, ApplyError{Severity: "error", Message: err.Error()})
		}
		return prepared
	}
	if errs := r.validateCompiledTemplates(compiled, r.entryTemplateTypes(name)); len(errs) > 0 {
		prepared.Errors = append(prepared.Errors, errs...)
		return prepared
	}
	// 归属相关的检查放在编译成功之后：编译错误本身更基础，先让作者把语法
	// 和模板引用修好，再来讨论隔离问题，报错顺序才对得上思路。
	if errs := r.checkOwnership(key, owner, compiled); len(errs) > 0 {
		prepared.Errors = append(prepared.Errors, errs...)
		return prepared
	}
	prepared.Compiled = compiled
	return prepared
}

// commitLocked registers a prepared script. The caller must hold r.mu.
func (r *Registry) commitLocked(result *ApplyResult, opts ApplyOptions, key, newHash string, prepared *preparedScript, persist bool) {
	old := r.entries[key]
	if conflicts := r.applyRemovalConflicts(key, prepared.Compiled); len(conflicts) > 0 {
		result.OK = false
		for _, message := range conflicts {
			result.Errors = append(result.Errors, ApplyError{
				Severity: "error", Block: "模板依赖", Message: message,
				Hint: "先修改依赖方的父列表或删除依赖方，再重新应用该脚本",
			})
		}
		return
	}
	if old != nil {
		delete(r.entries, key)
		r.releaseLocked(old, result, persist)
		if r.sink != nil {
			r.sink.UnregisterFuncs(old.Funcs)
			r.sink.UnregisterEvents(old.Events)
		}
	}
	newEntry := &Entry{
		Owner: opts.Owner,
		Hash:  newHash, Templates: map[string]int{}, Rules: map[string]int{},
		Funcs: []string{}, Events: []string{},
		FuncDefs: toFuncRecords(prepared.Compiled.Funcs), EventDefs: prepared.Compiled.Events,
	}
	names := make([]string, 0, len(prepared.Compiled.Templates))
	for typeName := range prepared.Compiled.Templates {
		names = append(names, typeName)
	}
	sort.Strings(names)
	for _, typeName := range names {
		if parents, ok := prepared.Compiled.TemplateParents[typeName]; ok {
			r.store.SetTemplateParents(typeName, parents)
		}
		r.store.AddTemplate(typeName, prepared.Compiled.Templates[typeName])
		if persist {
			if err := r.store.SaveTemplateFile(typeName); err != nil {
				result.Warnings = append(result.Warnings, ApplyError{Severity: "warning", Message: "模板落盘失败: " + err.Error()})
			}
		}
		newEntry.Templates[typeName] = 1
		result.Applied.Templates = append(result.Applied.Templates, typeName)
		// clampValue caches per (type, path) min/max from template annotations;
		// any template write invalidates it.
		r.engine.InvalidateBounds()
	}
	for _, rule := range prepared.Compiled.Rules {
		// 归属在提交这一刻写进规则本体：引擎只看规则，不再回头问注册表。
		rule.Owner = opts.Owner
		r.engine.AddRule(rule)
		newEntry.Rules[rule.ID] = 1
		result.Applied.Rules = append(result.Applied.Rules, rule.ID)
	}
	for _, def := range prepared.Compiled.Funcs {
		newEntry.Funcs = append(newEntry.Funcs, def.Name)
	}
	for _, def := range prepared.Compiled.Events {
		newEntry.Events = append(newEntry.Events, def.Name)
	}
	sort.Strings(newEntry.Funcs)
	sort.Strings(newEntry.Events)
	if old == nil {
		r.order = append(r.order, key)
	}
	r.entries[key] = newEntry
	if r.sink != nil {
		r.sink.RegisterFuncs(prepared.Compiled.Funcs)
		r.sink.RegisterEvents(prepared.Compiled.Events)
		r.sink.Refresh()
	}
	if persist {
		if err := r.Save(); err != nil {
			result.Errors = append(result.Errors, ApplyError{Severity: "error", Message: "保存注册表失败: " + err.Error()})
			result.OK = false
		}
		if err := r.writeSourceLocked(opts.Owner, opts.Name, opts.Text); err != nil {
			result.Warnings = append(result.Warnings, ApplyError{Severity: "warning", Message: "源文件写入失败: " + err.Error()})
		}
	}
}

// recordApplyResult mirrors one apply outcome into the diagnostic store.
func (r *Registry) recordApplyResult(result *ApplyResult, persist bool) {
	if r.diagnostics == nil || result == nil {
		return
	}
	if result.OK && !result.Noop {
		r.diagnostics.ClearByScript(result.Script)
	}
	for _, item := range result.Errors {
		code := "script.apply.failed"
		if !persist {
			code = "script.replay.failed"
		}
		if strings.Contains(item.Block, "安全") {
			code = "script.safety.blocked"
		}
		r.diagnostics.Add(diagnostics.Record{
			Code: code, Severity: diagnostics.SEVERITY_ERROR, Source: "registry",
			Script: result.Script, Line: item.Line, Message: item.Message, Hint: item.Hint,
		})
	}
	for _, item := range result.Warnings {
		r.diagnostics.Add(diagnostics.Record{
			Code: "script.apply.warning", Severity: diagnostics.SEVERITY_WARNING, Source: "registry",
			Script: result.Script, Line: item.Line, Message: item.Message, Hint: item.Hint,
		})
	}
}

// recordSkipped reports a registered script whose source file is missing.
func (r *Registry) recordSkipped(name string, err error) {
	if r.diagnostics == nil {
		return
	}
	message := "源文件缺失"
	if err != nil {
		message += ": " + err.Error()
	}
	r.diagnostics.Add(diagnostics.Record{
		Code: "script.replay.skipped", Severity: diagnostics.SEVERITY_ERROR, Source: "registry",
		Script: name, Message: message, Hint: "恢复源文件或重新 apply",
	})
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
	if old := r.entries[key]; old != nil && old.Hash == newHash && !opts.Force {
		r.mu.Unlock()
		result.Noop = true
		return result
	}
	r.commitLocked(result, opts, key, newHash, prepared, persist)
	r.mu.Unlock()
	// 刚应用完就顺手检查一遍：规则引用的函数/字段是否真的存在。
	//
	// **必须在解锁之后**：appendLintWarnings 会调 r.Get / r.allRules，
	// 那些自己要拿锁。原来写成 defer Unlock + 这里调用 → 自锁死，
	// 整台服务在启动时挂住（日志停在 replayed 之前，看着像跑得很慢）。
	r.appendLintWarnings(result)
	return result
}

// appendLintWarnings 把本脚本规则的静态检查结果并进 result.Warnings。
//
// 只报 warning 不报 error：脚本本身是合法的（编译过了），只是引用了
// 不存在的东西。打断 apply 会让一个小笔误变成「什么都写不进去」。
func (r *Registry) appendLintWarnings(result *ApplyResult) {
	if result == nil || !result.OK {
		return
	}
	for _, lint := range r.lintRulesOwnedBy(result.Script) {
		if lint.ParseError != "" {
			result.Warnings = append(result.Warnings, ApplyError{
				Severity: "warning", Block: lint.RuleID,
				Message: "条件表达式编译失败: " + lint.ParseError,
				Hint:    "这个规则永远不会触发；检查括号配对与运算符",
			})
		}
		for _, name := range lint.MissingFuncs {
			result.Warnings = append(result.Warnings, ApplyError{
				Severity: "warning", Block: lint.RuleID,
				Message: "引用了未注册的函数 '" + name + "'",
				Hint:    "函数体可能解析失败（多行字典字面量是常见原因），或拼错了名字",
			})
		}
		if len(lint.MissingPaths) > 0 {
			result.Warnings = append(result.Warnings, ApplyError{
				Severity: "warning", Block: lint.RuleID,
				Message: "引用了模板里没有的字段: " + strings.Join(lint.MissingPaths, ", "),
				Hint:    "检查域名字是否已在模板里声明",
			})
		}
	}
}

// lintRulesOwnedBy 只检查某个脚本自己的规则。
//
// 过滤靠 Entry.Rules（脚本 → 它注册了哪些规则 id）。不按 Owner 过滤：
// 一个实体可能有多个脚本，全查会把别人的问题重复报一遍。
func (r *Registry) lintRulesOwnedBy(scriptKey string) []engine.RuleLint {
	entry := r.Get(scriptKey)
	if entry == nil {
		return nil
	}
	own := make(map[string]bool, len(entry.Rules))
	for id := range entry.Rules {
		own[id] = true
	}
	if len(own) == 0 {
		return nil
	}
	all := r.allRules()
	filtered := make([]engine.Rule, 0, len(own))
	for _, rule := range all {
		if own[rule.ID] {
			filtered = append(filtered, rule)
		}
	}
	return engine.LintRules(filtered, engineLinter{funcs: r.funcExistence}, r.pathExists)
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
