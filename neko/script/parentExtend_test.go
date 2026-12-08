// parentExtend_test.go 固定「父列表只能追加」这条规则。
package registry

import "testing"

// TestIsParentExtension 逐条覆盖四种形态。
func TestIsParentExtension(t *testing.T) {
	cases := []struct {
		name     string
		incoming []string
		existing []string
		want     bool
	}{
		{"完全相同", []string{"A", "B"}, []string{"A", "B"}, true},
		{"尾部追加", []string{"A", "B", "C"}, []string{"A", "B"}, true},
		{"中间插入", []string{"A", "X", "B"}, []string{"A", "B"}, true},
		{"删除一个", []string{"A"}, []string{"A", "B"}, false},
		{"删除中间", []string{"A", "C"}, []string{"A", "B", "C"}, false},
		{"重排", []string{"B", "A"}, []string{"A", "B"}, false},
	}
	for _, tc := range cases {
		if got := isParentExtension(tc.incoming, tc.existing); got != tc.want {
			t.Errorf("%s: (%v → %v) = %v，期望 %v", tc.name, tc.existing, tc.incoming, got, tc.want)
		}
	}
}

// TestParentExtensionAllowsAddingKernel 复现真实场景：给 角色基础 补一个内核。
//
// 原来一律拒绝，导致「加一个关系内核」都做不到，只能绕过守卫。
func TestParentExtensionAllowsAddingKernel(t *testing.T) {
	existing := []string{"基础内核", "睡眠内核", "位置内核", "代谢内核"}
	incoming := append(append([]string{}, existing...), "关系内核")
	if !isParentExtension(incoming, existing) {
		t.Fatal("尾部追加内核应当被允许")
	}
}
