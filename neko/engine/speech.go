// speech.go 把「我想跟谁说句话」变成一次真实的发送。
//
// 规则层只能在自己身上记「想跟谁说」（写别人的对话目录属于跨实体写，
// 角色库的规则做不到）。所以引擎在 tick 末尾扫一遍这个意图，
// 通过注入的 Speaker 真的发出去，然后把意图清空。
//
// 和 mailbox.go 是同一对：一个读、一个写，都用接口隔开，
// 免得 engine 依赖 workspace（会多一条成环的边）。
package engine

import (
	"strings"
)

// speechCooldownMinutes 是说完之后安静多久。
//
// 120 分钟：一句话之后安静两个小时。太短会把对方信箱刷屏
// （信箱投影是全量未读，几十条会立刻把角色数据撑大）。
const speechCooldownMinutes = 120

// SpeechRequest 是一次待发送的对话。
type SpeechRequest struct {
	// From / To 都是实体 id 或角色名。To 允许是名字（场景在场列表给的是 id，
	// 但脚本取的是 基础.名字），由 Speaker 自己解析。
	From string
	To   string
	Body string
}

// Speaker 把一条对话真的送出去。返回 false 表示发送失败（对方不存在等）。
type Speaker interface {
	Say(request SpeechRequest) bool
}

// NewSpeaker 从函数造一个 Speaker。
func NewSpeaker(say func(SpeechRequest) bool) Speaker {
	return speakerFunc(say)
}

type speakerFunc func(SpeechRequest) bool

func (f speakerFunc) Say(request SpeechRequest) bool { return f(request) }

// SetSpeaker 装上发送通道。nil 表示「想说话」只记在数据里不真发。
func (m *StateMachine) SetSpeaker(speaker Speaker) {
	m.speaker = speaker
}

// flushSpeech 把每个角色的待说话意图发出去，然后清空意图。
//
// 清空在发送之后、无论成败：失败还留着意图会导致每 tick 重试一次，
// 而「对方不在这个房间/已经不存在」这类失败重试多少次都一样。
// 失败信息写进 自主.说明，让人看得见。
func (m *StateMachine) flushSpeech() {
	if m.speaker == nil {
		return
	}
	for _, ent := range m.store.ListAll() {
		if !m.isRole(ent.ID) {
			continue
		}
		to, _ := ent.GetOrNone("自主.想说话对象").(string)
		if strings.TrimSpace(to) == "" {
			continue
		}
		body, _ := ent.GetOrNone("自主.想说话内容").(string)
		from, _ := ent.GetOrNone("基础.名字").(string)
		// 发出去之前先把意图清空：Say 可能触发对方的处理，重入时不该看到旧意图。
		_ = ent.Set("自主.想说话内容", "")
		_ = ent.Set("自主.想说话对象", "")
		ok := m.speaker.Say(SpeechRequest{From: strings.TrimSpace(from), To: strings.TrimSpace(to), Body: strings.TrimSpace(body)})
		// 说完立刻进冷却，不等脚本的 auSpoken。
		//
		// 那条规则的条件是「对象非空 ∧ 内容为空」——而内容正是这里清掉的，
		// 所以它要**下一个** tick 才成立，中间留了一个 tick 的窗口。
		// 实测这个窗口里会重复发同一条（`梦梦，喵~` 连发三条）。
		_ = ent.Set("自主.冷却", speechCooldownMinutes)
		if !ok {
			_ = ent.Set("自主.说明", "想跟"+to+"说话，但没能送达")
		}
	}
}

// 说明：`自主.说明` 里的异常文案也走同一个道理——脚本的规则体不能拼接字符串，
// 所以失败信息在这里拼好再写进去（引擎侧是 Go，没有那个限制）。
