// deathGate_test.go 守「死亡是终局，不是标签」。
//
// 缺陷形态（实测）：`伤害.死亡` 只影响 `状态.身体` 这个词。把角色推到死亡后
// 代谢照常推进、饱食照常下降、自主层还会去吃饭，体力停在死前的 99。
// 状态词说「死亡」，世界当它活着。
package bootstrap

import (
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
)

// deathProbe 是测试里要观察的字段组合。
type deathProbe struct {
	Fatigue     any
	Body        any
	Stamina     any
	Intent      any
	Behavior    any
	Interaction any
}

// readDeathProbe 读取一个实体的死亡相关字段。
func readDeathProbe(rt *Runtime, id string) deathProbe {
	ent := rt.Store.Get(id)
	if ent == nil {
		return deathProbe{}
	}
	get := func(path string) any {
		v, _ := ent.Get(path)
		return v
	}
	return deathProbe{
		Fatigue:     get("代谢.体温"),
		Body:        get("状态.身体"),
		Stamina:     get("身体.体力"),
		Intent:      get("自主.状态"),
		Behavior:    get("行为.主动"),
		Interaction: get("交互.动作"),
	}
}

// TestDeathFreezesPhysiology 验证死亡后生理量不再变化。
//
// 关键点：不是「体力变成 0」这种单个断言，而是**什么都不再动**。
// 生理 tick 全部以 代谢.流逝分钟 > 0 为守卫，闸门把流逝分钟清零，
// 一个点覆盖全部下游。
func TestDeathFreezesPhysiology(t *testing.T) {
	rt, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ent := createDeathSubject(t, rt)

	before := readDeathProbe(rt, ent.ID)
	for i := 0; i < 3; i++ {
		rt.Machine.Tick("")
	}
	after := readDeathProbe(rt, ent.ID)

	if after.Fatigue != before.Fatigue {
		t.Errorf("死亡后体温仍在变：%v → %v", before.Fatigue, after.Fatigue)
	}
	if after.Body != "死亡" {
		t.Errorf("状态词应保持「死亡」，实际 %v", after.Body)
	}
	// 体力必须是 0：尸体没有精力。停在死前数值是最迷惑的形态
	// ——状态说死亡，体力说 100。
	if stamina, ok := after.Stamina.(float64); ok && stamina != 0 {
		t.Errorf("死亡后体力应为 0，实际 %v", after.Stamina)
	}
}

// TestDeathClearsIntents 验证死亡会清掉三类「活人才有的意图」。
//
// 不清的话，一具尸体还挂着「吃饭」的交互动作，下一个真实 tick 会被消费，
// 于是「死人吃了三个苹果」。
func TestDeathClearsIntents(t *testing.T) {
	rt, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ent := createDeathSubject(t, rt)

	// 必须跑一个 tick：意图是**规则清掉**的，不是 Set 时自动清。
	// 第一版漏了这一步，三条断言全红，看起来像闸门没生效。
	rt.Machine.Tick("")

	after := readDeathProbe(rt, ent.ID)
	if behavior, _ := after.Behavior.(string); behavior != "" {
		t.Errorf("死亡后 行为.主动 应清空，实际 %q", behavior)
	}
	if action, _ := after.Interaction.(string); action != "" {
		t.Errorf("死亡后 交互.动作 应清空，实际 %q", action)
	}
	if intent, _ := after.Intent.(string); intent != "空闲" {
		t.Errorf("死亡后 自主.状态 应为「空闲」，实际 %q", intent)
	}
}

// TestDeathFreezesEvenWithoutElapsedMinutes 验证手动 tick（不推进时间）也清意图。
//
// 闸门的第一条规则要 流逝分钟 > 0 才命中，第二条不该有这个前提——
// 否则「只做清理、不推进时间」的 tick 里，意图会留在尸体上。
func TestDeathFreezesEvenWithoutElapsedMinutes(t *testing.T) {
	rt, err := New(Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ent := createDeathSubject(t, rt)

	// 再挂一个意图，然后不推进时间地 tick 一次。
	if err := ent.Set("行为.主动", "睡觉"); err != nil {
		t.Fatal(err)
	}
	rt.Machine.Tick("")
	probe := readDeathProbe(rt, ent.ID)
	if behavior, _ := probe.Behavior.(string); behavior != "" {
		t.Errorf("不推进时间的 tick 也该清意图，实际 %q", behavior)
	}
}

// createDeathSubject 造一个「刚死、但身上还挂着活人意图」的角色。
func createDeathSubject(t *testing.T, rt *Runtime) *entity.Entity {
	t.Helper()
	// 引导只建 世界/房子/房间，不建角色（角色是用户创建的）。
	// 测试自己造一个：角色基础 的父链覆盖全部内核，所以 伤害/代谢/自主
	// 这些字段都存在。
	for _, ent := range rt.Store.ListAll() {
		if ent.GetOrNone("伤害.死亡") != nil {
			return armDeath(t, ent)
		}
	}
	ent, err := rt.Store.CreateWithTypes("角色:测试死者", []string{"角色基础"}, map[string]any{}, nil)
	if err != nil {
		t.Fatalf("创建测试角色: %v", err)
	}
	return armDeath(t, ent)
}

// armDeath 把一个实体推到「刚死、但还挂着活人意图」的状态。
func armDeath(t *testing.T, ent *entity.Entity) *entity.Entity {
	t.Helper()
	must := func(path string, value any) {
		if err := ent.Set(path, value); err != nil {
			t.Fatalf("写 %s: %v", path, err)
		}
	}
	must("伤害.死亡", true)
	must("代谢.体温", 344)
	must("身体.体力", 99)
	must("自主.状态", "进餐")
	must("行为.主动", "睡觉")
	must("交互.动作", "吃")
	must("代谢.流逝分钟", 60)
	return ent
}
