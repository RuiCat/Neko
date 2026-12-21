// 作息：数据驱动的「几点该做什么」。一张表，两种用法：
//
//	作息规则（8667–8671）  自己执行
//	兜底补全（8700+）      折算分值、生成卡片，交给上层
//
// 原日程内核已合并进作息内核（docs/behavior/schedule-merge-plan.md），
// 这些用例原先测 日程.*，现在测 作息.* —— 被测的行为完全一样：
// 「该做没做」累积成紧迫度、卡片带要求字段与可选动作、阈值全部来自数据。
//
// 分层契约（docs/architecture/cognition-layers.md）：兜底补全不写意图。作息规则会写，
// 那是它的职责（自主层是唯一例外）；这里测的是**兜底那一侧**不写。
package registry

import (
	"strings"
	"testing"

	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/neko/events"
	"github.com/RuiCat/Neko/neko/function"
)

// scheduleFixture builds a character whose 作息 data drives one entry per phase.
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
		"作息": map[string]any{
			// 关掉「自己执行」，只保留「算数据」。
			//
			// 这个文件测的是**兜底补全那一侧**：该做没做时把紧迫度抬起来、
			// 生成卡片交给上层。如果 启用=true，作息规则会自己把
			// 行为.主动 写成「吃饭」，于是 作息已做() 立刻为真、已进归零、
			// 请求永远不发——测不到想测的东西。
			//
			// 合并日程内核时正是靠这个开关把「算」和「做」分开的：
			// rtMatch / rtProgress 不看 启用，只有 rtSleep/rtEat/... 看。
			"启用": false,
			"表": []any{
				map[string]any{"时段": phase, "应做": "吃饭", "要求字段": "行为.主动", "可选": "吃饭 / 吃饭"},
			},
		},
	}, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	base := &fallbackFixture{store: store, machine: machine, ent: store.Get("角色:猫猫")}
	// 喂饱，让生理需求不干扰作息的分值。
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

	if got := f.text("作息.命中"); got != "吃饭" {
		t.Fatalf("日程.命中 = %q, want 吃饭（时段=%q）", got, 当前世界时段Of(f, t))
	}
	if got := f.text("作息.要求字段"); got != "行为.主动" {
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
		t.Fatalf("宽限用尽后 紧迫度 = %d, want %d（已进=%d）", got, line, f.number("作息.已进"))
	}

	// 再走一个宽限窗口，分值应越过触发线并发出请求。
	f.holdPhase(t)
	f.tick(t, grace)
	if got := f.number("请求.紧迫度"); got <= line {
		t.Fatalf("超过宽限后 紧迫度 = %d，应大于 %d（已进=%d）", got, line, f.number("作息.已进"))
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
	if got := f.number("作息.已进"); got == 0 {
		t.Fatalf("已进 = %d，命中未做时应累积", got)
	}

	f.set(t, "行为.主动", "吃饭")
	f.holdPhase(t)
	f.tick(t, 30)
	if got := f.number("作息.已进"); got != 0 {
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

// 当前世界时段Of 读世界实体上的阶段值。
//
// 合并前 日程.时段 是角色身上的一个缓存字段；合并后不再缓存，
// 需要时从世界读——同一份事实不做两份。
func 当前世界时段Of(f *scheduleFixture, t *testing.T) string {
	t.Helper()
	phase, _ := f.world.Get("状态.阶段")
	text, _ := phase.(string)
	return text
}
