// 男性侧与排尿的脚本回归：初始化、勃起、射精、受孕、尿意与时间窗。
package bootstrap_test

import (
	"strings"
	"testing"

	"github.com/RuiCat/Neko/runtime/bootstrap"
	"github.com/RuiCat/Neko/runtime/mcpserver"
)

type maleLayerFixture struct {
	rt   *bootstrap.Runtime
	srv  *mcpserver.Server
	male string
	fem  string
	fem2 string
	old  string
}

func newMaleLayerFixture(t *testing.T) *maleLayerFixture {
	t.Helper()
	rt, err := bootstrap.New(bootstrap.Options{DataDir: t.TempDir(), ScriptsDir: "../../scripts"})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	if _, err := rt.Store.CreateWithTypes("世界", []string{"世界"}, map[string]any{
		"环境": map[string]any{"当前时间": "2026-08-05T17:00:00+08:00", "当前月份": 8},
		"状态": map[string]any{"阶段": "下午", "每tick分钟": 1},
	}, nil); err != nil {
		t.Fatalf("create world: %v", err)
	}
	f := &maleLayerFixture{rt: rt, srv: rt.NewMCPServer(), male: "角色:测试男", fem: "角色:测试女", fem2: "角色:测试女2", old: "角色:旧男"}
	mk := func(id, name, gender string, initialized bool) {
		t.Helper()
		if _, err := rt.Store.CreateWithTypes(id, []string{"角色基础"}, map[string]any{
			"基础": map[string]any{"名字": name, "性别": gender, "年龄": 20, "已初始化": initialized},
		}, nil); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
		f.set(t, id, "作息.启用", false)
	}
	mk(f.male, "测试男", "男", false)
	mk(f.fem, "测试女", "女", false)
	mk(f.fem2, "测试女2", "女", false)
	mk(f.old, "旧男", "男", true)
	return f
}

func (f *maleLayerFixture) get(t *testing.T, id, path string) any {
	t.Helper()
	ent := f.rt.Store.Get(id)
	if ent == nil {
		t.Fatalf("entity %s missing", id)
	}
	return ent.GetOrNone(path)
}

func (f *maleLayerFixture) set(t *testing.T, id, path string, value any) {
	t.Helper()
	ent := f.rt.Store.Get(id)
	if ent == nil {
		t.Fatalf("entity %s missing", id)
	}
	if err := ent.Set(path, value); err != nil {
		t.Fatalf("set %s %s: %v", id, path, err)
	}
}

func (f *maleLayerFixture) tick(t *testing.T, minutes int) {
	t.Helper()
	res, err := f.srv.RunTick("", mcpserver.TickOptions{AdvanceMinutes: minutes, SkipJournal: true})
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(res.Errors) > 0 {
		t.Fatalf("tick errors: %v", res.Errors)
	}
}

func (f *maleLayerFixture) intValue(t *testing.T, id, path string) int {
	t.Helper()
	switch v := f.get(t, id, path).(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		t.Fatalf("%s %s = %#v, want number", id, path, v)
		return 0
	}
}

func (f *maleLayerFixture) boolValue(t *testing.T, id, path string) bool {
	t.Helper()
	v, ok := f.get(t, id, path).(bool)
	if !ok {
		t.Fatalf("%s %s = %#v, want bool", id, path, f.get(t, id, path))
	}
	return v
}

func (f *maleLayerFixture) stringValue(t *testing.T, id, path string) string {
	t.Helper()
	v, ok := f.get(t, id, path).(string)
	if !ok {
		t.Fatalf("%s %s = %#v, want string", id, path, f.get(t, id, path))
	}
	return v
}

func semensIn(t *testing.T, raw any) []map[string]any {
	t.Helper()
	if raw == nil {
		return nil
	}
	items, ok := raw.([]any)
	if !ok {
		t.Fatalf("content = %#v, want list", raw)
	}
	var out []map[string]any
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("content entry = %#v, want map", item)
		}
		if substance, _ := entry["物质"].(string); substance == "精液" {
			out = append(out, entry)
		}
	}
	return out
}

func numberValue(t *testing.T, value any) int {
	t.Helper()
	switch v := value.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		t.Fatalf("value = %#v, want number", value)
		return 0
	}
}

func TestMaleLayerLifecycle(t *testing.T) {
	f := newMaleLayerFixture(t)
	f.tick(t, 1)

	if !f.boolValue(t, f.male, "基础.男性器官已初始化") {
		t.Fatal("male organs should be initialized")
	}
	if !f.boolValue(t, f.male, "器官.阴茎.存在") || !f.boolValue(t, f.male, "器官.睾丸.存在") {
		t.Fatal("male organs should exist")
	}
	if f.boolValue(t, f.fem, "器官基础.阴茎.存在") {
		t.Fatal("female should not have male organs")
	}
	if !f.boolValue(t, f.old, "基础.男性器官已初始化") || !f.boolValue(t, f.old, "器官.阴茎.存在") {
		t.Fatal("existing male should be migrated")
	}

	f.set(t, f.male, "行为.类型", "亲密")
	f.set(t, f.male, "行为.强度", 60)
	f.set(t, f.male, "行为.唤起", 100)
	f.set(t, f.male, "行为.高潮冷却", 1000)
	f.set(t, f.male, "行为.不应期分钟", 0)
	f.set(t, f.male, "伤害.疼痛", 0)
	f.set(t, f.male, "判定阈值.疼痛", 100)
	f.tick(t, 15)
	if got := f.intValue(t, f.male, "器官性状.阴茎.充血度"); got != 80 {
		t.Fatalf("congestion = %d, want 80", got)
	}
	if got := f.intValue(t, f.male, "器官性状.阴茎.硬度"); got != 100 {
		t.Fatalf("hardness = %d, want 100", got)
	}
	if got := f.intValue(t, f.male, "器官性状.阴茎.当前直径"); got != 45 {
		t.Fatalf("diameter = %d, want 45", got)
	}
	if got := f.intValue(t, f.male, "器官.阴茎.应力"); got != 10 {
		t.Fatalf("penis stress = %d, want 10", got)
	}

	for path, value := range map[string]any{
		"行为.类型": "亲密", "行为.强度": 60, "行为.唤起": 100,
		"行为.高潮冷却": 0, "行为.不应期分钟": 0, "行为.经验": 0,
		"行为.射精目标": "阴道",
		"伤害.疼痛":   0, "判定阈值.疼痛": 100, "器官性状.睾丸.精子量": 500,
		"器官性状.前列腺.充血度": 50, "器官性状.精囊.充血度": 50,
	} {
		f.set(t, f.male, path, value)
	}
	f.tick(t, 1)
	if !f.boolValue(t, f.male, "行为.高潮") {
		t.Fatal("male should reach climax")
	}
	amount := f.intValue(t, f.male, "行为.射精量")
	if amount <= 0 {
		t.Fatalf("ejaculate amount = %d, want positive", amount)
	}
	if got := f.stringValue(t, f.male, "行为.射精目标"); got != "阴道" {
		t.Fatalf("ejaculate target = %q, want 阴道", got)
	}
	if got := f.intValue(t, f.male, "行为.不应期分钟"); got != 30 {
		t.Fatalf("refractory = %d, want 30", got)
	}
	if got := f.intValue(t, f.male, "器官性状.睾丸.精子量"); got >= 500 {
		t.Fatalf("testis sperm = %d, want consumed", got)
	}
	if f.intValue(t, f.male, "行为.精子活动力") <= 0 || f.intValue(t, f.male, "行为.精子存活分钟") <= 0 {
		t.Fatal("semen quality should be written")
	}

	f.set(t, f.male, "行为.高潮冷却", 0)
	f.set(t, f.male, "行为.唤起", 100)
	f.set(t, f.male, "行为.强度", 60)
	f.set(t, f.male, "行为.类型", "亲密")
	f.set(t, f.male, "伤害.疼痛", 0)
	f.set(t, f.male, "判定阈值.疼痛", 100)
	f.tick(t, 1)
	if f.boolValue(t, f.male, "行为.高潮") {
		t.Fatal("refractory period should block climax")
	}
	if got := f.intValue(t, f.male, "行为.不应期分钟"); got != 29 {
		t.Fatalf("refractory countdown = %d, want 29", got)
	}

	for path, value := range map[string]any{
		"基础.可孕": true, "生殖.周期分钟": 17280, "生殖.周期日": 12,
		"生殖.受孕窗口": true, "生殖.避孕": false, "生殖.怀孕状态": "未孕",
		"生殖.受孕概率": 100, "基础.属性.幸运": 100,
		"行为.被内射量": amount, "行为.被内射部位": "阴道",
		"行为.被内射活动力": 100, "行为.被内射存活分钟": 720,
		"器官性状.阴道.内容": []any{}, "器官性状.阴道.内容量": 0,
	} {
		f.set(t, f.fem, path, value)
	}
	f.tick(t, 1)
	semens := semensIn(t, f.get(t, f.fem, "器官性状.阴道.内容"))
	if len(semens) != 1 {
		t.Fatalf("vaginal semen entries = %d, want 1", len(semens))
	}
	if got := f.intValue(t, f.fem, "行为.被内射量"); got != 0 {
		t.Fatalf("receipt marker = %d, want cleared", got)
	}
	if got := f.intValue(t, f.fem, "行为.被内射活动力"); got != 0 {
		t.Fatalf("receipt activity marker = %d, want cleared", got)
	}
	if got := f.stringValue(t, f.fem, "生殖.怀孕状态"); got != "早孕" {
		t.Fatalf("pregnancy = %q, want 早孕", got)
	}
	if _, ok := semens[0]["活动力"]; !ok {
		t.Fatal("semen entry should carry activity")
	}
	if _, ok := semens[0]["存活"]; !ok {
		t.Fatal("semen entry should carry survival")
	}
	f.tick(t, 2)
	semens = semensIn(t, f.get(t, f.fem, "器官性状.阴道.内容"))
	if len(semens) != 1 {
		t.Fatalf("vaginal semen entries after another tick = %d, want 1", len(semens))
	}
	if _, ok := semens[0]["活动力"]; !ok {
		t.Fatal("semen activity should survive content limiting")
	}
	if _, ok := semens[0]["存活"]; !ok {
		t.Fatal("semen survival should survive content limiting")
	}
	if got := numberValue(t, semens[0]["存活"]); got >= 720 {
		t.Fatalf("semen survival = %d, want decayed", got)
	}
}

func TestMaleLayerSemenTimeWindow(t *testing.T) {
	f := newMaleLayerFixture(t)
	f.tick(t, 1)
	f.set(t, f.fem2, "基础.可孕", true)
	f.set(t, f.fem2, "基础.属性.幸运", 100)
	f.set(t, f.fem2, "生殖.周期分钟", 17280)
	f.set(t, f.fem2, "生殖.周期日", 12)
	f.set(t, f.fem2, "生殖.受孕窗口", true)
	f.set(t, f.fem2, "生殖.避孕", false)
	f.set(t, f.fem2, "生殖.怀孕状态", "未孕")
	f.set(t, f.fem2, "生殖.受孕概率", 100)
	f.set(t, f.fem2, "行为.体内暴露", false)
	f.set(t, f.fem2, "器官性状.阴道.内容", []any{map[string]any{
		"物质": "精液", "量": 10, "能量": 0, "水分": 0, "温度": 370,
		"活动力": 100, "存活": 1,
	}})
	f.tick(t, 2)
	if got := len(semensIn(t, f.get(t, f.fem2, "器官性状.阴道.内容"))); got != 0 {
		t.Fatalf("expired semen entries = %d, want 0", got)
	}
	if got := f.stringValue(t, f.fem2, "生殖.怀孕状态"); got != "未孕" {
		t.Fatalf("pregnancy after expiry = %q, want 未孕", got)
	}
	f.set(t, f.fem2, "器官性状.阴道.内容", []any{map[string]any{
		"物质": "精液", "量": 10, "能量": 0, "水分": 0, "温度": 370,
		"活动力": 0, "存活": 720,
	}})
	f.tick(t, 1)
	if got := len(semensIn(t, f.get(t, f.fem2, "器官性状.阴道.内容"))); got != 0 {
		t.Fatalf("dead semen entries = %d, want 0", got)
	}
	if got := f.stringValue(t, f.fem2, "生殖.怀孕状态"); got != "未孕" {
		t.Fatalf("pregnancy after dead semen = %q, want 未孕", got)
	}
}

func TestMaleLayerUrgencyAndVoiding(t *testing.T) {
	f := newMaleLayerFixture(t)
	f.tick(t, 1)
	for path, value := range map[string]any{
		"睡眠.状态": "清醒", "行为.主动": "", "行动.阶段": "空闲", "行动.当前": "",
		"规划.目标": "", "事件.当前": "", "请求.状态": "空闲", "请求.冷却": 0,
		"伤害.疼痛": 0, "生活.无聊": 0, "睡眠.疲劳": 0, "生活.清洁": 100,
		"器官性状.膀胱.尿量": 450, "器官性状.膀胱.尿意": 0, "器官性状.膀胱.溢出": false,
	} {
		f.set(t, f.fem2, path, value)
	}
	f.tick(t, 1)
	if got := f.stringValue(t, f.fem2, "请求.原因"); got != "尿" {
		t.Fatalf("request reason = %q, want 尿 (urgency=%d)", got, f.intValue(t, f.fem2, "请求.紧迫度"))
	}
	if got := f.stringValue(t, f.fem2, "请求.状态"); got != "待响应" {
		t.Fatalf("request status = %q, want 待响应", got)
	}
	if got := f.stringValue(t, f.fem2, "请求.提示"); !strings.Contains(got, "排尿") {
		t.Fatalf("request hint should offer 排尿: %s", got)
	}
	f.set(t, f.fem2, "行为.主动", "排尿")
	f.tick(t, 1)
	if got := f.intValue(t, f.fem2, "器官性状.膀胱.尿量"); got != 0 {
		t.Fatalf("urine after voiding = %d, want 0", got)
	}
	if got := f.intValue(t, f.fem2, "器官性状.膀胱.尿意"); got != 0 {
		t.Fatalf("urge after voiding = %d, want 0", got)
	}
	if f.boolValue(t, f.fem2, "器官性状.膀胱.溢出") {
		t.Fatal("overflow should clear after voiding")
	}
	if got := f.stringValue(t, f.fem2, "行动.结果"); got != "尿完了" {
		t.Fatalf("voiding result = %q, want 尿完了", got)
	}
	// 满膀胱应保持尿意 100 并标记溢出。
	f.set(t, f.fem2, "器官性状.膀胱.尿量", 500)
	f.set(t, f.fem2, "行为.主动", "")
	f.tick(t, 1)
	if got := f.intValue(t, f.fem2, "器官性状.膀胱.尿意"); got != 100 {
		t.Fatalf("full bladder urge = %d, want 100", got)
	}
	if !f.boolValue(t, f.fem2, "器官性状.膀胱.溢出") {
		t.Fatal("full bladder should be marked overflowing")
	}
}

func TestMaleLayerAllTargets(t *testing.T) {
	for _, target := range []string{"食道", "宫颈", "子宫", "输卵管"} {
		t.Run(target, func(t *testing.T) {
			f := newMaleLayerFixture(t)
			f.tick(t, 1)

			for path, value := range map[string]any{
				"行为.类型": "亲密", "行为.强度": 60, "行为.唤起": 100,
				"行为.高潮冷却": 0, "行为.不应期分钟": 0, "行为.经验": 0,
				"行为.射精目标": target, "伤害.疼痛": 0,
				"判定阈值.疼痛": 100, "器官性状.睾丸.精子量": 500,
				"器官性状.前列腺.充血度": 50, "器官性状.精囊.充血度": 50,
			} {
				f.set(t, f.male, path, value)
			}
			f.tick(t, 1)
			if got := f.stringValue(t, f.male, "行为.射精目标"); got != target {
				t.Fatalf("ejaculate target = %q, want %q", got, target)
			}
			amount := f.intValue(t, f.male, "行为.射精量")
			if amount <= 0 {
				t.Fatalf("ejaculate amount = %d, want positive", amount)
			}

			for path, value := range map[string]any{
				"行为.被内射量": amount, "行为.被内射部位": target,
				"行为.被内射活动力": 100, "行为.被内射存活分钟": 720,
				"器官性状." + target + ".内容":  []any{},
				"器官性状." + target + ".内容量": 0,
			} {
				f.set(t, f.fem, path, value)
			}
			f.tick(t, 1)
			if got := f.intValue(t, f.fem, "行为.被内射量"); got != 0 {
				t.Fatalf("receipt marker = %d, want cleared", got)
			}
			if got := f.stringValue(t, f.fem, "行为.被内射部位"); got != "" {
				t.Fatalf("receipt target marker = %q, want cleared", got)
			}
			semens := semensIn(t, f.get(t, f.fem, "器官性状."+target+".内容"))
			if len(semens) != 1 {
				t.Fatalf("%s semen entries = %d, want 1", target, len(semens))
			}
			if _, ok := semens[0]["活动力"]; !ok {
				t.Fatalf("%s semen should carry activity", target)
			}
			if _, ok := semens[0]["存活"]; !ok {
				t.Fatalf("%s semen should carry survival", target)
			}
		})
	}
}

func TestMaleLayerUterineConception(t *testing.T) {
	f := newMaleLayerFixture(t)
	f.tick(t, 1)
	for path, value := range map[string]any{
		"基础.可孕": true, "生殖.周期分钟": 17280, "生殖.周期日": 12,
		"生殖.受孕窗口": true, "生殖.避孕": false, "生殖.怀孕状态": "未孕",
		"生殖.受孕概率": 100, "基础.属性.幸运": 100,
		"行为.体内暴露": false,
		"行为.被内射量": 10, "行为.被内射部位": "子宫",
		"行为.被内射活动力": 100, "行为.被内射存活分钟": 720,
		"器官性状.子宫.内容": []any{}, "器官性状.子宫.内容量": 0,
	} {
		f.set(t, f.fem2, path, value)
	}
	f.tick(t, 1)
	if got := f.stringValue(t, f.fem2, "生殖.怀孕状态"); got != "早孕" {
		t.Fatalf("pregnancy = %q, want 早孕", got)
	}
	if got := len(semensIn(t, f.get(t, f.fem2, "器官性状.子宫.内容"))); got != 1 {
		t.Fatalf("uterine semen entries = %d, want 1", got)
	}

	f.set(t, f.fem2, "生殖.怀孕状态", "未孕")
	f.set(t, f.fem2, "行为.被内射量", 0)
	f.set(t, f.fem2, "行为.被内射部位", "")
	f.set(t, f.fem2, "基础.属性.幸运", 0)
	f.set(t, f.fem2, "生殖.受孕概率", 0)
	f.set(t, f.fem2, "器官性状.子宫.内容", []any{map[string]any{
		"物质": "精液", "量": 10, "能量": 0, "水分": 0, "温度": 370,
		"活动力": 100, "存活": 1,
	}})
	f.tick(t, 2)
	if got := len(semensIn(t, f.get(t, f.fem2, "器官性状.子宫.内容"))); got != 0 {
		t.Fatalf("expired uterine semen entries = %d, want 0", got)
	}
}

func TestRequestInteractionResponse(t *testing.T) {
	f := newMaleLayerFixture(t)
	f.tick(t, 1)
	for path, value := range map[string]any{
		"请求.状态": "待响应", "请求.要求字段": "交互.动作",
		"请求.原因": "玩", "请求.冷却": 0, "交互.动作": "玩",
		"行为.主动": "", "行动.当前": "",
	} {
		f.set(t, f.fem2, path, value)
	}
	f.tick(t, 1)
	if got := f.stringValue(t, f.fem2, "请求.状态"); got != "空闲" {
		t.Fatalf("request status = %q, want 空闲", got)
	}
	if got := f.stringValue(t, f.fem2, "请求.结果"); got != "模型已补全" {
		t.Fatalf("request result = %q, want 模型已补全", got)
	}
}
