# 结构调整：库分层 + 统一数据库 + 虚拟文件系统

> **状态说明（2026-12-07）**：本文是**改造记录**，按时间顺序写下了当时的判断。
> DSH 侧已整体移除（`plugins/`、`cmd/dsh-mcp/`、`runtime/monitor/`、`runtime/control` 主包、`design/`），
> 文中提到这些目录的段落属于历史。现行结构以 [ARCHITECTURE.md](../ARCHITECTURE.md) 为准。

> 状态：**阶段 0 与 1 已实施**（2026-12-07）——多模块 workspace、`mcp` 框架层、
> 全量接口拆分、`vfs.FS` 接口均已落地，见 §10/§11/§12。阶段 2 起仍在规划中。
>
> 本文**取代** `workspace-split-plan.md`、`mcp-decoupling-plan.md`、
> `bound-entity-db-plan.md` 三份的结论；那三份保留为过程记录。

## 1. 目标

四件事，按优先级：

1. **分层**：`neko`、`mcp`、`ws` 作为**底层库**，各自只实现自身核心功能；
   主程序 `neko-mcp` 装配它们。
2. **传输框架化**：`mcp` 与 `ws` 像 `net/http` 那样，只提供
   **注册 + 身份认证 + 隔离**，不含任何业务。
3. **数据统一入库**：不再用 JSON 文件存业务数据，全部走数据库。
4. **虚拟文件系统**：业务层的文件操作经 VFS 走数据库，可审计、可按实体隔离。

## 2. 分层

```
┌───────────────────────────────────────────────────────────────┐
│  neko-mcp（主程序）                                             │
│  · 进程生命周期、监听端口/socket、信号、日志                      │
│  · 实现 Resolver（绑定身份→子库）与 Resource（二进制资源）        │
│  · 装配各库、注册两类工具、装配数据库与 VFS                        │
└────────────┬──────────────────┬──────────────────┬────────────┘
             │                  │                  │
    ┌────────▼───────┐  ┌───────▼───────┐  ┌───────▼─────────┐
    │  mcp（库）      │  │  ws（库）      │  │  neko（库）       │
    │ stdio/http     │  │ websocket     │  │ .neko 语言        │
    │ 不做业务        │  │ 不做业务       │  │ 实体/引擎/脚本     │
    └────────┬───────┘  └───────┬───────┘  └───────┬─────────┘
             │                  │                  │
             └──────────┬───────┘                  │
                        │                          │
              ┌─────────▼──────────┐               │
              │  tool（库）         │               │
              │  Tool / BoundTool  │               │
              │  Registry / Scope  │               │
              └─────────┬──────────┘               │
                        │                          │
                        └────────────┬─────────────┘
                                     │ 依赖方向单向 ↓
                        ┌────────────▼──────────────┐
                        │  store（库）                │
                        │  数据库 + VFS 实现          │
                        │  全局库 / 实体库 / 文件表    │
                        └───────────────────────────┘
```

`tool` 层是这次调整的关键新增：它持有 `Tool`/`BoundTool` 接口与 `Registry`，
**不依赖 `mcp` 或 `ws`**，所以两个传输能共用同一份工具定义。


五条硬规则：

1. **`neko` 不 import `mcp` / `ws` / `tool`**——领域层不知道传输层存在。
2. **`mcp` / `ws` 不 import `neko`**——框架不认识「实体」「脚本」这些概念。
3. **`tool` 不 import `mcp` / `ws`**——工具定义与传输无关。
4. **所有库都不 import 主程序**；主程序单向依赖它们。
5. **`neko` 不做任何 `os.*` 直接 I/O**，一切文件操作经注入的 `vfs.FS` 接口。

第 4 条是「数据统一入库」能否成立的分水岭。现状有 **23 个包**直接做文件 I/O
（`registry` 11 处、`flow` 9 处、`emote` 7 处、`repair` 6 处……），
不做接口化就无法真正脱离本地文件。

## 3. `mcp` 与 `ws`：注册式框架，两类工具

### 3.1 核心区分：带不带子数据库

`mcp` 框架只认两种工具，区别只有一条——**是否附带子数据库**：

| | **通用工具**（Generic） | **绑定工具**（Bound） |
|---|---|---|
| 注册方式 | `Register(Tool)` | `RegisterBound(BoundTool)` |
| 认证 | **不需要**，无 key 也能调 | **需要**，连接头带身份 |
| 子数据库 | 无（不注入 DB） | **有**，框架按绑定解析出该实体的库，注入 ctx |
| 参数里的 `entity` | 无（与实体无关） | **不需要**（来自连接绑定，不是参数） |
| 典型用途 | 版本、健康检查、脚本管理、指标、工具清单 | 角色状态读写、tick、观测、诊断、记忆、任务 |

这条区分同时解决了三个问题：

1. **认证只加在需要的地方**——`stats`、`neko_script_list` 这类不需要身份，
   强制认证只是给客户端添麻烦。
2. **越权从根上消失**——绑定工具的实体来自握手，不是调用参数，
   客户端无法「换个 entity 试试」。
3. **隔离自然落地**——有 DB 才有隔离问题；没有 DB 的工具不需要隔离策略。

### 3.2 形状：与 `net/http` 同构

```go
// net/http
mux := http.NewServeMux()
mux.HandleFunc("/x", handler)
(&http.Server{Handler: mux, Addr: ":8080"}).ListenAndServe()
```

```go
// mcp —— 同名同形状，不替你监听
srv := mcp.NewServer(mcp.Options{
    Auth:    auth,       // 只被绑定工具使用
    Resolve: resolve,    // Principal + 请求头 → 实体 + 子库
    Notify:  notify,     // 可选：绑定工具的推送出口（见 §3.5）
})

// 通用工具：无认证、无 DB
srv.Register(mcp.Tool{
    Name: "stats",
    Handler: func(ctx context.Context, in StatsIn) (StatsOut, error) { ... },
})

// 绑定工具：认证通过后，ctx 里有 scope，scope.DB() 就是该实体的库
srv.RegisterBound(mcp.BoundTool{
    Name: "entity_state_get",
    Handler: func(ctx context.Context, scope mcp.Scope, in GetIn) (GetOut, error) {
        return readState(scope.DB(), in.Path)   // 不需要 entity 参数
    },
})

srv.Serve(ctx, transport)   // stdio 或 streamable-http，由主程序决定
```

两种 handler 签名不同，**这是刻意的**：绑定工具多一个 `scope` 参数，
编译器强制它必须拿到 DB 才能工作，写不出「忘了用绑定库」的代码。

### 3.3 框架提供 / 不提供

| 提供 | 不提供 |
|---|---|
| 注册面（两类）、按 Group 开关 | 任何业务工具 |
| 认证（仅绑定工具） | 「实体」这个概念（由 `Resolve` 实现决定） |
| `Scope` 注入 ctx | 数据库 schema |
| 连接注册表（用于 WS 回调） | 监听（`Listen` 是主程序的事） |
| 统一错误包装、调用审计 | 隔离策略的具体规则 |

```go
// 框架定义，主程序实现
type Resolver interface {
    // Resolve 把请求头解析成「绑定身份 + 子库」。
    Resolve(ctx context.Context, header http.Header) (Scope, error)
}

type Scope interface {
    PrincipalID() string      // 审计用
    Entity() string           // 绑定实体（存在 Attrs 里的那一个）
    DB() store.DB             // 子数据库（实体库 ⊕ 全局库视图）
    FS() vfs.FS               // 该实体的文件视图
    Notify(topic string, v any) error   // 向该连接的 WS 通道推送（见 §3.5）
}
```

`mcp` 包**不 import 领域包**：`Scope` 里的 `store.DB` / `vfs.FS` 都是接口，
由主程序注入实现。这样它能原样复用到任何领域。

### 3.4 `ws` 与 `mcp` 共用同一套工具定义

两者只是传输不同，工具定义应当只有一份：

```go
// 同一份 Tool / BoundTool，注册到两个传输
type Registry struct{ ... }             // 存放两侧注册的工具
reg.Register(statsTool)
reg.RegisterBound(entityGetTool)

mcpSrv := mcp.NewServer(...); reg.BindMCP(mcpSrv)
gw     := ws.NewGateway(...); reg.BindWS(gw)
```

好处：业务工具写一次，MCP 与 WS 两个入口行为必然一致；
测试只需覆盖一份。

因此 `mcp` / `ws` 之上有一个更薄的 `tool` 包存放 `Tool` / `BoundTool` / `Registry`
与 `Scope` 接口定义——**它不依赖 `mcp` 或 `ws`**，只依赖 `store`/`vfs` 的接口。

```
tool（接口 + 注册表）
  ├── mcp（stdio/http 传输）
  └── ws （websocket 传输）
```

### 3.5 WS 回调：绑定连接的推送通道

「支持组成 ws 回调」落在 `Scope.Notify`：

```go
// 绑定工具可以在执行过程中向同一连接的 WS 推送
func (h *TickHandler) Handle(ctx context.Context, scope mcp.Scope, in TickIn) (TickOut, error) {
    result := engine.Tick(scope.DB())
    for _, tr := range result.Transitions {
        _ = scope.Notify("tick.transition", tr)   // 不阻断主流程
    }
    return tickOut(result), nil
}
```

框架侧需要**连接注册表**：

```go
type Hub interface {
    // Attach 把一个 WS 连接登记到某个 Scope；同一实体可以有多个连接。
    Attach(scope Scope, conn Conn)
    Detach(scope Scope, conn Conn)
    // Push 向该实体的所有连接广播；无连接时返回 nil（不是错误）。
    Push(principalID, topic string, payload any) int
}
```

三条约束：

1. **推送是尽力而为**：连接不在线不报错，调用方不因推送失败而失败。
2. **按实体隔离**：`Push` 只到同一 `Principal`/`Entity` 的连接，
   框架不提供「广播给所有角色」的接口（那属于业务自己组装）。
3. **顺序**：同一连接内按调用顺序投递；跨连接不保证。

现有 `runtime/monitor/ws` 已有连接管理 + 帧写入 + 订阅 topic 的骨架
（`client.go` / `hub.go`），`ws` 库可以直接沿用它的握手与写帧部分，
把「订阅固定 topic」改成「按 Scope 推送」。

### 3.6 工具分类结果（现有 34 个）

按「是否需要子库」重分，两类大致如下（迁移时逐个确认）：

**绑定工具（约 8 个）** —— 参数里不再需要 `entity`：

```
entity_state_get / entity_state_set / entity_delete / entity_snapshot
state_machine_tick / state_machine_resolve
observation_get / diagnostics_query
```

**通用工具（其余）** —— 不需要认证、不需要 DB：

```
stats / inventory / world_clock / event_log
neko_script_list / neko_script_read / neko_script_write / neko_script_apply
neko_script_validate / neko_script_remove
gate_status / gate_teach / gate_train / judge_run
nightly_run / candidates_list / candidate_resolve / candidate_apply
repair_rollback / flow_run / emote_find
```

有几个是**边界情形**，需要单独判断：

| 工具 | 问题 | 建议 |
|---|---|---|
| `entity_create` | 创建新实体 = 创建新子库，本身不属于任何实体 | 通用工具，但要求调用方带 `create` scope |
| `entity_query` | 跨实体查询，不属于任何单个实体 | 通用工具（读全局索引表） |
| `context_send` | 向某个实体的上下文发消息 | 绑定工具（发给自己） |
| `flow_run` | 结算会写多个实体 | 绑定工具（以自己为主体发起） |

## 4. 数据库：全局库 + 实体库

（沿用并收敛 `bound-entity-db-plan.md` 的结论）

| | 全局库 | 实体库 |
|---|---|---|
| 内容 | 世界、场景/房间、物品账本、共享模板 | 该角色的数据、记忆、任务、关系 |
| 数量 | 每进程一个 | 每实体一个 |
| 写者 | 引擎（时钟、在场同步） | 只有绑定该实体的连接 |
| 文件 | `data/world.db` | `data/entities/<实体>.db` |

`Router.View(entityID)` 返回「实体库 ⊕ 全局库」的合并视图，
**引擎仍然只看到一个 DB**，读写路由藏在 View 里。

选型：`modernc.org/sqlite`（纯 Go、无 cgo、单文件可交叉编译）。
表结构用「路径 → JSON 值」单表起步，不拆强类型列（脚本字段上千且随时变化）。

## 5. 虚拟文件系统

### 5.1 为什么需要

「脚本作为工具接入」意味着用户会通过工具写脚本、改模板、存附件。
如果这些还落在宿主的真实磁盘上：

- 无法按实体隔离（猫猫能读梦梦的文件）；
- 无法审计（谁在什么时候改了哪个文件）；
- 无法随实体库一起备份/迁移。

VFS 把这些变成数据库里的记录，同时对外表现为一个普通文件接口。

### 5.2 接口

```go
// vfs 包（被 mcp / ws / neko 共同引用，不依赖它们）
type FS interface {
    ReadFile(ctx context.Context, name string) ([]byte, error)
    WriteFile(ctx context.Context, name string, data []byte, opts WriteOptions) error
    Remove(ctx context.Context, name string) error
    Stat(ctx context.Context, name string) (FileInfo, error)
    List(ctx context.Context, dir string) ([]FileInfo, error)
    // Open 给需要流式读写的大文件（见 §5.4）
    Open(ctx context.Context, name string, flag int) (File, error)
}
```

路径语义与 `os` 对齐（`/` 分隔、`..` 拒绝、绝对路径相对于作用域根），
上层用起来像 `os`，但落地在数据库。

### 5.3 落库形态

```sql
-- 文件元信息：与实体库/全局库同库同表结构
CREATE TABLE file (
  path       TEXT PRIMARY KEY,   -- 作用域内路径，如 /scripts/task/taskRules.neko
  size       INTEGER NOT NULL,
  mode       INTEGER NOT NULL,
  sha256     TEXT NOT NULL,      -- 内容寻址
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  author     TEXT NOT NULL       -- Principal.ID，审计用
);
-- 小文件内容直接内联；大文件走 blob
CREATE TABLE file_blob (
  sha256 TEXT PRIMARY KEY,
  data   BLOB NOT NULL           -- 相同内容只存一份（去重）
);
-- 每次写入的审计流水（append-only）
CREATE TABLE file_revision (
  path      TEXT NOT NULL,
  sha256    TEXT NOT NULL,
  written_at TEXT NOT NULL,
  author    TEXT NOT NULL,
  op        TEXT NOT NULL        -- create / update / delete
);
```

三个设计点：

1. **内容寻址**：`sha256` 做主键去重。脚本反复保存同一内容不占额外空间，
   也天然支持「回滚到某个 revision」。
2. **审计表 append-only**：`file_revision` 只增不改，回答「谁在何时改了什么」。
3. **小文件内联、大文件走 blob**：低于阈值（如 64 KiB）直接存 `file_blob`，
   超过的走流式（§5.4）。

### 5.4 必须留在真实文件系统的东西（重要）

这一步不能一刀切。三类东西**不适合**进数据库：

| 类别 | 例子 | 规模 | 处理 |
|---|---|---|---|
| **二进制资源** | 表情库 `emote_index.json`、`vec_db.npz`、`img/*.png` | GB 级 | 保留真实 FS，DB 只存**引用**（路径 + sha256 + 元信息） |
| **进程资源** | Unix socket、监听端口、日志文件 | 系统级 | 留在主程序，库不接触 |
| **训练产物** | `models/gate-mlp-v1.json`、`training/*` | 中 | 可选入库；默认留 FS，DB 记元信息 |

理由：SQLite 存 GB 级 BLOB 会让单库膨胀到无法备份（拷一个 `.db` 就是几个 GB），
且 `npz` 需要随机访问，BLOB 不适合。

所以 VFS 的定位是「**业务文件**的虚拟化」，不是「所有字节的虚拟化」。
`emote` 这类资源走「DB 索引 + 真实文件」，由主程序注入一个 `AssetFS` 实现。

### 5.5 现有 I/O 的迁移清单

23 个包有直接 I/O，按性质分三类：

| 性质 | 包 | 目标 |
|---|---|---|
| **业务文件** | `registry`（脚本源 11 处）、`flow`（9）、`repair`（6）、`triage`（2） | 改走 `vfs.FS` |
| **状态持久化** | `entity`（4）、`journal`（2）、`sessionboard`（1）、`observation`（1）、`candidates`（1）、`referenceset`（1）、`annotations`（1） | 改成 DB 表，不再有文件 |
| **资源/产物** | `emote`（7）、`learn`（2）、`nightly`（1）、`memory`（1） | 留 FS + DB 元信息（`AssetFS`） |

`neko` 库内只剩第一类与第二类，**没有第三类**——资源类全部由主程序装配。

## 6. 目录结构

```
Neko/
├── go.work
├── neko/                    module github.com/RuiCat/Neko/neko
│   ├── lang/                .neko 扫描、AST、解析
│   ├── compile/             AST → 模板/规则/函数/事件
│   ├── entity/              实体与模板（只依赖 vfs，不做 os I/O）
│   ├── engine/              条件、效果、Tick、冲突
│   ├── function/            @函数 解释器
│   ├── events/              字段变化 → @事件
│   ├── registry/            脚本注册表（源文件走 vfs）
│   └── diagnostics/
├── tool/                    module github.com/RuiCat/Neko/tool
│   ├── tool.go              Tool / BoundTool 接口
│   ├── registry.go          Registry：注册两类工具、按 Group 开关
│   └── scope.go             Scope 接口（DB / FS / Notify）
├── mcp/                     module github.com/RuiCat/Neko/mcp
│   ├── server.go            注册面绑定 tool.Registry
│   ├── resolver.go          Resolver 接口（唯一与认证相关的抽象）
│   ├── hub.go               连接注册表（WS 回调用）
│   └── transport/           stdio、streamable-http
├── ws/                      module github.com/RuiCat/Neko/ws
│   ├── gateway.go           注册面绑定 tool.Registry
│   ├── hub.go               连接管理与推送
│   └── handler.go
├── store/                   module github.com/RuiCat/Neko/store
│   ├── sqlite/              全局库 / 实体库实现
│   ├── router.go            View(entity) = 实体库 ⊕ 全局库
│   └── vfs/                 DB-backed FS 实现
├── neko-mcp/                主程序（module 或 cmd）
│   ├── main.go              装配、监听、信号
│   ├── tools/               业务工具的注册实现
│   ├── auth/                Authenticator 实现
│   └── isolate/             Isolator 实现
├── scripts/                 .neko 脚本初始内容（首次启动导入 VFS）
├── plugins/                 DSH 插件（JS）
└── docs/
```

注意 `scripts/` 的定位变化：它从「运行时读取的源目录」变成
**「首次启动的导入源」**——导入后源文件进 VFS，运行时不再读磁盘。

## 7. 迁移阶段

| 阶段 | 内容 | 风险 | 验收 |
|---|---|---|---|
| **0** | `vfs.FS` 接口 + `osfs` 实现（直通真实 FS） | 低 | 全仓库测试绿；行为零变化 |
| **1** | `neko` 库内 23 处 I/O 改走 `vfs.FS` 注入 | 中 | 与阶段 0 同（只是换了实现） |
| **2** | `store/sqlite` + `Router.View`（全局库 ⊕ 实体库） | 中 | 同一套测试跑 JSON 与 SQLite 两种后端 |
| **3** | `store/vfs`（DB 文件表 + 内容寻址 + 审计） | 中 | 文件读写往返一致、审计流水可查 |
| **4** | 拆 `mcp` 库：从 `mcpserver` 抽出框架部分 | 中 | 原 34 个工具清单不变 |
| **5** | 拆 `ws` 库：复用 `monitor/ws` 的握手 | 中 | WS 与 MCP 调同一处理器结果一致 |
| **6** | `neko-mcp` 主程序装配，旧 `cmd/*` 逐步退役 | 高 | 端到端：连接 → 认证 → 绑定 → 工具 → DB |
| **7** | 资源类（emote 等）改为 `AssetFS` 引用 | 低 | 表情检索结果不变 |

顺序理由：**先做接口（0、1），再做实现（2、3），最后拆框架（4、5）**。
反过来做会让 SQLite 直接绑死在 `*entity.Store` 的 33 处调用上。

阶段 1 是唯一「改动面大但没有可见收益」的一步（23 个包、几百处调用），
但它决定了后面能不能真的做到「不用本地 JSON」。

## 8. 风险与取舍

| 风险 | 说明 | 缓解 |
|---|---|---|
| 阶段 1 工程量被低估 | 23 个包、`registry` 的 symlink/路径穿越校验都要在 VFS 上重做 | 先只替换「读」，写留到阶段 3；symlink 语义直接废弃（VFS 无符号链接） |
| 双库跨实体查询变难 | `QuerySelector` 现在全库扫 | 全局库保留只读索引表 `entity_id → type`，跨实体查询走它 |
| 工具迁移丢失行为 | 34 个工具散在 `mcpserver` 各文件 | 阶段 4 只搬位置不改逻辑，用现有 e2e 兜底 |
| 主程序变胖 | 所有业务的注册都在 `neko-mcp` | 按 `tools/` 子包拆（`tools/entity`、`tools/script`、`tools/memory`） |
| 用户直接拷 `entities.json` 的备份习惯 | 切库后失效 | 提供 `neko-mcp export/import` 做 JSON 往返 |
| 二进制资源入库导致库膨胀 | emote 是 GB 级 | 按 §5.4 保留真实 FS，DB 只存引用 |

**明确不做**：

- 不用 Go 的 `plugin` 动态加载（跨平台差）；「脚本作为工具」靠 `.neko` 解释执行而非编译插件。
- 不让 `mcp` 包内置监听（保持 `net/http` 那种「框架不替你 `ListenAndServe`」的分工）。
- 不把 GB 级二进制塞进 SQLite。

## 9. 待决策

1. **`neko-mcp` 是独立 module 还是 `cmd/` 下的二进制？**
   独立 module 更彻底（可以单独发版），`cmd/` 更省事（go.work 不用加第五项）。
2. **`scripts/` 首次导入后还读不读磁盘？**
   建议：读（`--scripts-dir` 存在就用它覆盖导入一次），之后只读 VFS。
   这样开发时改脚本不必每次都走工具。
3. **文件审计保留多久？** `file_revision` 是 append-only，无上限会一直长。
   建议按天/条数裁剪，与服务端 `logs/` 的 7 天策略一致。
4. **`ws` 是否与 `mcp` 共用一套 `Tool` 定义？**
   建议共用（同一份 `Schema` + `Handler`），差异只在「怎么把响应编回去」。
   这样业务工具写一次，两个传输都能用。
5. **旧的 `astrbox-mcp` / `dsh-mcp` / `neko-chat` 等 10 个二进制怎么处置？**
   建议保留 `dsh-mcp`（DSH 适配器）与 `neko-mcp`（通用），其余合并或降级为子命令。

## 10. 已实施状态（2026-12-07）

### 10.1 已完成的：多模块 workspace

根目录不再有 `go.mod`，改用 `go.work` 串联 8 个模块：

| 模块 | 文件数 | 行数 | 说明 |
|---|---|---|---|
| `config/` | 2 | 339 | 域词汇配置，所有模块的种子 |
| `neko/` | 201 | 31214 | 领域层：`lang` `compile` `entity` `engine` `function` |
| | | | `events` `observation` `diagnostics` `script` `flow` |
| `store/` | 27 | 3785 | 持久化：`hardstate` `journal` `sessionboard` |
| `persona/` | 26 | 3882 | 人格补偿与记忆：`gate` `memory` `learn` `blackboard` `compensation` |
| `pipeline/` | 23 | 2462 | 离线：`nightly` `triage` `repair` `regression` |
| | | | `replay` `metrics` `annotations` `referenceset` `candidates` |
| `runtime/` | 150 | 20926 | 装配与服务：`bootstrap` `mcpserver` `control` |
| | | | `monitor` `driver` `emote` `chat` `llm` |
| `cmd/` | 30 | 3778 | 10 个二进制入口 |
| `internal/` | 1 | 42 | 仅剩 `testutil`（测试辅助） |
| `mcp/` | 3 | 258 | **MCP 框架层**：能力组注册 + 结果约定（零业务依赖） |

**依赖方向已验证无环**（按 `go list` 实测的组间 import 边）：

```
cmd → config, neko, store, persona, pipeline, runtime
runtime → config, neko, store, persona, pipeline
pipeline → neko, store, persona
persona → store
store → config, neko
neko → config
config → （无）
```

### 10.2 两个实施中发现的问题

**1. `~/.config/go/env` 里的 `GOFLAGS=-mod=mod` 会阻断 workspace。**
该机器上这个设置是历史遗留（非本仓库引入），workspace 模式下 `go build` 会报
`-mod may only be set to readonly or vendor when in workspace mode`。
已把该行清空。换机器时若遇到同样报错，先查 `go env GOFLAGS`。

**2. 根目录没有 `go.mod` 后，`go build ./...` 不再可用。**
Go 的语义是「`./...` 必须在某个模块内」。所以 Makefile 改成按模块循环：

```make
MODULES := config neko store persona pipeline runtime cmd internal
test:
	@for m in $(MODULES); do $(GO) test ./$$m/... -count=1 || exit 1; done
```

新增 `make workspace`（=`go work sync`）用于同步各模块依赖版本。

### 10.3 模块间版本策略

当前各模块之间用 `replace => ../xxx` 互相指向，**只在 workspace 内有效**。
这意味着：

- 本地开发完全正常（`go.work` 让所有模块同时生效）；
- 但**无法 `go get` 单个模块**——要让外部复用 `neko` 模块，必须先打 tag
  （`neko/v0.1.0`）并去掉 `replace`。

这是模块化的持续成本。如果 `neko` 始终只服务本仓库，可以永久保持 `replace` 形态；
如果要发布，需要引入 `git tag neko/vX.Y.Z` 的发版流程。

### 10.4 尚未实施的

规划 §7 的阶段 0–7（VFS 接口、SQLite、`tool` 层、`mcp`/`ws` 库、主程序装配）
**都还没开始**。当前只是「把包按模块分好了」，以下仍是原样：

- 数据仍在 `entities.json` / `templates/*.json`；
- `runtime/mcpserver` 仍是框架与业务混在一起；
- 没有 `tool` 包、没有 `mcp`/`ws` 独立库；
- 23 个包仍在直接做文件 I/O。

换句话说：**这次完成的是「目录与模块边界」，不是「架构分层」**。
下一步应当从 §7 的阶段 0（`vfs.FS` 接口）开始。

## 11. 已实施：`mcp` 框架层（2026-12-07 续）

### 11.1 拆出了什么

`runtime/mcpserver` 原本混着三件事：Server 结构、工具注册、结果约定。
第三件已抽成独立的 `mcp` 模块：

```
mcp/
├── doc.go       包的定位（对照 net/http 的形状）
├── result.go    Text / JSON / Fail —— 81 个调用点共用
└── registry.go  Group / Registry / Bind —— 能力组注册与开关
```

**它零业务依赖**，实测 import 只有：

```
encoding/json   fmt   sort   github.com/modelcontextprotocol/go-sdk/mcp
```

这条是硬规则：框架不认识「实体」「脚本」「记忆」，工具以
`RegisterFunc`（`func(*sdk.Server)`）的形式交给它，框架只负责
「装哪些组」。

### 11.2 能力组已可开关

`runtime/mcpserver` 的 `MCPServer()` 现在走注册表：

```go
func (s *Server) Registry() *nekomcp.Registry {
    reg := nekomcp.NewRegistry()
    reg.AddGroup(nekomcp.GroupEngine,   "entity",        s.addEntityTools)
    reg.AddGroup(nekomcp.GroupEngine,   "state_machine", s.addStateMachineTools)
    reg.AddGroup(nekomcp.GroupScript,   "script",        s.addScriptTools)
    reg.AddGroup(nekomcp.GroupPersona,  "training",      s.addTrainingTools)
    reg.AddGroup(nekomcp.GroupPipeline, "flow",          s.addFlowTool)
    reg.AddGroup(nekomcp.GroupHost,     "emote",         s.addEmoteTools)
    ...
}
```

**工具函数体一行没改**——每个 `addXxxTools` 只是被贴上了组标签。
这是有意的：能力组是「装哪些」，不该牵动「装什么」。

实测开关生效：

| 装配 | 工具数 |
|---|---|
| 全部（默认） | 31 |
| 只 `engine` | 14 |
| `engine`+`script` | 20 |
| `engine`+`pipeline` | 21 |

`cmd/astrbox-mcp` 的 e2e 断言（`want 31`）仍然通过，说明默认行为未变。

### 11.3 未知组会报错而不是静默

```go
if _, err := reg.Bind(nil, Group("不存在的组")); err == nil {
    // 不会被通过
}
```

组名写错必须炸出来。静默少装一组的表现是「服务起来了但少了十个工具」，
比直接报错难查得多。

### 11.4 顺带发现的一个坑

SDK 用**工具名**做主键。我第一版测试里两组都从 `t0` 开始命名，
结果 5 个工具只剩 3 个——同名被静默合并。这说明能力组之间不能有重名工具，
将来做「按组覆盖」时要注意。

### 11.5 还没做的

- `mcpserver` 的 `Server` 结构仍持有 25 个字段、直接访问私有状态；
  真正的「工具包各自独立」需要先把它拆成一个导出的 `Deps` 或 `Scope` 接口。
- `ws` 库、Principal/Resolver、VFS、数据库都还没开始。

## 12. 已实施：阶段 0 `vfs.FS`（2026-12-07 续）

### 12.1 新增 vfs 模块

```
vfs/
├── doc.go       接口定位与不做什么
├── fs.go        FS 接口 + Info / WriteOptions / ErrInvalidPath
└── osfs/
    └── osfs.go  直通实现：把每个调用转给宿主文件系统
```

`go.work` 现在 10 项。

接口只覆盖引擎真正用到的四个动作——**整文件读、整文件写、列目录、Stat**。
流式（`Open`）故意不做：GB 级的表情库留在真实文件系统，走单独的资产接口
（§5.4 已说明）。

三条语义保证，写进 doc 也写进测试：

1. 路径 `'/'` 分隔，前导 `/` 等价于相对作用域根；
2. `..` 一律拒绝（`ErrInvalidPath`），虚拟树只有一个根；
3. 缺失路径包 `fs.ErrNotExist`，调用方继续用 `errors.Is`。

删除是**幂等**的（缺文件不报错），省得调用方先探再删。

### 12.2 实测抓到一个真漏洞

第一版按常规写法先 `filepath.Clean` 再检查片段：

```go
cleaned := filepath.Clean("/" + name)     // "../outside" → "/outside"
for _, seg := range strings.Split(cleaned, "/") {
    if seg == ".." { return ErrInvalidPath }
}
```

`Clean` **把越权请求洗成了合法路径**，检测形同虚设。测试 `TestDotDotIsRejected`
当场暴露：

```
"../outside" 应被拒绝为非法路径，得到 open /tmp/xxx/001/outside: no such file or directory
```

修法是**先按原始片段拒绝，再归一化**。这条如果留到数据库后端才修，会变成
「按实体隔离失效」——正是这次 VFS 要解决的问题本身。

### 12.3 契约测试即规范

`osfs_test.go` 的 8 个用例是 `vfs.FS` 的行为规范：数据库后端实现同一接口时
应当能跑同一组（只换 `New` 工厂）。

| 用例 | 固定了什么 |
|---|---|
| `TestWriteReadRoundTrip` | 基本往返 |
| `TestAbsoluteAndRelativeAreTheSame` | `/x`、`x`、`./x` 等价 |
| `TestDotDotIsRejected` | 三种越权写法都拒绝 |
| `TestMissingFileWrapsNotExist` | 读/Stat/List 都包 `fs.ErrNotExist` |
| `TestRemoveIsIdempotent` | 删不存在的文件不报错 |
| `TestListIsSortedAndDirectOnly` | 按名排序、只列一级 |
| `TestMkdirAllAndStat` | 建目录 + Stat 的 Mode/Name |
| `TestWriteReplacesContent` | 重写完全替换（不追加） |

### 12.4 阶段 0 验收

| 项 | 结果 |
|---|---|
| 10 个模块编译 | 全通过 |
| `vfs/osfs` 测试 | 8 个用例全过 |
| 原有测试（entity/engine/store/runtime） | 全绿，行为零变化 |
| `make build` | 10 个二进制 |

### 12.5 下一步：阶段 1

把 `neko` 库的 48 处 `os.*` 调用改走注入的 `vfs.FS`。分布：

| 包 | 处数 | 性质 |
|---|---|---|
| `neko/entity` | 14 | 模板/实体 JSON 落盘 |
| `neko/script` | 17 | 脚本源文件读写 + symlink 检查 |
| `neko/engine` | 7 | 决策日志、状态日志 |
| `neko/observation` | 1 | 快照 |

其中 `neko/script` 的 17 处含 symlink 检测与相对路径校验，在虚拟树上没有意义
——按 §12.1 的语义，symlink 直接废弃，那部分代码随之删除。

## 13. 已实施：阶段 2 SQLite 后端（按域拆子表）

### 13.1 表结构

```
entity        实体元信息（id / type / types）
entity_key    实体键值对
template      模板（data + parents 两个 JSON 列）
field_<域>    按顶层域拆的字段子表
meta          版本号等
```

**字段按域拆子表**，这是这一步的核心决定。脚本层的字段天然按顶层命名空间分组
（代谢、睡眠、器官、记忆、任务…），一个角色就有上千行。单表的问题不是性能，
而是语义：「查代谢」和「删记忆」都得在同一张大表上按前缀筛，扩展数据也没法
长成自己的形状。拆开后每个域一张表：

- 单域查询走本表主键，不用扫全表；
- 清理一个域就是 `DELETE FROM field_代谢`；
- 将来记忆/任务要加自己的列，直接在 `field_记忆` 上加，不动通用结构。

表名从域名派生，所以必须安全化——域名来自脚本，绝不能让它拼进 DDL 原样执行。
非 `[字母/数字/_]` 的字符转成 `_x<hex>_`，避免 `甲-乙` 与 `甲_乙` 撞表。无点的
顶层标量进 `field_misc`。

实测（真实 `scripts/` 语料 + 一个 `角色基础` 实体，跑两个 tick）：

```
43 张域子表，合计 1067 行，数据库文件 4.0 KB

field_器官性状   380 行
field_器官       104 行
field_器官基础   100 行
field_容器        56 行
field_部件        44 行
field_判定阈值    36 行
field_基础        29 行
field_代谢        24 行
...
```

### 13.2 与 vfs 的关系：数据库 + 侧车目录

`FileSystem()` 不返回空树，而是 `<db>.files/` 这个伴随目录。理由：

数据库里装**实体数据与模板**（可事务、可迁移、可按实体分库）；
`scipts.json`（派生索引）、`logs/`、`archives/` 这类**派生物**留在盘上
——它们可以随时删、删了能重建，塞进库里只会让数据与索引混在一起。

### 13.3 一个死锁坑

`SetMaxOpenConns(1)` + 事务内用 `db.sql.Query` = 自锁。事务占着唯一连接，
事务内的另一次查询会等这个连接释放，永远等不到。

`saveLocked` 里要枚举域子表来清空，第一版直接调 `fieldTables()`（走 `db.sql`），
测试 600 秒超时。修法是拆出 `fieldTablesTx(tx)`，事务内一律走 tx。

这个坑在单连接 SQLite 上很典型：**任何在事务内发起的第二条连接都会死锁**。

### 13.4 内存为权威副本

`Store` 在内存里保留全部 `*entity.Entity`，读写先过内存，`Save()` 整事务覆盖。
原因：引擎的 tick 是热路径，每次字段读写都打数据库会把一个 tick 变成上千次查询。
代价是 `Save()` 全量重写（DELETE + INSERT），对单实体几百行来说远低于一次 tick。

创建/删除会立刻 `Save()`：数据库后端没有「稍后落盘」的余地，进程退出就是丢数据。

### 13.5 测试

6 个用例，只依赖 `entity.Store` 接口，所以同一组将来能跑任何后端：

| 用例 | 固定了什么 |
|---|---|
| `TestFieldsGoToDomainSubTables` | 字段落在各自的域表，且 misc 表按需创建 |
| `TestRoundTripThroughSubTables` | 关库重开后嵌套字段与「列表里的映射」都能还原 |
| `TestDeleteRemovesRows` | 删除实体后子表无残留 |
| `TestTemplateRoundTrip` | 模板与父链持久化 |
| `TestSafeDomainEscapesSpecials` | 域名转义（含注入尝试） |
| `TestRealScriptsProduceDomainTables` | 真实脚本语料下产出 ≥10 张域表 |

### 13.6 表结构跟着脚本走，不跟写入走

第一版是「第一次写实体时惰性建表」。问题不在于慢，而在于**语义**：
「库里有哪些域表」取决于有没有人刚好写过那个字段——那是运行时偶然，
不是脚本声明的事实。脚本改了、实体还没跑，schema 就落后于代码。

现在建表挂在 `AddTemplate` 上（脚本 apply 的入口）：

```
@定义 代谢内核 { "代谢": {...} }
        ↓ AddTemplate
摊平叶子路径 → 取顶层段 → 得到域集合
        ↓
field_domain 目录登记 + CREATE TABLE IF NOT EXISTS
```

**代码里没有任何业务域名。** 唯一的结构性常量是保留表名
`field_root`（给没有点号的顶层标量用）。剩下的全部由数据推导：

- 域名 = 叶子路径的第一段（`entity.TemplateLeafPaths` 摊平后取）
- 表名 = `field_` + 自域名转义（非 `[字母/数字/_]` → `_x<hex>_`）
- 域 → 表名 持久化在 `field_domain`，因为转义有损、不能反推

`TestTablesFollowScriptsNotWrites` 用**脚本里不存在的域名**（甲域/乙域/丙域）
验证这一点：只 apply 模板、一个实体都不建，表就该出现；再加一个模板，
新域的表跟着出现。如果代码里还留着任何写死的域名映射，这个用例会立刻失败。

写入路径仍保留「未知域就地登记」的兜底：某个字段没被任何模板声明却写进来了
（内容层直接塞数据），也要能落库，而不是报错丢数据。

## 14. 已实施：全局库 ⊕ 实体库 + 后端可切换

### 14.1 两个库，一个视图

`store/router` 实现规划里的 §6.2 三条规则：

```
View(entity) = 实体库 ⊕ 全局库
```

| 规则 | 实现 |
|---|---|
| 读 | 实体库优先，读不到回落全局库 |
| 写 | 只动自己的库；全局库里的场景/世界由引擎写（在场同步） |
| 跨实体 | 另一个角色自己的实体不可见（`ErrCrossEntityRead`）；全局库的东西照常可见 |

引擎与脚本仍然只看到一个 `entity.Store`——路由全在 `view` 里面。这是让
「两个库」不污染业务代码的关键：`engine.Tick` 完全不知道自己在跨两个库读写。

8 个用例固定了这些规则，其中一个专门验证「改场景的在场写的是全局库本身，
不会在世界库凭空造角色」。

### 14.2 后端可切换

`bootstrap.Options.StoreKind`：`""`/`json` 用历史 JSON 实现，`sqlite` 用数据库。
切换发生在 `openStore` 一处，因为两种后端实现同一个接口。

CLI：`astrbox-mcp --store=sqlite`。

未知后端名报错而不是悄悄退回 JSON——静默降级会让人以为在用数据库、
实际上数据还在文件里。

### 14.3 二进制实测

```
./bin/astrbox-mcp --store=sqlite --data-dir /tmp/sqlrun --scripts-dir scripts
```

```
注册表为空，已从 scripts/ 引导 125 个脚本 (failed=0)
实体 0, 模板 78, 规则 207, 脚本 125
兜底房子 "房子"（房间 4 间，默认 "客厅"）

/tmp/sqlrun/world.db        954 KB
/tmp/sqlrun/world.files/    侧车目录
```

库内：

```
表 64 张（58 张域子表 + entity/entity_key/template/meta/field_domain 等）
实体数 5（兜底房子的房子 + 4 间房）
域目录：('', field_root) ('九型', field_九型) ('事件', field_事件) ...
```

125 个真实脚本一条不落地进了数据库。域子表全部来自脚本推导，代码里零业务域名。

### 14.4 已接入：每实体一库

原计划要把 `engine.New(store)` 改成 `engine.New(resolver)`。实施时发现**不需要**：

`Entity.Set` 是直接在对象上改，对象属于哪个库，`Save` 就写回哪个库。
所以只要让 `Router` 自己实现 `entity.Store`（语义是「所有库的并集」），
引擎和脚本一行都不用动：

```
engine.New(router)   // 引擎看到的仍是「一个 Store」
router.ListAll()     → 所有库的并集
router.Get("猫猫")    → 找到拥有它的那个库
router.Save()        → 各库分别落盘
```

这是整个改造里最省钱的一处：**隔离靠数据归属，不靠引擎感知**。

装配策略（`runtime/bootstrap/router.go`，数据驱动）：

| 判据 | 落库 |
|---|---|
| 在 `config.GlobalEntities` 里，或类型是 `场景`/`世界` | 全局库 |
| 组合了 `config.RoleKernelTemplate`（默认 `角色基础`） | 各自的库 |
| 其余 | 全局库 |

「是不是角色」用**角色模板**判断，不认 id 前缀——加一个新的共享容器类型
（比如「房子」）不需要改代码。这条一开始写错过：按「不在全局列表里就是角色」
分，结果把兜底房子也拆出去了。

按需开库靠 `Router.SetOpenStore`：策略指定了一个还没有库的实体时，就地建库
并挂上。没有这个闭环，新建的角色会掉回全局库。

实测（`--store=sqlite` + 真实 scripts/ + 两个角色）：

```
world.db                        932 KB   房子/客厅/卧室/厨房/浴室
entities/角色_x003a_猫猫.db      1032 KB  角色:猫猫
entities/角色_x003a_梦梦.db      1032 KB  角色:梦梦

并集视图：7 个实体，全部可见
```

### 14.5 已实施：数据读取按 Header 约束

上一版把「每实体一库」接上了，但数据读取仍走并集视图——这偏离了规划里
「连接绑定实体」（`bound-entity-db-plan.md` §5）的设计。现在补上：

```
HTTP 头  X-Neko-Key / X-Neko-Entity
   ↓ mcp.AuthMiddleware（SDK 的 AddReceivingMiddleware）
ctx 里的 mcp.Principal{Peer, Entity, Scopes}
   ↓ mcpserver.resolveStore(ctx)
Router.View(Principal.Entity)   ← 只看到自己 + 全局库
```

三层各自的边界：

| 层 | 知道什么 | 不知道什么 |
|---|---|---|
| `mcp`（框架） | 头名、Principal 的字符串字段 | 「实体」是什么、库在哪 |
| `mcpserver` | Principal → View 的映射 | 库是 SQLite 还是 JSON |
| `router` | 两个库怎么合并、怎么隔离 | 请求从哪来 |

**工具侧改动**：`entity_state_get/set/query/delete` 等读数据的 handler 改走
`resolveStore(ctx)`，并加 `checkEntityAccess`——`entity` 参数不再自由，
跨角色访问直接拒绝。

两个刻意保留并集的地方（都写了注释）：

- `snapshotStates`：一次 tick 可能触及多个角色，快照要覆盖全部；
- `flow_run`：结算在主体/对象/素材之间进行，不属于单一连接。

### 14.6 「越权」与「不存在」必须分开

`checkEntityAccess` 最初把两者混在一起，测试立刻抓到：查一个拼错的实体名
返回「跨实体读取被拒绝」，把人误导成权限问题。现在按归属判断：

| 情况 | 结果 |
|---|---|
| 在全局库里（场景/世界/物品） | 允许 |
| 在自己的库里 | 允许 |
| 在别的实体的库里 | `ErrCrossEntityRead` |
| 哪个库都没有 | 允许（交给业务报 not-exist） |

### 14.7 还没做的

- `ws` 库仍未实现：WebSocket 连接要走同一条 Principal 链路。
- `Principal.Scopes` 已定义但未在工具上强制：`Allows(group)` 还没有调用方。
- 认证默认是「信任头」：`http_token` 非空时校验 key，否则不校验。
  真正对外部署需要接入更完整的凭据管理。

### 14.8 调用链改为中间件链式注册

上一版把「Principal → 视图」写死在 `mcpserver.resolveStore` 里，每个工具自己调。
这带来两个问题：工具容易漏（实测只有 4 个工具走对），且 `mcpserver` 内置了
resolver/router 的装配知识，分层上不该由它决定。

现在改成**业务代码在装配时链式注册中间件**：

```go
// runtime/bootstrap（业务装配）
server.Use(
    nekomcp.AuthMiddleware(headerResolver()),          // 头 → Principal
    mcpserver.ScopeMiddleware(func(p nekomcp.Principal) entity.Store {
        return r.Router.View(p.Entity)                  // Principal → 库
    }),
)
```

工具侧只读 ctx：

```go
store := s.resolveStore(ctx)   // 优先取中间件注入的 scope，缺省回落
```

三层职责因此彻底分开：

| 层 | 做什么 | 代价 |
|---|---|---|
| `mcp` 框架 | 提供 `Use()` 累积中间件、`WithScope`/`ScopeFrom` 通用槽位 | 不认识实体与存储 |
| `mcpserver` | 提供 `ScopeMiddleware` 与 `resolveStore` 读取优先级 | 不认识具体装配策略 |
| `bootstrap` | 决定「哪个 Principal 看哪个库」 | 不碰 HTTP 与 MCP 细节 |

框架层的 scope 槽位是 `any`：`WithScope(ctx, 任意值)`，框架不解释它。
这样 `mcp` 保持零业务依赖，而业务代码想往 ctx 里挂什么都可以。

中间件顺序有测试固定：先注册的先执行，第二段能看到第一段塞进 ctx 的值。

### 14.9 全部读工具统一受绑定约束

中间件链解决了「装配在哪」，但工具里还有一批直接读 `s.store`。现在逐个分清：

| 位置 | 归类 | 处理 |
|---|---|---|
| `entity_create` | 连接级 | 按 `resolveStore(ctx)` 创建，落进自己的库 |
| `entityIDs`（报错候选列表） | 连接级 | 拆成两个：`entityIDs(ctx)` 按视图、`allEntityIDs()` 全量 |
| `inventory` / `stats` | 连接级 | 按视图统计 |
| `runTick` | 框架级 | 保留并集：一次 tick 要动所有实体 |
| `syncTickMinutes` | 框架级 | 保留并集：时间轴同步要覆盖全部实体 |
| `tickJournal` | 框架级 | 保留并集：回合记录覆盖 tick 触及的全部实体 |
| `worldClock` | 框架级 | 保留并集：世界是全局实体，与连接无关 |
| `publish.escalationText` | 框架级 | 保留并集：升级推送是服务端主动行为，没有当前连接 |
| `flow_run` | 框架级 | 保留并集：结算跨主体/对象/素材 |

关键是**分类而不是一刀切**：假若把 tick 也改成按连接视图，一个连接触发 tick
就只能动自己，世界时钟与在场同步会全部失效。

`entityIDs` 那处值得单说：它只用于「实体不存在，可用: [...]」这样的报错。
按视图算之后，绑定连接的报错里不会出现别的角色名字——这是信息层面的泄漏，
比读数据更难察觉。

新增 `TestEveryReadToolHonoursBinding` 固定三点：绑定视图含自己与场景、
不含别的角色；`entityIDs(ctx)` 不泄漏；`allEntityIDs()` 仍看全量。

## 15. 已实施：Principal.Scopes 强制

### 15.1 认证 ≠ 授权

`Principal.Scopes` 定义了但没人消费——一把只读 key 也能调 `entity_delete`。
现在补上：

```
AuthMiddleware     你是谁     → Principal{Peer, Entity, Scopes}
ScopeMiddleware    你能用什么 → 按工具的组比对 Scopes
ScopeMiddleware    你能看什么 → 按 Entity 取 View（已在 §14.5）
```

三步都在中间件链里，顺序不能换（认证要先给出 Principal）。

### 15.2 中间件的三条规则

```go
mcp.ScopeMiddleware(func(toolName string) mcp.Group { ... })
```

| 情况 | 行为 |
|---|---|
| 没有 Principal | 放行（stdio 单机，或没装认证） |
| `Scopes` 为空 | 放行（不限组） |
| 工具的组不在 `Scopes` | 拒绝，返回明确原因 |

只拦 `tools/call`；`tools/list` 仍放行——客户端能看到工具清单但不一定能调。
这比「藏起来」友好：调用方拿到「X 组不在允许范围」而不是「找不到工具」。

### 15.3 「工具名 → 组」是业务知识

框架只提供 `GroupOf` 回调，映射写在装配层（`runtime/bootstrap/scopes.go`）：

```go
{"entity_", GroupEngine}, {"neko_script_", GroupScript},
{"gate_", GroupPersona},  {"nightly_run", GroupPipeline},
{"context_", GroupHost},  ...
```

用前缀而不是逐条列举：工具名前缀本来就是这套工具的分组标记。
新增工具沿用前缀就自动归类。

**这里有个静默风险**：新工具如果前缀不在规则里，`toolGroup` 返回空串 →
中间件放行 → 一把受限 key 也能调它。所以加了两条测试：

- `TestEveryToolMapsToAGroup`：列出真实注册的全部工具，逐个断言有组
- `TestGroupedToolsCoverAllGroups`：每个能力组都至少有一个工具（防止规则把
  整组漏掉）

### 15.4 测试

| 用例 | 固定了什么 |
|---|---|
| `TestScopeMiddlewareRejectsForeignGroup` | 只允许 engine 组时，`nightly_run` 被拒、`entity_state_get` 放行 |
| `TestScopeMiddlewareEmptyScopesAllowsAll` | 空 Scopes 不限制 |
| `TestEveryToolMapsToAGroup` | 31 个真实工具都有组 |
| `TestGroupedToolsCoverAllGroups` | 五个能力组都有覆盖 |

## 16. 已实施：内容层与示例数据

### 16.1 `neko-data` 之前根本不支持 sqlite

`--store=sqlite` 能起服务，但 `neko-data` 没有这个参数——**没法往数据库里导数据**。
加了 `-store` 并接到 `bootstrap.Options`。

### 16.2 重启后角色全消失（真实缺陷）

第一次端到端跑就撞上：导入角色、重启、`Get("角色:咪咪")` 返回 nil。
数据明明在 `entities/角色_x003a_咪咪.db` 里。

`buildRouter` 只做单向：把全局库里的角色**搬出去**，从不扫描
`entities/*.db` 把已有库**挂回来**。所以进程一重启，所有角色「消失」——
文件在，但 router 不知道它们存在。

修法是 `attachExistingStores`：扫描目录、打开每个库、按库内的实体 id 挂上。
文件名是转义过的（`角色:咪咪` → `角色_x003a_咪咪`），无法逆推，所以
**以库内的实体 id 为准**。

`TestExistingEntityStoresAreReattached` 固定这条：建角色 → 关闭 → 重开 → 角色还在。

### 16.3 示例内容层

```
examples/content/
├── README.md                     三条内容层约定
├── world/world.neko              世界单例
├── scenes/home.neko              房子 + 四间房
└── characters/mimi.neko          一只猫娘 + 日程
```

```bash
./bin/neko-data --store=sqlite --data-dir /tmp/neko --scripts-dir scripts \
  apply --content examples/content
```

导入后实测（每 tick 60 分钟）：

```
场景=客厅 坐标=沙发 种族=猫娘
日程条目=5 个
tick1 饱食=82 饥饿=18 时段=清晨 日程=洗漱 | 请求=空闲
tick2 饱食=60 饥饿=40 时段=上午 日程=吃饭 | 请求=空闲
tick3 饱食=45 饥饿=55 时段=上午 日程=吃饭 | 请求=待响应/吃饭   ← 兜底接管
tick6 饱食=18 饥饿=82 时段=下午 日程=学习 | 请求=待响应/饿
```

状态派生、日程命中、兜底请求三条链在导入的数据上全部成立。

### 16.4 内容层的三条约定

写进 `examples/content/README.md`：

1. **不写派生字段。** 体力/疲劳/饥饿由脚本在 tick 里算，手写会和结算打架。
2. **场景引用写实体 id。** `位置.场景 = "客厅"` 指 id 为 `客厅` 的场景实体。
3. **组合链决定能跑哪些规则。** `[角色基础, 角色定义:猫娘]` = 全部内核 + 猫娘修饰。

### 16.5 已知冲突：兜底房子与内容层重名

bootstrap 先建兜底房子（`房子` + 客厅/卧室/厨房/浴室），所以内容层里同名的
`@实例` 会被 apply 跳过（`skip 房子 (已存在)`）。

这不是 bug 但值得知道：
- 兜底房子是**保命机制**（保证任何角色都有可解析的场景）；
- 内容层想自定义房间，要么换 id（`公寓` / `主卧`），要么关掉 `fallback_house` 配置。

`examples/content` 保持与兜底房子同名，是为了演示「两者可以共存」——
apply 只补建缺的，不覆盖已有状态。

## 17. 已实施：`neko-mcp` 统一主程序

### 17.1 归属与现状

原来 10 个独立二进制，按功能分三类。现在有一个主程序 `neko-mcp`，
子命令按这三类组织：

| 类别 | 子命令 | 状态 |
|---|---|---|
| 服务 | `serve` | ✅ 已并入 |
| 数据 | `data`（apply/audit/validate/create/delete） | ✅ 已并入 |
| 工具 | `chat` `context` `emote` `metrics` `nightly` `replay` `train` | ⏳ 未并入 |

`neko-mcp` 的 `usage` 会把未并入的项连同对应旧二进制一起列出来——比「静默不支持」
好，用户知道去哪找。

### 17.2 逻辑搬到 `runtime/cli`

关键决定：**命令体搬进库里，入口只做参数解析**。

```
runtime/cli/
├── serve.go       Serve() + RunServe() + Token 中间件 + 回环判定
└── data/          apply / audit / validate / create / delete
```

这样旧二进制可以退化成薄包装：

```go
func main() {
    if err := cli.RunServe(os.Args[1:]); err != nil { ... }
}
```

**为什么不是让 neko-mcp 去 exec 旧二进制**：那会引入子进程、信号转发、
退出码翻译，还要在 PATH 里找自己。共享一个函数简单得多。

### 17.3 旧二进制全部保留

`astrbox-mcp`、`neko-data` 现在是薄包装，行为与之前完全一致。
保留的理由：

- DSH 插件的默认路径写死了 `~/.dsh-neko/Neko/bin/dsh-mcp`；
- 安装脚本、systemd 单元、用户自己的 cron 都指向这些名字；
- 换名字的收益（少几个文件）远小于破坏部署的成本。

实测两者等价：同一份内容分别用 `neko-mcp data` 与 `neko-data` 导入，
产出同样的库结构（`world.db` + `entities/角色_x003a_咪咪.db`）。

### 17.4 顺带删掉的重复

`cmd/astrbox-mcp/httpAuth.go` 的 token 中间件与回环判定搬进 `runtime/cli`，
`cmd/neko-data` 的五个文件搬进 `runtime/cli/data`（测试跟着走）。
`ctrl/neko-data` 现在只剩 main.go。

### 17.5 未并入的七个命令

它们各自独立（不共享 bootstrap 装配），迁移价值低：
`emote` 是资源工具、`metrics`/`replay`/`nightly` 是离线脚本、
`train` 是训练、`chat`/`context` 是调试入口。

要并入的话路径已铺好：搬到 `runtime/cli/<name>`、加一行 `commands` 注册。

## 18. 已实施：9 个子命令 + principals 配置 + 运行态项目

### 18.1 `neko-mcp` 收齐 9 个子命令

```
serve   data   chat   context   emote   metrics   nightly   replay   train
```

七个工具类命令搬到 `runtime/cli/<name>`，旧二进制全部退化成三行包装。
`exitCode()` 适配器把「返回退出码」的老入口转成 error，不用改每个命令的
错误打印逻辑。

`cmd/` 目录现在全部是薄包装（最大 19 行），逻辑都在库里。

### 18.2 principals：认证之后按 key 授权

`config.json` 新增一张表：

```json
"principals": [
  {"key": "panel",  "name": "面板", "entity": "角色:猫猫", "scopes": ["engine"]},
  {"key": "dsh",    "name": "DSH",  "entity": "角色:猫猫"},
  {"key": "ops",    "name": "运维", "scopes": ["pipeline"]}
]
```

| 字段 | 含义 |
|---|---|
| `key` | 调用方在 `X-Neko-Key` 里带的凭据 |
| `name` | 填进 `Principal.Peer`（**不存明钥**） |
| `entity` | 默认绑定的实体（连接头优先） |
| `scopes` | 允许的工具组，空 = 全部 |

**「配了表但 key 不在表里 → 拒绝」**。反过来写（不在表里就放行）会让
漏配一把 key 变成万能钥匙，这是最容易犯的错。

没配 principals 时退回单 token 模式，历史行为不变。

### 18.3 顺带修：对外监听只认 http_token

```go
// 之前：只用 principals 的部署会被误拦
if !isLoopbackAddr(addr) && cfg.HttpToken == "" { 拒绝 }
// 现在
if !isLoopbackAddr(addr) && !cfg.HasAuth() { 拒绝 }
```

`HasAuth()` = 有 token 或有 principals。另外加了 `PrincipalMiddleware`：
按表校验 key，具体权限仍由 mcp 中间件链的 `headerResolver` 决定。

### 18.4 顺带修：`state_machine_tick` 无法推进代谢

工具把 `TickOptions{}` 写死了，所以 MCP 客户端调 `world_clock` 推进时间后，
时钟走了、饱食却一动不动——因为代谢是按「本 tick 实际推进的分钟数」结算的。

补了 `advance_minutes` 参数并写进工具描述。

**踩了一个坑**：给它写 jsonschema 时写了「（0=不推进时钟）」，SDK 把 `0=`
当成表达式，`AddTool` 直接 panic。而且 panic 发生在**请求到达时**（Bind 是
懒加载），服务看着启动成功，一调工具就空响应。加了
`TestToolArgTagsAreParseable` 固定住：tag 里除了白名单关键词，不允许出现 `x=值`。

### 18.5 运行态项目：env-1207-1956-0c539fd2

猫猫的数据放在独立的隔离环境里，**不进仓库、不发布**。

```
/srv/workspaces/env-1207-1956-0c539fd2/
├── bin/neko-mcp            二进制（源码不进环境）
├── scripts/                内核脚本
├── content/                内容层：猫猫 / 房子 / 世界（本机私有）
└── data/
    ├── config.json         principals 表
    ├── world.db            全局库（场景、世界）
    └── entities/角色_x003a_猫猫.db   猫猫自己的库
```

**端口 233 的落地方式**：容器以非 root 运行，绑不了 1024 以下的端口，
sbx 也不支持给已有容器加端口映射。所以服务留在容器里监听 9233
（保持隔离），宿主机用一个 60 行的 python TCP 转发把 233 接过来。

### 18.6 实测

鉴权分级：

```
不带 key            → 401
未注册 key          → 401
cat-readonly        → 200
```

工具组限制：

```
cat-readonly + stats       → 成功
cat-readonly + nightly_run → 工具 "nightly_run" 属于 "pipeline" 组，不在 [engine] 允许范围内
```

猫猫状态（绑定 `X-Neko-Entity: 角色:猫猫`）：

```
基础.名字=猫猫  基础.种族=猫娘  位置.场景=客厅
起点   饱食=82  饥饿=0   疲劳=5   时段=傍晚
tick1  饱食=82  饥饿=18  疲劳=8   时段=深夜  命中=睡觉  请求=睡觉
tick2  饱食=39  饥饿=61  疲劳=11  时段=凌晨            请求=饿
tick3  饱食=19  饥饿=81  疲劳=14  时段=凌晨            请求=饿
tick4  饱食=9   饥饿=91  疲劳=17  时段=清晨  命中=洗漱  请求=饿
```

代谢、日程、兜底请求三条链在真实进程 + 真实网络路径上全部成立。

## 19. 修复：中文实体 id 进不了 HTTP 头

### 19.1 症状

Android 客户端（Ktor + OkHttp）在**构造请求时**就抛异常：

```
java.lang.IllegalArgumentException: Unexpected char 0x89d2 at 0 in X-Neko-Entity value: 角色:猫猫
```

`0x89d2` 是「角」。HTTP 头的 field-value 按 RFC 7230 只能是 ASCII，
OkHttp 严格执行这一点。请求根本没发出去——所以服务端一行日志都没有。

**我之前的测试为什么没发现**：用 curl 测的，而 Go 的 http 服务端对头值很宽松，
非 ASCII 照收不误。这也说明「用一个宽松的客户端测」会漏掉客户端侧的兼容问题。

### 19.2 根因

设计上把实体 id 直接当头的值用，而实体 id 是中文（`角色:猫猫`、`世界`、`客厅`）。
中文进不了头，这不是实现 bug，是接口设计没考虑传输层的字符集限制。

### 19.3 三层兼容（客户端不用改代码）

| 方式 | 写法 | 说明 |
|---|---|---|
| **ASCII 别名** | `X-Neko-Entity: maomao` | 推荐。配置里映射到中文 id |
| 百分号编码 | `X-Neko-Entity: %E8%A7%92%E8%89%B2%3A%E7%8C%AB%E7%8C%AB` | 服务端 `DecodeHeaderValue` 还原 |
| URL 查询参数 | `/ws?entity=角色:猫猫` | URL 可安全承载中文 |

配置：

```json
"entity_aliases": {
  "maomao": "角色:猫猫",
  "cat": "角色:猫猫",
  "world": "世界",
  "living": "客厅"
}
```

别名只在**解析身份**时起作用，得到的仍是真实 id，因此后续的库视图、
分区授权、工具参数都按真实 id 走——隔离没有被绕过。

实测（绑定 `cat-readonly` + `X-Neko-Entity: maomao`）：

```
查 角色:猫猫        → 名字 = 猫猫        ✅
查 角色:梦梦        → 实体不存在         ✅ 隔离仍生效
查 客厅（全局）     → 值 = 客厅          ✅ 全局可见
```

### 19.4 测试

- `TestDecodeHeaderValue`：ASCII 原样、百分号编码还原、坏编码不炸
- `TestHeaderPrincipalDecodesEntity`：编码过的头解析出中文实体
- `TestResolveEntity`：别名解析、非别名原样返回、不配别名时行为不变

## 20. 修正：MCP 端点归到 233，不占博客的 443

### 20.1 我绕的弯路

先开了 8443 → 云防火墙没开，白折腾。
又往博客的 443 塞了 `location /mcp/` → 让两个服务共用一套 vhost。

后一条是错的：**233 本来就是给这个项目开的端口**，云防火墙已放行。
跟博客共用 443 只会让两边的 `client_max_body_size`、`proxy_buffering`、
超时都变成「得协调」的关系，没有任何好处。

现在 443 的博客配置已完全还原（`mcp` 出现 0 次），233 有独立 vhost。

### 20.2 最终拓扑

| 端口 | 归属 | 协议 | 路径 |
|---|---|---|---|
| 443 | 博客 | HTTPS | `/` |
| 666 | sbxd（沙箱） | HTTPS | `/mcp` |
| **233** | **猫猫引擎** | **HTTPS** | **`/mcp`** |

`/etc/nginx/sites-available/neko-mcp` 独立一份，各管各的参数。

### 20.3 两个必须注意的细节

**① `location = /mcp` 必须精确匹配。**
只写 `location /mcp/` 的话，请求 `/mcp` 会被 nginx 301 到 `/mcp/`，
而 301 会让客户端把 POST 改成 GET，MCP 握手直接崩。

**② 证书只签了域名。**
`subjectAltName = DNS:littleruicat.top`，所以：
- `https://littleruicat.top:233/mcp` → 200
- `https://39.104.15.175:233/mcp` → 证书校验失败（`-k` 跳过才行）

必须用域名。

### 20.4 凭据与实体头的最终形态

令牌（`Authorization: Bearer <token>` 或 `X-Neko-Key: <token>`）：

```
完整   HZ0fR3d_iH6sSaFKohzRxSp-_4wugiQXnB6mWjzo298   全部 31 个工具
只读   IMT6_SGuyd_-8oSBV2mA1yMqVnwnsEMEf_ULLh4bibc   仅 engine 组
运维   RNIXZf1FAZDYJYO0BXL0qqj--L59u5imdRWS0wuoUw0   仅 pipeline 组
```

实体头必须 ASCII（HTTP 头限制），用别名：

```
X-Neko-Entity: maomao     → 角色:猫猫
```

### 20.5 顺带引入的约束

- `config.MIN_TOKEN_LENGTH = 24`：短 key 在加载期直接报错
- `neko-mcp keygen`：生成 32 字节随机（43 字符 base64url）
- 认证失败包 `auth.ErrInvalidToken`：401 而不是 500

这三条让「手写一个 `cat-full`」这种失败方式不可能再发生。
代价是几个老测试里的短 token 失效，已更新（`keygen_test` 里的
`cat-full` 是**故意**保留的——它测的就是「短 key 被拒」）。

## 21. 凭据进数据库 + 三级权限 + 管理工具

### 21.1 为什么搬进数据库

配置文件里的 `principals` 有三个问题：改动要重启、明文躺在磁盘上、
没法运行时增删。搬进 `api_key` 表之后，管理动作变成工具调用。

**但存的是哈希，不是明文**：

```sql
hash    TEXT NOT NULL UNIQUE   -- sha256("neko-api-key\x00" + token)
prefix  TEXT NOT NULL DEFAULT '' -- 哈希前 8 位，只用于列表辨认
```

整库泄露也拿不到可用凭据。代价是明文只显示一次，丢了只能 `key_rotate`。

### 21.2 三级权限

```
entity   绑定的实体 → 能看哪个库（Router.View）
scopes   工具组     → 能用哪几组（engine/script/persona/pipeline/host）
tools    工具白名单 → 精确到单个工具
admin    管理权     → 能不能动别的凭据
```

判定顺序（`ScopeMiddleware`）：

```
① Tools 白名单  非空时要求精确命中
② admin         key_* 前缀的工具必须显式授予
③ Scopes        组级过滤
```

**`tools` 与 `scopes` 同时生效**，不是二选一：组管粗粒度开关，白名单管
「只给这几个」。只配 `tools` 不配 `scopes` 也能用——白名单已经足够严。

**admin 单独一维**，不靠 scope 组合推导。「能管别人的凭据」和「能用某个工具」
是两件事，混在一起迟早出事。

### 21.3 连接头不再参与身份判定

这是本次最要紧的行为变更。之前：

```go
// 头里的实体优先 → 调用方自己决定看哪个库
if principal.Entity != "" {
    out.Entity = principal.Entity     // ← 越权入口
}
```

一把只读 key 只要改个 `X-Neko-Entity` 就能读到别人的实体。

现在身份**只来自凭据**。实测：

```
key 绑 maomao + 伪造头 X-Neko-Entity: 角色:梦梦
  查 角色:梦梦  → ❌ 不存在（可用列表里只有猫猫可见的那些）
  查 角色:猫猫  → ✅ 猫猫
```

### 21.4 管理工具

| 工具 | 作用 |
|---|---|
| `key_create` | 建凭据，返回**唯一一次**明文 |
| `key_list` | 列出（只显示前缀） |
| `key_update` | 改 entity / scopes / tools / admin / enabled |
| `key_delete` | 删除 |
| `key_rotate` | 换明文，权限不变，旧 key 立即失效 |

两个保护：

- **最后一把管理凭据不能删或降权**（`ensureAnotherAdmin`）。否则一次误操作
  之后谁也管不了凭据，只能停机改数据库。
- **引导走命令行**：`key_create` 需要 admin，库里一把凭据都没有时谁也拿不到，
  所以第一把必须 `neko-mcp key add -name ... -admin`。

### 21.5 命令行入口

```bash
neko-mcp key add -name 猫猫管理 -admin -entity maomao
neko-mcp key list
neko-mcp key disable -id key-xxx
neko-mcp key delete -id key-xxx
```

与 MCP 的 `key_*` 工具是同一张表，区别只是入口：工具需要 admin，
命令行需要能碰到数据库文件——后者在「一把凭据都没有」时是唯一的路。

### 21.6 认证优先级

```
① 凭据库有记录  → 完全按库（配置文件里的 principals 不再参与）
② 库里没记录    → 退回配置文件（老部署兼容）
③ 都没有        → 不鉴权（本机/stdio）
```

启动日志会明说是哪条路：

```
astrbox: HTTP 按凭据库鉴权（Bearer）
astrbox: HTTP 按 principals 表鉴权（3 把 key，Bearer）
```

### 21.7 实测

```
库里的 key        → 200
配置文件里的旧 key → 401（库优先，配置不再生效）
无凭据            → 401

只读 key 白名单内的 fs_list     → 成功
只读 key 白名单外的 fs_write    → 拒绝：不在这把凭据的工具白名单里
只读 key 调 key_create          → 拒绝：不在这把凭据的工具白名单里
```

## 22. 旧实现清理：认证只剩一条路

### 22.1 删掉的东西

| 删掉的 | 原因 |
|---|---|
| `config.HttpToken` | 静态单 token，与凭据库重复 |
| `config.Principals` / `PrincipalRule` | 配置文件里的凭据表，与数据库重复 |
| `config.EntityAliases` | 只为绕开「HTTP 头不能放中文」而存在 |
| `config.MIN_TOKEN_LENGTH` / `CheckTokenStrength` / `HasAuth` | 配套的单 token 校验 |
| `mcp.HeaderEntity`（`X-Neko-Entity`） | 曾能覆盖 key 绑定的实体 = 越权入口 |
| `mcp.DecodeHeaderValue` | 只为解码头里的中文实体 |
| `ws.HeaderPartition` | WS 侧同一个头 |
| `cli.TokenMiddleware` / `cli.BearerAuth` | 静态 token 与配置表两条旧认证 |
| `runtime/monitor` 之外的 `http_token` 依赖 | dsh-mcp 改用 `-monitor-token` |

### 22.2 现在的形状

```
凭据（数据库 api_key 表）→ Principal{Entity, Scopes, Tools, Admin}
                          ↓
            Router.View(entity)     ← 能看哪个库
            ScopeMiddleware         ← 能用哪些工具
```

一条链，没有分支。启动日志只有两种可能：

```
astrbox: HTTP 按凭据库鉴权（Bearer）
astrbox: 警告：HTTP 无鉴权（库里没有凭据），仅建议本机使用
```

### 22.3 为什么别名也跟着删了

`EntityAliases` 唯一的存在理由是 HTTP 头只能放 ASCII，而实体 id 是中文。
现在实体 id 只存在于数据库和工具参数里，两处都能安全放中文——别名失去了
存在意义。留着反而会出问题：数据库里存着旧别名（`maomao`），解析器一删就
变成「查不到这个实体」。清理时正好在运行环境里撞到了这个。

### 22.4 清理过程中修的两个真 bug

**① `hasAnyKey(nil)` 空指针。**
JSON 后端没有凭据表，`runtime.Keys` 是 nil，而 `hasAnyKey` 直接调
`keys.ListAPIKeys()` → panic。测试 `TestHTTPRefusesNonLoopbackWithoutToken`
把它炸了出来。

**② `data/world.db` 被跟踪进了仓库。**
运行态数据库进了版本库，于是 `copyRepoDirs` 把「我建过的那些凭据」也复制进
测试临时目录，导致「库里有没有凭据」这个判断在测试里失控——
`TestHTTPRefusesNonLoopbackWithoutToken` 因此假通过。

已加 `.gitignore` 覆盖 `data/` 下所有运行态产物。

### 22.5 dsh-mcp 的 monitor token

monitor 面板是本机运维界面，凭据来自命令行：

```bash
dsh-mcp -monitor-token <token>     # 或 ASTRBOX_MONITOR_TOKEN
```

它**不**读 MCP 的凭据库。理由：面板凭据和 MCP 凭据是两种东西——
一个面向本机浏览器，一个面向远程客户端，混成一套会让「谁能看面板」
和「谁能改世界」绑死。

### 22.6 迁移提示

从旧版本升级要重建凭据（旧明文已无法使用）：

```bash
neko-mcp key add -name 管理 -admin -entity "角色:猫猫"
```

**`-entity` 要填真实实体 id**（`角色:猫猫`），不是旧别名（`maomao`）。
