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
		// 被拿在手里的不算「房间里的东西」：它跟着人走，
		// 列在原来的房间会让人以为还在地上（放下才是放回房间）。
		if holderPath != "" {
			if holder, ok := candidate.GetOrNone(holderPath).(string); ok && strings.TrimSpace(holder) != "" {
				continue
			}
		}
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
