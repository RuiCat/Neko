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
	// HttpToken protects the HTTP transport (empty = no auth).
	HttpToken string `json:"http_token"`
	// EntityAliases 把 ASCII 别名映射到真实实体 id。
	//
	// 存在的理由很实际：HTTP 头值只允许 ASCII，而实体 id 是中文
	// （角色:猫猫）。手机/Android 客户端（OkHttp）在构造请求时就会拒绝
	// 非 ASCII 头值，所以必须给中文实体一个 ASCII 入口。
	//
	//	{"maomao": "角色:猫猫", "world": "世界"}
	EntityAliases map[string]string `json:"entity_aliases"`
	// Principals 把一把 key 映射成它能做什么。
	//
	// 空表示「不分权」：带了 http_token 的连接拿到全部组与并集视图。
	// 非空时，key 必须在列表里，且 Scopes 决定它能调哪些工具组（空 = 全部）。
	//
	// 这是「认证之后还要授权」的配置面：认证判断 key 对不对，这里决定
	// 这个 key 该不该调某个工具。
	Principals []PrincipalRule `json:"principals"`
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
			{Name: "客厅", Points: []string{"房间中央", "沙发", "窗边", "门口"}, Links: []string{"卧室", "厨房", "浴室"}},
			{Name: "卧室", Points: []string{"房间中央", "床", "书桌", "窗边"}},
			{Name: "厨房", Points: []string{"房间中央", "灶台", "桌边", "水池"}},
			{Name: "浴室", Points: []string{"房间中央", "浴缸", "镜子前"}},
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
	if err := c.ValidatePrincipals(); err != nil {
		return err
	}
	if err := c.CheckTokenStrength(); err != nil {
		return err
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

// MIN_TOKEN_LENGTH 是凭据的最短长度。
//
// 24 不是随便定的：短 token 在离线爆破面前基本等于没有（8 位小写 + 数字
// 只有 2.8 万亿量级，一张卡几小时）。配到 24 位随机 base64url 之后，
// 爆破成本远超任何现实动机——换句话说，这时安全边界才是「不知道 token」，
// 而不是「猜不出来」。
const MIN_TOKEN_LENGTH = 24

// PrincipalRule 是一条 key → 权限的映射。
type PrincipalRule struct {
	// Key 是调用方在 X-Neko-Key 头里带的凭据。
	Key string `json:"key"`
	// Name 是给人看的名字（填进 Principal.Peer，不会泄露 key）。
	Name string `json:"name"`
	// Entity 是这把 key 默认绑定的实体（空 = 不绑定，走并集视图）。
	Entity string `json:"entity"`
	// Scopes 是允许的工具组（engine / script / persona / pipeline / host）。
	// 空表示全部允许。
	Scopes []string `json:"scopes"`
}

// ResolveEntity 把别名还原成真实实体 id；不是别名就原样返回。
func (c Config) ResolveEntity(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if target, ok := c.EntityAliases[name]; ok {
		return target
	}
	return name
}

// CheckTokenStrength 校验单 token 模式的 http_token 强度。
//
// 单 token 是旧配置面，一样要求足够长：它和 principals 里的 key 是同一个
// 东西，凭什么一个能弱一个不能。
func (c Config) CheckTokenStrength() error {
	token := strings.TrimSpace(c.HttpToken)
	if token == "" {
		return nil
	}
	if len(token) < MIN_TOKEN_LENGTH {
		return fmt.Errorf("http_token 只有 %d 字符，至少 %d 位；用 `neko-mcp keygen` 生成",
			len(token), MIN_TOKEN_LENGTH)
	}
	return nil
}

// HasAuth 报告是否配置了任何凭据（单 token 或 principals 表）。
func (c Config) HasAuth() bool {
	return strings.TrimSpace(c.HttpToken) != "" || len(c.Principals) > 0
}

// PrincipalByKey 按 key 查出规则。第二返回值表示是否找到。
func (c Config) PrincipalByKey(key string) (PrincipalRule, bool) {
	key = strings.TrimSpace(key)
	if key == "" {
		return PrincipalRule{}, false
	}
	for _, rule := range c.Principals {
		if strings.TrimSpace(rule.Key) == key {
			return rule, true
		}
	}
	return PrincipalRule{}, false
}

// ValidatePrincipals 检查 principals 配置自身是否一致。
func (c Config) ValidatePrincipals() error {
	seen := map[string]string{}
	for index, rule := range c.Principals {
		key := strings.TrimSpace(rule.Key)
		if key == "" {
			return fmt.Errorf("principals[%d]: key 不能为空", index)
		}
		if previous, exists := seen[key]; exists {
			return fmt.Errorf("principals[%d]: key 与 %q 重复", index, previous)
		}
		seen[key] = key
		if len(key) < MIN_TOKEN_LENGTH {
			return fmt.Errorf("principals[%d] (%s): key 只有 %d 字符，至少 %d 位。"+
				"用 `neko-mcp keygen` 生成，别手写——短 token 等于没有",
				index, rule.Name, len(key), MIN_TOKEN_LENGTH)
		}
		for _, scope := range rule.Scopes {
			if strings.TrimSpace(scope) == "" {
				return fmt.Errorf("principals[%d]: scopes 里有空值", index)
			}
		}
	}
	return nil
}
