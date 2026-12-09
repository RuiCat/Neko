// boundsSweep_test.go 拿**真实脚本集**里的全部 min/max 声明做全量扫描。
//
// 已有的 clamp 测试都是手工造一两个模板来验机制本身；这个测试反过来，
// 遍历所有真实模板字段，逐个写越界值，看是否被拉回边界内。
//
// 为什么值得单写一个：min/max 散在 12 个 .neko 文件里、250 多条，谁都记不住
// 哪条写了哪条忘了。而漏掉的边界不会报错，只会让某个生理量悄悄跑到 -1e9，
// 然后在几十 tick 之后以「角色行为诡异」的形式出现。
package bootstrap

import (
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
)

// boundsCase 是一个带数值边界的字段声明。
type boundsCase struct {
	Template string
	Path     string
	Min, Max float64
	HasMin   bool
	HasMax   bool
}

// collectBounds 从全部模板的 __annotations__ 里挑出声明了 min 或 max 的字段。
func collectBounds(rt *Runtime) []boundsCase {
	var out []boundsCase
	for _, name := range rt.Store.ListTemplates() {
		tpl := rt.Store.GetTemplate(name)
		raw, ok := tpl["__annotations__"]
		if !ok {
			continue
		}
		annotations, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		for path, spec := range annotations {
			fields, ok := spec.(map[string]any)
			if !ok {
				continue
			}
			// 只处理数值类型：字符串/枚举没有 min/max 可比。
			switch fields["type"] {
			case "int", "float", "number":
			default:
				continue
			}
			c := boundsCase{Template: name, Path: path}
			if v, ok := toFloat(fields["min"]); ok {
				c.Min, c.HasMin = v, true
			}
			if v, ok := toFloat(fields["max"]); ok {
				c.Max, c.HasMax = v, true
			}
			if c.HasMin || c.HasMax {
				out = append(out, c)
			}
		}
	}
	return out
}

// toFloat 把注解里的数字转成 float64；nil 或非数字返回 false。
func toFloat(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	}
	return 0, false
}

// TestBoundsAreDeclared 确认确实读到了大量边界声明。
//
// 这是给下面两个测试的「前提断言」：如果 collectBounds 哪天因为模板结构
// 变了而返回空，扫描测试会「全部通过」但什么都没测——那是最坏的情况。
func TestBoundsAreDeclared(t *testing.T) {
	rt, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	cases := collectBounds(rt)
	t.Logf("读到 %d 个带数值边界的字段声明", len(cases))
	if len(cases) < 100 {
		t.Fatalf("只读到 %d 个边界声明，明显不对（脚本里有 250+ 条 min/max）。"+
			"要么注解结构变了、要么 collectBounds 解析错了——"+
			"无论哪种，下两个测试都会「全部通过」但什么都没验证", len(cases))
	}
	// 抽查几个一定存在的：饱食 0–100、体力 0–100。
	seen := map[string]boundsCase{}
	for _, c := range cases {
		seen[c.Path] = c
	}
	for _, path := range []string{"身体.饱食", "身体.体力"} {
		if c, ok := seen[path]; !ok {
			t.Errorf("应该有边界声明的字段 %s 没读到", path)
		} else if c.Min != 0 || c.Max != 100 {
			t.Errorf("%s 的边界应为 0–100，读到 %v–%v", path, c.Min, c.Max)
		}
	}
}

// TestBoundsRejectBelowMin 把每个字段写成 min-1000，验证被拉回 min。
func TestBoundsRejectBelowMin(t *testing.T) {
	rt, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	checked := 0
	for _, c := range collectBounds(rt) {
		if !c.HasMin {
			continue
		}
		ent := sweepTarget(t, rt, c.Template)
		got, err := rt.Machine.ValidateWrite(ent, c.Path, c.Min-1000)
		if err != nil {
			// 字段不在这个实体上（模板没被组合）时跳过：不是缺陷。
			continue
		}
		checked++
		value, ok := toFloat(got)
		if !ok {
			t.Errorf("%s.%s: 期望数值，得到 %#v", c.Template, c.Path, got)
			continue
		}
		if value < c.Min {
			t.Errorf("%s.%s: 写入 %.0f（min-1000）后应是 %.0f，实际 %.0f",
				c.Template, c.Path, c.Min-1000, c.Min, value)
		}
	}
	t.Logf("检查了 %d 个下界", checked)
	if checked < 50 {
		t.Fatalf("只检查到 %d 个下界，扫描面太小", checked)
	}
}

// TestBoundsRejectAboveMax 把每个字段写成 max+1000，验证被拉回 max。
func TestBoundsRejectAboveMax(t *testing.T) {
	rt, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	checked := 0
	for _, c := range collectBounds(rt) {
		if !c.HasMax {
			continue
		}
		ent := sweepTarget(t, rt, c.Template)
		got, err := rt.Machine.ValidateWrite(ent, c.Path, c.Max+1000)
		if err != nil {
			continue
		}
		checked++
		value, ok := toFloat(got)
		if !ok {
			t.Errorf("%s.%s: 期望数值，得到 %#v", c.Template, c.Path, got)
			continue
		}
		if value > c.Max {
			t.Errorf("%s.%s: 写入 %.0f（max+1000）后应是 %.0f，实际 %.0f",
				c.Template, c.Path, c.Max+1000, c.Max, value)
		}
	}
	t.Logf("检查了 %d 个上界", checked)
	if checked < 50 {
		t.Fatalf("只检查到 %d 个上界，扫描面太小", checked)
	}
}

// sweepTarget 为指定模板造一个实体。
//
// 两种错误做法都试过：
//
//	· 用 store.ListAll()[0]（世界/房子）—— 它们只组合了少量模板，
//	  ValidateWrite 对「实体上没有的字段」直接放行，708 条边界全部
//	  「未生效」，看起来像 708 个缺陷，其实只是测错了对象。
//	· 用一个组合了全部 81 个模板的实体 —— 这种形态真实世界不存在，
//	  类型解析出来的链和角色完全不同，于是器官容量那 19 条会假失败。
//
// 正确做法是**一条边界回到它自己的模板上测**：声明在 器官内核 里的
// 字段，就在一个只组合了 器官内核（及其父）的实体上验。这才是真实形态。
func sweepTarget(t *testing.T, rt *Runtime, template string) *entity.Entity {
	t.Helper()
	id := "扫描:" + template
	if ent := rt.Store.Get(id); ent != nil {
		return ent
	}
	ent, err := rt.Store.CreateWithTypes(id, []string{template}, map[string]any{}, nil)
	if err != nil {
		t.Fatalf("创建扫描目标 %s: %v", template, err)
	}
	return ent
}
