// talk.go 是实体之间的消息：写对方的 inbox，自己留一份 outbox。
package workspace

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/RuiCat/Neko/vfs"
)

// Message 是一条实体间的消息。
type Message struct {
	ID     string    `json:"id"`
	From   string    `json:"from"`
	To     string    `json:"to"`
	Body   string    `json:"body"`
	Topic  string    `json:"topic,omitempty"`
	SentAt time.Time `json:"sent_at"`
	Read   bool      `json:"read"`
}

// MAX_MESSAGE_BYTES 限制单条消息正文长度，避免有人把整个文件贴进来。
const MAX_MESSAGE_BYTES = 16 * 1024

// Talk 是一个实体的对话目录。
type Talk struct {
	fs   vfs.FS
	self string
}

// Inbox 读自己收到的消息，最新的在前。limit 0 表示全部。
func (t *Talk) Inbox(limit int) ([]Message, error) {
	return t.read(DIR_TALK+"/"+DIR_INBOX, limit)
}

// Outbox 读自己发出的消息，最新的在前。
func (t *Talk) Outbox(limit int) ([]Message, error) {
	return t.read(DIR_TALK+"/"+DIR_OUTBOX, limit)
}

// MarkRead 把指定 id 的消息标记为已读。
func (t *Talk) MarkRead(ids []string) (int, error) {
	wanted := map[string]bool{}
	for _, id := range ids {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			wanted[trimmed] = true
		}
	}
	if len(wanted) == 0 {
		return 0, nil
	}
	dir := DIR_TALK + "/" + DIR_INBOX
	infos, err := t.fs.List(dir)
	if err != nil {
		if isNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	changed := 0
	for _, info := range infos {
		if info.IsDir() || !strings.HasSuffix(info.Name, ".json") {
			continue
		}
		name := dir + "/" + info.Name
		raw, readErr := t.fs.ReadFile(name)
		if readErr != nil {
			continue
		}
		var message Message
		if json.Unmarshal(raw, &message) != nil {
			continue
		}
		if !wanted[message.ID] || message.Read {
			continue
		}
		message.Read = true
		patched, marshalErr := json.MarshalIndent(message, "", "  ")
		if marshalErr != nil {
			continue
		}
		if writeErr := t.fs.WriteFile(name, patched, vfs.WriteOptions{}); writeErr != nil {
			return changed, writeErr
		}
		changed++
	}
	return changed, nil
}

// read 读一个方向的消息目录。
func (t *Talk) read(dir string, limit int) ([]Message, error) {
	infos, err := t.fs.List(dir)
	if err != nil {
		if isNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]Message, 0, len(infos))
	for _, info := range infos {
		if info.IsDir() || !strings.HasSuffix(info.Name, ".json") {
			continue
		}
		raw, readErr := t.fs.ReadFile(dir + "/" + info.Name)
		if readErr != nil {
			continue
		}
		var message Message
		if json.Unmarshal(raw, &message) != nil {
			continue
		}
		out = append(out, message)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SentAt.After(out[j].SentAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// Send 把消息投递到目标实体的 inbox，并在自己的 outbox 留一份。
//
// 为什么落盘而不是直接推送：对方可能没在线。写进对方的目录之后，
// 在线就用 ws 推一条事件（由调用方做），离线就等对方下次 Inbox 捞到。
func (m *Manager) Send(from, to, body, topic string) (Message, error) {
	from = strings.TrimSpace(from)
	to = strings.TrimSpace(to)
	if from == "" {
		return Message{}, fmt.Errorf("发送方实体为空")
	}
	if to == "" {
		return Message{}, fmt.Errorf("接收方实体为空")
	}
	if strings.TrimSpace(body) == "" {
		return Message{}, fmt.Errorf("消息正文为空")
	}
	if len(body) > MAX_MESSAGE_BYTES {
		return Message{}, fmt.Errorf("消息正文 %d 字节，超过上限 %d", len(body), MAX_MESSAGE_BYTES)
	}

	id, err := newID("msg")
	if err != nil {
		return Message{}, err
	}
	message := Message{ID: id, From: from, To: to, Body: body, Topic: topic, SentAt: time.Now().UTC()}
	raw, err := json.MarshalIndent(message, "", "  ")
	if err != nil {
		return Message{}, err
	}

	// 时间前缀让目录列举本身就是时间序，不用全读再排序。
	stamp := message.SentAt.Format("20060102T150405")
	name := fmt.Sprintf("%s-%s.json", EscapeID(from), stamp)

	target := m.For(to)
	if err := target.Ensure(); err != nil {
		return Message{}, fmt.Errorf("建对方工作区失败: %w", err)
	}
	if err := target.fs.WriteFile(DIR_TALK+"/"+DIR_INBOX+"/"+name, raw, vfs.WriteOptions{}); err != nil {
		return Message{}, fmt.Errorf("写入对方 inbox 失败: %w", err)
	}

	source := m.For(from)
	if err := source.Ensure(); err != nil {
		return Message{}, err
	}
	if err := source.fs.WriteFile(DIR_TALK+"/"+DIR_OUTBOX+"/"+name, raw, vfs.WriteOptions{}); err != nil {
		// 自己那份写失败不回滚对方的：消息已经送达，缺一份副本不算致命。
		return message, nil
	}
	return message, nil
}
