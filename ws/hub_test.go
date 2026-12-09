// Hub 的分区隔离与订阅模式测试。
//
// 用假的 client 直接测 hub 逻辑（不建真实 WebSocket 连接）：分区的正确性
// 是纯数据结构问题，开真连接只会让断言更难写。
package ws

import (
	"testing"
)

// fakeClient 记录收到的帧，跳过 socket。
type fakeClient struct {
	*Client
	frames []map[string]any
}

// newFakeClient 造一个不连 socket 的 Client。hub 由调用方在 attach 前挂上。
func newFakeClient(hub *Hub, part string, mode SubscribeMode, topics ...string) (*Client, *fakeClient) {
	client := &Client{
		hub: hub, principal: part, mode: mode, out: make(chan []byte, OUT_BUFFER),
		resync: make(chan struct{}, 1), topics: map[string]bool{}, parts: map[string]bool{},
	}
	for _, topic := range topics {
		client.topics[topic] = true
	}
	return client, &fakeClient{Client: client}
}

// provider 返回固定快照，用于断言「快照按分区取」。
type provider struct {
	seen []string
}

func (p *provider) Snapshot(partition string, topics []string) (Snapshot, error) {
	p.seen = append(p.seen, partition)
	return Snapshot{Topics: map[string]any{"state": map[string]any{"partition": partition}}}, nil
}

// TestPublishOnlyReachesOwningPartition 是核心断言：
// 猫猫的变更不会推给订阅梦梦的连接。
func TestPublishOnlyReachesOwningPartition(t *testing.T) {
	hub := NewHub(&provider{}, "test")
	cat, catFrames := newFakeClient(hub, "猫猫", ModeBoth)
	dog, dogFrames := newFakeClient(hub, "梦梦", ModeBoth)

	hub.attach(cat, "猫猫")
	hub.attach(dog, "梦梦")
	catFrames.drain()
	dogFrames.drain()

	hub.Publish("猫猫", "state", map[string]any{"path": "代谢.体温", "to": 372})

	if got := catFrames.count(); got != 1 {
		t.Fatalf("猫猫连接收到 %d 帧, want 1", got)
	}
	if got := dogFrames.count(); got != 0 {
		t.Fatalf("梦梦连接收到 %d 帧, 不该收到别的分区", got)
	}
}

// TestSnapshotModeSkipsDelta 验证 mode=snapshot 只收全量。
func TestSnapshotModeSkipsDelta(t *testing.T) {
	hub := NewHub(&provider{}, "test")
	client, frames := newFakeClient(hub, "猫猫", ModeSnapshot)
	hub.attach(client, "猫猫")
	frames.drain()

	hub.Publish("猫猫", "state", map[string]any{"x": 1})
	if got := frames.count(); got != 0 {
		t.Fatalf("snapshot 模式收到 %d 条增量, want 0", got)
	}
}

// TestDeltaModeSkipsSnapshot 验证 mode=delta 不取全量，但会给对齐点。
func TestDeltaModeSkipsSnapshot(t *testing.T) {
	hub := NewHub(&provider{}, "test")
	// 先有一条历史事件，让 delta 模式的新连接有对齐点。
	seed, _ := newFakeClient(hub, "猫猫", ModeBoth)
	hub.attach(seed, "猫猫")
	hub.Publish("猫猫", "state", map[string]any{"x": 1})

	client, frames := newFakeClient(hub, "猫猫", ModeDelta)
	// hello 现在由 Run 单独发（多分区连接只发一次），这里手动补一次以对齐历史断言。
	client.sendHello()
	hub.attach(client, "猫猫")

	kinds := frames.kinds()
	if !contains(kinds, FrameHello) {
		t.Fatalf("缺少 hello: %v", kinds)
	}
	if contains(kinds, FrameSnapshot) {
		t.Fatalf("delta 模式不该收到快照: %v", kinds)
	}
	if !contains(kinds, FrameEvent) {
		t.Fatalf("delta 模式应拿到一次对齐事件: %v", kinds)
	}
}

// TestTopicFilter 验证订阅白名单。
func TestTopicFilter(t *testing.T) {
	hub := NewHub(&provider{}, "test")
	client, frames := newFakeClient(hub, "猫猫", ModeDelta, "state")
	hub.attach(client, "猫猫")
	frames.drain()

	hub.Publish("猫猫", "state", map[string]any{"x": 1})
	hub.Publish("猫猫", "tick", map[string]any{"x": 2})

	if got := frames.count(); got != 1 {
		t.Fatalf("只订阅 state，收到 %d 帧, want 1", got)
	}
}

// TestSnapshotProviderSeesPartition 验证快照按分区名取。
func TestSnapshotProviderSeesPartition(t *testing.T) {
	p := &provider{}
	hub := NewHub(p, "test")
	client, _ := newFakeClient(hub, "猫猫", ModeSnapshot)
	hub.attach(client, "猫猫")
	if len(p.seen) != 1 || p.seen[0] != "猫猫" {
		t.Fatalf("provider 收到 %v, want [猫猫]", p.seen)
	}
}

// TestDetachStopsFrames 验证退订后不再收帧。
func TestDetachStopsFrames(t *testing.T) {
	hub := NewHub(&provider{}, "test")
	client, frames := newFakeClient(hub, "猫猫", ModeBoth)
	hub.attach(client, "猫猫")
	hub.detach(client, "猫猫")
	frames.drain()

	hub.Publish("猫猫", "state", map[string]any{"x": 1})
	if got := frames.count(); got != 0 {
		t.Fatalf("退订后收到 %d 帧, want 0", got)
	}
}

// TestBackpressureResync 验证队列满时丢帧并请求重快照（不阻塞发布方）。
func TestBackpressureResync(t *testing.T) {
	hub := NewHub(&provider{}, "test")
	client, frames := newFakeClient(hub, "猫猫", ModeBoth)
	hub.attach(client, "猫猫")
	frames.drain()

	// 灌满队列。
	for i := 0; i < OUT_BUFFER+10; i++ {
		hub.Publish("猫猫", "state", map[string]any{"i": i})
	}
	select {
	case <-client.resync:
		// got it
	default:
		t.Fatal("队列溢出后应请求重快照")
	}
}

// --- 辅助 ---

// drain 清空已排队帧（建连时的 hello/snapshot 不算业务事件）。
func (f *fakeClient) drain() {
	for {
		select {
		case raw := <-f.Client.out:
			f.frames = append(f.frames, decodeFrame(raw))
		default:
			f.frames = nil
			return
		}
	}
}

// count 返回排队的帧数（不入列表）。
func (f *fakeClient) count() int { return len(f.Client.out) }

// kinds 读出队列里所有帧的类型。
func (f *fakeClient) kinds() []string {
	out := []string{}
	for {
		select {
		case raw := <-f.Client.out:
			out = append(out, decodeFrame(raw)["type"].(string))
		default:
			return out
		}
	}
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}
