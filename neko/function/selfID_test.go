// 自引用字段 {e}.ID 在「函数体」这条求值路径上也要能解析。
//
// 两条求值路径：engine/resolver.go（规则体）与 function/entityAccess.go
// （@函数 体）。只补一处会出现「规则里能用、函数里不能用」—— 最难查的形态：
// 同一份脚本一半生效一半不生效。engine 那边有 TestSelfIDResolves
// （neko/engine/clampTypes_test.go），这里补函数体这一侧。
//
// 失败方式同样隐蔽：解析失败时 {e}.ID 会退化成字面量字符串写进数据。
package function

import (
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/neko/lang"
)

func TestSelfIDResolvesInFunctionBody(t *testing.T) {
	store := entity.NewStore(t.TempDir())
	store.AddTemplate("测试内核", map[string]any{"值": ""})
	ent, err := store.Create("角色:猫猫", "测试内核", map[string]any{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	executor := New(store)
	def := neko.FuncDef{Name: "取自己", Body: `返回 {e}.ID`}
	if err := executor.Register(def); err != nil {
		t.Fatalf("register: %v", err)
	}
	got, err := executor.Call("取自己", nil, ent)
	if err != nil {
		t.Fatalf("{e}.ID 应能解析，实际报错: %v", err)
	}
	if got != "角色:猫猫" {
		t.Fatalf("{e}.ID 应返回实体 id，实际 %#v（若退化成字面量说明没走自引用分支）", got)
	}
}
