// Package mcpserver exposes the AstrBox engine as MCP tools over stdio/HTTP.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/RuiCat/Neko/embedding"
	nekomcp "github.com/RuiCat/Neko/mcp"
	"github.com/RuiCat/Neko/neko/diagnostics"
	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/neko/events"
	"github.com/RuiCat/Neko/neko/observation"
	"github.com/RuiCat/Neko/neko/script"
	"github.com/RuiCat/Neko/persona/blackboard"
	"github.com/RuiCat/Neko/persona/compensation"
	"github.com/RuiCat/Neko/runtime/control/ops"
	"github.com/RuiCat/Neko/runtime/driver"
	"github.com/RuiCat/Neko/runtime/emote"
	"github.com/RuiCat/Neko/store/hardstate"
	"github.com/RuiCat/Neko/store/journal"
	"github.com/RuiCat/Neko/store/router"
	"github.com/RuiCat/Neko/store/sqlite"
	"github.com/RuiCat/Neko/workspace"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Server bundles the engine components behind one MCP server.
type Server struct {
	store       entity.Store
	machine     engine.Machine
	registry    *registry.Registry
	logger      *engine.StateLogger
	dataDir     string
	bridge      *events.Bridge
	eventBus    *events.Bus
	diagnostics diagnostics.StoreAPI
	// contextDriver enables the context_list/context_send tools when set.
	contextDriver *driver.Driver
	// contextTools registers the cross-context tools; the dsh-mcp entry sets it.
	contextTools bool
	// workspaces 是实体工作区管理器；nil 表示工作区工具未启用。
	workspaces *workspace.Manager
	// roots 是工具可见的两类根：共享文件夹 + 实体工作区。
	// fs_* 与 emote_* 都只在这两类根里走，不存在「数据目录随便读」的路径。
	roots *workspace.Roots
	// emoteSubdir 是表情库在共享文件夹下的子目录（默认 emotes）。
	emoteSubdir string
	// embedding 是 embedding 客户端；nil 表示未配置，emote_rebuild 不可用。
	embedding *embedding.Client
	// emotesEnabled 控制是否注册表情工具。
	//
	// 默认 false：emote_find 与 emote_rebuild 都要调 embedding（Ollama），
	// 没有它的话 emote_find 每次调用都失败——注册一个必然失败的工具
	// 只会让调用方反复重试。等 Ollama 就绪再用 -emotes 打开。
	emotesEnabled bool
	// workspaceObserver 接收工作区变化（ws 推送用）。
	workspaceObserver func(entityID, area, op, id string)
	// keys 是凭据表；nil 表示该后端不支持凭据管理（JSON 后端）。
	keys *sqlite.Store
	// tickMu serializes RunTick so MCP tools and the control plane share one
	// in-flight tick per process.
	tickMu sync.Mutex
	// tickObserverMu guards tickObserver, which is set once at wiring time.
	tickObserverMu sync.RWMutex
	// tickObserver receives every finished tick outside tickMu.
	tickObserver func(engine.TickResult)
	// journal writes one TurnRecord per tick when enabled; the snapshot
	// sequence and schema are fixed at wiring time.
	journal         journal.WriterAPI
	journalSequence hardstate.Sequencer
	hardStateSchema hardstate.Schema
	// sessionMu guards sessionID, updated by the control plane.
	sessionMu sync.RWMutex
	sessionID string
	// board and assembler enable the compensation dry-run per tick.
	board     blackboard.BoardAPI
	assembler compensation.AssemblerAPI
	// teachMu serializes teacher-sample appends; trainMu keeps one training run
	// at a time (the pipeline writes shared work dirs and model files).
	teachMu sync.Mutex
	trainMu sync.Mutex
	// observations records every tick's net changes and direct writes; nil
	// disables the observation side effect without changing tick behavior.
	observations      observation.BusAPI
	observationPolicy observation.PolicyAPI
	// boardPublisher forwards script push messages to the session board; nil
	// disables the board side effect without changing tick behavior.
	boardPublisherMu sync.RWMutex
	boardPublisher   func(entityID, text string)
	// escalationPublisher forwards an unanswered 补全请求 card once 已发 reaches
	// 2, so the host can start a real turn instead of waiting for the next one.
	// nil keeps escalation script-only (astrbox-mcp without the DSH bridge).
	escalationMu        sync.RWMutex
	escalationPublisher func(entityID, text string)
	// opsDeps backs the operational tools (nightly/judge/candidates/repair);
	// bootstrap wires it from the runtime.
	opsDeps ops.Deps
	// emoteClient answers emote_find; bootstrap wires it from the runtime.
	emoteClient *emote.Client
	// router owns the 全局库 ⊕ 实体库 split. nil means "one store" (the
	// historical single-library behaviour); resolveStore falls back to s.store.
	router *router.Router
	// 这里曾经有个 `resolver nekomcp.Resolver` 字段 + `SetResolver()` 安装点，
	// 文档写着「装上之后每个连接就只看得到自己 + 全局库」。
	//
	// 它是**死 API**：字段只被 SetResolver 写，没有任何地方读。视图隔离
	// 实际一直由 resolveStore() 实现——那里调 nekomcp.PrincipalFrom(ctx)，
	// 再用 Router.View(principal.Entity) 拿到该实体的库。也就是说
	// 「装上 resolver 才隔离」这句是错的：隔离本来就生效，跟这个字段无关。
	//
	// 删掉而不是保留，因为它比没有更危险——读代码的人会以为隔离开关在
	// 这里，于是去查「谁调了 SetResolver」，查不到，再怀疑隔离没生效。
	// （同类问题的完整清单见 docs/behavior/known-gaps.md 的「声明了能力但没接线」。）
	// middleware is registered by the assembly layer (auth, scope, audit...).
	// Applied in registration order when the SDK server is built.
	middleware []nekomcp.Middleware
	// observationSink receives every observation event for realtime push.
	// nil means nobody is listening (pure MCP deployment).
	observationSink func(entityID string, events []observation.Event)
}

// New builds an MCP server over an initialized store, engine and registry.
func New(store entity.Store, machine engine.Machine, reg *registry.Registry) *Server {
	return &Server{store: store, machine: machine, registry: reg}
}

// SetStateLogger enables daily tick logging (optional).
func (s *Server) SetStateLogger(logger *engine.StateLogger) { s.logger = logger }

// SetJournal enables one TurnRecord per finished tick. The sequence and schema
// are fixed at wiring time; appends never block the tick gate.
func (s *Server) SetJournal(writer journal.WriterAPI, sequence hardstate.Sequencer, schema hardstate.Schema) {
	s.journal = writer
	s.journalSequence = sequence
	s.hardStateSchema = schema
}

// SetSessionID records the active DSH session for later turn records. The
// control plane calls it on every session event.
func (s *Server) SetSessionID(id string) {
	s.sessionMu.Lock()
	s.sessionID = id
	s.sessionMu.Unlock()
}

// SetLearningLoop enables the compensation dry-run: every journaled tick
// builds a package from the board and attaches the activated experts. No
// remote model is called here; that arrives with the LLM adapter.
func (s *Server) SetLearningLoop(board blackboard.BoardAPI, assembler compensation.AssemblerAPI) {
	s.board = board
	s.assembler = assembler
}

// currentSessionID returns the last session seen, or an empty string.
func (s *Server) currentSessionID() string {
	s.sessionMu.RLock()
	defer s.sessionMu.RUnlock()
	return s.sessionID
}

// SetDataDir sets the directory used for manual snapshots.
func (s *Server) SetDataDir(path string) { s.dataDir = path }

// SetEventBridge exposes validation/event logs through the event_log tool.
func (s *Server) SetEventBridge(bridge *events.Bridge) { s.bridge = bridge }

// SetDiagnostics wires the shared diagnostic store (optional).
func (s *Server) SetDiagnostics(store diagnostics.StoreAPI) { s.diagnostics = store }

// SetTickObserver registers the tick observer. The callback runs outside
// tickMu and must not call RunTick/TryRunTick/WithStateWrite/Store.Save; see
// notifyTick for the non-blocking delivery contract.
func (s *Server) SetTickObserver(observer func(engine.TickResult)) {
	s.tickObserverMu.Lock()
	s.tickObserver = observer
	s.tickObserverMu.Unlock()
}

// SetEventBus exposes the structured event dispatch history (optional).
func (s *Server) SetEventBus(bus *events.Bus) { s.eventBus = bus }

// SetContextDriver enables the cross-context tools (optional).
func (s *Server) SetContextDriver(contextDriver *driver.Driver) { s.contextDriver = contextDriver }

// EnableContextTools registers context_list/context_send in this server.
func (s *Server) EnableContextTools() { s.contextTools = true }

// Registry builds the capability registry: which tool sets exist and which
// group each belongs to. Tool bodies are untouched — each entry is the same
// addXxxTools function as before, now labelled with a group so a caller can
// expose a subset.
//
// Groups follow docs/architecture/architecture-restructure.md §3.6:
//
//	engine   实体/状态/时钟/tick/观测/诊断——任何宿主都需要
//	script   .neko 脚本的读写与校验
//	persona  门控与训练
//	pipeline nightly/candidates/repair/flow
//	host     宿主专用（跨上下文、表情）
func (s *Server) Registry() *nekomcp.Registry {
	reg := nekomcp.NewRegistry()
	reg.AddGroup(nekomcp.GroupEngine, "entity", s.addEntityTools)
	reg.AddGroup(nekomcp.GroupEngine, "state_machine", s.addStateMachineTools)
	reg.AddGroup(nekomcp.GroupEngine, "diagnostics", s.addDiagnosticsTools)
	reg.AddGroup(nekomcp.GroupEngine, "inventory", s.addInventoryTool)
	reg.AddGroup(nekomcp.GroupEngine, "stats", s.addStatsTool)
	reg.AddGroup(nekomcp.GroupEngine, "snapshot", s.addSnapshotTool)
	// 快照的读回侧：列表与还原。
	reg.AddGroup(nekomcp.GroupEngine, "snapshot_read", s.addSnapshotReadTools)
	// 跨实体原子批写：一次拿住状态锁写多个实体，中间不插 tick。
	reg.AddGroup(nekomcp.GroupEngine, "batch_write", s.addBatchWriteTool)
	reg.AddGroup(nekomcp.GroupEngine, "event_log", s.addEventLogTool)
	reg.AddGroup(nekomcp.GroupEngine, "observation", s.addObservationTool)
	reg.AddGroup(nekomcp.GroupEngine, "world_clock", s.addWorldClockTool)
	// 工作区：每个实体一块独立目录，文件/记忆/任务/对话都在里面。
	reg.AddGroup(nekomcp.GroupEngine, "workspace", s.addWorkspaceTools)
	// 凭据管理：能管其他 key，比普通工具危险，工具内部还会再判 admin。
	reg.AddGroup(nekomcp.GroupEngine, "keys", s.addKeyTools)
	reg.AddGroup(nekomcp.GroupScript, "script", s.addScriptTools)
	reg.AddGroup(nekomcp.GroupScript, "script_file", s.addScriptFileTools)
	// 脚本重载：把磁盘上改过的内容重新装进运行态，省掉重启。
	reg.AddGroup(nekomcp.GroupScript, "script_reload", s.addScriptReloadTool)
	// 模板对齐：把内核新增的字段补到老实体身上（启动时也自动跑一次）。
	reg.AddGroup(nekomcp.GroupEngine, "schema_sync", s.addSchemaSyncTool)
	// 大响应落盘后的取数工具：先在 dump 里检索，再按 offset 分块读。
	reg.AddGroup(nekomcp.GroupEngine, "dump", s.addDumpTools)
	reg.AddGroup(nekomcp.GroupPersona, "training", s.addTrainingTools)
	reg.AddGroup(nekomcp.GroupPipeline, "flow", s.addFlowTool)
	reg.AddGroup(nekomcp.GroupPipeline, "ops", s.addOpsTools)
	if s.emotesEnabled {
		reg.AddGroup(nekomcp.GroupHost, "emote", s.addEmoteTools)
		// 表情库的读写：列表/详情对所有凭据开放；增删改由 admin 把关。
		reg.AddGroup(nekomcp.GroupEngine, "emote_admin", s.addEmoteAdminTools)
	}
	if s.contextTools {
		reg.AddGroup(nekomcp.GroupHost, "context", s.addContextTools)
	}
	return reg
}

// MCPServer constructs and registers every tool (all groups enabled).
func (s *Server) MCPServer() *mcp.Server {
	server, err := s.Registry().Bind(nil)
	if err != nil {
		// Bind 只在能力组名字写错时失败；那是编译期就该发现的问题，
		// 落到运行期说明代码被改坏了，直接 panic 比返回半残的 server 好。
		panic("mcpserver: " + err.Error())
	}
	// 装配方注册的中间件按顺序套上：认证 → 作用域 → 工具。
	// 没注册时什么都不加，行为与历史一致。
	if len(s.middleware) > 0 {
		server.AddReceivingMiddleware(s.middleware...)
	}
	return server
}

// MCPServerWithGroups constructs a server exposing only the given groups;
// an empty list means all of them.
func (s *Server) MCPServerWithGroups(groups ...nekomcp.Group) (*mcp.Server, error) {
	return s.Registry().Bind(nil, groups...)
}

// RunStdio serves the MCP protocol over stdin/stdout.
func (s *Server) RunStdio(ctx context.Context) error {
	return s.MCPServer().Run(ctx, &mcp.StdioTransport{})
}

// 结果约定由 mcp 框架包实现（nekomcp.Text/JSON/Fail）。这里保留同名的薄别名，
// 是为了让 81 个既有调用点不必改动；新代码请直接用 nekomcp。
var (
	textResult = nekomcp.Text
	jsonResult = nekomcp.JSON
	fail       = nekomcp.Fail
)

type entityGetArgs struct {
	Entity string `json:"entity,omitempty" jsonschema:"单个实体ID（例如某个角色或场景的 id）"`
	// Entities 是一次读多个实体：与 entity 二选一，也可以同时给（合并去重）。
	Entities []string `json:"entities,omitempty" jsonschema:"一次读多个实体ID（最多 50 个）；与 entity 合并去重"`
	Path     string   `json:"path,omitempty" jsonschema:"单个点分路径，如 身体.体力；留空返回完整数据"`
	// Paths 是一次读多个路径：每个实体会返回这些路径的值，缺的放进 missing。
	Paths       []string `json:"paths,omitempty" jsonschema:"一次读多个路径（最多 50 个）；与 path 合并去重"`
	Diagnostics string   `json:"diagnostics,omitempty" jsonschema:"诊断附加内容：none/summary/full，默认 summary"`
}

type entitySetArgs struct {
	Entity string         `json:"entity" jsonschema:"实体ID"`
	Path   string         `json:"path,omitempty" jsonschema:"点分路径；与 values 二选一"`
	Value  string         `json:"value,omitempty" jsonschema:"值（JSON 或纯文本）；与 path 配对"`
	Values map[string]any `json:"values,omitempty" jsonschema:"批量写入：path → 值（JSON 或纯文本）；与 path/value 二选一"`
}

type entityQueryArgs struct {
	Query string `json:"query,omitempty" jsonschema:"单条查询：类型通配 / 实体ID / key:字段=值 / 路径=值"`
	// Queries 是多条查询，取并集（按实体 id 去重）。
	// 与 query 二选一，也可以都给（一起算）。
	Queries []string `json:"queries,omitempty" jsonschema:"多条查询，取并集；与 query 二选一或同时给"`
	// Limit 限制返回条数（默认 200，上限 200）。
	Limit int `json:"limit,omitempty" jsonschema:"最多返回多少条（默认 200）"`
}

type entityCreateArgs struct {
	Type string `json:"type" jsonschema:"实体类型（需存在模板）"`
	Name string `json:"name" jsonschema:"实体ID（唯一）"`
	Data string `json:"data,omitempty" jsonschema:"初始数据（JSON）"`
}

type entityDeleteArgs struct {
	Entity string `json:"entity" jsonschema:"实体ID（不可撤销：同时删除该实体的事件黑板）"`
}

func (s *Server) addEntityTools(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "entity_state_get",
		Description: "读取实体状态值。单目标：entity + path（不填 path 返回完整数据）。" +
			"多目标：entities[] + paths[]（任一可为空），一次读多个实体/路径，" +
			"不存在的实体与越权的实体进 errors，缺的字段进 missing，其余照常返回。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args entityGetArgs) (*mcp.CallToolResult, any, error) {
		batch, err := args.normalize()
		if err != nil {
			return fail("%s", err)
		}
		return jsonResult(s.readBatch(ctx, batch))
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "entity_state_set",
		Description: "写入实体状态值并落盘：path/value 单条，或 values 批量（path → 值）。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args entitySetArgs) (*mcp.CallToolResult, any, error) {
		values, err := args.setValues()
		if err != nil {
			return fail("%s", err)
		}
		if accessErr := s.checkEntityAccess(ctx, args.Entity); accessErr != nil {
			return fail("%s", accessErr)
		}
		// 写路径额外判一次：共享实体（世界/场景）对普通凭据只读。
		if writeErr := s.checkEntityWrite(ctx, args.Entity); writeErr != nil {
			return fail("%s", writeErr)
		}
		// 用 storeFor 而不是 resolveStore：resolveStore 只按**主实体**解析视图，
		// 多实体凭据（api_key.entities）写第二个角色时会报「实体不存在」。
		// 读路径（readBatch）早就用 storeFor 了，写路径漏了——实测绑猫猫的凭据
		// 能读梦梦、写不了梦梦，就是这个不一致造成的。
		paths, err := s.writeEntityPathsIn(s.storeFor(ctx, args.Entity), args.Entity, values, hardstate.SOURCE_MCP)
		if err != nil {
			if errors.Is(err, ErrEntityMissing) {
				return fail("实体 '%s' 不存在。可用: %s", args.Entity, jsonString(s.entityIDs(ctx)))
			}
			return fail("%s", err)
		}
		return jsonResult(map[string]any{"ok": true, "entity": args.Entity, "paths": paths})
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: "entity_query",
		Description: "查询实体：类型通配 / by id / key:查询 / 字段值查询。" +
			"queries[] 可一次给多条，结果取并集（按实体 id 去重）；limit 限制返回条数（默认 200）。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args entityQueryArgs) (*mcp.CallToolResult, any, error) {
		queries := dedupeStrings(append(append([]string(nil), args.Queries...), args.Query))
		if len(queries) == 0 {
			return fail("缺少 query 或 queries")
		}
		if len(queries) > MaxBatchQueries {
			return fail("一次最多 %d 条查询（给了 %d 条）", MaxBatchQueries, len(queries))
		}
		payload, err := s.runQueries(ctx, queries, args.Limit)
		if err != nil {
			return fail("%s", err)
		}
		return jsonResult(payload)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "entity_create",
		Description: "创建实体（深拷贝模板链 + 数据覆盖）。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args entityCreateArgs) (*mcp.CallToolResult, any, error) {
		data := map[string]any{}
		if strings.TrimSpace(args.Data) != "" {
			parsed := parseValue(args.Data)
			object, ok := parsed.(map[string]any)
			if !ok {
				object = map[string]any{"值": parsed}
			}
			data = object
		}
		// 新建必须走 router 的**放置策略**，而不是当前视图的 primary。
		//
		// 视图是「这次调用能看到哪些库」，不是「新东西该放哪」。用视图建
		// 会把新角色塞进当前调用方的库里——实测绑定猫猫的凭据新建
		// 角色:梦梦，她直接躺进了猫猫的数据库，永远没有自己的库。
		//
		// 放置策略（Router.pick）按类型链判断是不是角色，是就开新库并
		// 复制模板，那才是唯一正确的答案。
		store := s.resolveStore(ctx)
		create := func(name, typeName string, body map[string]any) (*entity.Entity, error) {
			if s.router != nil {
				return s.router.Create(name, typeName, body, nil)
			}
			return store.Create(name, typeName, body, nil)
		}
		if err := s.WithStateWrite(func() error {
			if _, err := create(args.Name, args.Type, data); err != nil {
				return fmt.Errorf("创建失败: %s", err)
			}
			if err := store.Save(); err != nil {
				return fmt.Errorf("保存失败: %s", err)
			}
			// 从 router 读回：新实体可能刚在另一个库里建好，
			// 当前视图的 primary 不一定看得到它。
			if created := s.entityByID(args.Name); created != nil {
				s.seedObservations(created.ID, created.Snapshot())
			}
			return nil
		}); err != nil {
			return fail("%s", err)
		}
		return textResult(fmt.Sprintf("✅ 已创建实体 %s (类型: %s)", args.Name, args.Type))
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "entity_delete",
		Description: "删除实体及其观察流并落盘（不可撤销）。实体不存在时返回错误。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args entityDeleteArgs) (*mcp.CallToolResult, any, error) {
		entityID := strings.TrimSpace(args.Entity)
		if entityID == "" {
			return fail("缺少 entity")
		}
		if accessErr := s.checkEntityAccess(ctx, entityID); accessErr != nil {
			return fail("%s", accessErr)
		}
		// 同 entity_state_set：删的可能是主实体之外的绑定实体。
		if err := s.deleteEntityIn(s.storeFor(ctx, entityID), entityID); err != nil {
			// 「不存在」才列可用清单；「删不掉」已经有明确原因，列清单只会更乱。
			if errors.Is(err, ErrEntityMissing) {
				return fail("实体 '%s' 不存在。可用: %s", entityID, jsonString(s.entityIDs(ctx)))
			}
			return fail("%s", err)
		}
		return jsonResult(map[string]any{"ok": true, "deleted": entityID})
	})
}

// entityIDs lists the entity ids visible to this call. 绑定连接只看到自己 + 全局库，
// 所以报错信息里不会泄漏别的角色名字。
func (s *Server) entityIDs(ctx context.Context) []string {
	return storeEntityIDs(s.resolveStore(ctx))
}

// allEntityIDs lists every entity (framework-level callers: tick, flow).
func (s *Server) allEntityIDs() []string { return storeEntityIDs(s.store) }

// storeEntityIDs renders one store's entity ids, sorted.
func storeEntityIDs(store entity.Store) []string {
	ids := make([]string, 0, store.Count())
	for _, ent := range store.ListAll() {
		ids = append(ids, ent.ID)
	}
	sort.Strings(ids)
	return ids
}

func parseValue(raw string) any {
	var parsed any
	if err := json.Unmarshal([]byte(raw), &parsed); err == nil {
		return parsed
	}
	return raw
}

func jsonString(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(raw)
}
