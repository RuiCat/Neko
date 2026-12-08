// orderContract_test.go 守「同一 tick 内谁必须先跑」的声明式契约。
package bootstrap

import (
	"testing"

	"github.com/RuiCat/Neko/neko/script"
)

// TestOrderContractsHold 验证全部顺序契约在当前脚本集上成立。
//
// 这个测试的价值在于：谁调整了规则的优先级，这里会立刻失败，
// 而失败信息直接说「为什么这条必须先跑」。
//
// 类似的 bug 踩过两次：
//
//	· 关系规则被自己的清理规则挡住（被凶 5 次关系不动）
//	· 喝水规则占了 交互.动作 之后吃饭永远轮不到
func TestOrderContractsHold(t *testing.T) {
	rt, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	for _, contract := range rt.Registry.CheckOrderContracts() {
		t.Errorf("%s 必须先于 %s 跑（共享字段 %s）\n  当前顺序反了。原因：%s",
			contract.Earlier, contract.Later, contract.Shared, contract.Why)
	}
	t.Logf("检查了 %d 条顺序契约", len(registry.ORDER_CONTRACTS))
}
