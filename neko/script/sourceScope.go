// sourceScope.go 决定一个脚本的源文件落在哪个文件系统、哪个目录里。
//
// 之所以单独成文件：脚本源分成两个世界——
//
//	全局脚本  <scripts-dir>/…                     版本化内核，进 git
//	实体脚本  <data-dir>/entities/<转义 id>/scripts/  运行态数据，不进 git
//
// 隔离能不能成立，全看这里的路径有没有分对：实体脚本只要和全局脚本共用
// 一个目录，同名的实体脚本就会把全局脚本盖掉，前面所有检查都白做。
package registry

import (
	"strings"

	"github.com/RuiCat/Neko/vfs"
)

// SetEntityScriptsScope 指定实体脚本源的根（通常是 <数据目录>/entities）。
//
// 必须在 ReplayAll / BootstrapFromSources 之前调用：那两步要按归属读源文件。
func (r *Registry) SetEntityScriptsScope(fs vfs.FS, root string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entityScriptsFS = fs
	r.entityScriptsRoot = strings.Trim(strings.TrimSpace(root), "/")
}

// sourceFSFor 返回一个归属对应的文件系统与目录前缀。
func (r *Registry) sourceFSFor(owner string) (vfs.FS, string) {
	if owner == "" {
		return r.scriptsFS, r.scriptsDir
	}
	if r.entityScriptsFS == nil {
		// 没配实体脚本根时退回 <scriptsDir>/entities/<转义 id>/。
		// 关键是**不能**和全局脚本共用一个目录：那样实体脚本 `daily`
		// 会直接盖掉全局的 `daily.neko`，隔离就白做了。
		return r.scriptsFS, joinScope(r.scriptsDir, "entities", vfs.SafeName(owner))
	}
	return r.entityScriptsFS, joinScope(r.entityScriptsRoot, vfs.SafeName(owner), "scripts")
}

// sourcePath 返回一个脚本的源文件路径。
//
// 没登记过的脚本按归属推导位置：全局在 scriptsDir 下，实体在
// entities/<转义 id>/scripts/ 下。这样首次写入不必先建索引。
func (r *Registry) sourcePath(owner, name string) string {
	key := qualifyKey(owner, name)
	r.sourcesMu.RLock()
	path, ok := r.sources[key]
	r.sourcesMu.RUnlock()
	if ok {
		return path
	}
	_, dir := r.sourceFSFor(owner)
	return joinScope(dir, name+".neko")
}

// readSource 读一个归属的脚本源。
func (r *Registry) readSource(owner, name string) ([]byte, error) {
	fs, _ := r.sourceFSFor(owner)
	return fs.ReadFile(r.sourcePath(owner, name))
}

// statSource 看一个归属的脚本源是否存在。
func (r *Registry) statSource(owner, name string) error {
	fs, _ := r.sourceFSFor(owner)
	_, err := fs.Stat(r.sourcePath(owner, name))
	return err
}

// removeSource 删一个归属的脚本源。
func (r *Registry) removeSource(owner, name string) error {
	fs, _ := r.sourceFSFor(owner)
	return fs.Remove(r.sourcePath(owner, name))
}

// safeStat 按归属选文件系统再取文件信息。
//
// 写入路径要先确认目标不是目录，而实体脚本住在另一个文件系统里，
// 所以不能直接用 r.scriptsFS。
func (r *Registry) safeStat(owner, path string) (vfs.Info, error) {
	fs, _ := r.sourceFSFor(owner)
	return fs.Stat(path)
}

// ownerFromSourcePath 从 scriptsDir 下的路径推出归属。
//
// scripts/entities/<实体>/x.neko 的归属是 <实体>；其余都算全局。
// 实体 id 里不允许出现 "/"（见 validateOwner），所以按最后一个分隔符
// 切分不会歧义。
func ownerFromSourcePath(scriptsDir, path string) string {
	prefix := scriptsDir + "/entities/"
	if !strings.HasPrefix(path, prefix) {
		return ""
	}
	rest := strings.TrimPrefix(path, prefix)
	index := strings.LastIndex(rest, "/")
	if index < 0 {
		return ""
	}
	return rest[:index]
}
