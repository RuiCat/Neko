// 订阅授权测试：允许集合决定一条连接能看哪些分区。
package ws

import (
	"testing"
)

// TestSubscribeOtherPartitionIsForbidden 是推送到位的隔离断言。
//
// 没有它的话，凭据只绑了猫猫的连接发一帧 subscribe{partition:梦梦}
// 就能收到别人的字段变更。
func TestSubscribeOtherPartitionIsForbidden(t *testing.T) {
	hub := NewHub(&provider{}, "test")
	client, frames := newFakeClient(hub, "猫猫", ModeBoth)
	client.allowed = ParsePartitions([]string{"猫猫"})
	hub.attach(client, "猫猫")
	frames.drain()

	client.applySubscribe(SubscribeRequest{Type: ClientSubscribe, Partition: "梦梦"})

	kinds := frames.kinds()
	if !contains(kinds, FrameError) {
		t.Fatalf("订阅别人的分区应返回 error，收到 %v", kinds)
	}
	if client.hasPart("梦梦") {
		t.Fatal("被拒后不该挂上那个分区")
	}
	if !client.hasPart("猫猫") {
		t.Fatal("被拒后自己的分区不该被摘掉")
	}
}

// TestSubscribeOwnPartitionAllowed 验证订阅自己不受影响。
func TestSubscribeOwnPartitionAllowed(t *testing.T) {
	hub := NewHub(&provider{}, "test")
	client, _ := newFakeClient(hub, "猫猫", ModeBoth)
	client.allowed = ParsePartitions([]string{"猫猫"})
	hub.attach(client, "猫猫")

	if err := client.allowed.Allow("猫猫"); err != nil {
		t.Fatalf("订阅自己应允许: %v", err)
	}
}

// TestNoAllowListMeansOpen 验证没有集合时行为与历史一致（单机面板）。
//
// 授权数据现在跟着连接走：nil 集合 = 不限，非 nil 才是白名单。
// 这两者不能混——混了就会出现「空集合被当成不限」的越权。
func TestNoAllowListMeansOpen(t *testing.T) {
	var open PartitionSet
	if err := open.Allow("梦梦"); err != nil {
		t.Fatalf("nil 集合不该限制: %v", err)
	}
	empty := ParsePartitions([]string{})
	if err := empty.Allow("梦梦"); err == nil {
		t.Fatal("空集合应拒绝一切（它和白名单为 nil 是两件事）")
	}
}

// TestMultiPartitionSubscribe 是一条连接订阅多个分区的核心断言：
// 允许集合里的分区可以同时订上，集合外的仍然被拒。
func TestMultiPartitionSubscribe(t *testing.T) {
	hub := NewHub(&provider{}, "test")
	client, frames := newFakeClient(hub, "猫猫", ModeBoth)
	client.allowed = ParsePartitions([]string{"猫猫", "梦梦"})
	hub.attach(client, "猫猫")
	frames.drain()

	client.applySubscribe(SubscribeRequest{Type: ClientSubscribe, Partitions: []string{"猫猫", "梦梦"}})
	if !client.hasPart("梦梦") {
		t.Fatalf("允许集合里的第二个分区应能订上，当前 %v", client.partsList())
	}

	// 集合外的依旧被拒。
	client.applySubscribe(SubscribeRequest{Type: ClientSubscribe, Partitions: []string{"猫猫", "路人"}})
	if client.hasPart("路人") {
		t.Fatal("集合外的分区不该被挂上")
	}
	if !contains(frames.kinds(), FrameError) {
		t.Fatal("越权订阅应返回 error 帧")
	}
}

// TestSubscribeReplacesPreviousSet 验证「换」而不是「追加」的语义。
func TestSubscribeReplacesPreviousSet(t *testing.T) {
	hub := NewHub(&provider{}, "test")
	client, _ := newFakeClient(hub, "猫猫", ModeBoth)
	client.allowed = ParsePartitions([]string{"猫猫", "梦梦"})
	hub.attach(client, "猫猫")
	client.applySubscribe(SubscribeRequest{Type: ClientSubscribe, Partitions: []string{"猫猫", "梦梦"}})

	client.applySubscribe(SubscribeRequest{Type: ClientSubscribe, Partition: "猫猫"})
	if client.hasPart("梦梦") {
		t.Fatalf("新集合里没有的分区应被摘掉，当前 %v", client.partsList())
	}
}

// TestUnsubscribeAll 验证不带分区就退订全部。
func TestUnsubscribeAll(t *testing.T) {
	hub := NewHub(&provider{}, "test")
	client, _ := newFakeClient(hub, "猫猫", ModeBoth)
	client.allowed = ParsePartitions([]string{"猫猫", "梦梦"})
	hub.attach(client, "猫猫")
	client.applySubscribe(SubscribeRequest{Type: ClientSubscribe, Partitions: []string{"猫猫", "梦梦"}})

	client.applyUnsubscribe(SubscribeRequest{Type: ClientUnsubscribe})
	if got := client.partsList(); len(got) != 0 {
		t.Fatalf("应退订全部，实际还留着 %v", got)
	}
}

// TestParsePartitions 规整空白与重复项。
func TestParsePartitions(t *testing.T) {
	set := ParsePartitions([]string{" 猫猫 ", "梦梦", "猫猫", ""})
	if len(set) != 2 {
		t.Fatalf("应剩 2 个分区，实际 %v", set.List())
	}
	if err := set.Allow("梦梦"); err != nil {
		t.Fatal("梦梦应被允许")
	}
	if err := set.Allow("路人"); err == nil {
		t.Fatal("路人应被拒绝")
	}
}
