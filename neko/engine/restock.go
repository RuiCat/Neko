// restock.go 在 tick 里补齐耗尽的可消耗物件。
//
// 为什么在引擎层而不是脚本层：补给要改的是房间里的物件，那些是**全局库**
// 里的实体，而角色库的规则只能改自己的字段（跨库写被路由拒绝）。
// 实测在规则里写 `厨房:苹果.数量 = 8` 会「求值失败」。
//
// 为什么每个 tick 都要检查（而不是启动时一次）：引擎启动时补一次不够——
// 长跑测试中途不重启，8 个苹果两天吃完之后就再没有补给了，
// 实测两个人一起饿到 8%。
//
// 开销：只遍历实体、读一个数字字段，130 来个实体是微秒级。
package engine

import (
	"strings"

	"github.com/RuiCat/Neko/neko/entity"

	"github.com/RuiCat/Neko/config"
)

// restockThreshold 见底到什么程度补：数量低于它就该补了。
//
// 用 1 而不是 0：0 的时候最后一个已经被吃掉，那时物件要么数量为 0
// 还挂着（可补），要么已经被删（补不了，需要重建）。1 是「剩一个」，
// 这时候补既及时又不会让数量看起来永远不变。
const restockThreshold = 2.0

// reconcileRestock 把耗尽的可消耗物件补回满值。
//
// 补的是「满值」而不是「配置值」：配置里写的就是这一堆的容量
// （苹果 8 个、小鱼干 6 条），吃完补满等于「家里又进了货」。
func (m *StateMachine) reconcileRestock() {
	cfg := config.Current()
	// nil 视为开启：老配置文件里没有这个键，行为不能变。
	if cfg.RestockEnabled != nil && !*cfg.RestockEnabled {
		return
	}
	if len(cfg.FallbackRooms) == 0 {
		return
	}
	// 房间 → 物件短名 → 满值。
	wanted := map[string]map[string]float64{}
	for _, room := range cfg.FallbackRooms {
		roomName := strings.TrimSpace(room.Name)
		if roomName == "" {
			continue
		}
		for _, item := range room.Items {
			itemName := strings.TrimSpace(item.Name)
			if itemName == "" {
				continue
			}
			full, ok := toFloatValue(item.Fields["数量"])
			if !ok || full <= 0 {
				continue
			}
			if wanted[roomName] == nil {
				wanted[roomName] = map[string]float64{}
			}
			wanted[roomName][itemName] = full
		}
	}
	if len(wanted) == 0 {
		return
	}
	for _, ent := range m.store.ListAll() {
		if isSceneEntity(ent) {
			continue
		}
		full, ok := restockTarget(ent, wanted)
		if !ok {
			continue
		}
		current, ok := toFloatValue(ent.GetOrNone("数量"))
		if ok && current >= restockThreshold {
			continue
		}
		_ = ent.Set("数量", full)
	}
}

// restockTarget 找出这个实体该补到多少：按它所在房间 + 名称查配置。
func restockTarget(ent *entity.Entity, wanted map[string]map[string]float64) (float64, bool) {
	room, _ := ent.GetOrNone("所属场景").(string)
	room = strings.TrimSpace(room)
	if room == "" {
		return 0, false
	}
	byName, ok := wanted[room]
	if !ok {
		return 0, false
	}
	name, _ := ent.GetOrNone("名称").(string)
	full, ok := byName[strings.TrimSpace(name)]
	return full, ok
}
