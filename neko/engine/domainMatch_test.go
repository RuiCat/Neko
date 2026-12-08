// domainMatch_test.go 固定一条注解匹配规则：同名叶子不能跨域串台。
package engine

import (
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
)

// TestValidateWriteIgnoresSameNamedFieldInOtherDomain 是真实踩到的坑：
//
//	事件内核  有  阶段[int,min:0,max:99]
//	行动内核  有  阶段（字符串）
//
// 后缀匹配（"这条声明管所有叫 阶段 的字段"）会把整数字段的条件套到
// 字符串字段上，于是 `行动.阶段 = ""` 被报「需要整数」——两个完全
// 无关的域互相污染。
func TestValidateWriteIgnoresSameNamedFieldInOtherDomain(t *testing.T) {
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	store.AddTemplate("行动内核", map[string]any{
		"行动":              map[string]any{"阶段": "空闲"},
		"__annotations__": map[string]any{"行动.阶段": map[string]any{"type": "str"}},
	})
	store.AddTemplate("事件内核", map[string]any{
		"事件":              map[string]any{"阶段": 0},
		"__annotations__": map[string]any{"事件.阶段": map[string]any{"type": "int", "min": float64(0), "max": float64(99)}},
	})
	ent, err := store.CreateWithTypes("角色:测试", []string{"行动内核", "事件内核"}, map[string]any{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	machine := New(store)

	// 行动.阶段 是字符串，写空串必须通过（不该被 事件.阶段 的 int 声明拦下）。
	if _, err := machine.ValidateWrite(ent, "行动.阶段", ""); err != nil {
		t.Fatalf("行动.阶段 是字符串，写空串应通过，却报: %v", err)
	}
	// 事件.阶段 仍要按 int 约束。
	if _, err := machine.ValidateWrite(ent, "事件.阶段", "文字"); err == nil {
		t.Fatal("事件.阶段 是 int，写字符串应报错")
	}
}
