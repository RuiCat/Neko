// publish.go forwards script push messages to the session board: the engine
// writes 交互.推送.消息, and subscribed sessions receive it as a board delta.
package mcpserver

import (
	"strings"

	"github.com/RuiCat/Neko/neko/diagnostics"
	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/observation"
)

// pushMessagePath is the field the script push rule writes the message to.
const pushMessagePath = "交互.推送.消息"

// Escalation paths of the fallback-completion kernel. 请求.已发 reaching 2 means
// one resend already went unnoticed, which is when the host is asked to start a
// turn; 请求.提示 carries the self-contained card it should deliver.
const (
	escalationCountPath = "请求.已发"
	escalationTextPath  = "请求.提示"
	escalationThreshold = 2
)

// SetBoardPublisher wires the session-board publisher. Without it the tick
// behaves exactly as before: script messages stay in the observation stream.
func (s *Server) SetBoardPublisher(publish func(entityID, text string)) {
	s.boardPublisherMu.Lock()
	s.boardPublisher = publish
	s.boardPublisherMu.Unlock()
}

// SetEscalationPublisher wires the upgrade channel of the fallback-completion
// kernel: once 请求.已发 reaches 2 (one resend already went unanswered) the tick
// hands the entity's 请求.提示 card to publish. Without it escalation stays on
// the observation/board channel only.
func (s *Server) SetEscalationPublisher(publish func(entityID, text string)) {
	s.escalationMu.Lock()
	s.escalationPublisher = publish
	s.escalationMu.Unlock()
}

// publishTick forwards each changed push message of a finished tick, and asks
// the escalation publisher to start a turn when a request went unanswered.
// Neither write can fail a tick: a broken sink only loses that message.
func (s *Server) publishTick(result engine.TickResult) {
	s.boardPublisherMu.RLock()
	publish := s.boardPublisher
	s.boardPublisherMu.RUnlock()
	s.escalationMu.RLock()
	escalate := s.escalationPublisher
	s.escalationMu.RUnlock()
	if publish == nil && escalate == nil && s.diagnostics == nil {
		return
	}
	for _, group := range observation.ChangesFromWrites(result.Writes) {
		for _, change := range group.Changes {
			switch change.Path {
			case pushMessagePath:
				if publish == nil {
					continue
				}
				text, ok := change.To.(string)
				if !ok || strings.TrimSpace(text) == "" {
					continue
				}
				publish(group.Entity, text)
			case escalationCountPath:
				if countOf(change.To) < escalationThreshold {
					continue
				}
				if escalate == nil {
					// 没有宿主驱动（astrbox-mcp 单独跑）时，升级无处投递；
					// 记一条诊断，这样面板上能看到「有人在等补全」而不是静默。
					s.recordEscalationDiagnostic(group.Entity)
					continue
				}
				text := s.escalationText(group.Entity)
				if text == "" {
					continue
				}
				escalate(group.Entity, text)
			}
		}
	}
}

// recordEscalationDiagnostic notes an unanswered fallback request when no
// escalation publisher is wired. The code is stable so the panel can filter it.
//
// 这是**纯 MCP 部署下的预期行为**，不是配置缺失。`serve` 模式没有「会话回合」
// 这个概念——没有人坐在那里等模型回复，所以「升级一条请求」没有地方可投。
// 请求卡本身仍在 `请求.提示` 里，任何客户端都能读。
//
// 文案原来写「无投递通道（未接上下文驱动）」，读起来像配错了什么。实测这个
// 告警在诊断里长期挂着 1–2 条，每轮 review 都要重新判断一遍「这是不是 bug」。
// 改成明说「当前模式如此」，并给出真正该做的事。
func (s *Server) recordEscalationDiagnostic(entityID string) {
	if s.diagnostics == nil {
		return
	}
	s.diagnostics.Add(diagnostics.Record{
		Code:     "fallback.escalation",
		Severity: diagnostics.SEVERITY_WARNING,
		Source:   "mcpserver",
		Entity:   entityID,
		Message:  "兜底补全请求已升级，但当前是纯 MCP 模式，没有会话回合可投递（预期行为）",
		Hint:     "请求卡在 请求.提示 里，客户端可直接读；要让它自动起回合，用 neko-mcp context/chat 而不是 serve",
	})
}

// escalationText reads the request card of one entity for the escalation
// publisher. A missing entity or field yields "" so the caller skips it.
// escalationText reads the request card for the escalation publisher.
//
// 这里读并集而不是某个连接的视图：升级推送发生在 tick 之后，没有「当前连接」
// 这个概念——它是服务端主动行为，要能看到任何实体的请求行。
func (s *Server) escalationText(entityID string) string {
	if s.store == nil {
		return ""
	}
	ent := s.store.Get(entityID)
	if ent == nil {
		return ""
	}
	raw, err := ent.Get(escalationTextPath)
	if err != nil {
		return ""
	}
	text, ok := raw.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(text)
}

// countOf renders one numeric change as an int, tolerating the int/float shapes
// the engine and the JSON store both produce.
func countOf(value any) int {
	switch typed := value.(type) {
	case int:
		return typed
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	case float32:
		return int(typed)
	}
	return 0
}
