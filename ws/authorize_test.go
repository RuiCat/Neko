// 订阅授权测试：绑定猫猫的连接不能订阅梦梦的分区。
package ws

import (
	"errors"
	"testing"
)

// TestSubscribeOtherPartitionIsForbidden 是推送到位的隔离断言。
//
// 没有它的话，Header 约束只在「读工具」上成立：连接握手绑了猫猫，
// 发一帧 subscribe{partition:梦梦} 就能收到别人的字段变更。
func TestSubscribeOtherPartitionIsForbidden(t *testing.T) {
	hub := NewHub(&provider{}, "test")
	hub.SetPolicy(PartitionPolicyFunc(SelfOnly))

	client, frames := newFakeClient(hub, "猫猫", ModeBoth)
	client.setPrincipal("猫猫")
	hub.attach(client, "猫猫")
	frames.drain()

	client.applySubscribe(SubscribeRequest{Type: ClientSubscribe, Partition: "梦梦"})

	kinds := frames.kinds()
	if !contains(kinds, FrameError) {
		t.Fatalf("订阅别人的分区应返回 error，收到 %v", kinds)
	}
	if client.partName != "猫猫" {
		t.Fatalf("被拒后分区不应改变，实际 %q", client.partName)
	}
}

// TestSubscribeOwnPartitionAllowed 验证订阅自己不受影响。
func TestSubscribeOwnPartitionAllowed(t *testing.T) {
	hub := NewHub(&provider{}, "test")
	hub.SetPolicy(PartitionPolicyFunc(SelfOnly))
	client, _ := newFakeClient(hub, "猫猫", ModeBoth)
	client.setPrincipal("猫猫")
	hub.attach(client, "猫猫")

	if err := hub.allow("猫猫", "猫猫"); err != nil {
		t.Fatalf("订阅自己应允许: %v", err)
	}
}

// TestNoPolicyMeansOpen 验证不装策略时行为与历史一致（单机面板）。
func TestNoPolicyMeansOpen(t *testing.T) {
	hub := NewHub(&provider{}, "test")
	if err := hub.allow("猫猫", "梦梦"); err != nil {
		t.Fatalf("不装策略时不该限制: %v", err)
	}
}

// TestPolicyCanAllowSharedPartitions 验证策略可以放行共享分区。
func TestPolicyCanAllowSharedPartitions(t *testing.T) {
	hub := NewHub(&provider{}, "test")
	// 允许看自己 + 「场景」这个共享分区。
	hub.SetPolicy(PartitionPolicyFunc(func(principal, target string) error {
		if principal == target || target == "场景" {
			return nil
		}
		return ErrForbidden
	}))
	if err := hub.allow("猫猫", "场景"); err != nil {
		t.Fatalf("共享分区应允许: %v", err)
	}
	if err := hub.allow("猫猫", "梦梦"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("别人的分区应拒绝, got %v", err)
	}
}
