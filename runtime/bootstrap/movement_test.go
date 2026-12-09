// 房间内移动 + 兜底房子。
//
// 范围：移动只在房间里做，不跨房间、没有寻路；兜底落在「房子」这一级，
// 房子装若干房间，每间有若干点位。移动是被动结算——只有上层写
// `行动.当前 = "移动"` 才会发生，本层不自己决定去哪。
package bootstrap_test

import (
	"strings"
	"testing"

	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/runtime/bootstrap"
)

// 这个文件放在 bootstrap_test 包里：registry 的测试要 import bootstrap，
// 而 bootstrap 又 import registry，写在一起会形成测试期导入环。

// moveFixture boots a full runtime so the fallback house is materialised the
// same way production does it, then adds one character and one world clock.
type moveFixture struct {
	runtime *bootstrap.Runtime
	ent     *entity.Entity
}

func newMoveFixture(t *testing.T) *moveFixture {
	t.Helper()
	runtime, err := bootstrap.New(bootstrap.Options{DataDir: t.TempDir(), ScriptsDir: "../..//scripts"})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	if _, err := runtime.Store.CreateWithTypes("角色:猫猫", []string{"角色基础"}, map[string]any{
		"基础": map[string]any{"名字": "角色:猫猫"},
	}, nil); err != nil {
		t.Fatalf("create character: %v", err)
	}
	if _, err := runtime.Store.Create("世界", "世界", map[string]any{
		"环境": map[string]any{"当前时间": "2026-08-05T08:00:00+08:00", "当前月份": 8},
		"状态": map[string]any{"阶段": "清晨", "每tick分钟": 5},
	}, nil); err != nil {
		t.Fatalf("create world: %v", err)
	}
	ent := runtime.Store.Get("角色:猫猫")
	// 移动测试要的是「房间内移动能到达」，不该被生理需求或作息打断。
	//
	// 实测漏了这一步时，TestInRoomMoveArrives 偶发失败：
	// 角色饿了，作息/自主写 行为.主动="吃饭"，bfEat 把 行动.结果 覆盖成
	// 「吃饱了」，而断言期望它提到到达的点位。那不是移动坏了，是
	// **饥饿正确地打断了移动**——测试需要一个不饿的环境。
	for path, value := range map[string]any{
		"作息.启用":  false, // 关掉作息，避免它按「清晨」安排吃饭
		"代谢.胃内容": 1500,
		"身体.水分":  95,
		"睡眠.疲劳":  0,
		"睡眠.睡眠债": 0,
		"伤害.疼痛":  0,
		"交互.动作":  "",
		"行为.主动":  "",
	} {
		if err := ent.Set(path, value); err != nil {
			t.Fatalf("准备移动测试环境 %s: %v", path, err)
		}
	}
	return &moveFixture{runtime: runtime, ent: ent}
}

func (f *moveFixture) set(t *testing.T, path string, value any) {
	t.Helper()
	if err := f.ent.Set(path, value); err != nil {
		t.Fatalf("set %s: %v", path, err)
	}
}

func (f *moveFixture) text(path string) string {
	value, _ := f.ent.GetOrNone(path).(string)
	return value
}

func (f *moveFixture) tick(minutes int) {
	_ = f.ent.Set("代谢.流逝分钟", minutes)
	f.runtime.Machine.Tick("")
}

// roomPoints returns the 点位 of the character's current room.
func (f *moveFixture) roomPoints(t *testing.T) []string {
	t.Helper()
	room := f.runtime.Store.Get(f.text("位置.场景"))
	if room == nil {
		t.Fatalf("位置.场景 = %q 指向不存在的实体", f.text("位置.场景"))
	}
	raw, _ := room.GetOrNone("点位").([]any)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if name, ok := item.(string); ok {
			out = append(out, name)
		}
	}
	return out
}

// TestFallbackHouseIsMaterialised pins the fallback home: one house plus its
// rooms, every room a 场景 entity carrying its own 点位.
func TestFallbackHouseIsMaterialised(t *testing.T) {
	f := newMoveFixture(t)
	house := f.runtime.Store.Get("房子")
	if house == nil {
		t.Fatal("兜底房子没有建出来")
	}
	rooms, _ := house.GetOrNone("房间").([]any)
	if len(rooms) < 2 {
		t.Fatalf("房子.房间 = %v，至少要两个房间", rooms)
	}
	for _, raw := range rooms {
		roomID, _ := raw.(string)
		room := f.runtime.Store.Get(roomID)
		if room == nil {
			t.Fatalf("房间 %q 不存在", roomID)
		}
		if room.Type != "场景" {
			t.Fatalf("房间 %q 类型 = %q，必须是 场景（在场同步只认这个类型）", roomID, room.Type)
		}
		if points, _ := room.GetOrNone("点位").([]any); len(points) == 0 {
			t.Fatalf("房间 %q 没有点位", roomID)
		}
		if area, _ := room.GetOrNone("区域").(string); area != "房子" {
			t.Fatalf("房间 %q 的区域 = %q，应回指房子", roomID, area)
		}
	}
}

// TestNewCharacterLandsInFallbackRoom proves the create hook places characters
// created after bootstrap (content apply / entity_create), not just at startup.
func TestNewCharacterLandsInFallbackRoom(t *testing.T) {
	f := newMoveFixture(t)
	scene := f.text("位置.场景")
	if scene == "" {
		t.Fatal("新角色 位置.场景 为空：场景温度解析会失败")
	}
	if f.runtime.Store.Get(scene) == nil {
		t.Fatalf("位置.场景 = %q 指向不存在的实体", scene)
	}
}

// TestInRoomMoveArrives covers the happy path: a valid point of the current
// room is reached in the same tick the action completes.
func TestInRoomMoveArrives(t *testing.T) {
	f := newMoveFixture(t)
	points := f.roomPoints(t)
	if len(points) < 2 {
		t.Fatalf("房间点位 = %v，至少需要两个", points)
	}
	target := points[1]

	f.set(t, "行动.当前", "移动")
	f.set(t, "行动.目标", target)
	f.set(t, "行动.总分钟", 10)
	for i := 0; i < 4; i++ {
		f.tick(5)
		if f.text("位置.坐标") == target {
			if got := f.text("行动.结果"); !strings.Contains(got, target) {
				t.Fatalf("行动.结果 = %q，应提到到达的点位", got)
			}
			return
		}
	}
	t.Fatalf("位置.坐标 = %q, want %q（阶段=%q）", f.text("位置.坐标"), target, f.text("行动.阶段"))
}

// TestMoveToUnknownPointIsRejected pins the validation: a point that is not in
// the room interrupts the action and never writes 位置.坐标.
func TestMoveToUnknownPointIsRejected(t *testing.T) {
	f := newMoveFixture(t)
	f.set(t, "行动.当前", "移动")
	f.set(t, "行动.目标", "月球")
	f.tick(5)

	if got := f.text("行动.中断原因"); got != "目标不在本房间" {
		t.Fatalf("中断原因 = %q, want 目标不在本房间", got)
	}
	if got := f.text("位置.坐标"); got != "" {
		t.Fatalf("位置.坐标 = %q，非法目标不该写入", got)
	}
}

// TestMoveToPointOfAnotherRoomIsRejected proves movement stays inside one room:
// 床 belongs to 卧室, so it must fail while standing in 客厅.
func TestMoveToPointOfAnotherRoomIsRejected(t *testing.T) {
	f := newMoveFixture(t)
	if f.text("位置.场景") != "客厅" {
		t.Skipf("默认房间不是客厅（%q），跳过这条房间归属断言", f.text("位置.场景"))
	}
	f.set(t, "行动.当前", "移动")
	f.set(t, "行动.目标", "床")
	f.tick(5)
	if got := f.text("行动.中断原因"); got != "目标不在本房间" {
		t.Fatalf("在客厅去床不该成立，中断原因 = %q", got)
	}
}

// TestMoveIsPassive proves the layer adds no agency: without an upper-layer
// intent, no movement happens at all.
func TestMoveIsPassive(t *testing.T) {
	f := newMoveFixture(t)
	for i := 0; i < 3; i++ {
		f.tick(30)
	}
	if got := f.text("位置.坐标"); got != "" {
		t.Fatalf("位置.坐标 = %q：没人下指令却移动了", got)
	}
	if got := f.text("行动.当前"); got != "" {
		t.Fatalf("行动.当前 = %q：本层不得自己下指令", got)
	}
}

// TestCardListsReachablePoints pins the card: the model must see the room and
// its points, otherwise 行动.目标 has nothing to pick from.
func TestCardListsReachablePoints(t *testing.T) {
	f := newMoveFixture(t)
	f.set(t, "器官性状.胃.内容", []any{})
	for i := 0; i < 8 && f.text("请求.状态") == "空闲"; i++ {
		f.tick(60)
	}
	card := f.text("请求.提示")
	if card == "" {
		t.Fatal("没有生成补全卡片")
	}
	if !strings.Contains(card, "可去：") {
		t.Fatalf("卡片缺少可去点位:\n%s", card)
	}
	if !strings.Contains(card, "房间=") {
		t.Fatalf("卡片缺少房间:\n%s", card)
	}
}

// TestHouseRoomsAreConnected pins the house graph: 客厅 reaches every other
// room and the links are symmetric, so a 换房间 action is possible both ways.
func TestHouseRoomsAreConnected(t *testing.T) {
	f := newMoveFixture(t)
	house := f.runtime.Store.Get("房子")
	rooms, _ := house.GetOrNone("房间").([]any)
	if len(rooms) < 3 {
		t.Fatalf("房子.房间 = %v，至少要三个房间才谈得上连通", rooms)
	}
	for _, raw := range rooms {
		roomID, _ := raw.(string)
		room := f.runtime.Store.Get(roomID)
		links, _ := room.GetOrNone("连接").([]any)
		if len(links) == 0 {
			t.Fatalf("房间 %q 没有连接，走不出去也进不来", roomID)
		}
		for _, linkRaw := range links {
			link, _ := linkRaw.(string)
			// 对称：A 连 B 必须意味着 B 连 A。
			target := f.runtime.Store.Get(link)
			if target == nil {
				t.Fatalf("房间 %q 连接到不存在的 %q", roomID, link)
			}
			back, _ := target.GetOrNone("连接").([]any)
			found := false
			for _, backRaw := range back {
				if name, _ := backRaw.(string); name == roomID {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("连接不对称：%q → %q，但 %q 没有回连", roomID, link, link)
			}
		}
	}
}

// TestRoomChangeWorks proves a 换房间 action actually moves the character: the
// scene id changes, the point resets, and 在场 follows in the same tick.
func TestRoomChangeWorks(t *testing.T) {
	f := newMoveFixture(t)
	from := f.text("位置.场景")
	links, _ := f.runtime.Store.Get(from).GetOrNone("连接").([]any)
	if len(links) == 0 {
		t.Fatalf("起始房间 %q 没有出口", from)
	}
	target, _ := links[0].(string)

	f.set(t, "行动.当前", "换房间")
	f.set(t, "行动.目标", target)
	f.set(t, "行动.总分钟", 20)
	for i := 0; i < 6; i++ {
		f.tick(5)
		if f.text("位置.场景") == target {
			if got := f.text("位置.坐标"); got != "房间中央" {
				t.Fatalf("换房后 位置.坐标 = %q, want 房间中央（旧点位跨房间没有意义）", got)
			}
			// 在场由引擎在本 tick 末尾重算，两边都该更新。
			before := f.runtime.Store.Get(from)
			after := f.runtime.Store.Get(target)
			if ids, _ := before.GetOrNone("在场").([]any); len(ids) != 0 {
				t.Fatalf("原房间 %q 在场 = %v，应已清空", from, ids)
			}
			if ids, _ := after.GetOrNone("在场").([]any); len(ids) == 0 {
				t.Fatalf("新房间 %q 在场为空，引擎没跟上", target)
			}
			return
		}
	}
	t.Fatalf("换房间没有发生：位置.场景 = %q, want %q（阶段=%q 原因=%q）",
		f.text("位置.场景"), target, f.text("行动.阶段"), f.text("行动.中断原因"))
}

// TestRoomChangeToNonAdjacentIsRejected proves the house graph is actually
// consulted: after moving into 卧室 (which only links back to 客厅), 厨房 is
// unreachable in one hop and must be refused.
func TestRoomChangeToNonAdjacentIsRejected(t *testing.T) {
	f := newMoveFixture(t)
	// 先走到客厅的对门房间：它的 连接 里只有客厅。
	adjacent := f.linkedRooms(t, f.text("位置.场景"))
	if len(adjacent) == 0 {
		t.Fatal("起始房间没有出口")
	}
	inner := adjacent[0]
	f.moveRoom(t, inner)

	far := ""
	for _, raw := range f.houseRooms(t) {
		name, _ := raw.(string)
		if name == "" || name == inner || name == "客厅" {
			continue
		}
		linked := false
		for _, link := range f.linkedRooms(t, inner) {
			if link == name {
				linked = true
				break
			}
		}
		if !linked {
			far = name
			break
		}
	}
	if far == "" {
		t.Skipf("房间 %q 与其余房间全连通，没有不相邻的目标", inner)
	}

	f.set(t, "行动.当前", "换房间")
	f.set(t, "行动.目标", far)
	f.tick(5)
	if got := f.text("行动.中断原因"); got != "不是相邻房间" {
		t.Fatalf("%q → %q 应被拒绝，中断原因 = %q", inner, far, got)
	}
	if got := f.text("位置.场景"); got != inner {
		t.Fatalf("位置.场景 = %q，不该改变", got)
	}
}

// houseRooms returns the house's room id list.
func (f *moveFixture) houseRooms(t *testing.T) []any {
	t.Helper()
	rooms, _ := f.runtime.Store.Get("房子").GetOrNone("房间").([]any)
	return rooms
}

// linkedRooms returns the rooms adjacent to roomID.
func (f *moveFixture) linkedRooms(t *testing.T, roomID string) []string {
	t.Helper()
	room := f.runtime.Store.Get(roomID)
	if room == nil {
		t.Fatalf("房间 %q 不存在", roomID)
	}
	raw, _ := room.GetOrNone("连接").([]any)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if name, ok := item.(string); ok {
			out = append(out, name)
		}
	}
	return out
}

// moveRoom drives one 换房间 action to completion.
func (f *moveFixture) moveRoom(t *testing.T, target string) {
	t.Helper()
	f.set(t, "行动.当前", "换房间")
	f.set(t, "行动.目标", target)
	f.set(t, "行动.总分钟", 20)
	for i := 0; i < 6; i++ {
		f.tick(5)
		if f.text("位置.场景") == target {
			return
		}
	}
	t.Fatalf("换到 %q 失败：场景 = %q（原因=%q）", target, f.text("位置.场景"), f.text("行动.中断原因"))
}

// TestRoomChangeIsPassive is the layer contract for the second action too.
func TestRoomChangeIsPassive(t *testing.T) {
	f := newMoveFixture(t)
	from := f.text("位置.场景")
	for i := 0; i < 6; i++ {
		f.tick(30)
	}
	if got := f.text("位置.场景"); got != from {
		t.Fatalf("位置.场景 = %q：没人下指令却换了房间", got)
	}
	if got := f.text("行动.当前"); got != "" {
		t.Fatalf("行动.当前 = %q：本层不得自己下指令", got)
	}
}
