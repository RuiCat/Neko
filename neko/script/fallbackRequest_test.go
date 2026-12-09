// 兜底补全请求：需求越线 → 结构化请求 → 模型补全 / 升级 / 超时。
package registry

import (
	"strings"
	"testing"

	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/neko/events"
	"github.com/RuiCat/Neko/neko/function"
)

// fallbackFixture loads the real script set and builds one idle character.
type fallbackFixture struct {
	store   RegistryStore
	machine engine.Machine
	ent     *entity.Entity
}

func newFallbackFixture(t *testing.T) *fallbackFixture {
	t.Helper()
	dataDir := t.TempDir()
	store := entity.NewStore(dataDir)
	machine := engine.New(store)
	funcs := function.New(store)
	ev := events.NewSystem(store, funcs)
	machine.SetFuncCaller(funcs)
	loadRepoScripts(t, store, machine, funcs, ev, dataDir)

	if _, err := store.Create("角色:猫猫", "角色基础", map[string]any{
		"基础": map[string]any{"名字": "角色:猫猫"},
		"位置": map[string]any{"场景": "家:厨房"},
	}, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	return &fallbackFixture{store: store, machine: machine, ent: store.Get("角色:猫猫")}
}

// tick advances the world by minutes so 流逝分钟>0 guards engage.
func (f *fallbackFixture) tick(t *testing.T, minutes int) {
	t.Helper()
	if err := f.ent.Set("代谢.流逝分钟", minutes); err != nil {
		t.Fatalf("set 流逝分钟: %v", err)
	}
	f.machine.Tick("")
}

func (f *fallbackFixture) set(t *testing.T, path string, value any) {
	t.Helper()
	if err := f.ent.Set(path, value); err != nil {
		t.Fatalf("set %s: %v", path, err)
	}
}

func (f *fallbackFixture) get(path string) any { return f.ent.GetOrNone(path) }

func (f *fallbackFixture) text(path string) string {
	value, _ := f.get(path).(string)
	return value
}

// number renders one numeric field. Script literals survive as int64 because
// they round-trip through the compiler's JSON-shaped values, so int64 is the
// common case, not the exception.
func (f *fallbackFixture) number(path string) int {
	switch typed := f.get(path).(type) {
	case int:
		return typed
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	}
	return 0
}

// starve empties the stomach so 代谢投影饥饿() reports 100.
func (f *fallbackFixture) starve(t *testing.T) {
	f.set(t, "器官性状.胃.内容", []any{})
}

// feed puts one meal into the stomach ledger. 代谢.胃内容 is a projection of
// 器官性状.胃.内容 (recomputed every tick), so feeding has to touch the ledger.
func (f *fallbackFixture) feed(t *testing.T) {
	f.set(t, "器官性状.胃.内容", []any{map[string]any{
		"物质": "食物", "量": 1000, "能量": 1400, "水分": 400, "温度": 370,
	}})
}

func TestFallbackRequestFiresWhenIdle(t *testing.T) {
	f := newFallbackFixture(t)
	f.starve(t)
	f.tick(t, 15)

	if got := f.text("请求.状态"); got != "待响应" {
		t.Fatalf("请求.状态 = %q, want 待响应（紧迫度=%d）", got, f.number("请求.紧迫度"))
	}
	if got := f.number("请求.版本"); got != 1 {
		t.Fatalf("请求.版本 = %d, want 1", got)
	}
	if got := f.text("请求.原因"); got != "饿" {
		t.Fatalf("请求.原因 = %q, want 饿", got)
	}
	card := f.text("请求.提示")
	for _, want := range []string{"补全请求", "回写：entity_state_set", "行为.主动", "吃饭"} {
		if !strings.Contains(card, want) {
			t.Fatalf("提示缺少 %q:\n%s", want, card)
		}
	}
}

// TestFallbackRequestHysteresis pins the answered path: the request closes and
// the cooldown keeps it from refiring while the need is still above the trigger.
func TestFallbackRequestHysteresis(t *testing.T) {
	f := newFallbackFixture(t)
	f.starve(t)
	f.tick(t, 15)
	if got := f.number("请求.版本"); got != 1 {
		t.Fatalf("首次请求 版本 = %d", got)
	}
	f.set(t, "行为.主动", "吃饭")
	f.tick(t, 15)
	if got := f.text("请求.状态"); got != "空闲" {
		t.Fatalf("请求.状态 = %q, want 空闲", got)
	}
	if got := f.text("请求.结果"); got != "模型已补全" {
		t.Fatalf("请求.结果 = %q", got)
	}
	if got := f.number("请求.冷却"); got != 30 {
		t.Fatalf("请求.冷却 = %d, want 30", got)
	}
	// bfEat 已在同一 tick 里清空 行为.主动，冷却期内不得重发。
	f.tick(t, 15)
	if got := f.number("请求.版本"); got != 1 {
		t.Fatalf("冷却期内重发了：版本 = %d", got)
	}
}

// TestFallbackRequestEscalatesAndTimesOut walks the unanswered path:
// 触发 → 等满升级线 → 再等一轮 → 催一次 → 再等 → 放弃。
//
// 「再等一轮」是必须的：rqWait（8701）在 rqFire（8720）之前跑，触发后的
// 第一个 tick 里 等待 就攒到 15。升级条件若是 `>=`，那一刻就升级——
// 15 分钟的节流等于零，实测 15 分钟 tick 下 tick2 就催了。
// 改成 `>` 之后要等下一个 tick 才跨过阈值，这才是「等 15 分钟」。
func TestFallbackRequestEscalatesAndTimesOut(t *testing.T) {
	f := newFallbackFixture(t)
	f.starve(t)
	f.tick(t, 15)
	if got := f.number("请求.已发"); got != 1 {
		t.Fatalf("请求.已发 = %d, want 1", got)
	}
	// 等待攒到 15，但还没越过阈值。
	f.tick(t, 15)
	if got := f.number("请求.已发"); got != 1 {
		t.Fatalf("刚攒满等待就升级了（已发 = %d），节流失效", got)
	}
	// 再一个 tick 才真正越过。
	f.tick(t, 15)
	if got := f.number("请求.已发"); got != 2 {
		t.Fatalf("请求.已发 = %d, want 2（升级触发点）", got)
	}
	if got := f.number("请求.版本"); got != 2 {
		t.Fatalf("请求.版本 = %d, want 2", got)
	}
	f.tick(t, 15)
	f.tick(t, 15)
	if got := f.text("请求.状态"); got != "空闲" {
		t.Fatalf("请求.状态 = %q, want 空闲（超时后应可再次触发）", got)
	}
	if got := f.text("请求.结果"); !strings.Contains(got, "超时") {
		t.Fatalf("请求.结果 = %q, want 含超时", got)
	}
	if got := f.number("请求.冷却"); got != 60 {
		t.Fatalf("请求.冷却 = %d, want 60", got)
	}
	if got := f.number("请求.已发"); got != 0 {
		t.Fatalf("请求.已发 = %d, want 0（复位后才能再升级）", got)
	}
}

// TestFallbackRequestRespectsBusyStates pins every exclusion: a character that
// is already doing something must not be interrupted by a request.
func TestFallbackRequestRespectsBusyStates(t *testing.T) {
	cases := []struct {
		name  string
		path  string
		value any
	}{
		{"行动中", "行动.当前", "学习"},
		{"有行为", "行为.主动", "吃饭"},
		{"有规划目标", "规划.目标", "去买菜"},
		{"剧情事件中", "事件.当前", "事件:生日"},
		// 深睡要连睡眠债一起设：债还清的角色本来就该醒（bSleepWakeDebt），
		// 醒了之后被请求是正确行为，不是这条用例想测的东西。
		{"深睡", "睡眠.状态", "深睡"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFallbackFixture(t)
			f.starve(t)
			f.set(t, tc.path, tc.value)
			if tc.name == "深睡" {
				f.set(t, "睡眠.睡眠债", 60)
				// 还得喂饱：bSleepWakeHungry 会在饱食 < 10 时打断深睡
				// （那是正确行为——饿醒的人本来就该被请求）。这条用例要测
				// 的是「能维持深睡的角色不被请求打扰」，所以先把她喂饱。
				f.feed(t)
			}
			f.tick(t, 15)
			if got := f.text("请求.状态"); got != "空闲" {
				t.Fatalf("%s=%v 时仍发出了请求（状态 %q）", tc.path, tc.value, got)
			}
		})
	}
}

// TestFallbackRequestDirtyAndBored covers the two needs added by the life kernel.
func TestFallbackRequestDirtyAndBored(t *testing.T) {
	t.Run("脏", func(t *testing.T) {
		f := newFallbackFixture(t)
		f.feed(t)
		f.set(t, "生活.清洁", 20)
		f.tick(t, 15)
		if got := f.text("请求.原因"); got != "脏" {
			t.Fatalf("请求.原因 = %q, want 脏（紧迫度=%d）", got, f.number("请求.紧迫度"))
		}
		if !strings.Contains(f.text("请求.提示"), "洗澡") {
			t.Fatalf("提示缺少洗澡: %s", f.text("请求.提示"))
		}
	})

	t.Run("无聊", func(t *testing.T) {
		f := newFallbackFixture(t)
		f.feed(t)
		f.set(t, "生活.无聊", 75)
		f.tick(t, 15)
		if got := f.text("请求.原因"); got != "无聊" {
			t.Fatalf("请求.原因 = %q, want 无聊（紧迫度=%d）", got, f.number("请求.紧迫度"))
		}
		if got := f.text("请求.要求字段"); got != "行动.当前" {
			t.Fatalf("请求.要求字段 = %q, want 行动.当前", got)
		}
	})
}

// TestLifeKernelDecaysAndRecovers pins the life ledger itself.
func TestLifeKernelDecaysAndRecovers(t *testing.T) {
	f := newFallbackFixture(t)
	before := f.number("生活.清洁")
	f.tick(t, 720)
	if after := f.number("生活.清洁"); after >= before {
		t.Fatalf("半天后清洁未衰减: %d → %d", before, after)
	}

	f.set(t, "生活.清洁", 20)
	f.set(t, "行为.主动", "洗澡")
	f.tick(t, 15)
	if got := f.number("生活.清洁"); got < 90 {
		t.Fatalf("洗澡后清洁 = %d, want >= 90", got)
	}
	if got := f.text("行为.主动"); got != "" {
		t.Fatalf("行为.主动 应被清空, got %q", got)
	}

	f.set(t, "行动.当前", "学习")
	f.set(t, "生活.无聊", 40)
	f.tick(t, 15)
	if got := f.number("生活.无聊"); got != 0 {
		t.Fatalf("行动中无聊 = %d, want 0", got)
	}
}

// TestCleanProjectionReachesStatus pins 角色状态.清洁 as the L5 projection of the
// life ledger, so readers of the old path keep working.
func TestCleanProjectionReachesStatus(t *testing.T) {
	f := newFallbackFixture(t)
	f.set(t, "生活.清洁", 42)
	// 余数一起清零：它会累积不足 1 点的衰减（这是修复「清洁永远不衰减」的方式），
	// 带着上一个用例的残留会让 15 分钟的 tick 就扣掉 1 点。
	f.set(t, "生活.清洁余数", 0)
	f.tick(t, 15)
	if got := f.number("角色状态.清洁"); got != 42 {
		t.Fatalf("角色状态.清洁 = %d, want 42", got)
	}
}

// TestFallbackRequestSatisfiedExternally pins the self-resolving path: if the
// need drops below the reset band (someone fed the character), the request
// closes without the model answering.
func TestFallbackRequestSatisfiedExternally(t *testing.T) {
	f := newFallbackFixture(t)
	f.starve(t)
	f.tick(t, 15)
	if got := f.text("请求.状态"); got != "待响应" {
		t.Fatalf("请求.状态 = %q, want 待响应", got)
	}

	// 别人喂饱了：胃里放 1500 能量 ⇒ 饱食 100、饥饿 0
	f.feed(t)
	f.tick(t, 5)
	if got := f.text("请求.状态"); got != "空闲" {
		t.Fatalf("请求.状态 = %q, want 空闲", got)
	}
	if got := f.text("请求.结果"); got != "已解决" {
		t.Fatalf("请求.结果 = %q, want 已解决", got)
	}
	if got := f.text("请求.提示"); got != "" {
		t.Fatalf("已解决后应清空 提示, got %q", got)
	}
	if got := f.number("请求.冷却"); got != 30 {
		t.Fatalf("请求.冷却 = %d, want 30", got)
	}
}

// TestFallbackRequestWaitsWhileCooling proves the cooldown really gates a new
// request even though the need is still above the trigger.
func TestFallbackRequestWaitsWhileCooling(t *testing.T) {
	f := newFallbackFixture(t)
	f.starve(t)
	f.tick(t, 15)
	f.set(t, "行为.主动", "吃饭")
	f.tick(t, 15) // 关闭 + 冷却 30
	// 再饿回去，且冷却未消
	f.starve(t)
	f.tick(t, 10)
	if got := f.text("请求.状态"); got != "空闲" {
		t.Fatalf("冷却期内不应发请求，状态 = %q（冷却=%d）", got, f.number("请求.冷却"))
	}
	// 冷却走完（30 已用 10，再 25 足够）
	f.tick(t, 25)
	if got := f.text("请求.状态"); got != "待响应" {
		t.Fatalf("冷却结束后应重新发请求，状态 = %q（冷却=%d）", got, f.number("请求.冷却"))
	}
}

// TestNewCharacterStartsFed pins the initial-data invariant the fallback request
// depends on: a freshly created character must not be starving, otherwise the
// very first tick fires a completion request for a character nobody has played
// yet. 饱食 comes from the stomach ledger (代谢.胃内容 is its projection), so the
// initial meal lives in 器官内核's template.
func TestNewCharacterStartsFed(t *testing.T) {
	f := newFallbackFixture(t)

	// 胃账本必须有初始内容；代谢.胃内容 是它的投影，tick 前还是模板默认值。
	if content, ok := f.get("器官性状.胃.内容").([]any); !ok || len(content) == 0 {
		t.Fatal("器官性状.胃.内容 为空：新建角色首个 tick 就会把 饱食 算成 0")
	}
	f.tick(t, 15)
	if got := f.number("代谢.胃内容"); got == 0 {
		t.Fatal("首个 tick 后 代谢.胃内容 仍为 0，投影没读到账本")
	}
	if got := f.number("角色状态.饱食"); got < 60 {
		t.Fatalf("首个 tick 后 饱食 = %d, want >= 60（与模板声明的 82 对齐）", got)
	}
	if got := f.text("请求.状态"); got != "空闲" {
		t.Fatalf("新建角色首个 tick 不应发补全请求，状态 = %q（紧迫度=%d）",
			got, f.number("请求.紧迫度"))
	}
}

// TestStomachDrainsOverHours proves the initial meal is real food, not a
// constant: 饱食 must fall as time passes and eventually trigger the request.
func TestStomachDrainsOverHours(t *testing.T) {
	f := newFallbackFixture(t)
	f.tick(t, 15)
	start := f.number("角色状态.饱食")

	f.tick(t, 120)
	after := f.number("角色状态.饱食")
	if after >= start {
		t.Fatalf("两小时后 饱食 未下降: %d → %d", start, after)
	}
	if got := f.text("请求.状态"); got != "空闲" {
		t.Fatalf("两小时后不该饿到发请求，状态 = %q（饱食=%d）", got, after)
	}

	// 继续按 30 分钟推进，兜底应当在某个时刻接管。
	// 注意用 30 分钟而不是 120：等待/冷却都是流逝分钟倒计时，一步跨 2 小时
	// 会把「首发 → 升级 → 超时」压进两三个 tick，看不到 待响应 的中间态。
	fired := false
	reason := ""
	for i := 0; i < 40; i++ {
		f.tick(t, 30)
		if f.text("请求.状态") == "待响应" {
			fired = true
			reason = f.text("请求.原因")
			break
		}
	}
	if !fired {
		t.Fatalf("长时间未进食应触发兜底（饱食=%d 紧迫度=%d 结果=%q）",
			f.number("角色状态.饱食"), f.number("请求.紧迫度"), f.text("请求.结果"))
	}
	if reason != "饿" {
		t.Fatalf("请求.原因 = %q, want 饿", reason)
	}
}
