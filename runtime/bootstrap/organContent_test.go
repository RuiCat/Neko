// organContent_test.go 端到端守「器官内容列表不膨胀」。
package bootstrap

import "testing"

// TestOrganContentListStaysBounded 跑真实脚本 + 连续喂食，
// 验证器官内容列表会长到多大的上限。
//
// 背景：一个角色跑几天后 `器官性状.肠道.内容` 攒到 49926 条、5 MB
// （最小一条的 `量` 是 1.3e-253），每次 tick 读它都要深拷贝 5 MB，
// 单次 tick 从 7 ms 涨到 21 秒。修完之后应稳定在个位数。
func TestOrganContentListStaysBounded(t *testing.T) {
	if testing.Short() {
		t.Skip("skip in -short")
	}
	rt := newBenchRuntime(t, "")
	ent := rt.Store.Get("角色:猫猫")
	if ent == nil {
		t.Fatal("测试角色没建出来")
	}
	food := []any{
		map[string]any{"物质": "食物", "量": 800, "能量": 900, "水分": 400, "温度": 370},
	}
	if err := ent.Set("器官性状.胃.内容", food); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		rt.Machine.Tick("")
	}

	got, _ := ent.Get("器官性状.肠道.内容")
	list, _ := got.([]any)
	if len(list) > 5 {
		t.Fatalf("肠道内容 %d 条——应归并到个位数（只有不同物质才会多条）", len(list))
	}
	for index, item := range list {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		amount, _ := entry["量"].(float64)
		if amount > 0 && amount < 1 {
			t.Fatalf("第 %d 条的量是 %v——小于 1 的残余应当被丢弃", index, amount)
		}
	}
}
