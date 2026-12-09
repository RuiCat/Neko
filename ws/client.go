// client.go 是一条连接的状态：订阅哪些分区、seq、出站队列与背压降级。
//
// 一条连接可以同时订阅多个分区（一把凭据绑了多个实体时就是这样）：
// 帧里始终带 partition 字段，客户端据此分开处理，库不替它合并。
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

	mu  sync.Mutex
	seq uint64
	// principal 是主分区：这条连接「是谁」（凭据绑定的第一个实体）。
	principal string
	// allowed 是允许订阅的分区集合。nil 表示不限制。
	allowed PartitionSet
	// parts 是当前实际订阅的分区集合（可以有多个）。
	parts map[string]bool
	mode  SubscribeMode
	paths []string
	out   chan []byte
	// resync 请求重新对齐；多分区时一次对齐所有分区。
	resync chan struct{}
	// topics 为空表示收全部 topic。
	topics map[string]bool
}

// newClient 建一条连接状态。
//
// principal 进 hello 帧；allowed 为 nil 时允许订阅任意分区（单机模式）。
func newClient(hub *Hub, conn *websocket.Conn, principal string, allowed PartitionSet, mode SubscribeMode, topics []string, paths []string) *Client {
	client := &Client{
		hub: hub, conn: conn, principal: principal, allowed: allowed,
		mode: mode, paths: paths, out: make(chan []byte, OUT_BUFFER),
		resync: make(chan struct{}, 1), topics: map[string]bool{},
		parts: map[string]bool{},
	}
	for _, topic := range topics {
		if trimmed := strings.TrimSpace(topic); trimmed != "" {
			client.topics[trimmed] = true
		}
	}
	return client
}

// initialParts 是握手完成后默认订阅的分区：允许集合里的全部；没有集合就是主分区。
func (c *Client) initialParts() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if list := c.allowed.List(); len(list) > 0 {
		return list
	}
	if c.principal != "" {
		return []string{c.principal}
	}
	return nil
}

// partsList 返回当前订阅的分区（排序，便于断言与日志）。
func (c *Client) partsList() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.parts))
	for name := range c.parts {
		out = append(out, name)
	}
	// 分区数很少，插入排序就够，省一个 import。
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// addPart / removePart 维护当前订阅集合。
func (c *Client) addPart(name string) {
	c.mu.Lock()
	if c.parts == nil {
		c.parts = map[string]bool{}
	}
	c.parts[name] = true
	c.mu.Unlock()
}

func (c *Client) removePart(name string) {
	c.mu.Lock()
	delete(c.parts, name)
	c.mu.Unlock()
}

func (c *Client) hasPart(name string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.parts[name]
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

// sendHello 发一次 hello。多分区连接也只发一次：它是「这条连接是谁」，不是「哪个分区」。
func (c *Client) sendHello() {
	c.mu.Lock()
	defer c.mu.Unlock()
	partitions := orderByPrincipal(c.principal, c.allowed.List())
	c.pushLocked(helloFrame(0, c.hub.version, c.hub.helloExtras(), c.principal, partitions, time.Now()))
}

// orderByPrincipal 把主分区排到最前：客户端的「默认显示哪个角色」看的是
// hello.partition，而 allowed.List() 是字典序——不排的话默认会落到名字靠前的
// 那个角色上，跟凭据的主实体对不上。
func orderByPrincipal(principal string, partitions []string) []string {
	if principal == "" {
		return partitions
	}
	out := make([]string, 0, len(partitions))
	out = append(out, principal)
	for _, name := range partitions {
		if name != principal {
			out = append(out, name)
		}
	}
	return out
}

// sendSnapshotFor 为一个分区排队初始帧。调用方持分区锁。
func (c *Client) sendSnapshotFor(state *partition, name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.mode.wantsSnapshot() {
		c.enqueueSnapshotLocked(name)
	}
	// mode=delta 的连接没有全量可对齐，用它订阅过的 topic 的最近一次事件
	// 补一个起点，避免客户端在收到第一条增量前完全没有基准。
	if c.mode == ModeDelta {
		for topic, payload := range state.latest {
			if len(c.topics) == 0 || c.topics[topic] {
				c.pushLocked(eventFrame(0, name, topic, payload))
			}
		}
	}
}

// enqueueSnapshotLocked 取某个分区的一份全量并排队。
// 失败时发 error 帧但不关连接：一次取数失败不该打断别人的面板。
func (c *Client) enqueueSnapshotLocked(partitionName string) {
	// 注意：调用方已持有 c.mu，这里不能走会再取锁的 topicList。
	snapshot, err := c.hub.snapshot(partitionName, c.topicListLocked())
	c.seq++
	if err != nil {
		raw, _ := json.Marshal(errorFrame(c.seq, "snapshot_failed", err.Error()))
		c.enqueueRawLocked(raw)
		return
	}
	// 每个 topic 一帧：客户端因此能按 topic 局部更新，不必整屏重画。
	for _, topic := range mergedTopicOrder(c.topicListLocked(), snapshot) {
		data, hasData := snapshot.Topics[topic]
		if failure, failed := snapshot.Errors[topic]; failed {
			c.seq++
			raw, _ := json.Marshal(errorFrame(c.seq, "snapshot_failed", topic+": "+failure.Error()))
			c.enqueueRawLocked(raw)
			continue
		}
		if !hasData {
			continue
		}
		c.seq++
		raw, marshalErr := json.Marshal(snapshotFrame(c.seq, partitionName, topic, data))
		if marshalErr != nil {
			continue
		}
		c.enqueueRawLocked(raw)
	}
}

// topicListLocked 是 topicList 的不加锁版本；调用方须持 c.mu。
func (c *Client) topicListLocked() []string {
	out := make([]string, 0, len(c.topics))
	for topic := range c.topics {
		out = append(out, topic)
	}
	return out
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

// resyncNow 用一份新快照替换掉可能缺失的中间态：当前订阅的每个分区各一份。
func (c *Client) resyncNow() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drainLocked()
	if !c.mode.wantsSnapshot() {
		return
	}
	names := make([]string, 0, len(c.parts))
	for name := range c.parts {
		names = append(names, name)
	}
	for _, name := range names {
		c.enqueueSnapshotLocked(name)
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

// applySubscribe 把订阅换成一个新的分区集合，然后按需重发快照。
//
// 「换」而不是「加」：客户端每次给出完整的目标集合，服务端不需要猜它想保留谁。
// 单个分区用 `partition` 字段（等价于只有一个元素的集合），多个用 `partitions`。
func (c *Client) applySubscribe(request SubscribeRequest) {
	targets := normalizeTargets(request)
	if len(targets) == 0 {
		c.push(errorFrame(0, "bad_request", "subscribe 缺少 partition / partitions"))
		return
	}
	for _, target := range targets {
		if err := c.allowed.Allow(target); err != nil {
			c.push(errorFrame(0, "forbidden", err.Error()+": "+target))
			return
		}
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
	if len(request.Topics) > 0 {
		c.mu.Lock()
		c.topics = map[string]bool{}
		for _, topic := range request.Topics {
			if trimmed := strings.TrimSpace(topic); trimmed != "" {
				c.topics[trimmed] = true
			}
		}
		c.mu.Unlock()
	}

	// 先摘掉不在新集合里的分区，再挂上新增的。
	for _, current := range c.partsList() {
		if !containsString(targets, current) {
			c.hub.detach(c, current)
		}
	}
	for _, target := range targets {
		if !c.hasPart(target) {
			c.hub.attach(c, target)
			continue
		}
	}
	// 集合没变也要重发快照：可能是 topic/path 过滤条件变了。
	c.mu.Lock()
	c.drainLocked()
	c.scheduleResyncLocked()
	c.mu.Unlock()
}

// applyUnsubscribe 退订：不带分区就退订全部，带了就退掉那几个。
func (c *Client) applyUnsubscribe(request SubscribeRequest) {
	targets := normalizeTargets(request)
	if len(targets) == 0 {
		targets = c.partsList()
	}
	for _, target := range targets {
		c.hub.detach(c, target)
	}
}

// Run 服务一条连接直到关闭。
func (c *Client) Run(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	c.sendHello()
	for _, name := range c.initialParts() {
		c.hub.attach(c, name)
	}

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		c.writeLoop(ctx)
	}()

	protocolError := c.readLoop(ctx)
	for _, name := range c.partsList() {
		c.hub.detach(c, name)
	}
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

// normalizeTargets 把一次订阅请求规整成分区列表。
func normalizeTargets(request SubscribeRequest) []string {
	out := make([]string, 0, len(request.Partitions)+1)
	for _, name := range request.Partitions {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if trimmed := strings.TrimSpace(request.Partition); trimmed != "" {
		out = append(out, trimmed)
	}
	return uniqueStrings(out)
}

func uniqueStrings(items []string) []string {
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	return out
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

// mergedTopicOrder 先按订阅列表顺序，再补 provider 额外给出的 topic。
//
// 订阅顺序就是客户端的期望顺序：它先要 state 就先给 state。provider 多给的
// topic（业务主动补充的）排后面，按名字排序保证稳定。
func mergedTopicOrder(preferred []string, snapshot Snapshot) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(preferred)+len(snapshot.Topics))
	for _, topic := range preferred {
		if _, hasData := snapshot.Topics[topic]; hasData || snapshot.Errors[topic] != nil {
			seen[topic] = true
			out = append(out, topic)
		}
	}
	rest := make([]string, 0, len(snapshot.Topics))
	for topic := range snapshot.Topics {
		if !seen[topic] {
			rest = append(rest, topic)
		}
	}
	sortStrings(rest)
	return append(out, rest...)
}
