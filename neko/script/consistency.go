package registry

import (
	"fmt"
	"sort"

	"github.com/RuiCat/Neko/neko/diagnostics"
)

// ScanConsistency rebuilds script/source consistency diagnostics and returns
// the number of findings. It clears the previous consistency generation first.
func (r *Registry) ScanConsistency() int {
	if r.diagnostics == nil {
		return 0
	}
	type registered struct{ name, hash string }
	r.mu.Lock()
	entries := make([]registered, 0, len(r.entries))
	for name, entry := range r.entries {
		entries = append(entries, registered{name: name, hash: entry.Hash})
	}
	r.mu.Unlock()
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })

	r.sourcesMu.RLock()
	orphans := make([]string, 0, len(r.sources))
	for name := range r.sources {
		orphans = append(orphans, name)
	}
	r.sourcesMu.RUnlock()
	sort.Strings(orphans)

	known := make(map[string]bool, len(entries))
	r.diagnostics.ClearBySource("consistency")
	count := 0
	for _, item := range entries {
		known[item.name] = true
		owner, bare := splitKey(item.name)
		readFS, _ := r.sourceFSFor(owner)
		path := r.sourcePath(owner, bare)
		// 虚拟树没有符号链接，「源是 symlink」这条检查已无意义；
		// 只剩「文件在不在、内容 hash 对不对」两件事。
		if _, err := readFS.Stat(path); err != nil {
			r.addConsistency("script.source.missing", diagnostics.SEVERITY_ERROR, item.name,
				"scripts.json 有条目但源文件缺失", "恢复源文件或重新 apply")
			count++
			continue
		}
		raw, err := readFS.ReadFile(path)
		if err != nil {
			r.addConsistency("script.source.unreadable", diagnostics.SEVERITY_ERROR, item.name,
				"脚本源不可读: "+err.Error(), "检查文件权限")
			count++
			continue
		}
		if actual := textHash(string(raw)); actual != item.hash {
			r.addConsistency("script.hash.mismatch", diagnostics.SEVERITY_WARNING, item.name,
				fmt.Sprintf("注册 hash %s 与源文件 %s 不一致", item.hash, actual), "重新 apply 或读取 actual_hash")
			count++
		}
	}
	for _, name := range orphans {
		if known[name] {
			continue
		}
		r.addConsistency("script.source.orphan", diagnostics.SEVERITY_WARNING, name,
			"源文件存在但未在 scripts.json 注册", "重新 apply 该脚本或移出 scripts/")
		count++
	}
	return count
}

// CheckScript re-checks one script after a write and records any finding.
func (r *Registry) CheckScript(name string) {
	if r.diagnostics == nil {
		return
	}
	r.mu.Lock()
	entry := r.entries[name]
	r.mu.Unlock()
	if entry == nil {
		return
	}
	owner, bare := splitKey(name)
	readFS, _ := r.sourceFSFor(owner)
	path := r.sourcePath(owner, bare)
	if _, err := readFS.Stat(path); err != nil {
		r.addConsistency("script.source.missing", diagnostics.SEVERITY_ERROR, name,
			"scripts.json 有条目但源文件缺失", "恢复源文件或重新 apply")
		return
	}
	raw, err := readFS.ReadFile(path)
	if err != nil {
		return
	}
	if actual := textHash(string(raw)); actual != entry.Hash {
		r.addConsistency("script.hash.mismatch", diagnostics.SEVERITY_WARNING, name,
			fmt.Sprintf("注册 hash %s 与源文件 %s 不一致", entry.Hash, actual), "重新 apply 或读取 actual_hash")
	}
}

// addConsistency records one consistency finding.
func (r *Registry) addConsistency(code string, severity diagnostics.Severity, script, message, hint string) {
	r.diagnostics.Add(diagnostics.Record{
		Code: code, Severity: severity, Source: "consistency",
		Script: script, Message: message, Hint: hint,
	})
}

// PruneMissingSources 删除「注册表里有、磁盘上没有」的脚本条目。
//
// 注册表（scripts.json）是**派生索引**，源文件才是真值。删掉一个内核的
// 源文件之后，条目会一直留在注册表里，每次启动都报几条
// `script.source.missing`——它们不会自愈，因为引导只处理「磁盘上有但
// 注册表没有」这个方向（HasUnregisteredSources），反方向没人管。
//
// 安全性：
//
//	· 判据是「indexSources 扫出来的集合里没有」而不是「stat 失败」——
//	  后者会把路径配置错误误判成文件删除，一次清掉整个注册表。
//	· 源文件真的回来时，HasUnregisteredSources 会触发重新引导，
//	  条目自动重建。所以这里删掉不丢东西。
//
// 返回被删除的条目名。
func (r *Registry) PruneMissingSources() []string {
	r.indexSources()
	r.sourcesMu.RLock()
	present := make(map[string]bool, len(r.sources))
	for key := range r.sources {
		present[key] = true
	}
	r.sourcesMu.RUnlock()

	r.mu.Lock()
	var missing []string
	for key := range r.entries {
		if !present[key] {
			missing = append(missing, key)
		}
	}
	r.mu.Unlock()
	if len(missing) == 0 {
		return nil
	}
	sort.Strings(missing)
	for _, key := range missing {
		owner, name := splitKey(key)
		// Remove 会拒绝「还有别人依赖的模板」——孤儿脚本的模板通常
		// 已经没人用了，但如果有依赖，保留条目比强删安全。
		if result := r.Remove(owner, name); !result.OK {
			continue
		}
	}
	if r.diagnostics != nil {
		for _, key := range missing {
			r.diagnostics.Add(diagnostics.Record{
				Code:     "script.pruned",
				Severity: diagnostics.SEVERITY_INFO,
				Source:   "registry",
				Script:   key,
				Message:  "源文件已不存在，注册表条目已清理（注册表是派生索引）",
				Hint:     "如果这是误删，把源文件放回去再重启即可自动重建",
			})
		}
	}
	return missing
}
