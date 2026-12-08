// carriedItems.go 把「谁拿着什么」反推到角色自己身上。
//
// 物品只有 `持有人 = 角色名字` 这一个方向。角色想知道「我手里有什么」时
// 没有任何入口——只能扫遍所有物品反查，而脚本没有「遍历全部实体」的能力。
// 后果：手里攥着苹果却视而不见，饿了还跑去别的房间找饭。
//
// 和 在场 / 场景.物品 一样，由引擎每 tick 末尾反推一次。
//
// 一个必须小心的点：`持有人` 存的是**名字**不是 id，而名字可能重名。
// 名字对应不到唯一角色时**跳过**——宁可不显示，也不能把物品挂到别人手上。
package engine

import (
	"sort"
	"strings"

	"github.com/RuiCat/Neko/config"
	"github.com/RuiCat/Neko/neko/entity"
)

// isRole 复用配置里的角色内核名，避免在引擎里再写死一次 "角色基础"。
func (m *StateMachine) isRole(id string) bool {
	return entity.IsRoleEntity(m.store, config.Current().RoleKernelTemplate, id)
}

// reconcileCarriedItems 从物品的 持有人 反推各角色的 携带.物品。
func (m *StateMachine) reconcileCarriedItems() {
	cfg := config.Current()
	field := strings.TrimSpace(cfg.CarriedItemsField)
	holderPath := strings.TrimSpace(cfg.ItemHolderPath)
	if field == "" || holderPath == "" {
		return
	}
	// 名字 → 角色 id。重名的名字直接丢弃，不猜。
	byName := make(map[string]string, 8)
	ambiguous := make(map[string]bool, 4)
	for _, candidate := range m.store.ListAll() {
		if !m.isRole(candidate.ID) {
			continue
		}
		name, _ := candidate.GetOrNone("基础.名字").(string)
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if existing, seen := byName[name]; seen && existing != candidate.ID {
			ambiguous[name] = true
			continue
		}
		byName[name] = candidate.ID
	}
	carried := make(map[string][]string, 4)
	for _, candidate := range m.store.ListAll() {
		holder, _ := candidate.GetOrNone(holderPath).(string)
		holder = strings.TrimSpace(holder)
		if holder == "" || ambiguous[holder] {
			continue
		}
		roleID, ok := byName[holder]
		if !ok {
			continue
		}
		carried[roleID] = append(carried[roleID], candidate.ID)
	}
	for roleID := range carried {
		sort.Strings(carried[roleID])
	}
	for _, role := range m.store.ListAll() {
		if !m.isRole(role.ID) {
			continue
		}
		ids := carried[role.ID]
		current := sceneOccupantIDs(role, field)
		if equalStringSlices(current, ids) {
			continue
		}
		values := make([]any, len(ids))
		for index, id := range ids {
			values[index] = id
		}
		_ = role.Set(field, values)
	}
}
