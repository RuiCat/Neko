// owner.go 处理脚本的归属：全局脚本（属于所有人）与实体脚本（属于某个实体）。
//
// 隔离的目的只有一个：**角色的脚本不污染全局脚本**。所以被隔离的是
// 「定义」——模板名、规则 id、函数名不能跨归属重名，实体脚本也不能改动
// 别的角色实体。不被隔离的是「世界」：规则效果照样可以去改共享实体
// （苹果、场景），因为那些东西本来就是大家共享的。
package registry

import (
	"fmt"
	"strings"
)

// KEY_SEPARATOR splits an owner from a script name inside the registry key.
//
// 用 "/" 是因为脚本名校验（validateName）不允许它，所以 owner 与 name 的
// 拼接不会产生歧义：`角色:猫猫/daily` 只可能是一个实体脚本。
const KEY_SEPARATOR = "/"

// GLOBAL_OWNER 是全局归属的标记值，空串。
const GLOBAL_OWNER = ""

// qualifyKey 把 (owner, name) 拼成注册表里的键。全局脚本的键就是脚本名本身，
// 所以旧的 scripts.json 不需要任何迁移。
func qualifyKey(owner, name string) string {
	if owner == "" {
		return name
	}
	return owner + KEY_SEPARATOR + name
}

// splitKey 把注册表键拆回 (owner, name)。
func splitKey(key string) (owner, name string) {
	if index := strings.LastIndex(key, KEY_SEPARATOR); index >= 0 {
		return key[:index], key[index+1:]
	}
	return "", key
}

// validateOwner 校验所有者 id 能安全地做键前缀与目录名。
//
// 实体 id 里可能出现任何字符（`角色:猫猫`），但它不能含 "/"——否则
// 键会拆错，脚本也会写进别的目录。这条检查放在 Apply 入口，让错误在
// 写盘之前就暴露。
func validateOwner(owner string) string {
	if owner == "" {
		return ""
	}
	if strings.Contains(owner, KEY_SEPARATOR) {
		return fmt.Sprintf("所有者 id %q 不能包含 %q", owner, KEY_SEPARATOR)
	}
	if strings.TrimSpace(owner) != owner {
		return fmt.Sprintf("所有者 id %q 首尾不能有空白", owner)
	}
	return ""
}

// ownerScriptsDir 返回一个归属的脚本源目录（相对 scriptsDir）。
//
// 全局脚本直接躺在 scripts/ 下——这是已经跑了很久的布局，不改。
// 实体脚本收进 scripts/entities/<实体>/，一层目录就够，不必再分内核与规则：
// 实体脚本天然是「这个角色的全部脚本」。
func ownerScriptsDir(owner string) string {
	if owner == "" {
		return ""
	}
	return "entities" + KEY_SEPARATOR + owner
}

// joinScope 拼路径，忽略空段，不消费 ".."。
//
// 和 vfs.Sub 同一口径：用字符串拼接而不是 path.Join，后者会把 ".." 洗掉，
// 让越界检测形同虚设。
func joinScope(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.Trim(part, "/")
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "/")
}
