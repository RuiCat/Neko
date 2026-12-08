// validateWrite_test.go 固定「工具写入也要受模板约束」。
package engine

import (
	"strings"
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
)

func newValidateFixture(t *testing.T) (entity.Store, *entity.Entity, *StateMachine) {
	t.Helper()
	store := entity.NewStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	store.AddTemplate("身体内核", map[string]any{
		"身体": map[string]any{"体力": 80},
		"__annotations__": map[string]any{
			"身体.体力": map[string]any{"type": "int", "min": float64(0), "max": float64(100)},
		},
	})
	ent, err := store.Create("角色:猫猫", "身体内核", map[string]any{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return store, ent, New(store)
}

// TestValidateWriteRejectsWrongType 是这次修复的主因：
// 往 int 字段写字符串必须报错，而不是照单全收。
//
// 静默接受的话，`身体.体力 = "很多"` 会让整条生理链（行动能耗、代谢消耗、
// 状态词判定）要么报错要么静默算错，而错误出现在离原因很远的地方。
func TestValidateWriteRejectsWrongType(t *testing.T) {
	_, ent, machine := newValidateFixture(t)
	if _, err := machine.ValidateWrite(ent, "身体.体力", "很多"); err == nil {
		t.Fatal("往 int 字段写字符串应当报错")
	}
	// 正常的整数仍要通过。
	if _, err := machine.ValidateWrite(ent, "身体.体力", 70); err != nil {
		t.Fatalf("正常整数不该被拒: %v", err)
	}
}

// TestValidateWriteClampsOutOfRange 固定另一半：越界夹住而不是拒收。
//
// 写 99999 通常是「想写满」，夹住符合本意；拒收反而让人莫名其妙。
func TestValidateWriteClampsOutOfRange(t *testing.T) {
	_, ent, machine := newValidateFixture(t)

	got, err := machine.ValidateWrite(ent, "身体.体力", 99999)
	if err != nil {
		t.Fatalf("越界不该报错（应当夹住）: %v", err)
	}
	if got != float64(100) && got != 100 {
		t.Fatalf("99999 应夹到 100，实际 %v", got)
	}

	got, err = machine.ValidateWrite(ent, "身体.体力", -50)
	if err != nil {
		t.Fatalf("越界不该报错: %v", err)
	}
	if got != float64(0) && got != 0 {
		t.Fatalf("-50 应夹到 0，实际 %v", got)
	}
}

// TestValidateWritePassesUnannotatedPaths 没有声明就没有约束。
func TestValidateWritePassesUnannotatedPaths(t *testing.T) {
	_, ent, machine := newValidateFixture(t)
	if _, err := machine.ValidateWrite(ent, "身体.没声明过的字段", "随便"); err != nil {
		t.Fatalf("没有注解的路径应原样放行: %v", err)
	}
}

// TestValidateWriteErrorMessageNamesField 错误信息要点出是哪个字段、错在哪。
func TestValidateWriteErrorMessageNamesField(t *testing.T) {
	_, ent, machine := newValidateFixture(t)
	_, err := machine.ValidateWrite(ent, "身体.体力", "很多")
	if err == nil {
		t.Fatal("应报错")
	}
	message := err.Error()
	// 要点出：哪个字段、错在哪、声明类型是什么。三样缺一，调用方就得去翻模板。
	// path 由调用方（writeEntityPathsIn）拼在前面，ValidateWrite 只负责
	// 「错在哪、声明类型是什么」。
	for _, want := range []string{"整数", "int"} {
		if !strings.Contains(message, want) {
			t.Fatalf("错误信息应包含 %q，实际: %s", want, message)
		}
	}
	if strings.Count(message, "int") > 1 {
		t.Fatalf("错误信息把类型重复了: %s", message)
	}
}

// TestValidateWriteRejectsNilForNumbers 固定一条会打断结算链的写法：
// 数值字段写 null。
//
// `体力 = nil` 之后任何 `体力 - 1` 都是 `int - <nil>`，整个结算被跳过，
// 而错误只出现在 tick 的 Errors 里，上层看不到。
func TestValidateWriteRejectsNilForNumbers(t *testing.T) {
	_, ent, machine := newValidateFixture(t)
	if _, err := machine.ValidateWrite(ent, "身体.体力", nil); err == nil {
		t.Fatal("数值字段写 null 应当报错")
	}
}
