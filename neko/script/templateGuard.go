// templateGuard.go validates @实体 composition before a script is committed and
// guards template removal when another registered template depends on it.
package registry

import (
	"fmt"
	"sort"
	"strings"

	"github.com/RuiCat/Neko/neko/compile"
	"github.com/RuiCat/Neko/neko/entity"
)

// entryTemplateTypes returns the template names contributed by one script.
func (r *Registry) entryTemplateTypes(name string) map[string]bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]bool{}
	if entry := r.entries[name]; entry != nil {
		for typeName := range entry.Templates {
			out[typeName] = true
		}
	}
	return out
}

// validateCompiledTemplates enforces strict single-owner composition for @实体
// templates. skipTypes are template names this script already contributed to;
// re-applying it must not look like a duplicate against its own old fields.
func (r *Registry) validateCompiledTemplates(compiled *compiler.Result, skipTypes map[string]bool) []ApplyError {
	templates := r.store.Templates()
	parents := r.store.TemplateParentsSnapshot()
	errs := []ApplyError{}
	affected := map[string]bool{}

	for typeName, incoming := range compiled.Templates {
		incomingParents := compiled.TemplateParents[typeName]
		existingParents := parents[typeName]
		// 父列表的变更规则：**允许追加，拒绝删除或重排**。
		//
		// 追加一个父模板是安全的：已有实例只是多了一批字段，启动时的模板对齐
		// 会把它们补上（缺字段的规则静默失效是另一回事，那边有专门的机制）。
		// 删除父模板则会**丢字段**——实例上那些值还在，但模板不再声明，
		// 之后任何读它的规则都拿不到值，而且没人会注意到。
		//
		// 原来是一律拒绝（`!SameParents` 就报错），结果连「给角色基础加一个
		// 关系内核」都做不到，只能绕过守卫。真正该挡的是丢字段。
		// 例外：被删掉的那些父模板如果**已经不存在**，那是修复悬空引用，
		// 不是丢字段——没有字段可丢。典型场景是废弃一个内核（合并 / 删除
		// 其脚本），父列表里的名字成了悬空条目，留着反而会让组合解析失败。
		if len(incomingParents) > 0 && len(existingParents) > 0 &&
			!entity.SameParents(incomingParents, existingParents) &&
			!isParentExtension(incomingParents, existingParents) &&
			!r.removesOnlyOrphanParents(incomingParents, existingParents) {
			errs = append(errs, templateApplyError(
				"模板 '%s' 的父列表只能追加，不能删除或重排: 新 [%s]，已注册 [%s]",
				typeName, strings.Join(incomingParents, ", "), strings.Join(existingParents, ", ")))
			continue
		}
		if len(incomingParents) > 0 {
			parents[typeName] = entity.CopyParents(incomingParents)
		}
		existing := templates[typeName]
		if existing != nil && !skipTypes[typeName] &&
			(len(incomingParents) > 0 || len(parents[typeName]) > 0) {
			for _, err := range entity.CheckDuplicatePaths(typeName, existing, incoming) {
				errs = append(errs, templateApplyError("%s", err.Error()))
			}
		}
		templates[typeName] = entity.DeepMerge(existing, incoming)
		affected[typeName] = true
	}

	markAffectedDescendants(templates, parents, affected)
	for typeName := range affected {
		if len(parents[typeName]) == 0 {
			continue // legacy @定义 types keep the last-writer-wins behaviour.
		}
		for _, err := range entity.ValidateComposition(typeName, templates[typeName], templates, parents) {
			errs = append(errs, templateApplyError("%s", err.Error()))
		}
	}
	return errs
}

// markAffectedDescendants extends affected to every template whose composition
// graph reaches one of the changed templates.
func markAffectedDescendants(templates map[string]map[string]any, parents map[string][]string, affected map[string]bool) {
	names := make([]string, 0, len(templates))
	for name := range templates {
		names = append(names, name)
	}
	sort.Strings(names)
	for changed := true; changed; {
		changed = false
		for _, name := range names {
			if affected[name] {
				continue
			}
			for _, parent := range parents[name] {
				if affected[parent] {
					affected[name], changed = true, true
					break
				}
			}
			if affected[name] {
				continue
			}
			for changedName := range affected {
				if strings.HasPrefix(name, changedName+":") {
					affected[name], changed = true, true
					break
				}
			}
		}
	}
}

// applyRemovalConflicts reports dependents that would lose a parent because a
// re-applied script no longer contributes one of its old templates.
func (r *Registry) applyRemovalConflicts(name string, compiled *compiler.Result) []string {
	old := r.entries[name]
	if old == nil {
		return nil
	}
	removed := map[string]bool{}
	for typeName := range old.Templates {
		if _, stillProvided := compiled.Templates[typeName]; stillProvided {
			continue
		}
		if r.refCountLocked("template", typeName) == 1 {
			removed[typeName] = true
		}
	}
	return r.dependencyConflicts(removed)
}

// dependencyConflicts reports remaining templates that would lose a parent when
// the removed set disappears.
func (r *Registry) dependencyConflicts(removed map[string]bool) []string {
	if len(removed) == 0 {
		return nil
	}
	conflicts := []string{}
	for _, name := range r.store.ListTemplates() {
		if removed[name] {
			continue
		}
		for _, parent := range r.store.GetTemplateParents(name) {
			if removed[parent] {
				conflicts = append(conflicts, fmt.Sprintf("模板 '%s' 依赖即将删除的父模板 '%s'", name, parent))
			}
		}
		for removedName := range removed {
			if strings.HasPrefix(name, removedName+":") {
				conflicts = append(conflicts, fmt.Sprintf("模板 '%s' 依赖即将删除的类型 '%s'", name, removedName))
			}
		}
	}
	sort.Strings(conflicts)
	return conflicts
}

func templateApplyError(format string, args ...any) ApplyError {
	return ApplyError{
		Severity: "error",
		Block:    "模板组合",
		Message:  fmt.Sprintf(format, args...),
		Hint:     "组合要求严格单所有者：字段不得重复、子模板不得覆盖父模板、父模板必须存在且无环",
	}
}

// isParentExtension 报告 incoming 是否只是在 existing 的基础上**追加**。
//
// 判据：existing 的每一项都能在 incoming 里按**相同顺序**找到（子序列）。
// 这样 [A,B] → [A,B,C] 通过，[A,B] → [A,C,B] 和 [A,B] → [A] 都不通过：
// 前者改了组合顺序（字段覆盖顺序会变），后者丢了父模板。
func isParentExtension(incoming, existing []string) bool {
	index := 0
	for _, wanted := range existing {
		for index < len(incoming) && incoming[index] != wanted {
			index++
		}
		if index >= len(incoming) {
			return false
		}
		index++
	}
	return true
}

// removesOnlyOrphanParents 报告「被删掉的父模板都是无主的」。
//
// 场景：废弃一个内核。删掉它的脚本之后，模板对象可能还留在 store 里
// （因为别的模板的父列表还引用着它），但**已经没有任何脚本在提供它了**。
// 这时把它从父列表里去掉是修复悬空引用——没有人会再往实例上补这些字段，
// 留着只会让组合解析拿不到定义。
//
// 判据不能只看「模板对象还在不在」：那正是鸡生蛋——模板还在，恰恰是因为
// 父列表引用它；要删引用，就得先承认它已经无主。
//
// 反过来，父模板仍有提供者（比如 代谢内核 有 metabolismModel.neko）时，
// 删掉它会让实例真的丢字段，必须拒绝。
func (r *Registry) removesOnlyOrphanParents(incoming, existing []string) bool {
	keep := map[string]bool{}
	for _, name := range incoming {
		keep[name] = true
	}
	dropped := 0
	for _, name := range existing {
		if keep[name] {
			continue
		}
		dropped++
		if r.templateHasProvider(name) {
			return false // 还有脚本在提供它，删了会丢字段
		}
	}
	return dropped > 0
}

// templateHasProvider 报告是否还有**活着的**脚本声明这个模板。
//
// 「活着」= 注册表里有条目 **且** 它的源文件还在。
//
// 只看 entries 会死锁：删掉内核的源文件之后，条目还在注册表里（Remove
// 因为「有模板依赖它」而拒绝），于是这里仍认为有人在提供它，父列表就永远
// 删不掉，模板也永远释放不掉。而源文件已经没了，那条目本身就是待清理的。
//
// 所以判据要落到「源文件在不在」——注册表是派生索引，源文件才是真值。
func (r *Registry) templateHasProvider(typeName string) bool {
	r.sourcesMu.RLock()
	sources := make(map[string]bool, len(r.sources))
	for key := range r.sources {
		sources[key] = true
	}
	r.sourcesMu.RUnlock()
	_ = sources

	r.mu.Lock()
	defer r.mu.Unlock()
	for key, entry := range r.entries {
		if _, ok := entry.Templates[typeName]; !ok {
			continue
		}
		if sources[key] {
			return true
		}
	}
	return false
}
