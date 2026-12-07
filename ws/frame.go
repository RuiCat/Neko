// frame.go 定义帧词汇。代码不写业务 topic —— topic 是注册时给的名字。
package ws

import "time"

// Frame 类型。
const (
	// FrameHello 是连接建立后第一帧，报告服务端版本与时间。
	FrameHello = "hello"
	// FrameSnapshot 是一个 topic 的全量视图。
	FrameSnapshot = "snapshot"
	// FrameEvent 是一个增量事件。
	FrameEvent = "event"
	// FrameError 是服务端返回的错误。
	FrameError = "error"
)

// 客户端可发的帧。
const (
	// ClientSubscribe 订阅一个分区。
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
	// Partition 是分区名（业务侧给的名字，通常是实体 id）。
	Partition string `json:"partition"`
	// Mode 是 snapshot / delta / both。
	Mode SubscribeMode `json:"mode,omitempty"`
	// Paths 是字段前缀过滤（空表示不过滤）。
	Paths []string `json:"paths,omitempty"`
}

// helloFrame 报告连接身份。
func helloFrame(seq uint64, version string, now time.Time) map[string]any {
	return map[string]any{
		"type": FrameHello, "seq": seq, "version": version,
		"serverTime": now.UTC().Format(time.RFC3339Nano),
	}
}

// snapshotFrame 包一份全量。
func snapshotFrame(seq uint64, partition string, data any) map[string]any {
	return map[string]any{
		"type": FrameSnapshot, "seq": seq, "partition": partition, "data": data,
	}
}

// eventFrame 包一个增量。
func eventFrame(seq uint64, partition, topic string, payload any) map[string]any {
	return map[string]any{
		"type": FrameEvent, "seq": seq, "partition": partition, "topic": topic, "data": payload,
	}
}

// errorFrame 包一个错误。
func errorFrame(seq uint64, code, message string) map[string]any {
	return map[string]any{"type": FrameError, "seq": seq, "code": code, "message": message}
}
