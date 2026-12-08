// builtinDrift_test.go 防止「内置函数表」与真实实现对不上。
//
// 这张表是手工维护的（内置函数在 neko/function/valueOps.go 的 switch 里，
// 不在注册表里，没法直接问）。手工表最容易出的问题是「加了新内置但忘了
// 同步」——后果是规则静态检查把它报成「未注册」，假阳性。
//
// 这里用源码扫描做交叉验证：从 valueOps.go 里抽出所有 case 分支，
// 减去运算符，剩下的必须都在表里。
package registry

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// TestBuiltinFuncsMatchImplementation 交叉验证内置函数表。
func TestBuiltinFuncsMatchImplementation(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "function", "valueOps.go"))
	if err != nil {
		t.Skipf("找不到内置函数实现: %v", err)
	}
	pattern := regexp.MustCompile(`case "([^"]+)"`)
	operators := map[string]bool{
		"-": true, "*": true, "/": true, "+": true,
		"<": true, "<=": true, "!=": true, "==": true, ">": true, ">=": true,
		"∧": true, "∨": true,
	}
	found := 0
	for _, match := range pattern.FindAllStringSubmatch(string(raw), -1) {
		name := match[1]
		if operators[name] {
			continue
		}
		found++
		if !builtinFuncs[name] {
			t.Errorf("内置函数 %q 在实现里存在但不在 builtinFuncs 表里——"+
				"规则静态检查会把它误报成「未注册」", name)
		}
	}
	if found == 0 {
		t.Fatal("没从实现里抽出任何内置函数，正则可能失效了")
	}
	t.Logf("交叉验证了 %d 个内置函数", found)
}
