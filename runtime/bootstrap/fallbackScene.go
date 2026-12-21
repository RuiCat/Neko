// fallbackScene.go materialises the fallback home: one house holding several
// rooms, and points every stranded character at a real room.
//
// Why this exists: 位置.场景 stores a scene entity id and the scene functions
// resolve it with `实体ID.字段`. A character whose scene is empty or dangling
// makes 场景环境温读取() return nil, which used to poison the whole metabolic
// chain (docs/behavior/fallback-behavior.md §10.5). A house that always exists removes
// that class of failure and gives in-room movement somewhere to happen.
package bootstrap

import (
	"log"
	"sort"
	"strings"

	"github.com/RuiCat/Neko/config"
	"github.com/RuiCat/Neko/neko/entity"
)

// Template names the fallback home is built from.
const (
	sceneTemplateName = "场景"
	houseTemplateName = "房屋内核"
)

// ensureFallbackHouse creates the fallback house and its rooms when absent,
// then points every empty or dangling 位置.场景 at the default room. Each step
// is a no-op when the content layer already provides valid entities.
func ensureFallbackHouse(store entity.Store) {
	if store == nil {
		return
	}
	cfg := config.Current()
	houseID := strings.TrimSpace(cfg.FallbackHouse)
	if houseID == "" {
		return
	}
	rooms := createFallbackRooms(store, houseID, cfg.FallbackRooms)
	createdHouse := createFallbackHouse(store, houseID, rooms)
	// 物件单独补给：不能挂在 createFallbackRooms 里——那条路径在房间
	// **已存在**时会 continue（保留运行期状态），于是已经存在的房子
	// 永远得不到新配置的物件。实测第一次上线时四间房都建过，
	// 结果一个物件都没生成。
	seedRoomItems(store, cfg.FallbackRooms)
	roomID := defaultRoomID(cfg)
	moved := repointDanglingScenes(store, roomID, cfg.ScenePath())
	// 运行期新建的实体（entity_create / @实例 apply）也要落到默认房间，
	// 否则新角色第一个 tick 就在没有场景的状态下解析温度。
	installScenePlacer(store, roomID, cfg.ScenePath())
	if createdHouse || len(rooms) > 0 || moved > 0 {
		log.Printf("astrbox: 兜底房子 %q（房间 %d 间，默认 %q，回收悬空场景引用 %d 个）",
			houseID, len(rooms), roomID, moved)
	}
}

// createFallbackRooms makes the room entities (type 场景) and returns their ids
// in config order. A room that already exists is kept as-is so runtime state
// (occupants, item lists) is never overwritten.
func createFallbackRooms(store entity.Store, houseID string, rooms []config.FallbackRoom) []string {
	if !store.HasTemplate(sceneTemplateName) {
		return nil
	}
	ids := make([]string, 0, len(rooms))
	for _, room := range rooms {
		name := strings.TrimSpace(room.Name)
		if name == "" {
			continue
		}
		ids = append(ids, name)
		if store.Get(name) != nil {
			continue
		}
		points := make([]any, 0, len(room.Points))
		for _, point := range room.Points {
			if trimmed := strings.TrimSpace(point); trimmed != "" {
				points = append(points, trimmed)
			}
		}
		links := make([]any, 0, len(room.Links))
		for _, link := range room.Links {
			if trimmed := strings.TrimSpace(link); trimmed != "" {
				links = append(links, trimmed)
			}
		}
		if _, err := store.Create(name, sceneTemplateName, map[string]any{
			"场景ID": name,
			"名称":   name,
			"类型":   "房间",
			"区域":   houseID,
			"环境温":  240,
			"湿度":   50,
			"光照":   "明亮",
			"物品":   []any{},
			"连接":   links,
			"在场":   []any{},
			"点位":   points,
		}, nil); err != nil {
			log.Printf("astrbox: 创建兜底房间 %q 失败: %v", name, err)
		}
	}
	seedRoomLinks(store, rooms)
	return ids
}

// seedRoomItems 给每个房间放上它配置的初始物件。
//
// **幂等且不覆盖**：同名物件已经存在就整个跳过。物件是带运行期状态的
// （数量被吃掉多少、饮品剩余多少），用配置覆盖会把这些抹回初始值——
// 每次重启角色就又有满屋子的苹果，看起来像「食物吃不完」。
//
// 用房间自己的 物品 列表判断「有没有」，而不是查全局 id：同名物件在不同
// 房间是合法的（两间屋子各有一个苹果），而 id 必须全局唯一，所以实际
// 落地时 id 会带房间前缀，不能靠 id 判断。
func seedRoomItems(store entity.Store, rooms []config.FallbackRoom) {
	for _, room := range rooms {
		name := strings.TrimSpace(room.Name)
		if name == "" || len(room.Items) == 0 {
			continue
		}
		scene := store.Get(name)
		if scene == nil {
			continue
		}
		existing := map[string]bool{}
		if raw, ok := scene.GetOrNone("物品").([]any); ok {
			for _, item := range raw {
				if id, ok := item.(string); ok {
					// 房间列表里存的是实体 id（带房间前缀），还原成短名比对。
					existing[trimRoomPrefix(id, name)] = true
				}
			}
		}
		for _, item := range room.Items {
			itemName := strings.TrimSpace(item.Name)
			if itemName == "" || existing[itemName] {
				continue
			}
			if !store.HasTemplate(strings.TrimSpace(item.Type)) {
				log.Printf("astrbox: 房间 %q 的物件 %q 类型 %q 没有模板，跳过", name, itemName, item.Type)
				continue
			}
			fields := map[string]any{}
			for key, value := range item.Fields {
				fields[key] = value
			}
			// 名称与所在房间由这里统一写，配置里不用重复。
			fields["名称"] = itemName
			fields["所属场景"] = name
			fields["持有人"] = ""
			id := roomItemID(name, itemName)
			if existing := store.Get(id); existing != nil {
				// 已存在：只补「耗尽」的那几种，不动其余状态。
				//
				// 这是「日常补给」在引擎侧的落点。规则层造不出实体
				// （多主体规则只能改在场的东西），所以补货放在这里，
				// 由脚本记的「该补货了」触发、每次启动时执行。
				//
				// 只补数量与剩余量，不重置 趣味/今日次数 这类
				// 「已经用过的痕迹」——那会让世界看起来像刚开局。
				restockItem(existing, fields)
				continue
			}
			if _, err := store.Create(id, item.Type, fields, nil); err != nil {
				log.Printf("astrbox: 创建物件 %q（房间 %q）失败: %v", itemName, name, err)
			}
		}
	}
}

// roomItemID 造物件的实体 id：房间前缀 + 短名。
//
// 为什么需要前缀：实体 id 全局唯一，而「两间屋子各有一个苹果」是正常需求。
// 前缀让它们变成不同的实体，短名仍然是同房间内的交互句柄。
func roomItemID(room, name string) string {
	return room + ":" + name
}

// trimRoomPrefix 把 "厨房:苹果" 还原成 "苹果"；没有前缀时原样返回。
func trimRoomPrefix(id, room string) string {
	prefix := room + ":"
	if strings.HasPrefix(id, prefix) {
		return strings.TrimPrefix(id, prefix)
	}
	return id
}

// seedRoomLinks writes each room's 连接 list, making the graph symmetric. A room
// that already declares its own 连接 is left alone, so content-provided layouts
// win over the config default.
func seedRoomLinks(store entity.Store, rooms []config.FallbackRoom) {
	linkSet := make(map[string]map[string]bool, len(rooms))
	for _, room := range rooms {
		if name := strings.TrimSpace(room.Name); name != "" {
			linkSet[name] = map[string]bool{}
		}
	}
	for _, room := range rooms {
		from := strings.TrimSpace(room.Name)
		if from == "" {
			continue
		}
		for _, raw := range room.Links {
			to := strings.TrimSpace(raw)
			if to == "" || to == from {
				continue
			}
			if _, ok := linkSet[to]; !ok {
				continue
			}
			linkSet[from][to] = true
			// 对称补齐：A 连 B 意味着 B 也连 A。
			linkSet[to][from] = true
		}
	}
	for name, targets := range linkSet {
		room := store.Get(name)
		if room == nil {
			continue
		}
		if existing, err := room.Get("连接"); err == nil {
			if list, ok := existing.([]any); ok && len(list) > 0 {
				continue
			}
		}
		sorted := make([]string, 0, len(targets))
		for target := range targets {
			sorted = append(sorted, target)
		}
		sort.Strings(sorted)
		values := make([]any, 0, len(sorted))
		for _, target := range sorted {
			values = append(values, target)
		}
		_ = room.Set("连接", values)
	}
}

// createFallbackHouse makes the house entity and records its room list.
func createFallbackHouse(store entity.Store, houseID string, roomIDs []string) bool {
	if !store.HasTemplate(houseTemplateName) {
		return false
	}
	rooms := make([]any, 0, len(roomIDs))
	for _, id := range roomIDs {
		rooms = append(rooms, id)
	}
	if existing := store.Get(houseID); existing != nil {
		// 房子已存在：只补齐房间列表，不动其它字段。
		_ = existing.Set("房间", rooms)
		return false
	}
	if _, err := store.Create(houseID, houseTemplateName, map[string]any{
		"名称": houseID,
		"类型": "住所",
		"房间": rooms,
		"兜底": true,
		"描述": "没有位置时回到的住处：客厅 / 卧室 / 厨房 / 浴室",
	}, nil); err != nil {
		log.Printf("astrbox: 创建兜底房子 %q 失败: %v", houseID, err)
		return false
	}
	return true
}

// defaultRoomID picks the room stranded characters are placed in.
func defaultRoomID(cfg config.Config) string {
	if room := strings.TrimSpace(cfg.FallbackRoom); room != "" {
		return room
	}
	for _, room := range cfg.FallbackRooms {
		if name := strings.TrimSpace(room.Name); name != "" {
			return name
		}
	}
	return ""
}

// repointDanglingScenes rewrites 位置.场景 for every entity that composes the
// location kernel and whose scene is empty or missing. Entities without that
// field are skipped: creating it would invent state the template never declared.
func repointDanglingScenes(store entity.Store, roomID, scenePath string) int {
	if roomID == "" || scenePath == "" || store.Get(roomID) == nil {
		return 0
	}
	moved := 0
	for _, ent := range store.ListAll() {
		if ent.ID == roomID {
			continue
		}
		current, err := ent.Get(scenePath)
		if err != nil {
			continue
		}
		id, _ := current.(string)
		if strings.TrimSpace(id) != "" && store.Get(id) != nil {
			continue
		}
		if ent.Set(scenePath, roomID) == nil {
			moved++
		}
	}
	return moved
}

// installScenePlacer chains the store's create hook so a freshly created entity
// lands in a real room before its first tick. OnCreate is a single slot shared
// with the event bridge and the monitor, so this wraps the previous hook instead
// of replacing it.
func installScenePlacer(store entity.Store, roomID, scenePath string) {
	if roomID == "" || scenePath == "" || store.Get(roomID) == nil {
		return
	}
	previous := store.OnCreate()
	store.SetOnCreate(func(ent *entity.Entity) {
		if ent != nil && ent.ID != roomID {
			if current, err := ent.Get(scenePath); err == nil {
				id, _ := current.(string)
				if strings.TrimSpace(id) == "" || store.Get(id) == nil {
					_ = ent.Set(scenePath, roomID)
				}
			}
		}
		if previous != nil {
			previous(ent)
		}
	})
}

// FallbackHouseID reports the configured fallback house id (diagnostics/tests).
func FallbackHouseID() string { return strings.TrimSpace(config.Current().FallbackHouse) }

// EnsureFallbackHouse is ensureFallbackHouse for callers outside bootstrap.
func EnsureFallbackHouse(store entity.Store) { ensureFallbackHouse(store) }

// fallbackItemAliases 记住「短名 → 实体 id」的映射，供运行期按名字查物件。
//
// 交互规则用 `$2.名称 = $1.交互.目标` 匹配，也就是按**名称**而不是 id，
// 所以同名物件出现在两个房间时两条规则会同时命中——需要靠
// `$2.所属场景 = $1.位置.场景` 把范围收窄到同一间屋子（已有条件）。
// 这里只是留一个可查的表，方便工具与测试定位物件。
func fallbackItemID(store entity.Store, room, name string) string {
	id := roomItemID(room, name)
	if store.Get(id) != nil {
		return id
	}
	return name
}

// restockItem 把耗尽的可消耗物件补回配置值。
//
// 只处理两类：
//
//	· 食物：数量 <= 0 时补回
//	· 饮品：剩余 <= 0 时补回，并把 可饮 重新置 true
//
// 刻意不碰：玩具的「今日次数」、物件的「描述/品质」——那些是状态，
// 不是消耗量。每次启动都重置它们等于世界每天回到开局。
func restockItem(ent *entity.Entity, wanted map[string]any) {
	if ent == nil || wanted == nil {
		return
	}
	// 食物：看数量。
	if want, ok := wanted["数量"]; ok {
		if current, ok := ent.GetOrNone("数量").(float64); ok && current <= 0 {
			_ = ent.Set("数量", want)
			log.Printf("astrbox: 补给 %q（数量 → %v）", ent.ID, want)
			return
		}
	}
	// 饮品：看剩余。
	if drink, ok := wanted["饮品"].(map[string]any); ok {
		if want, ok := drink["剩余"]; ok {
			if current, ok := ent.GetOrNone("饮品.剩余").(float64); ok && current <= 0 {
				_ = ent.Set("饮品.剩余", want)
				_ = ent.Set("饮品.可饮", true)
				log.Printf("astrbox: 补给 %q（剩余 → %v）", ent.ID, want)
			}
		}
	}
}
