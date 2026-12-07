// policy.go 决定一条连接能订阅哪些分区。
//
// 与 mcp 侧的作用域是同一套语义：握手的 X-Neko-Entity 定下身份，
// 只能看自己 + 全局库。没有它，绑定猫猫的连接订阅一下梦梦就能收别人的变更。
package push

import (
	"github.com/RuiCat/Neko/runtime/bootstrap"
)

// partitionPolicy 依运行时数据判断订阅是否允许。
//
// 允许三种情况：
//
//	聚合分区（"*"）  总览/面板需要，但只在没有绑定时放行
//	自己的分区       握手绑定的那个
//	全局实体         场景/世界/物品，对所有连接可见
//
// 其余一律拒绝。
func partitionPolicy(runtime *bootstrap.Runtime) func(principal, target string) error {
	return func(principal, target string) error {
		if principal == "" {
			// 没有绑定的连接（单机/stdio）不限制。
			return nil
		}
		if target == principal {
			return nil
		}
		if target == PartitionAll {
			// 聚合分区包含所有角色：绑定的连接不该看。
			return errForbidden
		}
		// 全局库里的东西（场景/世界/物品）对所有连接可见。
		if runtime != nil && runtime.Router != nil {
			if owner, _ := runtime.Router.Resolve(principal, target); owner == "world" {
				return nil
			}
		}
		return errForbidden
	}
}

// errForbidden 表示订阅了一个没有权限的分区。
var errForbidden = forbiddenError{}

// forbiddenError 是一条给客户端看的拒绝原因。
type forbiddenError struct{}

// Error 实现 error。
func (forbiddenError) Error() string { return "无权订阅该分区" }
