// replay.go 负责启动时把源文件重新变成活的规则。
//
// 规则只存在于内存里，scripts.json 只记 id 与引用计数，所以每次启动都要
// 重放。重放按依赖顺序走：模板 → 组合 → 函数 → 规则，否则 @实体 组合会
// 因为父模板还没注册而失败。
package registry

import (
	"sort"
	"strings"

	"github.com/RuiCat/Neko/vfs"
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
	// 实体脚本也要索引：它们不在 scriptsDir 下，而在
	// entities/<转义 id>/scripts/（独立文件系统）。
	//
	// 只扫 scriptsDir 的后果：scripts.json 这个**派生索引**丢一次，实体脚本
	// 就再也回不来了 —— 源文件明明在磁盘上，注册表里却没有条目，重放
	// 只走注册表，于是那些规则永远不加载。实测删掉 scripts.json 后
	// 猫猫的行为规则全丢。
	if r.entityScriptsFS != nil && r.entityScriptsRoot != "" {
		r.indexEntitySources(sources)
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
	for _, key := range r.replayOrder() {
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

// indexEntitySources 把 entities/<转义 id>/scripts/*.neko 收进索引。
//
// 目录名是转义后的实体 id（角色:猫猫 → 角色_x003a_猫猫），无法逆推，
// 所以归属要按**注册表里已有的 owner** 反查：Entry.Owner 存的是原始 id。
// 反查不到时用目录名（转义形态）——至少能让脚本被找到，归属交给重放时的
// 注册表条目决定。
func (r *Registry) indexEntitySources(sources map[string]string) {
	entries, err := r.entityScriptsFS.List(r.entityScriptsRoot)
	if err != nil {
		return
	}
	// 转义目录名 → 原始 owner id。
	//
	// 两个来源都要看：
	//   ① 注册表里已有条目的 Owner（正常情况）
	//   ② 库里的实体 id（注册表丢了之后的恢复路径）
	//
	// 只看 ① 时，索引一丢就再也还原不出原始 id —— 目录名是转义形态
	// （角色_x003a_猫猫），拿它当 owner 会让规则归属错位，执行期过滤不中，
	// 规则静默失效。
	ownerByDir := map[string]string{}
	r.mu.Lock()
	for _, entry := range r.entries {
		if entry.Owner != "" {
			ownerByDir[vfs.SafeName(entry.Owner)] = entry.Owner
		}
	}
	r.mu.Unlock()
	if r.store != nil {
		for _, ent := range r.store.ListAll() {
			ownerByDir[vfs.SafeName(ent.ID)] = ent.ID
		}
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		owner := ownerByDir[entry.Name]
		if owner == "" {
			owner = entry.Name
		}
		scriptsDir := joinScope(r.entityScriptsRoot, entry.Name, "scripts")
		files, err := r.entityScriptsFS.List(scriptsDir)
		if err != nil {
			continue
		}
		for _, file := range files {
			if file.IsDir() || !strings.HasSuffix(file.Name, ".neko") {
				continue
			}
			name := strings.TrimSuffix(file.Name, ".neko")
			key := qualifyKey(owner, name)
			if _, exists := sources[key]; !exists {
				sources[key] = joinScope(scriptsDir, file.Name)
			}
		}
	}
}

// HasUnregisteredSources 报告磁盘上是否存在注册表里没有的源文件。
//
// 用来决定启动时要不要引导：注册表非空、但内核新加了几对文件，
// 那些文件既不会被重放（重放只走注册表）也不会被引导（引导原本只在
// 注册表为空时触发），于是永远加载不了。
func (r *Registry) HasUnregisteredSources() bool {
	r.indexSources()
	r.sourcesMu.RLock()
	defer r.sourcesMu.RUnlock()
	r.mu.Lock()
	registered := len(r.entries)
	r.mu.Unlock()
	return len(r.sources) > registered
}

// replayOrder 按依赖顺序排出重放清单：模板 → 组合 → 函数 → 规则。
//
// 不排序时按注册表顺序（目录遍历顺序）走，就会出现
// 「组合模板 'X' 的父模板 'Y' 不存在」——Y 还没重放。实测新加一个内核
// （模型 + 函数 + 规则三件套）后，metabolismAttach 排在 autonomyModel
// 之前，每次启动都失败，规则一条不生效，而日志只说「重放失败」。
//
// BootstrapFromSources 一直用 bootstrapPass 排序，但 ReplayAll 没有——
// 于是「首次引导成功、之后每次启动都失败」这种最迷惑的形态。
//
// 同段内保持注册表原序：同段脚本互不依赖，稳定排序让日志可比。
func (r *Registry) replayOrder() []string {
	keys := r.List()
	pass := make(map[string]int, len(keys))
	for _, key := range keys {
		owner, name := splitKey(key)
		raw, err := r.readSource(owner, name)
		if err != nil {
			// 读不到就按最后一段排，反正它会走 Skipped 分支。
			pass[key] = 3
			continue
		}
		pass[key] = bootstrapPass(raw)
	}
	sort.SliceStable(keys, func(i, j int) bool { return pass[keys[i]] < pass[keys[j]] })
	return keys
}
