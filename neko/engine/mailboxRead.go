// mailboxRead.go 让角色「读过」消息这件事能传出去。
//
// 投影（mailbox.go）是单向的：读文件系统 → 写角色字段。但角色读过之后
// 需要把那个字段清掉，否则投影会一直把它贴回来，未读数永远不降。
//
// 做法和 speech.go 一样：规则只在自己身上记一个「已读」意图，
// 引擎在 tick 末尾把它变成一次真正的 MarkRead，然后清空意图。
package engine

import (
	"strings"
)

// Reader 把「我读过消息了」传出去。返回 false 表示没能标记。
type Reader interface {
	MarkRead(entityID string) bool
}

// NewReader 从函数造一个 Reader。
func NewReader(mark func(entityID string) bool) Reader {
	return readerFunc(mark)
}

type readerFunc func(entityID string) bool

func (f readerFunc) MarkRead(entityID string) bool { return f(entityID) }

// SetReader 装上「标记已读」的通道。nil 表示不同步。
func (m *StateMachine) SetReader(reader Reader) {
	m.reader = reader
}

// flushMailboxRead 处理「已读」意图。
//
// 清空在标记之后、无论成败：失败还留着会导致每 tick 重试，
// 而「消息文件读不到」这类失败重试多少次都一样。
func (m *StateMachine) flushMailboxRead() {
	if m.reader == nil {
		return
	}
	for _, ent := range m.store.ListAll() {
		if !m.isRole(ent.ID) {
			continue
		}
		flag, _ := ent.GetOrNone("信箱.待标记已读").(string)
		if strings.TrimSpace(flag) == "" {
			continue
		}
		_ = ent.Set("信箱.待标记已读", "")
		m.reader.MarkRead(ent.ID)
	}
}
