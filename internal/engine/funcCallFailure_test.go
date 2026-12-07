// 回归：动作值的函数求值失败时，不能把 "函数()" 当字面量写进字段。
// 写进去会污染该字段（变成字符串），之后所有读它的规则一起失败，
// 表现为整条代谢链静默冻结在调用文本上。
package engine

import (
	"errors"
	"strings"
	"testing"

	"github.com/RuiCat/Neko/internal/entity"
)

// failingCaller fails every call, standing in for a rule whose arguments do not
// resolve (an unwritten field, a missing scene entity, ...).
type failingCaller struct{}

func (failingCaller) Call(name string, args []any, current *entity.Entity) (any, error) {
	return nil, errors.New("模拟求值失败")
}

func TestFailedFunctionCallSkipsWrite(t *testing.T) {
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatalf("load store: %v", err)
	}
	store.AddTemplate("测试内核", map[string]any{
		"数值":  int64(42),
		"文本值": "原值",
	})
	if _, err := store.Create("实体", "测试内核", nil, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	machine := New(store)
	machine.SetFuncCaller(failingCaller{})
	when := "1 = 1"
	machine.AddRule(Rule{
		ID: "broken", Match: "[*]", Enabled: true,
		Branches: []Branch{{If: &when, Then: []Op{
			{Op: "set", Path: "数值", Value: "某函数()"},
		}}},
	})

	result := machine.Tick("")
	ent := store.Get("实体")
	if got := ent.GetOrNone("数值"); got != int64(42) {
		t.Fatalf("数值 = %#v, want 原值 42（失败时应跳过写入）", got)
	}
	if len(result.Errors) == 0 {
		t.Fatal("求值失败应记入 TickResult.Errors，而不是静默")
	}
	if !strings.Contains(result.Errors[0], "broken") {
		t.Fatalf("错误信息应指出规则: %v", result.Errors)
	}
}

// TestWorkingFunctionCallStillWrites guards the normal path against the skip.
func TestWorkingFunctionCallStillWrites(t *testing.T) {
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatalf("load store: %v", err)
	}
	store.AddTemplate("测试内核", map[string]any{"数值": int64(0)})
	if _, err := store.Create("实体", "测试内核", nil, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	machine := New(store)
	machine.SetFuncCaller(stubCaller{value: int64(7)})
	when := "1 = 1"
	machine.AddRule(Rule{
		ID: "works", Match: "[*]", Enabled: true,
		Branches: []Branch{{If: &when, Then: []Op{
			{Op: "set", Path: "数值", Value: "某函数()"},
		}}},
	})
	machine.Tick("")
	if got := store.Get("实体").GetOrNone("数值"); got != int64(7) {
		t.Fatalf("数值 = %#v, want 7", got)
	}
}

type stubCaller struct{ value any }

func (s stubCaller) Call(name string, args []any, current *entity.Entity) (any, error) {
	return s.value, nil
}
