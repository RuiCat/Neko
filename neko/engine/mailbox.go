// mailbox.go 把「谁给我发了什么」投影到角色自己的数据上。
//
// 问题：消息存在 workspace 的文件系统里（`talk/inbox/*.json`），而角色的
// 数据里什么都没有。于是**内核完全不知道有人跟自己说过话**——
// 关系不会变、情绪不会动、也不会回一句。说话只能靠外部 push，
// 说完对方也没反应。
//
// 和 在场 / 携带 / 场景.物品 同一套做法：引擎每 tick 从「别处的真相」
// 反推一份视图到实体上，让脚本能读到。
//
// 为什么不直接把 Message 类型搬进引擎：那会让 engine 依赖 workspace，
// 而 workspace 依赖 vfs、engine 依赖 entity —— 多一条边就多一个环的风险。
// 用一个最小的接口（三个字段）隔开，装配层负责适配。
package engine

import (
	"sort"
	"strings"

	"github.com/RuiCat/Neko/neko/entity"
)

// InboxEntry 是投影用的一条未读消息（只保留给脚本看的那几个字段）。
type InboxEntry struct {
	// From 是发送方的实体 id（"角色:梦梦"）。
	From string
	// Body 是消息正文，已经截断过（见 MailboxSource）。
	Body string
	// Topic 是话题标签，可能为空。
	Topic string
}

// MailboxSource 读一个实体的未读消息。返回 nil 表示「没有信箱」
// （没接工作区，或这个实体没被创建过对话目录）。
type MailboxSource interface {
	Unread(entityID string) []InboxEntry
}

// NewMailboxSource 从函数造一个 MailboxSource，方便装配层直接传闭包。
func NewMailboxSource(read func(entityID string) []InboxEntry) MailboxSource {
	return mailboxFunc(read)
}

type mailboxFunc func(entityID string) []InboxEntry

func (f mailboxFunc) Unread(entityID string) []InboxEntry { return f(entityID) }

// SetMailboxSource 装上读未读消息的来源。nil 表示不同步。
func (m *StateMachine) SetMailboxSource(source MailboxSource) {
	m.mailbox = source
}

// reconcileMailbox 把每个角色的未读消息投影到 信箱.未读。
//
// 只写「发件人 + 摘要」而不是全文：一条消息 16 KB，十个人同时说话就是
// 上百 KB 挂在角色身上，每次 tick 深拷贝。摘要 40 字足够让模型判断
// 「谁在跟我说话、大概说了什么」，要看全文有 talk_inbox 工具。
//
// 另外单独存 未读数 与 最后发件人：前者用于「有没有人找我」这类判断
// （不用每次算列表长度），后者用于「要不要回应他」。
func (m *StateMachine) reconcileMailbox() {
	if m.mailbox == nil {
		return
	}
	field := strings.TrimSpace(mailboxField)
	if field == "" {
		return
	}
	for _, ent := range m.store.ListAll() {
		if !m.isRole(ent.ID) {
			continue
		}
		entries := m.mailbox.Unread(ent.ID)
		summaries := make([]any, 0, len(entries))
		lastFrom := ""
		for _, entry := range entries {
			summaries = append(summaries, mailboxSummary(entry))
			if lastFrom == "" {
				lastFrom = strings.TrimSpace(entry.From)
			}
		}
		sort.SliceStable(summaries, func(i, j int) bool {
			return summaries[i].(string) < summaries[j].(string)
		})
		current := mailboxStrings(ent, field)
		if equalStringSlices(current, mailboxAsStrings(summaries)) &&
			mailboxCount(ent) == len(entries) {
			continue
		}
		_ = ent.Set(field, summaries)
		_ = ent.Set("信箱.未读数", len(entries))
		_ = ent.Set("信箱.最后发件人", lastFrom)
	}
}

// mailboxField 是投影目标（角色身上的字段）。
const mailboxField = "信箱.未读"

// mailboxSummary 把一条消息压成「发件人：前 40 字」。
func mailboxSummary(entry InboxEntry) string {
	from := strings.TrimSpace(entry.From)
	if from == "" {
		from = "某人"
	}
	body := strings.TrimSpace(entry.Body)
	runes := []rune(body)
	if len(runes) > 40 {
		body = string(runes[:40]) + "…"
	}
	return from + "：" + body
}

// mailboxStrings 读当前的投影值。
func mailboxStrings(ent *entity.Entity, path string) []string {
	raw, ok := ent.GetOrNone(path).([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

// mailboxAsStrings 把 []any 转成 []string 以便比较。
func mailboxAsStrings(items []any) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

// mailboxCount 读当前投影的未读数。
func mailboxCount(ent *entity.Entity) int {
	if value, ok := toFloatValue(ent.GetOrNone("信箱.未读数")); ok {
		return int(value)
	}
	return 0
}
