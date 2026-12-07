// schemaSyncPath.go 是 schemaSync 的路径工具：按点分路径取值。
package entity

import "strings"

// lookupPath 按点分路径从嵌套 map 里取值。
//
// 和 Entity.Get 的区别：这里只读一个已经合并好的模板 map，不碰实体锁，
// 也不做类型转换——补字段时只需要「模板原本写的默认值」。
func lookupPath(root map[string]any, path string) (any, bool) {
	if len(root) == 0 || path == "" {
		return nil, false
	}
	var current any = root
	for _, part := range strings.Split(path, ".") {
		m, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		next, exists := m[part]
		if !exists {
			return nil, false
		}
		current = next
	}
	// 取到的仍是嵌套 map 说明这条路径不是叶子，不该拿来当默认值。
	if _, isMap := current.(map[string]any); isMap {
		return nil, false
	}
	return current, true
}
