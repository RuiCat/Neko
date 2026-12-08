// role.go 判定一个实体是不是「角色」。
//
// 这条判据有两个用处，必须是同一份实现：
//  1. 存储路由——角色才有独立的库（runtime/bootstrap/router.go）
//  2. 脚本隔离——实体脚本不能改别的角色实体
//
// 判据是「类型链里有没有角色内核」，而不是「id 叫什么」：这样加一个新种族
// （角色定义:狐娘）不用改这里，而给猫娘起名叫「苹果」也不会被当成共享实体。
package entity

import "strings"

// IsRoleEntity reports whether the entity's type chain carries the role kernel.
//
// 只看类型，不看 id：`角色定义:猫娘`、`角色基础` 是角色；`苹果`、`场景`、
// `房子` 不是。实体不存在时返回 false——「还没建」不等于「是角色」，脚本
// 里建一个新苹果不该被这层拦住。
func IsRoleEntity(store Store, roleKernel, id string) bool {
	if store == nil || strings.TrimSpace(id) == "" {
		return false
	}
	ent := store.Get(id)
	if ent == nil {
		return false
	}
	if IsRoleType(roleKernel, []string{ent.Type}, ent.Types) {
		return true
	}
	// 没直接命中时沿父链找。
	//
	// `@实例 角色:梦梦 [角色定义:猫娘]` 的 Types 只有 角色定义:猫娘，
	// 而 角色基础 在它的父链上（`@实体 角色定义:猫娘 [角色基础, 猫娘, ...]`）。
	// 只看 Types 数组会漏判——实测梦梦被判成「不是角色」，于是
	// 携带.物品 的同步整个跳过她，症状是她抱着苹果却说「家里没吃的」。
	//
	// 猫猫的 Types 恰好写成了 [角色基础, 角色定义:猫娘]，所以没暴露；
	// 同一个项目里两种建法共存时才会显形。
	for _, typeName := range append([]string{ent.Type}, ent.Types...) {
		if strings.TrimSpace(typeName) == "" {
			continue
		}
		if IsRoleType(roleKernel, store.ResolveOrder(typeName)) {
			return true
		}
	}
	return false
}

// IsRoleType reports whether any of the given type names is a role type.
//
// 同时接受 Type（旧式单类型）与 Types（@实例 的组合列表），因为内容层两种
// 写法都还在用。
func IsRoleType(roleKernel string, names ...[]string) bool {
	kernel := strings.TrimSpace(roleKernel)
	if kernel == "" {
		return false
	}
	for _, list := range names {
		for _, name := range list {
			trimmed := strings.TrimSpace(name)
			if trimmed == kernel || strings.HasPrefix(trimmed, kernel+":") {
				return true
			}
		}
	}
	return false
}
