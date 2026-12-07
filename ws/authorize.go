// authorize.go 决定一条连接能订阅哪些分区。
//
// 握手的认证只回答「你是谁」；订阅还要回答「你能看谁」。两者分开是因为
// 一条连接可能被允许看多个分区（自己的 + 共享的场景），而握手时只有一个
// X-Neko-Entity。
package ws

import "strings"

// PartitionPolicy 判定一条连接能否订阅某个分区。
//
// 返回 error 表示拒绝，连接会收到一帧 error 并保持断开订阅的状态（不关连接：
// 订阅失败不该把整条连接打死，客户端可能只是拼错了分区名）。
type PartitionPolicy interface {
	// Allow 报告 principal 能否订阅 target 分区。
	Allow(principal, target string) error
}

// PartitionPolicyFunc 把函数适配成 PartitionPolicy。
type PartitionPolicyFunc func(principal, target string) error

// Allow 实现 PartitionPolicy。
func (f PartitionPolicyFunc) Allow(principal, target string) error { return f(principal, target) }

// SelfOnly 是最严的策略：只能订阅自己的分区（握手时绑定的那个）。
//
// 单角色部署用它就够——没有共享分区可看，也就没有越权的余地。
func SelfOnly(principal, target string) error {
	if strings.TrimSpace(principal) == strings.TrimSpace(target) {
		return nil
	}
	return ErrForbidden
}

// ErrForbidden 表示订阅了一个没有权限的分区。
var ErrForbidden = forbiddenError{}

// forbiddenError 是一个哨兵错误，文案给客户端看。
type forbiddenError struct{}

// Error 实现 error。
func (forbiddenError) Error() string { return "无权订阅该分区" }
