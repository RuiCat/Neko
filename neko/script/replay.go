// replay.go 负责启动时把源文件重新变成活的规则。
//
// 规则只存在于内存里，scripts.json 只记 id 与引用计数，所以每次启动都要
// 重放。重放按依赖顺序走：模板 → 组合 → 函数 → 规则，否则 @实体 组合会
// 因为父模板还没注册而失败。
package registry

import (
	"sort"
	"strings"
)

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

// ReplayAll re-applies every registered script from its source file.
func (r *Registry) ReplayAll() ReplayResult {
	out := ReplayResult{Replayed: []string{}, Skipped: []string{}, Failed: []string{}, Details: map[string][]string{}}
	for _, key := range r.List() {
		owner, name := splitKey(key)
		if validateName(name) != "" {
			out.Failed = append(out.Failed, key)
			continue
		}
		// 必须按归属选文件系统：实体脚本住在数据目录下的
		// entities/<id>/scripts/，用 scriptsFS 去读必然「源文件缺失」，
		// 而且失败方式是静默跳过——规则看着注册了，其实一条都没生效。
		raw, err := r.readSource(owner, name)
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

// ReplayChanged 只重放源文件内容变了的脚本。
//
// 和 ReplayAll 的区别：ReplayAll 无视 hash 全部重来（force=true），会先
// 释放再重建每一个模板与规则，引用计数抖一遍；这里逐条比对源文件的 hash，
// 内容没变的直接跳过——实测同内容再应用只要 36µs，真变了才付 12ms。
//
// owner 为空表示只处理全局脚本；给实体 id 则只处理该实体的脚本。
// 返回的 Skipped 里包含「源文件没变」的脚本，Details 里说明原因。
func (r *Registry) ReplayChanged(owner string) ReplayResult {
	owner = strings.TrimSpace(owner)
	out := ReplayResult{Replayed: []string{}, Skipped: []string{}, Failed: []string{}, Details: map[string][]string{}}
	for _, key := range r.List() {
		scriptOwner, name := splitKey(key)
		if scriptOwner != owner {
			continue
		}
		if validateName(name) != "" {
			out.Failed = append(out.Failed, key)
			out.Details[key] = append(out.Details[key], "脚本名非法")
			continue
		}
		current := r.Get(key)
		raw, err := r.readSource(scriptOwner, name)
		if err != nil {
			out.Skipped = append(out.Skipped, key)
			out.Details[key] = append(out.Details[key], "源文件读不到: "+err.Error())
			continue
		}
		// 内容没变就不用动：这是本方法存在的全部意义。
		if current != nil && current.Hash == textHash(string(raw)) {
			out.Skipped = append(out.Skipped, key)
			out.Details[key] = append(out.Details[key], "内容未变")
			continue
		}
		// persist=false：源文件本来就在磁盘上，不需要反写。
		result := r.applyScript(ApplyOptions{Owner: scriptOwner, Name: name, Text: string(raw), Force: true}, false)
		if result.OK {
			out.Replayed = append(out.Replayed, key)
			continue
		}
		out.Failed = append(out.Failed, key)
		for _, item := range result.Errors {
			out.Details[key] = append(out.Details[key], item.Message)
		}
	}
	return out
}
