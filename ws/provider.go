// provider.go 是库与业务之间的唯一抽象：业务告诉库「这个分区现在的全量是什么」。
package ws

// Provider 由业务实现。
//
// Snapshot 在两种时机被调用：连接订阅时、背压降级需要重对齐时。
// 库不知道快照里装的是什么——实体？面板数据？随便。
//
// 返回 error 时该次快照被跳过并发一帧 error，连接保留：一次取数失败
// 不该把别人的面板打断。
type Provider interface {
	Snapshot(partition string) (any, error)
}

// ProviderFunc 把函数适配成 Provider。
type ProviderFunc func(partition string) (any, error)

// Snapshot 实现 Provider。
func (f ProviderFunc) Snapshot(partition string) (any, error) { return f(partition) }
