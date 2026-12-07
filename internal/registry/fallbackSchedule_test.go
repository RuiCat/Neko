// 日程：数据驱动的「几点该做什么」，只产生提示，不写意图。
//
// 分层契约（docs/cognition-layers.md）：仓库里所有规则都是被动结算，
// 没有任何一条主动写 行为.主动 / 行动.当前 / 规划.目标。日程因此也只能
// 提高 请求.紧迫度、给出卡片，真正的动作仍由上层写。这些用例同时把
// 「阈值全部来自 判定阈值.*」这条也钉住。
package registry

import (
	"strings"
	"testing"

	"github.com/RuiCat/Neko/internal/engine"
	"github.com/RuiCat/Neko/internal/entity"
	"github.com/RuiCat/Neko/internal/events"
	"github.com/RuiCat/Neko/internal/function"
)

// scheduleFixture builds a character whose 日程 data drives one entry per phase.
type scheduleFixture struct {
	*fallbackFixture
	world *entity.Entity
}

func newScheduleFixture(t *testing.T, phase string) *scheduleFixture {
	t.Helper()
	dataDir := t.TempDir()
	store := entity.NewStore(dataDir)
	machine := engine.New(store)
	funcs := function.New(store)
	ev := events.NewSystem(store, funcs)
	machine.SetFuncCaller(funcs)
	loadRepoScripts(t, store, machine, funcs, ev, dataDir)

	world, err := store.Create("世界", "世界", map[string]any{
		"环境": map[string]any{"当前时间": "2026-08-05T12:30:00+08:00", "当前月份": 8},
		// 阶段由脚本规则重算，这里给初值只是为了第一个 tick 前后读得通。
		"状态": map[string]any{"阶段": phase, "每tick分钟": 30},
	}, nil)
	if err != nil {
		t.Fatalf("create world: %v", err)
	}
	if _, err := store.Create("角色:猫猫", "角色基础", map[string]any{
		"基础": map[string]any{"名字": "角色:猫猫"},
		"日程": map[string]any{"条目": []any{
			map[string]any{"时段": phase, "应做": "吃饭", "要求字段": "行为.主动", "可选": "吃饭 / 吃早饭"},
		}},
	}, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	base := &fallbackFixture{store: store, machine: machine, ent: store.Get("角色:猫猫")}
	// 喂饱，让生理需求不干扰日程的分值。
	base.feed(t)
	return &scheduleFixture{fallbackFixture: base, world: world}
}

// holdPhase keeps the world clock inside one phase so 已进 can accumulate.
// The phase rule rewrites 状态.阶段 from 环境.当前时间 every tick, so the clock
// must not be advanced across a phase boundary.
func (f *scheduleFixture) holdPhase(t *testing.T) {
	t.Helper()
	if err := f.world.Set("环境.当前时间", "2026-08-05T12:30:00+08:00"); err != nil {
		t.Fatalf("freeze clock: %v", err)
	}
}

func TestScheduleMarksPhaseEntry(t *testing.T) {
	f := newScheduleFixture(t, "上午")
	f.holdPhase(t)
	f.tick(t, 30)

	if got := f.text("日程.命中"); got != "吃饭" {
		t.Fatalf("日程.命中 = %q, want 吃饭（时段=%q）", got, f.text("日程.时段"))
	}
	if got := f.text("日程.要求字段"); got != "行为.主动" {
		t.Fatalf("日程.要求字段 = %q, want 行为.主动", got)
	}
	// 命中即 60 分，低于触发线，不打扰。
	if got := f.number("请求.紧迫度"); got != 60 {
		t.Fatalf("请求.紧迫度 = %d, want 60（宽限内不触发）", got)
	}
	if got := f.text("请求.状态"); got != "空闲" {
		t.Fatalf("宽限内不该发请求，状态 = %q", got)
	}
}

// TestScheduleEscalatesAfterGrace covers the linear ramp: beyond the grace
// window the score rises until it crosses 兜底触发.
func TestScheduleEscalatesAfterGrace(t *testing.T) {
	f := newScheduleFixture(t, "上午")
	grace := f.number("判定阈值.兜底日程宽限分钟")
	line := f.number("判定阈值.兜底日程线")
	f.holdPhase(t)

	// 第一个 tick 只建立命中（8680 读的是上一 tick 的命中），从第二个才开始累积。
	f.tick(t, grace)
	f.holdPhase(t)
	f.tick(t, grace)
	if got := f.number("请求.紧迫度"); got != line {
		t.Fatalf("宽限用尽后 紧迫度 = %d, want %d（已进=%d）", got, line, f.number("日程.已进"))
	}

	// 再走一个宽限窗口，分值应越过触发线并发出请求。
	f.holdPhase(t)
	f.tick(t, grace)
	if got := f.number("请求.紧迫度"); got <= line {
		t.Fatalf("超过宽限后 紧迫度 = %d，应大于 %d（已进=%d）", got, line, f.number("日程.已进"))
	}
	if got := f.text("请求.状态"); got != "待响应" {
		t.Fatalf("越过触发线后应发请求，状态 = %q（紧迫度=%d）", got, f.number("请求.紧迫度"))
	}
	if got := f.text("请求.原因"); got != "吃饭" {
		t.Fatalf("请求.原因 = %q, want 吃饭（来自身日程条目）", got)
	}
	if got := f.text("请求.要求字段"); got != "行为.主动" {
		t.Fatalf("请求.要求字段 = %q，应取日程条目的要求字段", got)
	}
	card := f.text("请求.提示")
	if !strings.Contains(card, "日程：") || !strings.Contains(card, "应做 吃饭") {
		t.Fatalf("卡片应包含日程行:\n%s", card)
	}
}

// TestScheduleNeverWritesIntent is the layer contract: 日程 only raises urgency
// and writes its own 日程.* fields; it must not touch 行为.主动 / 行动.当前 /
// 规划.目标, because that would create a second source of intent.
func TestScheduleNeverWritesIntent(t *testing.T) {
	f := newScheduleFixture(t, "上午")
	f.holdPhase(t)
	for i := 0; i < 4; i++ {
		f.holdPhase(t)
		f.tick(t, 30)
	}
	if got := f.text("请求.状态"); got != "待响应" {
		t.Fatalf("应当已经发出日程请求，状态 = %q", got)
	}
	for _, path := range []string{"行为.主动", "行动.当前", "规划.目标"} {
		if got := f.text(path); got != "" {
			t.Fatalf("%s = %q：日程层不得写意图字段", path, got)
		}
	}
}

// TestScheduleResetsWhenDone proves the reminder stops once the upper layer
// actually does the planned thing.
func TestScheduleResetsWhenDone(t *testing.T) {
	f := newScheduleFixture(t, "上午")
	// 第一个 tick 建立命中，第二个 tick 才会开始累积（8680 读上一 tick 的命中）。
	f.holdPhase(t)
	f.tick(t, 30)
	f.holdPhase(t)
	f.tick(t, 30)
	if got := f.number("日程.已进"); got == 0 {
		t.Fatalf("已进 = %d，命中未做时应累积", got)
	}

	f.set(t, "行为.主动", "吃饭")
	f.holdPhase(t)
	f.tick(t, 30)
	if got := f.number("日程.已进"); got != 0 {
		t.Fatalf("上层做了之后 已进 = %d, want 0", got)
	}
}

// TestThresholdsAreData proves the 16 numbers really moved into 判定阈值内核:
// changing the template value changes when the request fires, without touching
// any function.
func TestThresholdsAreData(t *testing.T) {
	f := newFallbackFixture(t)
	f.starve(t)

	// 饿线 70 → 100 让饥饿 100 只折算成 70 分；再把触发线抬到 90，就不该触发。
	// 直接改实体字段：模板在这里已经合并过了，改模板不会影响既有实体。
	f.set(t, "判定阈值.兜底饿线", 100)
	f.set(t, "判定阈值.兜底触发", 90)
	f.tick(t, 15)
	if got := f.number("请求.紧迫度"); got != 70 {
		t.Fatalf("抬高饿线后 紧迫度 = %d, want 70（100×70/100）", got)
	}
	if got := f.text("请求.状态"); got != "空闲" {
		t.Fatalf("触发线 90 时不该发请求，状态 = %q", got)
	}
}
