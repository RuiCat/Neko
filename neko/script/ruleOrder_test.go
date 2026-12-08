// ruleOrder_test.go 固定关系规则的段位顺序。
//
// 这类错误是最难查的：规则注册了、tick 正常跑、日志干净，只是条件永远
// 不成立——因为更早的规则已经把触发它读的字段清空了。
package registry

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

// TestRelationRulesOrderedBeforeClear 检查 relationRules.neko 里
// 关系累计规则的优先级必须小于清空 行为.主动 的规则。
func TestRelationRulesOrderedBeforeClear(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "scripts", "kernel", "relation", "relationRules.neko"))
	if err != nil {
		t.Skipf("找不到关系规则文件: %v", err)
	}
	// 抓「优先级: N ... id: X」配对。
	priorities := map[string]int{}
	blockPattern := regexp.MustCompile(`优先级:\s*(\d+)[\s\S]{0,400}?id:\s*([A-Za-z]+)`)
	for _, m := range blockPattern.FindAllStringSubmatch(string(raw), -1) {
		value, _ := strconv.Atoi(m[1])
		priorities[m[2]] = value
	}
	if len(priorities) == 0 {
		t.Fatal("没能解析出任何规则优先级")
	}

	// 清空 行为.主动 的两条。
	clearRules := []string{"rlPassiveGood", "rlPassiveBad"}
	// 读 行为.主动 认对象的三条。
	bondRules := []string{"rlPetBond", "rlPraiseBond", "rlHurtBond"}

	clearAt, ok := priorities[clearRules[0]]
	if !ok {
		t.Fatalf("没找到 %s 的优先级", clearRules[0])
	}
	for _, name := range bondRules {
		at, found := priorities[name]
		if !found {
			t.Fatalf("没找到 %s 的优先级", name)
		}
		if at >= clearAt {
			t.Fatalf("%s（%d）必须早于 %s（%d）：它要读 行为.主动，而后者会清空它",
				name, at, clearRules[0], clearAt)
		}
	}
}
