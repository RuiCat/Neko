// 对话测试：发到对方 inbox，自己留 outbox，双向隔离。
package workspace_test

import (
	"testing"

	"github.com/RuiCat/Neko/workspace"
)

// TestSendLandsInBothBoxes 固定「对方收件箱 + 自己发件箱各一份」。
func TestSendLandsInBothBoxes(t *testing.T) {
	manager, _ := newManager(t)
	message, err := manager.Send("角色:猫猫", "角色:梦梦", "晚上一起吃饭？", "闲聊")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if message.ID == "" || message.From != "角色:猫猫" || message.To != "角色:梦梦" {
		t.Fatalf("消息字段不对: %+v", message)
	}

	inbox, err := manager.For("角色:梦梦").Talk().Inbox(0)
	if err != nil {
		t.Fatalf("Inbox: %v", err)
	}
	if len(inbox) != 1 || inbox[0].Body != "晚上一起吃饭？" {
		t.Fatalf("梦梦收件箱: %+v", inbox)
	}

	outbox, err := manager.For("角色:猫猫").Talk().Outbox(0)
	if err != nil {
		t.Fatalf("Outbox: %v", err)
	}
	if len(outbox) != 1 || outbox[0].ID != message.ID {
		t.Fatalf("猫猫发件箱: %+v", outbox)
	}
}

// TestSendCreatesTargetWorkspace 固定「对方还没工作区也能收」。
func TestSendCreatesTargetWorkspace(t *testing.T) {
	manager, _ := newManager(t)
	if manager.Exists("新角色") {
		t.Fatal("前提：还没工作区")
	}
	if _, err := manager.Send("猫猫", "新角色", "你好", ""); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if !manager.Exists("新角色") {
		t.Fatal("发送后应自动建出对方工作区")
	}
}

// TestSendRejectsBadInput 固定参数校验。
func TestSendRejectsBadInput(t *testing.T) {
	manager, _ := newManager(t)
	if _, err := manager.Send("", "猫猫", "x", ""); err == nil {
		t.Fatal("空发送方应报错")
	}
	if _, err := manager.Send("猫猫", "", "x", ""); err == nil {
		t.Fatal("空接收方应报错")
	}
	if _, err := manager.Send("猫猫", "梦梦", "  ", ""); err == nil {
		t.Fatal("空正文应报错")
	}
	overflow := make([]byte, workspace.MAX_MESSAGE_BYTES+1)
	for i := range overflow {
		overflow[i] = 'x'
	}
	if _, err := manager.Send("猫猫", "梦梦", string(overflow), ""); err == nil {
		t.Fatal("超长正文应报错")
	}
}

// TestMarkRead 固定已读标记。
func TestMarkRead(t *testing.T) {
	manager, _ := newManager(t)
	first, err := manager.Send("猫猫", "梦梦", "第一条", "")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	talk := manager.For("梦梦").Talk()
	inbox, _ := talk.Inbox(0)
	if len(inbox) != 1 || inbox[0].Read {
		t.Fatalf("新消息应为未读: %+v", inbox)
	}
	changed, err := talk.MarkRead([]string{first.ID})
	if err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	if changed != 1 {
		t.Fatalf("标记数 = %d", changed)
	}
	inbox, _ = talk.Inbox(0)
	if !inbox[0].Read {
		t.Fatal("应为已读")
	}
}

// TestInboxIsNotSharedBetweenEntities 固定「收件箱不串」。
func TestInboxIsNotSharedBetweenEntities(t *testing.T) {
	manager, _ := newManager(t)
	if _, err := manager.Send("猫猫", "梦梦", "只给梦梦", ""); err != nil {
		t.Fatalf("Send: %v", err)
	}
	// 第三方看不到这条
	other, err := manager.For("角色:第三人").Talk().Inbox(0)
	if err != nil {
		t.Fatalf("Inbox: %v", err)
	}
	if len(other) != 0 {
		t.Fatalf("第三方不该看到消息: %+v", other)
	}
}
