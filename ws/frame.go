// frame.go 定义帧词汇。库不写死任何 topic 名 —— topic 是业务给的名字。
package ws

import "time"

// Frame 类型。
const (
	// FrameHello 是连接建立后第一帧，报告服务端版本与时间。
	FrameHello = "hello"
	// FrameSnapshot 是一个 topic 的全量视图。
	FrameSnapshot = "snapshot"
	// FrameEvent 是一个 topic 的增量事件。
	FrameEvent = "event"
	// FrameError 是服务端返回的错误。
	FrameError = "error"
)

// 客户端可发的帧。
const (
	// ClientSubscribe 订阅（换分区或换 topic 集合）。
	ClientSubscribe = "subscribe"
	// ClientUnsubscribe 退订。
	ClientUnsubscribe = "unsubscribe"
	// ClientPing 心跳。
	ClientPing = "ping"
	// ClientPong 心跳回应。
	ClientPong = "pong"
)

// SubscribeMode 决定订阅要全量还是差异。
type SubscribeMode string

const (
	// ModeSnapshot 只要全量快照。
	ModeSnapshot SubscribeMode = "snapshot"
	// ModeDelta 只要增量事件。
	ModeDelta SubscribeMode = "delta"
	// ModeBoth 先快照后增量（默认）。
	ModeBoth SubscribeMode = "both"
)

// ParseMode 归一化订阅模式；空或未知都回落 both。
func ParseMode(raw string) SubscribeMode {
	switch SubscribeMode(raw) {
	case ModeSnapshot:
		return ModeSnapshot
	case ModeDelta:
		return ModeDelta
	default:
		return ModeBoth
	}
}

// wantsSnapshot 报告该模式是否需要全量。
func (m SubscribeMode) wantsSnapshot() bool { return m == ModeSnapshot || m == ModeBoth }

// wantsDelta 报告该模式是否需要增量。
func (m SubscribeMode) wantsDelta() bool { return m == ModeDelta || m == ModeBoth }

// SubscribeRequest 是客户端的一次订阅。
type SubscribeRequest struct {
	// Type 是 ClientSubscribe / ClientUnsubscribe / ClientPing。
	Type string `json:"type"`
	// Partition 是单个分区名（业务侧给的名字，通常是实体 id）。
	// 与 Partitions 二选一即可；两个都给时合并。
	Partition string `json:"partition"`
	// Partitions 是一次订阅的目标分区集合（多实体凭据用）。
	// 语义是「换成这一组」而不是「追加」：客户端每次给全集，服务端不猜。
	Partitions []string `json:"partitions,omitempty"`
	// Mode 是 snapshot / delta / both。
	Mode SubscribeMode `json:"mode,omitempty"`
	// Topics 是订阅的 topic 列表（空表示全收）。
	Topics []string `json:"topics,omitempty"`
	// Paths 是字段前缀过滤（空表示不过滤）。
	Paths []string `json:"paths,omitempty"`
}

// helloFrame 报告连接身份。extra 让业务补充自己的字段（如 readOnly）。
//
// partitions 是这条连接**被允许订阅的全部分区**：客户端据此在第一次快照之前
// 就知道「我有几个角色可看」，不必等下一条帧才把切换条画出来。
// nil（不限）时不带这个字段——空数组会被误读成「一个都没有」。
func helloFrame(seq uint64, version string, extra map[string]any, principal string, partitions []string, now time.Time) map[string]any {
	frame := map[string]any{
		"type": FrameHello, "seq": seq, "version": version,
		"serverTime": now.UTC().Format(time.RFC3339Nano),
	}
	if len(partitions) > 0 {
		frame["partitions"] = partitions
		primary := principal
		if primary == "" {
			primary = partitions[0]
		}
		frame["partition"] = primary
	}
	for key, value := range extra {
		frame[key] = value
	}
	return frame
}

// snapshotFrame 包一份 topic 全量。
func snapshotFrame(seq uint64, partition, topic string, data any) map[string]any {
	return map[string]any{
		"type": FrameSnapshot, "seq": seq,
		"partition": partition, "topic": topic, "data": data,
	}
}

// eventFrame 包一个通用增量（type=event，payload 在 data 里）。
func eventFrame(seq uint64, partition, topic string, payload any) map[string]any {
	return map[string]any{
		"type": FrameEvent, "seq": seq,
		"partition": partition, "topic": topic, "data": payload,
	}
}

// TypedEvent 让业务用「以 topic 为帧类型」的形式推送。
//
// 有些客户端（包括本仓库的面板）期望 `{"type":"tick","result":...}` 这样的
// 裸帧，而不是统一的 event 包装。库不判断哪种更好——由业务在 Publish 时选择。
//
// 字段为 nil 的那些不会出现在帧里，所以只给要用的字段赋值即可。
type TypedEvent struct {
	// Type 是帧类型，通常等于 topic。
	Type string
	// Fields 是帧的其余字段（payload 摊平到顶层，不做包装）。
	Fields map[string]any
}

// errorFrame 包一个错误。
func errorFrame(seq uint64, code, message string) map[string]any {
	return map[string]any{"type": FrameError, "seq": seq, "code": code, "message": message}
}

// typedFrame 把 TypedEvent 渲染成一帧。
//
// partition 一定要带上：一条连接可能同时订阅多个分区，客户端要靠它区分
// 「这帧是猫猫的还是梦梦的」，否则多个角色的数字会混在一起。
func typedFrame(seq uint64, partition string, event TypedEvent) map[string]any {
	frame := map[string]any{"type": event.Type, "seq": seq, "partition": partition}
	for key, value := range event.Fields {
		frame[key] = value
	}
	return frame
}

// sortStrings 是插入排序：topic 数量很少，不值得 import sort。
func sortStrings(items []string) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j] < items[j-1]; j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}
