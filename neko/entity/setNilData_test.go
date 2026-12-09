// setNilData_test.go 守「空实体也能接收字段写入」。
//
// 缺陷形态（实测）：删掉一个已被父列表引用的模板之后，Store 的类型链
// 解析失败，回退成 `&Entity{ID, Type}`（Data 是 nil）。紧接着
// attachFieldsLocked 把库里的字段写回这个实体，`Set` 就往 nil map 写
// → panic: assignment to entry in nil map → **整个进程起不来**。
//
// 一个模板缺失不该让服务崩溃，最多让那个实体少点模板默认值。
package entity

import "testing"

// TestSetOnEntityWithoutData 直接构造 Data 为 nil 的实体并写字段。
func TestSetOnEntityWithoutData(t *testing.T) {
	ent := &Entity{ID: "角色:测试"} // Data 未初始化
	if err := ent.Set("日程.条目", []any{}); err != nil {
		t.Fatalf("向空实体写字段不该失败: %v", err)
	}
	if got := ent.GetOrNone("日程.条目"); got == nil {
		t.Errorf("写进去的值读不回来")
	}
}

// TestSetNestedPathOnEmptyEntity 验证多级路径也能自建中间 map。
func TestSetNestedPathOnEmptyEntity(t *testing.T) {
	ent := &Entity{ID: "角色:测试"}
	if err := ent.Set("器官性状.胃.容量", 1200); err != nil {
		t.Fatalf("写多级路径: %v", err)
	}
	if got := ent.GetOrNone("器官性状.胃.容量"); got != 1200 {
		t.Errorf("读回 = %v, want 1200", got)
	}
}
