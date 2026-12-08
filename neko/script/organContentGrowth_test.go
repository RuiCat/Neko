// organContentGrowth_test.go 固定「器官内容列表不能无限膨胀」。
//
// 这是一个真实的灾难：一个角色跑几天之后 `器官性状.肠道.内容` 攒到
// 49926 条、5 MB，最小的一条 `量` 是 1.3e-253。每次 tick 读这个字段都要
// 深拷贝整份 5 MB，单次 tick 从 7 ms 涨到 **21 秒**。
//
// 三个缺陷叠在一起才长成这样，所以测试要分别守住：
//
//	① 按比例减少永远到不了 0（吸收 / 保留 / 限容都用 `> 0` 判断）
//	② 合并只 append 不归并（胃每 tick 往肠道送一条）
//	③ 没有上限
package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOrganContentFunctionsMergeAndDrop 检查三个函数都做了归并/丢弃。
func TestOrganContentFunctionsMergeAndDrop(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "scripts", "kernel", "organs", "organTraitFunctions.neko"))
	if err != nil {
		t.Skipf("找不到器官函数文件: %v", err)
	}
	text := string(raw)

	// ① 三个按比例缩放的函数都必须用 `>= 1` 而不是 `> 0`。
	for _, fn := range []string{"内容吸收", "内容保留", "内容限容"} {
		start := strings.Index(text, "@函数 "+fn+"(")
		if start < 0 {
			t.Fatalf("找不到函数 %s", fn)
		}
		end := strings.Index(text[start:], "\n}")
		if end < 0 {
			t.Fatalf("%s 函数体没闭合", fn)
		}
		body := text[start : start+end]
		if strings.Contains(body, "留 > 0") {
			t.Fatalf("%s 仍在用 `留 > 0` 判断——按比例减少永远到不了 0，"+
				"条目会无限逼近（实测最小 1.3e-253）而永不消失", fn)
		}
		if !strings.Contains(body, "留 >= 1") {
			t.Fatalf("%s 缺少 `留 >= 1` 的阈值判断", fn)
		}
	}

	// ② 容器合并必须归并。
	mergeStart := strings.Index(text, "@函数 容器合并(")
	if mergeStart < 0 {
		t.Fatal("找不到 容器合并")
	}
	mergeEnd := strings.Index(text[mergeStart:], "\n}")
	if mergeEnd < 0 {
		t.Fatal("容器合并 函数体没闭合")
	}
	if !strings.Contains(text[mergeStart:mergeStart+mergeEnd], "内容归并") {
		t.Fatal("容器合并 必须调用 内容归并——只 append 会让列表只增不减")
	}

	// ③ 归并函数存在。
	if !strings.Contains(text, "@函数 内容归并(") {
		t.Fatal("缺少 内容归并")
	}
}
