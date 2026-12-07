// hub.go 是连接注册表与分区广播。
package ws

import (
	"sync"
)

// Hub 管所有连接，按分区隔离推送。
//
// 一个分区是一个独立的订阅域（业务侧通常用实体 id）。字段变更只遍历
// 那个分区的连接，而不是广播给所有人再过滤——这是「按角色区分」的落地。
type Hub struct {
	mu         sync.RWMutex
	provider   Provider
	policy     PartitionPolicy
	helloExtra map[string]any
	version    string
	partitions map[string]*partition
}

// partition 是一个订阅域：它的连接、以及每 topic 的最新快照。
type partition struct {
	mu      sync.RWMutex
	clients map[*Client]struct{}
	// latest 缓存最近一次事件，供 mode=delta 的新连接直接拿到对齐点。
	latest map[string]any
}

// NewHub 建一个空 hub。provider 可以为 nil（此时不提供全量快照）。
func NewHub(provider Provider, version string) *Hub {
	return &Hub{
		provider:   provider,
		version:    version,
		partitions: map[string]*partition{},
	}
}

// SetPolicy 安装分区订阅策略。nil 表示不限制（单机面板模式）。
func (h *Hub) SetPolicy(policy PartitionPolicy) {
	h.mu.Lock()
	h.policy = policy
	h.mu.Unlock()
}

// allow 用当前策略判定一次订阅。调用方自己要保证 principal 正确。
func (h *Hub) allow(principal, target string) error {
	h.mu.RLock()
	policy := h.policy
	h.mu.RUnlock()
	if policy == nil {
		return nil
	}
	return policy.Allow(principal, target)
}

// SetProvider 替换快照来源（业务在装配后期才拿到 store 时用）。
func (h *Hub) SetProvider(provider Provider) {
	h.mu.Lock()
	h.provider = provider
	h.mu.Unlock()
}

// partition 返回（或惰性创建）一个分区的内部状态。
func (h *Hub) partition(name string) *partition {
	h.mu.Lock()
	defer h.mu.Unlock()
	state, ok := h.partitions[name]
	if !ok {
		state = &partition{clients: map[*Client]struct{}{}, latest: map[string]any{}}
		h.partitions[name] = state
	}
	return state
}

// lookup 只读地取一个分区，不创建。
func (h *Hub) lookup(name string) *partition {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.partitions[name]
}

// Partitions 返回当前有连接的分区名，便于诊断。
func (h *Hub) Partitions() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]string, 0, len(h.partitions))
	for name, state := range h.partitions {
		state.mu.RLock()
		live := len(state.clients) > 0
		state.mu.RUnlock()
		if live {
			out = append(out, name)
		}
	}
	return out
}

// attach 把一个连接挂到分区并（按模式）排队初始帧。
//
// 持分区锁调用 sendInitial，保证「快照先于任何增量」——否则并发发布
// 可能让增量抢在快照前面，客户端就永远缺那一段。
func (h *Hub) attach(client *Client, name string) {
	state := h.partition(name)
	state.mu.Lock()
	state.clients[client] = struct{}{}
	client.setPartition(name)
	client.sendInitial(state)
	state.mu.Unlock()
}

// detach 把连接从分区摘掉。
func (h *Hub) detach(client *Client, name string) {
	state := h.lookup(name)
	if state == nil {
		return
	}
	state.mu.Lock()
	delete(state.clients, client)
	state.mu.Unlock()
}

// Publish 向一个分区推一条增量事件。
//
// topic 是业务侧的语义标签（state / tick / diagnostics / log …），库只把它
// 原样放进帧里。payload 是任意 JSON 可序列化的东西。
//
// 没有连接的分区不缓存也不报错：没人听就不做工作。
func (h *Hub) Publish(partitionName, topic string, payload any) {
	state := h.lookup(partitionName)
	if state == nil {
		return
	}
	state.mu.RLock()
	clients := make([]*Client, 0, len(state.clients))
	for client := range state.clients {
		clients = append(clients, client)
	}
	state.mu.RUnlock()

	// 记住最近一次，供 mode=delta 的新连接对齐。
	state.mu.Lock()
	state.latest[topic] = payload
	state.mu.Unlock()

	for _, client := range clients {
		if client.wantsTopic(topic) {
			client.push(eventFrame(0, partitionName, topic, payload))
		}
	}
}

// PublishTyped 用「以 topic 为帧类型」的形式推一条事件。
//
// 与 Publish 的差别只在帧形状：Publish 产生 {"type":"event","topic":...}，
// PublishTyped 产生 {"type":"<topic>", ...fields}。业务按客户端期望选。
func (h *Hub) PublishTyped(partitionName, topic string, event TypedEvent) {
	state := h.lookup(partitionName)
	if state == nil {
		return
	}
	state.mu.RLock()
	clients := make([]*Client, 0, len(state.clients))
	for client := range state.clients {
		clients = append(clients, client)
	}
	state.mu.RUnlock()

	state.mu.Lock()
	state.latest[topic] = event
	state.mu.Unlock()

	for _, client := range clients {
		if client.wantsTopic(topic) {
			client.push(typedFrame(0, event))
		}
	}
}

// Latest 返回某分区某 topic 的最近一次事件（mode=delta 的对齐点）。
func (h *Hub) Latest(partitionName, topic string) (any, bool) {
	state := h.lookup(partitionName)
	if state == nil {
		return nil, false
	}
	state.mu.RLock()
	defer state.mu.RUnlock()
	value, ok := state.latest[topic]
	return value, ok
}

// snapshot 取一份全量，失败时返回 error 交给调用方降级。
func (h *Hub) snapshot(partitionName string, topics []string) (Snapshot, error) {
	h.mu.RLock()
	provider := h.provider
	h.mu.RUnlock()
	if provider == nil {
		return Snapshot{}, nil
	}
	return provider.Snapshot(partitionName, topics)
}

// SetHelloExtra 让业务往 hello 帧里补字段（如 readOnly）。nil 表示不补。
func (h *Hub) SetHelloExtra(extra map[string]any) {
	h.mu.Lock()
	h.helloExtra = extra
	h.mu.Unlock()
}

// helloExtras 读取 hello 附加字段。
func (h *Hub) helloExtras() map[string]any {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.helloExtra
}

// CloseAll 关闭所有连接（停机用）。
func (h *Hub) CloseAll() {
	h.mu.RLock()
	states := make([]*partition, 0, len(h.partitions))
	for _, state := range h.partitions {
		states = append(states, state)
	}
	h.mu.RUnlock()
	for _, state := range states {
		state.mu.RLock()
		for client := range state.clients {
			client.closeNow()
		}
		state.mu.RUnlock()
	}
}
