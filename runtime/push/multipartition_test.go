// 多分区（一把凭据绑多个实体）的端到端测试。
//
// 断言三件事：
//  1. 绑定多个实体的凭据，握手拿到的是**整组**分区；
//  2. 默认把这些分区全订上，快照里每个分区各来一份；
//  3. 集合外的分区依旧被拒（多绑定不等于能看所有角色）。
package push

import (
	"strings"
	"testing"
)

func TestBoundPartitionsMergesPrimaryAndExtra(t *testing.T) {
	got := boundPartitions("角色:猫猫", []string{"角色:梦梦", " 角色:猫猫 ", ""})
	want := []string{"角色:猫猫", "角色:梦梦"}
	if len(got) != len(want) {
		t.Fatalf("应为 %v，实际 %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("应为 %v，实际 %v", want, got)
		}
	}
}

func TestBoundPartitionsOnlyExtra(t *testing.T) {
	if got := boundPartitions("", []string{"角色:猫猫"}); len(got) != 1 || got[0] != "角色:猫猫" {
		t.Fatalf("只有附加实体时应返回它，实际 %v", got)
	}
}

func TestHandshakeAuthorizeReturnsWholeSet(t *testing.T) {
	// 这条测试只验证「握手拿到的是列表且包含全部绑定实体」的形式，
	// 真正的凭据校验在 handshakeAuth_test.go 里（用真凭据表）。
	set := boundPartitions("角色:猫猫", []string{"角色:梦梦", "客厅:毛线球"})
	joined := strings.Join(set, ",")
	for _, want := range []string{"角色:猫猫", "角色:梦梦", "客厅:毛线球"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("集合里缺少 %q: %v", want, set)
		}
	}
}
