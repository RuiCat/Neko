// Package bootstrap assembles the shared AstrBox runtime for every MCP entrypoint.
package bootstrap

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/RuiCat/Neko/config"
	"github.com/RuiCat/Neko/embedding"
	nekomcp "github.com/RuiCat/Neko/mcp"
	"github.com/RuiCat/Neko/neko/diagnostics"
	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/neko/events"
	"github.com/RuiCat/Neko/neko/function"
	"github.com/RuiCat/Neko/neko/observation"
	"github.com/RuiCat/Neko/neko/script"
	"github.com/RuiCat/Neko/persona/blackboard"
	"github.com/RuiCat/Neko/persona/compensation"
	"github.com/RuiCat/Neko/persona/gate"
	"github.com/RuiCat/Neko/persona/learn/mlp"
	"github.com/RuiCat/Neko/persona/learn/samples"
	"github.com/RuiCat/Neko/persona/memory"
	"github.com/RuiCat/Neko/pipeline/repair"
	"github.com/RuiCat/Neko/runtime/control/ops"
	"github.com/RuiCat/Neko/runtime/emote"
	"github.com/RuiCat/Neko/runtime/mcpserver"
	"github.com/RuiCat/Neko/store/hardstate"
	"github.com/RuiCat/Neko/store/journal"
	"github.com/RuiCat/Neko/store/router"
	"github.com/RuiCat/Neko/store/sessionboard"
	"github.com/RuiCat/Neko/store/sqlite"
	"github.com/RuiCat/Neko/vfs"
	"github.com/RuiCat/Neko/vfs/osfs"
	"github.com/RuiCat/Neko/workspace"
)

// Options selects the runtime locations. Empty strings follow the historical
// flag defaults: the current directory for config, data and scripts.
type Options struct {
	// DataDir holds entities.json, templates/, archives/ and logs/.
	// StoreKind=sqlite 时它是数据库文件所在目录。
	DataDir string
	// StoreKind selects the storage backend: "" or "json" keeps the historical
	// JSON files, "sqlite" uses one database file. 切换是配置项而不是重写：
	// 两种后端实现同一个 entity.Store 接口。
	StoreKind string
	// WorldDB is the global library's database file (StoreKind=sqlite only).
	// Empty means <DataDir>/world.db.
	WorldDB string
	// ScriptsDir holds scripts.json, *.neko and rules.json.
	ScriptsDir string
	// ConfigPath is the domain config JSON; a missing file means defaults.
	ConfigPath string
	// Journal enables per-turn journaling under <dataDir>/journal. It is opt-in
	// so tests and embedders that do not want a background writer stay
	// unchanged (the writer goroutine would race temp-dir cleanup).
	Journal bool
	// NightlyAt enables the in-process daily decay at local "HH:MM"; empty
	// disables it.
	NightlyAt string
	// NightlyFactor is the decay factor; 0 uses DEFAULT_NIGHTLY_FACTOR.
	NightlyFactor float64
	// NightlyPipeline additionally runs the P3 offline pipeline (triage,
	// repair, regression gate) on every nightly tick.
	NightlyPipeline bool
	// EmoteDir is the emote library directory (emote_index.json, vec_db.*,
	// img/). Empty resolves through $ASTRBOX_EMOTE_DIR, then config.json's
	// emote_dir, then the emote package's legacy default (see resolveEmoteDir).
	EmoteDir string
	// EmotesEnabled 控制是否注册表情工具。需要 embedding 后端（Ollama）；
	// 没有它时 emote_find 每次调用都会失败，所以默认关闭。
	EmotesEnabled bool
}

// Runtime is the assembled engine shared by astrbox-mcp and dsh-mcp. It owns
// one store, engine, event system, registry, diagnostics store and state logger.
type Runtime struct {
	Config config.Config
	// dataLock 持有数据目录的独占锁，Close 时释放。
	//
	// 没有它，两个进程指向同一个 data 目录会静默互相覆盖（见 dataDirLock.go）。
	dataLock *dataDirLock
	Store    entity.Store
	// EmoteSubdir 是表情库在共享文件夹下的子目录（默认 emotes）。
	EmoteSubdir string
	// EmotesEnabled 控制是否注册表情工具（需要 embedding 后端）。
	EmotesEnabled bool
	// Embedding 是 embedding 客户端；配置里没写 model 时为 nil。
	Embedding *embedding.Client
	// Keys 是凭据表（只有 sqlite 后端有）；nil 表示退回配置文件模式。
	Keys *sqlite.Store
	// Roots 是工具可见的两类根（共享文件夹 + 实体工作区）。
	// HTTP 文件端点要用它把「凭据绑定的实体」解析成实际目录，
	// 所以这里要暴露出来，不能只在 NewMCPServer 内部构造完就丢掉。
	Roots *workspace.Roots
	// Router owns the 全局库 ⊕ 实体库 split. nil when the backend keeps one
	// store (JSON).
	Router      *router.Router
	Machine     engine.Machine
	Funcs       *function.Executor
	Events      *events.System
	Registry    *registry.Registry
	Diagnostics diagnostics.StoreAPI
	StateLogger *engine.StateLogger
	Journal     journal.WriterAPI
	// JournalSequence issues snapshot IDs and is seeded from the journal.
	JournalSequence hardstate.Sequencer
	// HardState defines which fields the snapshot captures.
	HardState hardstate.Schema
	Board     blackboard.BoardAPI
	// Observations is the append-only change stream behind every push; the tick
	// writes it and the control plane serves it.
	Observations observation.BusAPI
	// ObservationRule decides which paths are worth pushing.
	ObservationRule observation.PolicyAPI
	// SessionBoards keeps the workspace/global session boards; the control
	// plane's /boards routes read and write it.
	SessionBoards *sessionboard.Store
	// Experts is the per-entity family of expert pools.
	Experts *memory.Set
	// ExpertsPath is where the expert contexts are persisted.
	ExpertsPath string
	Assembler   compensation.AssemblerAPI
	DataDir     string
	ScriptsDir  string
	// EmoteDir is passed to the emote_find backend.
	EmoteDir        string
	nightlyStop     chan struct{}
	nightlyDone     chan struct{}
	nightlyPipeline bool
}

// New loads config, data and scripts, replays scripts and assembles a Runtime.
// Fatal load failures are returned; recoverable ones are logged and skipped,
// matching the historical astrbox-mcp startup behavior.
func New(options Options) (*Runtime, error) {
	domainConfig, err := config.Load(options.ConfigPath)
	if err != nil {
		return nil, fmt.Errorf("配置加载失败: %v", err)
	}
	// embedding 客户端：配置里没写 model 就不建，依赖它的功能关掉。
	embeddingClient, embedErr := embedding.New(embedding.Config{
		BaseURL:     domainConfig.Embedding.BaseURL,
		APIKey:      domainConfig.Embedding.APIKey,
		Model:       domainConfig.Embedding.Model,
		Dim:         domainConfig.Embedding.Dim,
		TimeoutSecs: domainConfig.Embedding.TimeoutSecs,
		Batch:       domainConfig.Embedding.Batch,
	})
	if embedErr != nil && !errors.Is(embedErr, embedding.ErrNotConfigured) {
		log.Printf("astrbox: embedding 配置有问题: %v", embedErr)
		embeddingClient = nil
	}
	if embeddingClient != nil {
		log.Printf("astrbox: embedding 已启用 model=%s dim=%d base=%s",
			embeddingClient.Model(), embeddingClient.Dim(), domainConfig.Embedding.BaseURL)
	}

	if err := config.Set(domainConfig); err != nil {
		return nil, fmt.Errorf("配置无效: %v", err)
	}

	// 取数据目录独占锁，必须在打开任何库之前。
	//
	// 失败就整体返回错误：一个「能启动但会丢数据」的进程比启动不了更糟。
	dirLock, err := lockDataDir(options.DataDir)
	if err != nil {
		return nil, err
	}
	global, err := openStore(options)
	if err != nil {
		dirLock.Close()
		return nil, err
	}
	// 凭据表只有 sqlite 后端有；JSON 后端为 nil，认证退回配置文件模式。
	var apiKeys *sqlite.Store
	if sqliteStore, ok := global.(*sqlite.Store); ok {
		apiKeys = sqliteStore
	}
	// 每实体一库：全局库管场景/世界/物品与模板，角色各有一个库。
	domainRouter, err := buildRouter(global, options.DataDir, options.StoreKind)
	if err != nil {
		return nil, err
	}
	store := domainRouter
	machine := engine.New(store)
	machine.SetDecisionLog(store.FileSystem(), "llm_decisions.json")
	funcs := function.New(store)
	eventSystem := events.NewSystem(store, funcs)
	machine.SetFuncCaller(funcs)

	if rules, err := loadRules(filepath.Join(options.ScriptsDir, "rules.json")); err != nil {
		log.Printf("astrbox: rules.json 跳过: %v", err)
	} else if len(rules) > 0 {
		machine.AddRules(rules)
	}

	// 两个作用域：scripts.json 落在数据目录，脚本源在 ScriptsDir。
	// 分开是有意的——注册表是派生索引，源是版本化内容，它们的生命周期不同。
	reg, err := registry.New(store, machine, store.FileSystem(), "scripts.json", "/")
	if err == nil && options.ScriptsDir != "" {
		reg.SetScriptsFS(osfs.New(options.ScriptsDir))
	}
	// 实体脚本不进 scripts/：那是版本化的内核目录。它们跟实体库并列放在
	// **数据目录**里（entities/<转义 id>/scripts/），这样发布内核不会带出
	// 角色数据，删角色库也不会碰到内核。
	//
	// 注意这里不能用 store.FileSystem()：sqlite 后端的它根在 world.files/，
	// 那是脚本注册表和 shared/ 的地盘，实体脚本混进去就和「跟实体库并列」
	// 的意图不符了。
	if err == nil && options.DataDir != "" {
		reg.SetEntityScriptsScope(osfs.New(options.DataDir), ENTITY_SCRIPT_DIR)
	}
	if err != nil {
		return nil, fmt.Errorf("加载脚本注册表失败: %v", err)
	}
	// 函数注册失败要进日志：语言解析失败时函数根本不存在，而脚本照样
	// "应用成功"，直到规则调用它才报「函数未定义」——离原因太远。
	// 诊断存储要在函数注册之前建好：注册失败既打日志也进诊断。
	//
	// 只打日志的话，「函数不存在」这件事只在启动那一瞬间可见；
	// 而它的后果（引用它的规则永不触发）要几天后才显形。进诊断之后
	// diagnostics_query 随时能查，而且规则静态检查的结论能对上。
	diagStore := diagnostics.New(diagnostics.DEFAULT_CAPACITY)
	eventSystem.SetFuncErrorHandler(func(name string, err error) {
		log.Printf("astrbox: 函数 '%s' 注册失败: %v", name, err)
		diagStore.Add(diagnostics.Record{
			Code:     "script.func.register",
			Severity: diagnostics.SEVERITY_ERROR,
			Source:   "rule-lint",
			Script:   name,
			Message:  "函数 '" + name + "' 注册失败: " + err.Error(),
			Hint:     "函数体解析失败——检查语法（函数体的 if 条件要用 ==，规则体才允许单个 =）",
		})
	})
	reg.SetDiagnostics(diagStore)
	reg.SetFunctionSink(eventSystem)
	// 规则静态检查要知道「这个函数名注册了吗」。apply 时会用它顺手检查，
	// 启动时 LintAllRules 也用它。
	reg.SetFuncExistence(funcs)

	// 引导**必须先于**重放。
	//
	// 反过来的顺序会漏掉一种很具体的情况：新加一个内核（模型 + 函数 + 规则），
	// 同时把它的模板名写进 `@实体 角色基础 [...]`。重放先跑的时候，
	// 新模板还没注册，于是 `角色基础` 的组合失败：
	//   组合模板 '角色基础' 的父模板 '作息内核' 不存在
	// 而引导随后成功注册了模板——所以最终模板都在，只有组合那一步失败，
	// 而且只在**首次带新内核启动**时失败一次（下次启动新模板已存在，
	// 重放就能成功）。这种「第一次失败、第二次自愈」的 bug 最难查。
	if len(reg.List()) == 0 || reg.HasUnregisteredSources() {
		seeded, err := reg.BootstrapFromSources()
		if err != nil {
			log.Printf("astrbox: 从 scripts/ 引导失败: %v", err)
		} else if len(seeded.Replayed) > 0 || len(seeded.Failed) > 0 {
			log.Printf("astrbox: 已从 scripts/ 引导 %d 个脚本 (failed=%d)",
				len(seeded.Replayed), len(seeded.Failed))
		}
	}
	// 清理孤儿条目：注册表里有、磁盘上没有的脚本。
	//
	// 必须在重放之前：重放会为这些条目报 script.replay.skipped（源文件缺失），
	// 而那是个 ERROR 级诊断——一次内核合并之后每次启动都挂着几条，
	// 而且永远不会自愈（引导只处理反方向）。注册表是派生索引，
	// 源文件才是真值，所以直接删条目。
	if pruned := reg.PruneMissingSources(); len(pruned) > 0 {
		log.Printf("astrbox: 清理了 %d 个源文件已缺失的注册表条目: %v", len(pruned), pruned)
	}
	replay := reg.ReplayAll()
	// 旧日程数据检查：日程内核已合并进作息内核（docs/behavior/schedule-merge-plan.md）。
	//
	// 不自动迁移：两边「应做」的用词不同（日程可能写「学习」，作息写「玩」），
	// 自动迁移等于替人猜一个答案，猜错的表现是「角色作息莫名变了」，
	// 比报个警告难查得多。
	warnLegacyScheduleData(store, diagStore)

	// 模板对齐：把内核新增的字段补到老实例身上。
	//
	// 必须在重放之后：重放会把最新模板装进 store，对齐才有依据。
	// 漏掉这一步的后果没有报错——规则里读不到的路径只是「条件不成立」，
	// 于是那条规则永远不触发，日志一片干净。实测加 判定阈值.饥饿档 时
	// 猫猫身上没有这个字段，饿了 12 小时状态仍是「正常」。
	if syncReport, syncErr := entity.SyncAllSchemas(store); syncErr != nil {
		log.Printf("astrbox: 模板对齐失败（角色可能缺少新字段）: %v", syncErr)
	} else if syncReport.AddedCount > 0 || syncReport.OrphanedCount > 0 {
		log.Printf("astrbox: 模板对齐：%d 个实体补了 %d 个字段，%d 个悬空字段（未删除）",
			len(syncReport.Diffs), syncReport.AddedCount, syncReport.OrphanedCount)
		for _, diff := range syncReport.Diffs {
			if len(diff.Added) > 0 && len(diff.Added) <= 6 {
				log.Printf("astrbox:   %s +%v", diff.EntityID, diff.Added)
			}
			if len(diff.Orphaned) > 0 && len(diff.Orphaned) <= 6 {
				log.Printf("astrbox:   %s 悬空 %v", diff.EntityID, diff.Orphaned)
			}
		}
	}

	// 规则静态检查：引用了不存在的函数/字段的规则永远不会触发，
	// 而症状只是「什么都不发生」。在这里把可判定的那部分报出来，
	// 用不着等跑几天才发现。
	if linted := reg.LintAllRules(funcs); linted > 0 {
		log.Printf("astrbox: 规则静态检查发现 %d 个问题（见 diagnostics_query）", linted)
	}

	log.Printf("astrbox: 实体 %d, 模板 %d, 规则 %d, 脚本 %d (replayed=%d skipped=%d failed=%d)",
		store.Count(), len(store.ListTemplates()), len(machine.Rules()), len(reg.List()),
		len(replay.Replayed), len(replay.Skipped), len(replay.Failed))
	if len(replay.Failed) > 0 {
		log.Printf("astrbox: 重放失败脚本: %v", replay.Failed)
		for name, details := range replay.Details {
			log.Printf("  - %s: %v", name, details)
			// 也进诊断。
			//
			// 只打日志的话，这件事只在启动那一瞬间可见；而它的后果
			// （那个脚本的规则一条都没加载）要等很久才显形，
			// 显形时表现为「某个功能莫名不工作」，几乎不可能回溯到
			// 启动时那一行日志。实测加新内核时 metabolismAttach 组合失败，
			// 角色就少了一整个域的字段。
			diagStore.Add(diagnostics.Record{
				Code:     "script.replay.failed",
				Severity: diagnostics.SEVERITY_ERROR,
				Source:   "rule-lint",
				Script:   name,
				Message:  "脚本重放失败: " + strings.Join(details, "; "),
				Hint:     "组合模板缺父模板时，多半是引导与重放的顺序反了（新内核首次启动）",
			})
		}
	}
	if findings := reg.ScanConsistency(); findings > 0 {
		log.Printf("astrbox: 脚本一致性检查发现 %d 个问题（可通过 diagnostics_query 查看）", findings)
	}
	if repairRules, ruleErr := repair.LoadRules(repair.RulesPath(options.DataDir)); ruleErr != nil {
		log.Printf("astrbox: 读取修复规则失败: %v", ruleErr)
	} else if len(repairRules) > 0 {
		machine.AddRules(repairRules)
		log.Printf("astrbox: 已加载修复规则 %d 条", len(repairRules))
	}

	// 兜底房子：模板就绪后立刻建房子+房间并回填位置，之后所有实体都有
	// 可解析的场景（否则场景温度解析失败会顺着代谢链一路失败）。
	ensureFallbackHouse(store)

	journalDir := filepath.Join(options.DataDir, "journal")
	sequence := hardstate.NewSequence()
	if maxSeq, err := journal.MaxSequence(journalDir, time.Now()); err != nil {
		log.Printf("astrbox: 恢复交互日志序号失败: %v", err)
	} else {
		sequence.SetLast(maxSeq)
	}
	var journalWriter journal.WriterAPI
	if options.Journal {
		journalWriter = journal.NewWriter(journalDir)
	}
	board := blackboard.New()
	// Observation v2 replaces the per-entity event boards: one append-only
	// stream per scope, filtered at read time by observation.json.
	observations := observation.NewBus()
	observationPolicy, policyErr := observation.LoadPolicy(store.FileSystem(), "observation.json")
	if policyErr != nil {
		log.Printf("astrbox: 观察策略解析失败（按内置策略继续）: %v", policyErr)
	}
	// Seed every entity's current non-noise state once so a state projection
	// can show long-lived fields that never change after creation.
	for _, ent := range store.ListAll() {
		observation.SeedEntity(observations, observationPolicy, ent.ID, ent.Snapshot())
	}
	// Session boards are a separate subsystem (K30): a missing file is an empty
	// store, a corrupt one is logged and the control plane keeps serving empty.
	sessionBoards := sessionboard.NewStore(filepath.Join(options.DataDir, sessionboard.FILE_NAME))
	if err := sessionBoards.Load(); err != nil {
		log.Printf("astrbox: 加载会话黑板失败（按空黑板继续）: %v", err)
	}
	experts := memory.NewDefaultSet(memory.DEFAULT_CONTEXT_CAPACITY)
	expertsPath := filepath.Join(options.DataDir, "experts.json")
	if err := memory.LoadSetFile(expertsPath, experts); err != nil {
		log.Printf("astrbox: 恢复专家上下文失败: %v", err)
	}
	// 旧版本把桥接推送当成用户原话写进记忆，这些回声条目会在下一轮补偿包里
	// 把 NPC 自己的推送和回复再喂回去；加载时清掉（新条目已在写入侧拦截）。
	if dropped := experts.DropInjectedEchoes(); dropped > 0 {
		log.Printf("astrbox: 清理注入回声记忆 %d 条", dropped)
	}
	ruleGate := gate.NewRuleGate()
	gateImpl := gate.Gate(ruleGate)
	gateModelPath := filepath.Join(options.DataDir, "models", "gate-mlp-v1.json")
	if model, loadErr := mlp.LoadFile(gateModelPath); loadErr == nil {
		gateImpl = gate.NewModelGate(model, ruleGate, "gate-mlp-v1")
		log.Printf("astrbox: 门控模型已加载 %s（层宽 %v）", gateModelPath, model.Layers())
	} else if !errors.Is(loadErr, os.ErrNotExist) {
		log.Printf("astrbox: 门控模型加载失败，回落规则门控: %v", loadErr)
	}
	// 门控样本记录：默认开启（训练数据靠它积累），写失败只记日志、不影响回合。
	samplesPath := filepath.Join(options.DataDir, samples.SAMPLES_DIR, samples.SAMPLES_FILE)
	if sampleWriter, sampleErr := samples.NewWriter(samplesPath); sampleErr == nil {
		gateImpl = samples.NewRecordingGate(gateImpl, sampleWriter, func(err error) {
			log.Printf("astrbox: 门控样本记录失败: %v", err)
		})
	} else {
		log.Printf("astrbox: 门控样本记录未启用: %v", sampleErr)
	}
	assembler := compensation.NewAssembler(gateImpl, experts)

	runtime := &Runtime{
		Config: domainConfig,
		Store:  store,
		Keys:   apiKeys,
		// 表情工具需要 embedding 后端；由调用方显式打开。
		EmotesEnabled:   options.EmotesEnabled,
		Embedding:       embeddingClient,
		Router:          domainRouter,
		Machine:         machine,
		Funcs:           funcs,
		Events:          eventSystem,
		Registry:        reg,
		Diagnostics:     diagStore,
		StateLogger:     engine.NewStateLogger(store.FileSystem(), "logs", 7),
		Journal:         journalWriter,
		JournalSequence: sequence,
		HardState:       hardstate.DefaultSchema(),
		Board:           board,
		Observations:    observations,
		ObservationRule: observationPolicy,
		SessionBoards:   sessionBoards,
		Experts:         experts,
		ExpertsPath:     expertsPath,
		Assembler:       assembler,
		DataDir:         options.DataDir,
		ScriptsDir:      options.ScriptsDir,
		EmoteDir:        resolveEmoteDir(options, domainConfig, options.DataDir),
		dataLock:        dirLock,
	}
	runtime.startNightly(options)
	return runtime, nil
}

// Close persists expert contexts and flushes the journal writer. Callers that
// own the runtime should call it on shutdown; records queued after Close are
// rejected with an error.
func (r *Runtime) Close() error {
	// 锁最后放：直到所有数据都写完了，别的进程才该进来。
	// defer 顺序上它排最后执行。
	if r.dataLock != nil {
		defer func() {
			if err := r.dataLock.Close(); err != nil {
				log.Printf("astrbox: 释放数据目录锁失败: %v", err)
			}
		}()
	}
	r.stopNightly()
	if err := r.SaveExperts(); err != nil {
		return err
	}
	if r.Journal == nil {
		return nil
	}
	return r.Journal.Close()
}

// SaveExperts persists the experts' working memory to <data-dir>/experts.json.
func (r *Runtime) SaveExperts() error {
	if r.Experts == nil || r.ExpertsPath == "" {
		return nil
	}
	return memory.SaveSetFile(r.ExpertsPath, r.Experts)
}

// NewMCPServer wires the runtime into an MCP tool server, keeping the tool
// registry and result conventions of astrbox-mcp unchanged.
// WORKSPACE_DIR 是实体工作区根目录（相对数据目录）。
//
// 和 entities/ 并列：一个装实体状态（数据库），一个装工作区（文件）。
// 分开的好处是删工作区不会碰到状态，备份工作区也不用连数据库一起拷。
const WORKSPACE_DIR = "workspaces"

// ENTITY_SCRIPT_DIR 是实体脚本源的根（相对数据目录）。
//
// 与实体库同住 entities/：一个装状态（<id>.db），一个装脚本（<id>/scripts/）。
const ENTITY_SCRIPT_DIR = "entities"

// SHARED_DIR 是共享文件夹（相对数据目录）。
//
// 工具能碰的只有两处：这里 + 各实体自己的 workspaces/<id>/。
// 表情库住在 shared/emotes/ 下——它是共享资产，全库一份。
const SHARED_DIR = "shared"

func (r *Runtime) NewMCPServer() *mcpserver.Server {
	server := mcpserver.New(r.Store, r.Machine, r.Registry)
	server.SetDataDir(r.DataDir)
	// 工具响应超过 64 KiB 时落盘到 <数据目录>/dumps/ 并把路径回给调用方。
	// 不截断：截断后的 JSON 不可解析，调用方既拿不到数据也看不出缺了什么。
	nekomcp.SetSpillHook(func(payload []byte) (string, error) {
		return mcpserver.WriteSpill(r.DataDir, nekomcp.SpillName(), payload)
	})
	// 实体工作区：每个实体一块独立目录，文件/记忆/任务/对话都在里面。
	workspaces := workspace.NewManager(r.Store.FileSystem(), WORKSPACE_DIR)
	r.Roots = &workspace.Roots{
		Manager: workspaces,
		// 共享文件夹：全库一份，表情库住在它下面。
		Shared: vfs.Sub(r.Store.FileSystem(), SHARED_DIR),
	}
	server.SetRoots(r.Roots)
	// 信箱投影：让角色知道有人跟自己说过话。
	//
	// 消息存在 workspace 的对话目录（talk/inbox/*.json）里，而引擎不认识
	// 那个包（engine ← entity，workspace ← vfs，多一条边就多一个环的风险），
	// 所以用接口隔开、在这里做适配。
	if r.Machine != nil {
		// 说话出口：把「想跟谁说」变成一次真实的发送。
		// 和信箱投影相反的方向，同样用接口隔开。
		r.Machine.SetSpeaker(engine.NewSpeaker(func(req engine.SpeechRequest) bool {
			to := resolveRoleID(r.Store, req.To)
			if to == "" {
				return false
			}
			if _, err := workspaces.Send(req.From, to, req.Body, "自主"); err != nil {
				return false
			}
			return true
		}))
		// 标记已读：角色看过之后把消息标掉，否则未读数永远不降。
		r.Machine.SetReader(engine.NewReader(func(entityID string) bool {
			messages, err := workspaces.For(entityID).Talk().Inbox(50)
			if err != nil {
				return false
			}
			ids := make([]string, 0, len(messages))
			for _, message := range messages {
				if !message.Read {
					ids = append(ids, message.ID)
				}
			}
			if len(ids) == 0 {
				return true
			}
			_, err = workspaces.For(entityID).Talk().MarkRead(ids)
			return err == nil
		}))
		r.Machine.SetMailboxSource(engine.NewMailboxSource(func(entityID string) []engine.InboxEntry {
			messages, err := workspaces.For(entityID).Talk().Inbox(10)
			if err != nil {
				return nil
			}
			out := make([]engine.InboxEntry, 0, len(messages))
			for _, message := range messages {
				if message.Read {
					continue
				}
				out = append(out, engine.InboxEntry{
					From: message.From, Body: message.Body, Topic: message.Topic,
				})
			}
			return out
		}))
	}
	// 表情库在共享文件夹下的子目录；配置里能改名（多套表情库时用）。
	server.SetEmoteSubdir(r.EmoteSubdir)
	server.SetEmotesEnabled(r.EmotesEnabled)
	server.SetEmbedding(r.Embedding)

	// 表情检索用注入的 embedding 客户端；没配置时不建，emote_find 会明确报错。
	if r.Embedding != nil {
		server.SetEmoteClient(emote.NewClient(emote.Config{
			Dir:         r.EmoteDir,
			Model:       r.Embedding.Model(),
			EmbedClient: r.Embedding,
		}))
	}
	// 凭据表：只有 sqlite 后端有；JSON 后端为 nil，管理工具会明确报错。
	server.SetKeys(r.Keys)
	server.SetEventBridge(r.Events.Bridge())
	server.SetEventBus(r.Events.Bus())
	server.SetDiagnostics(r.Diagnostics)
	server.SetStateLogger(r.StateLogger)
	if r.Journal != nil {
		server.SetJournal(r.Journal, r.JournalSequence, r.HardState)
	}
	if r.Assembler != nil {
		server.SetLearningLoop(r.Board, r.Assembler)
	}
	if r.Observations != nil {
		server.SetObservations(r.Observations, r.ObservationRule)
	}
	server.SetOpsDeps(ops.Deps{
		Store: r.Store, Machine: r.Machine, Experts: r.Experts, DataDir: r.DataDir,
	})
	// 调用链在装配处组合：认证把请求头变成 Principal，作用域把 Principal
	// 变成「这次调用能看哪个库」，最后才进工具。
	// 两段都是中间件，业务代码注册；框架本身不认识实体与存储。
	server.Use(
		// 认证 → 授权 → 作用域：三步都在中间件链里，顺序不能换。
		nekomcp.AuthMiddleware(headerResolver(r.Keys)),
		nekomcp.ScopeMiddleware(toolGroup),
		mcpserver.ScopeMiddleware(func(principal nekomcp.Principal) entity.Store {
			if !principal.HasEntity() || r.Router == nil {
				return nil // 未绑定：留给 resolveStore 回落到并集视图
			}
			return r.Router.View(principal.Entity)
		}),
	)
	// 权限判定还要用 router 判断「这个实体在谁的库里」。
	server.SetRouter(r.Router)
	return server
}

func loadRules(path string) ([]engine.Rule, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return engine.ParseRules(raw)
}

// resolveRoleID 把「名字」解析成实体 id。
//
// 脚本拿到的是 基础.名字（"梦梦"），而发送需要实体 id（"角色:梦梦"）。
// 重名时返回空——宁可不发，也不能把话送到错的人那里。
func resolveRoleID(store entity.Store, name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if store.Get(name) != nil {
		return name
	}
	found := ""
	for _, ent := range store.ListAll() {
		if candidate, _ := ent.GetOrNone("基础.名字").(string); strings.TrimSpace(candidate) == name {
			if found != "" && found != ent.ID {
				return "" // 重名，不猜
			}
			found = ent.ID
		}
	}
	return found
}

// warnLegacyScheduleData 给「身上还留着旧日程数据」的实体一条诊断。
//
// 日程内核已经合并进作息内核，旧字段仍在模板里（不删，避免碰到读取方），
// 但没人再读它。留着数据的角色会以为「我配了日程」，实际生效的是作息表。
func warnLegacyScheduleData(store entity.Store, diag diagnostics.StoreAPI) {
	if store == nil || diag == nil {
		return
	}
	for _, ent := range store.ListAll() {
		raw := ent.GetOrNone("日程.条目")
		items, ok := raw.([]any)
		if !ok || len(items) == 0 {
			continue
		}
		diag.Add(diagnostics.Record{
			Code:     "schedule.legacy.data",
			Severity: diagnostics.SEVERITY_WARNING,
			Source:   "rule-lint",
			Script:   ent.ID,
			Message:  "该实体还留着 " + strconv.Itoa(len(items)) + " 条旧日程数据（日程.条目），但日程内核已合并进作息内核，这些数据不再生效",
			Hint:     "确认要保留哪一套后，把条目搬进 作息.表（字段名一致：时段/应做），再清空 日程.条目",
		})
	}
}
