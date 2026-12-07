// fallbackScene.go materialises the fallback home: one house holding several
// rooms, and points every stranded character at a real room.
//
// Why this exists: 位置.场景 stores a scene entity id and the scene functions
// resolve it with `实体ID.字段`. A character whose scene is empty or dangling
// makes 场景环境温读取() return nil, which used to poison the whole metabolic
// chain (docs/fallback-behavior.md §10.5). A house that always exists removes
// that class of failure and gives in-room movement somewhere to happen.
package bootstrap

import (
	"log"
	"sort"
	"strings"

	"github.com/RuiCat/Neko/internal/config"
	"github.com/RuiCat/Neko/internal/entity"
)

// Template names the fallback home is built from.
const (
	sceneTemplateName = "场景"
	houseTemplateName = "房屋内核"
)

// ensureFallbackHouse creates the fallback house and its rooms when absent,
// then points every empty or dangling 位置.场景 at the default room. Each step
// is a no-op when the content layer already provides valid entities.
func ensureFallbackHouse(store *entity.Store) {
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
func createFallbackRooms(store *entity.Store, houseID string, rooms []config.FallbackRoom) []string {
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

// seedRoomLinks writes each room's 连接 list, making the graph symmetric. A room
// that already declares its own 连接 is left alone, so content-provided layouts
// win over the config default.
func seedRoomLinks(store *entity.Store, rooms []config.FallbackRoom) {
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
func createFallbackHouse(store *entity.Store, houseID string, roomIDs []string) bool {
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
func repointDanglingScenes(store *entity.Store, roomID, scenePath string) int {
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
func installScenePlacer(store *entity.Store, roomID, scenePath string) {
	if roomID == "" || scenePath == "" || store.Get(roomID) == nil {
		return
	}
	previous := store.OnCreate
	store.OnCreate = func(ent *entity.Entity) {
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
	}
}

// FallbackHouseID reports the configured fallback house id (diagnostics/tests).
func FallbackHouseID() string { return strings.TrimSpace(config.Current().FallbackHouse) }

// EnsureFallbackHouse is ensureFallbackHouse for callers outside bootstrap.
func EnsureFallbackHouse(store *entity.Store) { ensureFallbackHouse(store) }
