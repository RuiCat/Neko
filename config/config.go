// Package config holds the domain vocabulary that used to be hard-coded in the
// engine: the state group, the state-definition field and the default subgroup.
// Defaults preserve the original .neko vocabulary; a JSON file may override them.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
)

// Config is the process-wide domain configuration.
type Config struct {
	// StateGroup is the top-level entity field holding machine states (默认 "状态").
	StateGroup string `json:"state_group"`
	// StateDefinitionField declares the allowed values per state group (默认 "状态定义").
	StateDefinitionField string `json:"state_definition_field"`
	// DefaultStateSubgroup is used by the `状态 = "x"` sugar (默认 "身体").
	DefaultStateSubgroup string `json:"default_state_subgroup"`
	// 凭据（key → 实体 / 权限）不在配置里，在数据库的 api_key 表。
	// 早先这里有 http_token / principals / entity_aliases 三套配置面，
	// 已全部移除：认证只有一条路（查库），不再有「配置文件也生效」的分支。
	// GlobalEntities are referenced without the {e} prefix.
	GlobalEntities []string `json:"global_entities"`
	// DefaultScene receives emit operations without an explicit scene.
	DefaultScene string `json:"default_scene"`
	// CurrentScenePath is the entity field holding the id of the scene it is in.
	// A scene target that is not a real entity (the default-scene token) resolves
	// through it, so `场景` means "the actor's current scene" (默认 "位置.场景").
	CurrentScenePath string `json:"current_scene_path"`
	// SceneEventField holds a scene's event list.
	SceneEventField string `json:"scene_event_field"`
	// SceneEventLimit keeps only the newest entries of that list; 0 = unbounded.
	// The board only ever projects the newest entry (bounded push).
	SceneEventLimit int `json:"scene_event_limit"`
	// SceneOccupancyField is the scene field holding the ids of the actors in it.
	// Every tick reconciles it from each actor's CurrentScenePath, so a move is a
	// scene change other agents can see (空 = 关闭同步).
	SceneOccupancyField string `json:"scene_occupancy_field"`
	// SceneItemsField is the scene field holding the ids of the items in it.
	// Every tick reconciles it from each item's ItemScenePath, so an item being
	// dropped in a room is something the room's occupants can see (空 = 关闭同步).
	SceneItemsField string `json:"scene_items_field"`
	// ItemScenePath is the item field holding the id of the scene it sits in.
	// An item with an empty value is nowhere: nobody can pick it up, because
	// pickup requires the item to be in the actor's current scene.
	ItemScenePath string `json:"item_scene_path"`
	// ItemHolderPath is the item field holding who carries it ("" = on the floor).
	// A carried item is not part of any room's item list: it follows the holder.
	ItemHolderPath string `json:"item_holder_path"`
	// CarriedItemsField is the role field listing the item ids it carries.
	// Every tick reconciles it from each item's ItemHolderPath, so a role can
	// answer "what am I holding" without scanning every item (空 = 关闭同步).
	CarriedItemsField string `json:"carried_items_field"`
	// RestockEnabled 控制「吃空的物件自动补满」。
	//
	// 默认开启（世界不会枯竭，长跑不需要人管）。关掉它有两个正当用途：
	//   · 压力测试：验证「家里真的没吃的」时角色怎么活
	//   · 剧情：一个资源紧张的开局
	// nil 视为 true，保持老配置的行为不变。
	RestockEnabled *bool `json:"restock_enabled,omitempty"`
	// ClassificationField holds an entity's multi-inheritance labels.
	ClassificationField string `json:"classification_field"`
	// EffectMap maps a free-text effect word to a dotted field path. It is data, not source: empty by default, effects then
	// resolve the word against the target entity's own leaf paths.
	EffectMap map[string]string `json:"effect_map"`
	// AssignMap maps a free-text assignment word ("身体状态") to a dotted path.
	// Data, not source: empty by default, assignments resolve against the entity.
	AssignMap map[string]string `json:"assign_map"`
	// BareFieldMap maps an unqualified script field ("体力") to a dotted path.
	// Data, not source: empty by default, bare fields then stay unqualified.
	BareFieldMap map[string]string `json:"bare_field_map"`
	// HardStatePaths is the field-level hard-state subset outside StateGroup.
	// Data, not source; empty means "no extra paths".
	HardStatePaths []string `json:"hard_state_paths"`
	// DefaultEntity is the entity a session event resolves against when the
	// caller gives none. Data, not source: empty means "no default".
	DefaultEntity string `json:"default_entity"`
	// WorldEntity / WorldTimePath / WorldMonthPath / WorldPhasePath describe the
	// single world-clock entity. Data-overridable; defaults match the bundled
	// world template.
	WorldEntity    string `json:"world_entity"`
	WorldTimePath  string `json:"world_time_path"`
	WorldMonthPath string `json:"world_month_path"`
	WorldPhasePath string `json:"world_phase_path"`
	// WorldStepPath is the world field holding this tick's step in minutes. The
	// tick writes the minutes it actually advanced here, so item spoilage and
	// physiology share one time axis instead of reading a stale constant.
	WorldStepPath string `json:"world_step_path"`
	// FallbackHouse is the fallback home: one house entity holding several
	// rooms. Bootstrap materialises it (and its rooms) when absent, and points
	// every dangling 位置.场景 at FallbackRoom, so 场景环境温读取() and the rest
	// of the metabolic chain always resolve.
	FallbackHouse string `json:"fallback_house"`
	// FallbackRoom is the room new/stranded characters are placed in; it must be
	// one of FallbackRooms' names. Empty means the first room.
	FallbackRoom string `json:"fallback_room"`
	// FallbackRooms seeds the house: room name plus its in-room points. In-room
	// movement only accepts these (plus "房间中央", which is always legal).
	FallbackRooms []FallbackRoom `json:"fallback_rooms"`
	// ElapsedMinutePath is the per-character field carrying how many minutes
	// this tick advanced. The tick writes it before rules run, so every
	// time-driven script reads one value. Data-overridable.
	ElapsedMinutePath string `json:"elapsed_minute_path"`
	// RoleKernelTemplate is the template name every character composes. The
	// storage router uses it to decide "is this a character" (characters get
	// their own database, shared things stay in the global one). Data, not
	// source: renaming the bundled template only needs a config change.
	RoleKernelTemplate string `json:"role_kernel_template"`
	// Persona is the fallback system persona for the local chat command.
	// Data, not source: empty means a neutral one-line default.
	Persona string `json:"persona"`
	// EmoteDir is the emote library directory (emote_index.json, vec_db.*,
	// img/). Empty means "the user did not configure it": nothing points at a
	// repository path by default, and the emote package's legacy default
	// applies. A relative value resolves against the config file's directory;
	// the -emote-dir flag and $ASTRBOX_EMOTE_DIR win over it.
	EmoteDir string `json:"emote_dir"`
	// Embedding 是 embedding 模型服务的连接参数。
	//
	// 留空即未配置：依赖它的功能（表情语义检索、以后的记忆索引）会关闭，
	// 而不是注册一堆必然失败的工具。
	Embedding EmbeddingConfig `json:"embedding"`
}

// EmbeddingConfig 是 embedding 服务的配置。
//
// 这里只放**连接参数**，协议实现在 github.com/RuiCat/Neko/embedding。
// 配置结构跟着那个包走，不在这里重复定义语义。
type EmbeddingConfig struct {
	// BaseURL 是服务根地址（不含 /embeddings），如 https://api.openai.com/v1。
	BaseURL string `json:"base_url"`
	// APIKey 是 Bearer 凭据；留空表示不带 Authorization（本地服务）。
	APIKey string `json:"api_key"`
	// Model 是模型名。**留空即未配置**——地址有默认值，模型没有。
	Model string `json:"model"`
	// Dim 是向量维度；配了就能在换模型时当场发现不一致。
	Dim int `json:"dim"`
	// TimeoutSecs 是单次请求超时（秒）。
	TimeoutSecs int `json:"timeout_secs"`
	// Batch 是批量请求的条数上限。
	Batch int `json:"batch"`
}

// FallbackRoom names one room of the fallback house, its in-room points and
// the rooms it connects to. A listed link is made symmetric at startup, so a
// single side is enough.
type FallbackRoom struct {
	// Name is the room entity id and its display name.
	Name string `json:"name"`
	// Points are the in-room positions movement accepts.
	Points []string `json:"points"`
	// Links are the adjacent room ids a 换房间 action may target.
	Links []string `json:"links,omitempty"`
	// Items are the objects this room starts with.
	//
	// 物件是**内容**（这个世界有什么东西），不是机制，所以放在配置里而不是
	// 脚本里：改了不用重放脚本，也不会和已有的实体数据打架。
	Items []FallbackItem `json:"items,omitempty"`
}

// FallbackItem is one object a room starts with.
//
// Name 同时是实体 id 与同房间内的交互句柄（`交互.目标`）—— 素材模板要求
// 「名称在同一场景内唯一」，用同一个名字当 id 最省心。
type FallbackItem struct {
	Name string `json:"name"`
	// Type is the template to build it from (食物 / 饮品 / 工具 …).
	Type string `json:"type"`
	// Fields overrides the template defaults (数量 / 食物.饱腹 …).
	Fields map[string]any `json:"fields,omitempty"`
}

// Default returns the vocabulary used by the bundled data and scripts.
func Default() Config {
	return Config{
		StateGroup:           "状态",
		StateDefinitionField: "状态定义",
		DefaultStateSubgroup: "身体",
		GlobalEntities:       []string{"场景", "世界", "时间", "天气", "全局"},
		DefaultScene:         "场景",
		CurrentScenePath:     "位置.场景",
		SceneEventField:      "事件",
		SceneEventLimit:      50,
		SceneOccupancyField:  "在场",
		SceneItemsField:      "物品",
		ItemScenePath:        "所属场景",
		ItemHolderPath:       "持有人",
		CarriedItemsField:    "携带.物品",
		ClassificationField:  "分类",
		EffectMap:            map[string]string{},
		AssignMap:            map[string]string{},
		BareFieldMap:         map[string]string{},
		HardStatePaths:       []string{},
		WorldEntity:          "世界",
		WorldTimePath:        "环境.当前时间",
		WorldMonthPath:       "环境.当前月份",
		WorldPhasePath:       "状态.阶段",
		WorldStepPath:        "状态.每tick分钟",
		ElapsedMinutePath:    "代谢.流逝分钟",
		RoleKernelTemplate:   "角色基础",
		FallbackHouse:        "房子",
		FallbackRoom:         "客厅",
		FallbackRooms: []FallbackRoom{
			// 星形拓扑：所有房间都从客厅进出。连通是对称补齐的，
			// 所以只在客厅这一侧写一遍就够。
			{Name: "客厅", Points: []string{"房间中央", "沙发", "窗边", "门口"}, Links: []string{"卧室", "厨房", "浴室"},
				Items: []FallbackItem{
					// 猫娘零食：够吃一阵，吃完等每日补给。
					{Name: "小鱼干", Type: "食物", Fields: map[string]any{
						"数量": 6, "食物": map[string]any{"饱腹": 30, "热量": 120, "水分": 20, "口味": "咸鲜", "可食": true},
					}},
					// 玩具：消磨无聊用，见 docs/behavior/world-items-plan.md §三。
					{Name: "毛线球", Type: "玩具", Fields: map[string]any{
						"数量": 1, "描述": "滚起来会散线的毛线球", "归属": "猫猫",
						"玩具": map[string]any{"趣味": 70, "耐用": 100},
					}},
				}},
			{Name: "卧室", Points: []string{"房间中央", "床", "书桌", "窗边"}},
			{Name: "厨房", Points: []string{"房间中央", "灶台", "桌边", "水池"},
				Items: []FallbackItem{
					{Name: "苹果", Type: "食物", Fields: map[string]any{
						"数量": 8, "食物": map[string]any{"饱腹": 20, "热量": 90, "水分": 100, "口味": "甜", "可食": true},
					}},
					// 水：剩余量而不是数量，见规划 §二。
					{Name: "水壶", Type: "饮品", Fields: map[string]any{
						"数量": 1, "描述": "厨房里的凉水壶",
						"饮品": map[string]any{"水分": 500, "可饮": true, "剩余": 3000, "常流": true, "温度": 220},
					}},
				}},
			{Name: "浴室", Points: []string{"房间中央", "浴缸", "镜子前"},
				Items: []FallbackItem{
					{Name: "漱口杯", Type: "饮品", Fields: map[string]any{
						"数量": 1, "描述": "接了水的漱口杯",
						"饮品": map[string]any{"水分": 200, "可饮": true, "剩余": 400, "温度": 220},
					}},
				}},
		},
	}
}

var current atomic.Value

func init() { current.Store(Default()) }

// Current returns the active configuration.
func Current() Config { return current.Load().(Config) }

// Set validates and installs a configuration process-wide.
func Set(cfg Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	current.Store(cfg)
	return nil
}

// Reset restores the defaults (used by tests).
func Reset() { current.Store(Default()) }

// Validate rejects names that cannot be used as dotted path segments.
func (c Config) Validate() error {
	fields := map[string]string{
		"state_group":            c.StateGroup,
		"state_definition_field": c.StateDefinitionField,
		"default_state_subgroup": c.DefaultStateSubgroup,
	}
	for key, value := range fields {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("%s 不能为空", key)
		}
		if strings.ContainsAny(value, ".[] ") {
			return fmt.Errorf("%s '%s' 不能包含 . [ ] 或空格", key, value)
		}
	}
	for _, name := range c.GlobalEntities {
		if strings.TrimSpace(name) == "" || strings.ContainsAny(name, ".[] ") {
			return fmt.Errorf("global_entities 含非法名称 '%s'", name)
		}
	}
	// 新加字段允许留空（老配置与测试里的 Config 字面量）：留空走 Default 的路径。
	if c.CurrentScenePath != "" && invalidPath(c.CurrentScenePath) {
		return fmt.Errorf("current_scene_path '%s' 不是合法的点分路径", c.CurrentScenePath)
	}
	if c.SceneEventLimit < 0 {
		return fmt.Errorf("scene_event_limit 不能为负数")
	}
	if c.SceneOccupancyField != "" && invalidPath(c.SceneOccupancyField) {
		return fmt.Errorf("scene_occupancy_field '%s' 不是合法的点分路径", c.SceneOccupancyField)
	}
	return nil
}

// invalidPath reports whether a dotted path cannot be a field path.
func invalidPath(path string) bool {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" || strings.HasPrefix(trimmed, ".") || strings.HasSuffix(trimmed, ".") {
		return true
	}
	return strings.ContainsAny(trimmed, "[] ") || strings.Contains(trimmed, "..")
}

// ScenePath returns the configured current-scene path; an empty value (old
// config or a Config literal) falls back to the built-in default.
func (c Config) ScenePath() string {
	if strings.TrimSpace(c.CurrentScenePath) == "" {
		return Default().CurrentScenePath
	}
	return strings.TrimSpace(c.CurrentScenePath)
}

// IsGlobalEntity reports whether a reference is a global entity.
func (c Config) IsGlobalEntity(name string) bool {
	for _, candidate := range c.GlobalEntities {
		if candidate == name {
			return true
		}
	}
	return false
}

// Load reads a JSON config file and merges it onto Default(). A missing file is
// not an error: defaults are returned (config is optional).
func Load(path string) (Config, error) {
	cfg := Default()
	if path == "" {
		return cfg, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("解析配置文件失败: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// StatePath joins a subgroup under the configured state group.
func (c Config) StatePath(subgroup string) string {
	if subgroup == "" {
		return c.StateGroup
	}
	return c.StateGroup + "." + subgroup
}

// NormalizePath rewrites the legacy leading "状态." / "身体." segments to the
// configured vocabulary. Non-legacy paths are returned unchanged.
func (c Config) NormalizePath(path string) string {
	if strings.HasPrefix(path, "状态.") {
		path = c.StateGroup + "." + path[len("状态."):]
	}
	if strings.HasPrefix(path, "身体.") {
		path = c.DefaultStateSubgroup + "." + path[len("身体."):]
	}
	return path
}
