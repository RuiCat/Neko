// routine_test.go 守「日常作息是兜底，不是强制」。
//
// 作息的设计意图（docs/routine-plan.md）：按世界时段给角色一套默认行为，
// 但排在所有硬需求之后。测试要覆盖的不是「能不能按时段动」，
// 而是**什么时候不该动** —— 那才是「兜底」这个词的全部含义。
package bootstrap

import (
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
)

// routineSubject 造一个配置好作息表的角色。
func routineSubject(t *testing.T, rt *Runtime) *entity.Entity {
	t.Helper()
	ent, err := rt.Store.CreateWithTypes("角色:作息测试", []string{"角色基础"}, map[string]any{}, nil)
	if err != nil {
		t.Fatalf("创建角色: %v", err)
	}
	must := func(path string, value any) {
		if err := ent.Set(path, value); err != nil {
			t.Fatalf("写 %s: %v", path, err)
		}
	}
	// 一个只有「深夜睡觉」的窄表，便于精确控制命中。
	must("作息.表", []any{
		map[string]any{"时段": "深夜", "应做": "睡觉"},
	})
	must("作息.启用", true)
	must("作息.命中", "")
	must("作息.最近", "")
	// 一切正常：不饿、不渴、不困、活着、清醒。
	must("伤害.死亡", false)
	must("睡眠.状态", "清醒")
	must("睡眠.疲劳", 10)
	must("睡眠.睡眠债", 5)
	must("身体.水分", 80)
	must("身体.饱食", 80)
	must("代谢.胃内容", 1200)
	must("行为.主动", "")
	must("行动.当前", "")
	must("行动.阶段", "空闲")
	must("交互.动作", "")
	return ent
}

// ensureWorld 保证有一个世界实体。
//
// 引导只建 房子/房间/物品，**不建世界**（世界是用户 `entity_create` 出来的，
// id 由配置项 world_entity 指定，默认「世界」）。测试的临时目录里没有它，
// 而 `作息命中条目()` 要通过 `当前世界时段()` 读 世界.状态.阶段，
// 没有世界就永远命中不了——表现为「作息完全不生效」。
func ensureWorld(t *testing.T, rt *Runtime) *entity.Entity {
	t.Helper()
	if world := rt.Store.Get("世界"); world != nil {
		return world
	}
	world, err := rt.Store.CreateWithTypes("世界", []string{"世界"}, map[string]any{}, nil)
	if err != nil {
		t.Fatalf("创建世界: %v", err)
	}
	return world
}

// setPhase 把世界时段设成指定值。
func setPhase(t *testing.T, rt *Runtime, phase string) {
	t.Helper()
	world := ensureWorld(t, rt)
	if err := world.Set("状态.阶段", phase); err != nil {
		t.Fatalf("写世界阶段: %v", err)
	}
}

// TestRoutineFiresInWindow 验证时段命中且一切空闲时会执行。
func TestRoutineFiresInWindow(t *testing.T) {
	rt, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ent := routineSubject(t, rt)
	setPhase(t, rt, "深夜")

	rt.Machine.Tick("")

	if hit, _ := ent.Get("作息.命中"); hit != "睡觉" {
		t.Errorf("深夜应命中「睡觉」，实际 %v", hit)
	}
	// 不能断言 行为.主动 == "睡觉"：bfSleep（8920）会在同一 tick 把它
	// 消费掉并写 睡眠.状态=深睡。那是正确行为，要看最终状态。
	if sleep, _ := ent.Get("睡眠.状态"); sleep != "深睡" {
		t.Errorf("应执行「睡觉」并进入深睡，实际 睡眠.状态=%v", sleep)
	}
	if recent, _ := ent.Get("作息.最近"); recent != "睡觉" {
		t.Errorf("应记住本时段已做，实际 %v", recent)
	}
}

// TestRoutineIdleInUnlistedWindow 验证没安排表的时段什么都不做。
func TestRoutineIdleInUnlistedWindow(t *testing.T) {
	rt, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ent := routineSubject(t, rt)
	setPhase(t, rt, "上午") // 表里没有这个时段

	rt.Machine.Tick("")

	if hit, _ := ent.Get("作息.命中"); hit != "" {
		t.Errorf("上午不在表里，命中应为空，实际 %v", hit)
	}
	if behavior, _ := ent.Get("行为.主动"); behavior != "" {
		t.Errorf("没安排的时段不该有动作，实际 %v", behavior)
	}
}

// TestRoutineYieldsToHunger —— 兜底的第一条：快饿死时先吃饭。
func TestRoutineYieldsToHunger(t *testing.T) {
	rt, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ent := routineSubject(t, rt)
	setPhase(t, rt, "深夜")
	// 饿到 5：投影口径是 胃内容 * 100 / 1500，所以直接清空胃内容。
	ent.Set("代谢.胃内容", 0)

	rt.Machine.Tick("")

	behavior, _ := ent.Get("行为.主动")
	if behavior == "睡觉" {
		t.Errorf("饱食 0 时不该按作息去睡（那是「强制」不是「兜底」），实际 行为.主动=%v", behavior)
	}
	if recent, _ := ent.Get("作息.最近"); recent == "睡觉" {
		t.Errorf("不该记成「本时段已做」，否则这一时段再也不会补")
	}
}

// TestRoutineYieldsToUrgentSleep —— 已困到硬阈值时，走自主层而不是作息。
func TestRoutineYieldsToUrgentSleep(t *testing.T) {
	rt, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ent := routineSubject(t, rt)
	setPhase(t, rt, "上午") // 表里没安排，只有自主层会动
	ent.Set("睡眠.疲劳", 75)

	rt.Machine.Tick("")

	// 自主层的 auSleep 会写「睡觉」，但说明应该是「困了」而不是「到点该睡了」。
	if note, _ := ent.Get("自主.说明"); note == "到点该睡了" {
		t.Errorf("疲劳 75 是生理需求，不该由作息触发，说明=%v", note)
	}
}

// TestRoutineYieldsToUpperIntent —— 上层已经指定了行为，不作息。
func TestRoutineYieldsToUpperIntent(t *testing.T) {
	rt, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ent := routineSubject(t, rt)
	setPhase(t, rt, "深夜")
	// 必须用**已登记**的动词：未登记的会被 bfUnknown（8990）当未知动作
	// 清掉，那时「变空」不是作息覆盖的，而是兜底清理的，测不出想测的东西。
	ent.Set("行为.主动", "洗澡") // 模型/玩家说了算

	rt.Machine.Tick("")

	// bfWash（8950）会消费「洗澡」并写 行动.结果，所以看结果而不是 行为.主动。
	if result, _ := ent.Get("行动.结果"); result != "干净了" {
		t.Errorf("上层意图该被正常执行，实际 行动.结果=%v", result)
	}
}

// TestRoutineOncePerWindow —— 同一时段只触发一次。
func TestRoutineOncePerWindow(t *testing.T) {
	rt, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ent := routineSubject(t, rt)
	setPhase(t, rt, "深夜")

	// 第一次：执行并记住（行为.主动 会被 bfSleep 消费，看「最近」）。
	rt.Machine.Tick("")
	if recent, _ := ent.Get("作息.最近"); recent != "睡觉" {
		t.Fatalf("第一次该执行并记住，实际 作息.最近=%v", recent)
	}
	// 模拟 bfSleep 把行为消费掉。
	ent.Set("行为.主动", "")

	// 第二次：同一时段，不该再触发。
	rt.Machine.Tick("")
	if behavior, _ := ent.Get("行为.主动"); behavior == "睡觉" {
		t.Errorf("同一时段第二次不该重复触发（会无限睡→醒→睡），实际 %v", behavior)
	}
}

// TestRoutineReFiresNextWindow —— 跨时段后重新触发。
func TestRoutineReFiresNextWindow(t *testing.T) {
	rt, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ent := routineSubject(t, rt)
	// 两个时段都用**不会让人睡着**的动作。
	//
	// 第一版用的是「深夜→睡觉、凌晨→洗漱」，结果第二个时段不触发——
	// 因为第一 tick 已经睡着了，`作息可以行动()` 里「深睡不做别的事」
	// 正确地拦住了它。那不是 bug，是测试没考虑到睡眠的连带效果。
	ent.Set("作息.表", []any{
		map[string]any{"时段": "深夜", "应做": "洗漱"},
		map[string]any{"时段": "凌晨", "应做": "吃饭"},
	})

	setPhase(t, rt, "深夜")
	rt.Machine.Tick("")
	if recent, _ := ent.Get("作息.最近"); recent != "洗漱" {
		t.Fatalf("第一个时段该执行「洗漱」，实际 %v", recent)
	}
	ent.Set("行为.主动", "")

	setPhase(t, rt, "凌晨")
	rt.Machine.Tick("")

	if recent, _ := ent.Get("作息.最近"); recent != "吃饭" {
		t.Errorf("跨时段后应触发新时段的行为，实际 作息.最近=%v", recent)
	}
}

// TestRoutineDisabled 验证开关能关掉。
func TestRoutineDisabled(t *testing.T) {
	rt, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ent := routineSubject(t, rt)
	setPhase(t, rt, "深夜")
	ent.Set("作息.启用", false)

	rt.Machine.Tick("")

	if recent, _ := ent.Get("作息.最近"); recent == "睡觉" {
		t.Errorf("启用=false 时不该按作息行动，实际 作息.最近=%v", recent)
	}
}

// TestRoutineSkipsDeadBody —— 尸体不做作息。
func TestRoutineSkipsDeadBody(t *testing.T) {
	rt, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ent := routineSubject(t, rt)
	setPhase(t, rt, "深夜")
	ent.Set("伤害.死亡", true)

	rt.Machine.Tick("")

	if recent, _ := ent.Get("作息.最近"); recent == "睡觉" {
		t.Errorf("死亡后不该按作息行动，实际 作息.最近=%v", recent)
	}
}

// TestRoutineSleepSurvivesLowDebt 验证作息睡眠不因为「债还清了」就中断。
//
// 生理睡眠的逻辑是「困了睡、不困就醒」（bSleepWakeDebt：债 <= 0 就醒）。
// 作息睡眠不一样：到点就睡，睡到这个时段结束。
//
// 实测少了这层区分时：深夜按作息睡着 → 债只有 5 → 睡一小时归零 →
// bSleepWakeDebt 立刻叫醒 → 于是「深夜睡觉」只持续一小时，接着起来吃饭。
// 比不睡还怪。
func TestRoutineSleepSurvivesLowDebt(t *testing.T) {
	rt, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ent := routineSubject(t, rt)
	setPhase(t, rt, "深夜")
	// 债为 0：生理上「完全不困」，bSleepWakeDebt 本该立刻让人醒。
	// 这正是要区分开的情况——作息说到点了，那就得睡。
	ent.Set("睡眠.睡眠债", 0)
	ent.Set("睡眠.疲劳", 0)

	rt.Machine.Tick("")

	if sleep, _ := ent.Get("睡眠.状态"); sleep != "深睡" {
		t.Fatalf("作息该让角色睡下，实际 睡眠.状态=%v", sleep)
	}
	if inSleep, _ := ent.Get("作息.在睡"); inSleep != true {
		t.Fatalf("该标记「作息在睡」，实际 %v", inSleep)
	}

	// 债是 0（生理上完全清醒），但作息睡眠期间不该醒。
	rt.Machine.Tick("")
	if sleep, _ := ent.Get("睡眠.状态"); sleep != "深睡" {
		t.Errorf("作息睡眠不该因债清而中断，实际 睡眠.状态=%v", sleep)
	}

	// 时段变了（深夜 → 清晨，命中变「吃饭」）：交还给生理判断，债清就该醒。
	//
	// 要 tick 两次：第一次清掉 在睡 标记（8671 段），第二次生理层的
	// bSleepWakeDebt（712 段）才看得到它。生理层排在作息层前面，
	// 这个一 tick 的滞后是分层决定的。
	setPhase(t, rt, "清晨")
	rt.Machine.Tick("")
	rt.Machine.Tick("")
	if sleep, _ := ent.Get("睡眠.状态"); sleep != "清醒" {
		t.Errorf("离开作息睡眠时段后，债清应该醒，实际 睡眠.状态=%v", sleep)
	}
	if inSleep, _ := ent.Get("作息.在睡"); inSleep != false {
		t.Errorf("离开作息睡眠时段后应清掉标记，实际 %v", inSleep)
	}
}
