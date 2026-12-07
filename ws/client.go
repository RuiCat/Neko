// client.go 是一条连接的状态：订阅、seq、出站队列与背压降级。
package ws

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	// OUT_BUFFER 是有界出站队列的容量。
	OUT_BUFFER = 256
	// WRITE_TIMEOUT 是单帧写超时，超时即断开。
	WRITE_TIMEOUT = 10 * time.Second
)

// Client 是一条已建立的连接。
type Client struct {
	hub  *Hub
	conn *websocket.Conn

	mu       sync.Mutex
	seq      uint64
	partName string
	mode     SubscribeMode
	paths    []string
	out      chan []byte
	resync   chan struct{}
	// topics 为空表示收全部 topic。
	topics map[string]bool
}

// newClient 建一条连接状态。partName 来自握手参数，mode 来自订阅。
func newClient(hub *Hub, conn *websocket.Conn, partName string, mode SubscribeMode, topics []string, paths []string) *Client {
	client := &Client{
		hub: hub, conn: conn, partName: partName, mode: mode,
		paths: paths, out: make(chan []byte, OUT_BUFFER),
		resync: make(chan struct{}, 1), topics: map[string]bool{},
	}
	for _, topic := range topics {
		if trimmed := strings.TrimSpace(topic); trimmed != "" {
			client.topics[trimmed] = true
		}
	}
	return client
}

// setPartition 记录当前分区名（attach 时调用）。
func (c *Client) setPartition(name string) {
	c.mu.Lock()
	c.partName = name
	c.mu.Unlock()
}

// wantsTopic 报告该连接是否关心某个 topic。
//
// 空 topics 集合表示「全收」：业务侧不想维护 topic 白名单时就不传。
func (c *Client) wantsTopic(topic string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.mode.wantsDelta() {
		return false
	}
	if len(c.topics) == 0 {
		return true
	}
	return c.topics[topic]
}

// acceptsPath 报告字段路径是否通过前缀过滤。
func (c *Client) acceptsPath(path string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.paths) == 0 || path == "" {
		return true
	}
	for _, filter := range c.paths {
		if path == filter || strings.HasPrefix(path, filter+".") {
			return true
		}
	}
	return false
}

// sendInitial 排队 hello 与（按模式）全量快照。调用方持分区锁。
func (c *Client) sendInitial(state *partition) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pushLocked(helloFrame(0, c.hub.version, time.Now()))
	if c.mode.wantsSnapshot() {
		c.enqueueSnapshotLocked()
	}
	// mode=delta 的连接没有全量可对齐，用它订阅过的 topic 的最近一次事件
	// 补一个起点，避免客户端在收到第一条增量前完全没有基准。
	if c.mode == ModeDelta {
		for topic, payload := range state.latest {
			if len(c.topics) == 0 || c.topics[topic] {
				c.pushLocked(eventFrame(0, c.partName, topic, payload))
			}
		}
	}
}

// enqueueSnapshotLocked 取一份全量并排队。失败时发 error 帧但不关连接：
// 一次取数失败不该打断别人的面板。
func (c *Client) enqueueSnapshotLocked() {
	data, err := c.hub.snapshot(c.partName)
	c.seq++
	if err != nil {
		raw, _ := json.Marshal(errorFrame(c.seq, "snapshot_failed", err.Error()))
		c.enqueueRawLocked(raw)
		return
	}
	raw, marshalErr := json.Marshal(snapshotFrame(c.seq, c.partName, data))
	if marshalErr != nil {
		return
	}
	c.enqueueRawLocked(raw)
}

// push 排队一帧（外部调用，自行加锁）。
func (c *Client) push(frame map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pushLocked(frame)
}

// pushLocked 排队一帧；调用方已持锁。
func (c *Client) pushLocked(frame map[string]any) {
	c.seq++
	frame["seq"] = c.seq
	raw, err := json.Marshal(frame)
	if err != nil {
		return
	}
	c.enqueueRawLocked(raw)
}

// enqueueRawLocked 把已序列化的帧放进队列；满了就丢队列并请求重快照。
//
// 这是整个推送的可靠性核心：不阻塞发布方，也不无限缓冲。丢的是中间过程，
// 不是状态——重发快照让客户端重新对齐。
func (c *Client) enqueueRawLocked(raw []byte) {
	select {
	case c.out <- raw:
	default:
		c.drainLocked()
		c.scheduleResyncLocked()
	}
}

// drainLocked 清空已排队帧，给重快照腾位置。
func (c *Client) drainLocked() {
	for {
		select {
		case <-c.out:
		default:
			return
		}
	}
}

// scheduleResyncLocked 请求一次重快照（合并重复请求）。
func (c *Client) scheduleResyncLocked() {
	select {
	case c.resync <- struct{}{}:
	default:
	}
}

// resyncNow 用一份新快照替换掉可能缺失的中间态。
func (c *Client) resyncNow() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drainLocked()
	if c.mode.wantsSnapshot() {
		c.enqueueSnapshotLocked()
	}
}

// writeLoop 独占所有写。
func (c *Client) writeLoop(ctx context.Context) {
	for {
		select {
		case raw := <-c.out:
			if err := c.write(ctx, raw); err != nil {
				return
			}
		case <-c.resync:
			c.resyncNow()
		case <-ctx.Done():
			return
		}
	}
}

// write 发一帧，带超时。
func (c *Client) write(ctx context.Context, raw []byte) error {
	writeCtx, cancel := context.WithTimeout(ctx, WRITE_TIMEOUT)
	defer cancel()
	return c.conn.Write(writeCtx, websocket.MessageText, raw)
}

// readLoop 处理客户端帧。返回 true 表示协议错误（用 1008 关闭）。
func (c *Client) readLoop(ctx context.Context) bool {
	for {
		_, data, err := c.conn.Read(ctx)
		if err != nil {
			return false
		}
		var request SubscribeRequest
		if err := json.Unmarshal(data, &request); err != nil {
			c.push(errorFrame(0, "bad_request", "帧不是合法 JSON"))
			return true
		}
		switch request.Type {
		case ClientPing:
			c.push(map[string]any{"type": ClientPong})
		case ClientSubscribe:
			c.applySubscribe(request)
		case ClientUnsubscribe:
			c.applyUnsubscribe(request)
		default:
			c.push(errorFrame(0, "bad_request", "未知帧类型 "+request.Type))
			return true
		}
	}
}

// applySubscribe 更新订阅：换分区、换模式、改过滤，然后按需重发快照。
func (c *Client) applySubscribe(request SubscribeRequest) {
	target := strings.TrimSpace(request.Partition)
	if target == "" {
		c.push(errorFrame(0, "bad_request", "subscribe 缺少 partition"))
		return
	}
	if request.Mode != "" {
		c.mu.Lock()
		c.mode = ParseMode(string(request.Mode))
		c.mu.Unlock()
	}
	if len(request.Paths) > 0 {
		c.mu.Lock()
		c.paths = append([]string(nil), request.Paths...)
		c.mu.Unlock()
	}

	// 换分区：先摘旧的，再挂新的。
	c.mu.Lock()
	previous := c.partName
	c.mu.Unlock()
	if previous != target {
		c.hub.detach(c, previous)
		c.hub.attach(c, target)
		return
	}
	// 同分区：清队列后重发快照，让新过滤条件立即生效。
	c.mu.Lock()
	c.drainLocked()
	c.scheduleResyncLocked()
	c.mu.Unlock()
}

// applyUnsubscribe 退出当前分区（连接保留，可以再订阅别的）。
func (c *Client) applyUnsubscribe(request SubscribeRequest) {
	target := strings.TrimSpace(request.Partition)
	c.mu.Lock()
	current := c.partName
	c.mu.Unlock()
	if target == "" || target == current {
		c.hub.detach(c, current)
	}
}

// Run 服务一条连接直到关闭。
func (c *Client) Run(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c.hub.attach(c, c.partName)

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		c.writeLoop(ctx)
	}()

	protocolError := c.readLoop(ctx)
	c.mu.Lock()
	current := c.partName
	c.mu.Unlock()
	c.hub.detach(c, current)
	cancel()
	<-writerDone

	code := websocket.StatusNormalClosure
	if protocolError {
		code = websocket.StatusPolicyViolation
	}
	_ = c.conn.Close(code, "")
}

// closeNow 停机时强关。
func (c *Client) closeNow() { _ = c.conn.CloseNow() }
