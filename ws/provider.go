// provider.go 是库与业务之间的唯一抽象：业务告诉库「这个分区现在是什么样」。
package ws

// Provider 由业务实现。
//
// Snapshot 在两种时机被调用：连接订阅时、背压降级需要重对齐时。
// 库不知道快照里装的是什么——实体状态？面板数据？随便。
//
// topics 是该连接订阅的 topic 列表（空表示全收）。业务按 topic 分别产出，
// 库给每个 topic 发一帧 snapshot —— 客户端因此能按 topic 增量更新界面，
// 而不是每收到一次变更就整屏重画。
//
// 返回的 map 的 key 是 topic 名。返回 nil 表示这个分区没有快照可用。
// 单个 topic 出错时把它放进 error 里，其余 topic 照常发。
type Provider interface {
	Snapshot(partition string, topics []string) (Snapshot, error)
}

// Snapshot 是一次全量取数的结果。
type Snapshot struct {
	// Topics 是 topic → 该 topic 的全量数据。
	Topics map[string]any
	// Errors 是 topic → 该 topic 取数失败的原因。
	Errors map[string]error
}

// ProviderFunc 把函数适配成 Provider。
type ProviderFunc func(partition string, topics []string) (Snapshot, error)

// Snapshot 实现 Provider。
func (f ProviderFunc) Snapshot(partition string, topics []string) (Snapshot, error) {
	return f(partition, topics)
}

// StaticSnapshot 用一个固定 map 当 Provider，测试与只读演示用。
func StaticSnapshot(topics map[string]any) Provider {
	return ProviderFunc(func(string, []string) (Snapshot, error) {
		return Snapshot{Topics: topics}, nil
	})
}
