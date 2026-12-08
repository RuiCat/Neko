// sceneItems.go keeps every scene's item list derived from the items' own
// scene field, the same way sceneOccupancy.go does for actors.
//
// 为什么必须在引擎层维护：`拾取` 的前置条件是
//
//	$2.所属场景 = $1.位置.场景
//
// 也就是说物品必须「在某间房里」才拿得到。而物品一旦建成，
// 没有任何规则会去写它的 所属场景 —— 结果是物品永远停在空中，
// 谁都拿不起，症状是「房间里有苹果，但拾取总是说目标不可用」。
package engine

import (
	"sort"
	"strings"

	"github.com/RuiCat/Neko/config"
)

// reconcileSceneItems 从每个物品的 ItemScenePath 反推各场景的 SceneItemsField。
func (m *StateMachine) reconcileSceneItems() {
	cfg := config.Current()
	field := strings.TrimSpace(cfg.SceneItemsField)
	itemPath := strings.TrimSpace(cfg.ItemScenePath)
	if field == "" || itemPath == "" {
		return
	}
	holderPath := strings.TrimSpace(cfg.ItemHolderPath)
	items := make(map[string][]string)
	for _, candidate := range m.store.ListAll() {
		sceneID := actorSceneID(candidate, itemPath)
		if sceneID == "" {
			continue
		}
		// 被拿在手里的**仍然列在房间里**。
		//
		// 这是物理事实：猫猫抱着苹果坐在客厅，那些苹果确实还在客厅。
		// 曾经把它排除掉，理由是「捡起来之后房间还列着它，看起来像还在地上」——
		// 但那混淆了两个不同的问题：
		//
		//   房间有什么（物理）  ← 本字段回答这个
		//   我能捡什么（可用）  ← 由 持有人 为空 单独判断
		//
		// 排除的后果很严重：一个人把食物抱在手里，对其他人来说那些食物
		// **根本不存在**（角色看不到别人的 携带.物品，跨库隔离）。
		// 实测猫猫抱着 99 个苹果，梦梦在同一个房间饿到 0 且永远「无解」。
		_ = holderPath
		items[sceneID] = append(items[sceneID], candidate.ID)
	}
	for sceneID := range items {
		sort.Strings(items[sceneID])
	}
	for _, scene := range m.store.ListAll() {
		if !isSceneEntity(scene) {
			continue
		}
		ids := items[scene.ID]
		current := sceneOccupantIDs(scene, field)
		if equalStringSlices(current, ids) {
			continue
		}
		values := make([]any, len(ids))
		for index, id := range ids {
			values[index] = id
		}
		_ = scene.Set(field, values)
	}
}
