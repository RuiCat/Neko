// name.go 是实体 id 到文件名的唯一转义实现。
//
// 三处都需要它，而且必须完全一致，否则同一个实体会在不同的地方落下
// 不同的目录名：
//
//	· 实体库     data/entities/<转义>.db
//	· 实体工作区 data/workspaces/<转义>/
//	· 实体脚本   data/entities/<转义>/scripts/
//
// `角色:猫猫` → `角色_x003a_猫猫`。中文直接保留（文件名支持 UTF-8，
// 且人看得懂），只有真正会破坏路径的字符才转义。
package vfs

import (
	"fmt"
	"strings"
)

// SafeName 把任意 id 转成安全的单个路径段。
func SafeName(id string) string {
	var out strings.Builder
	for _, r := range id {
		switch {
		case r == '_' || r == '-' || r == ' ',
			r >= '0' && r <= '9',
			r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r > 127:
			out.WriteRune(r)
		default:
			fmt.Fprintf(&out, "_x%04x_", r)
		}
	}
	name := out.String()
	if name == "" {
		return "_empty_"
	}
	// 点号已经被转义成 _x002e_，不会拼出 "." 或 ".."，不用额外判断。
	return name
}
