// 回归：条件右侧的 `$.路径` 与左侧一样是本体的引用，必须一并改写成 `{e}.`。
//
// 旧实现只替换第一个 `$.`，所以
//
//	$.紧迫度 >= $.判定阈值.中断紧迫度
//
// 编译出来是 `{e}.紧迫度 >= $.判定阈值.中断紧迫度`，右侧解析不到 ⇒ 整个条件恒假。
// acBreakUrgent（P8030，紧迫度越线就中断行动）因此从上脚本起就没生效过。
package compiler

import (
	"strings"
	"testing"

	"github.com/RuiCat/Neko/internal/neko"
)

// TestRightSideDollarIsRewritten pins both sides of a comparison.
func TestRightSideDollarIsRewritten(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want string
	}{
		{
			name: "单主体比较右侧字段",
			in:   "$.规划.紧迫度 >= $.判定阈值.中断紧迫度",
			want: "{e}.规划.紧迫度 >= {e}.判定阈值.中断紧迫度",
		},
		{
			name: "两侧都改，且不改数字",
			in:   "$.请求.紧迫度 >= $.判定阈值.兜底触发",
			want: "{e}.请求.紧迫度 >= {e}.判定阈值.兜底触发",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := RewriteCondition(tc.in, []neko.Subject{{Kind: "primary", Var: "$"}})
			if got != tc.want {
				t.Fatalf("改写结果 = %q, want %q", got, tc.want)
			}
			if strings.Contains(got, "$.") {
				t.Fatalf("仍残留 $. 引用: %q", got)
			}
		})
	}
}

// TestMultiSubjectKeepsDollarRefs guards the other direction: a multi-subject
// rule (with $1/$2) must not be rewritten, because its references bind to the
// cartesian product, not to the primary entity.
func TestMultiSubjectKeepsDollarRefs(t *testing.T) {
	got, _ := RewriteCondition("$1.交互.动作 = \"吃\" ∧ $2.食物.热量 > 0", []neko.Subject{
		{Kind: "multi", Var: "$1"},
		{Kind: "multi", Var: "$2"},
	})
	if !strings.Contains(got, "$1.") || !strings.Contains(got, "$2.") {
		t.Fatalf("多主体引用被改写掉了: %q", got)
	}
}
