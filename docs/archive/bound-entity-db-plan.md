# 宿主无关 MCP 框架：连接绑定实体 + 每实体数据库

> ⚠️ **已被取代**：本文的结论并入 [architecture-restructure.md](../architecture/architecture-restructure.md)。
> 保留为过程记录（分层与解耦的推导过程）。


> 状态：**规划稿（未实施）**。取代 `mcp-decoupling-plan.md` 的出口设计，
> 把「解耦」推进到「MCP 即框架、脚本即工具、数据即数据库」的形态。

## 1. 你的设定，翻译成四条硬约束

1. **双传输**：MCP（stdio/HTTP）与 WebSocket 同时提供，协议面一致。
2. **连接即身份**：建立连接时用请求头验证身份，并把「绑定实体」定下来；
   该连接上的每一次工具调用都以这个实体为基准。
3. **上下文按实体隔离**：上下文是连接层的，不是进程层的；
   每个绑定实体带一个独立数据库，工具直接用它。
4. **数据只在数据库**：不再读写本地文件（`entities.json` / `templates/*.json`）；
   记忆、任务这些也都是「注册为工具 + 数据库操作」。
5. **每实体两个库**：一个**全局库**（世界/场景/物品，全进程单例）、
   一个**实体库**（该角色自己的数据，每实体一个）。工具以「实体库为主、全局库为辅」读写。

## 2. 现状与目标的差距

| 项 | 现状 | 目标 |
|---|---|---|
| 传输 | `astrbox-mcp` 有 stdio/HTTP；WS 只有 `/monitor/ws`（只读推送，无工具调用） | 两者都提供**同一套工具**，WS 与 HTTP 对等 |
| 身份 | `http_token` 是全局单 token；`/monitor` 用它，MCP HTTP 用它 | 每连接带**身份 + 实体绑定**，不是全局 token |
| 实体作用域 | `entity` 是**每次调用的参数**（`entity_state_get(entity=...)`） | 连接级默认实体，参数可省 |
| 存储 | `entity.Store` 单一实例，`dataDir` 下的 JSON 文件 | **每实体一个数据库**，按连接解析 |
| 工具 | 34 个工具硬编码在 `mcpserver`，全部读写同一个 Store | 框架提供**工具注册面**，脚本/插件自行注册 |

好消息：**引擎层不需要重写**。`engine.Tick` / `function` / `registry` 都只依赖
`*entity.Store`，把 Store 换成「按实体路由的存储」即可，规则与脚本零改动。

## 3. 关键机制已经验证可行

### 3.1 HTTP 头能进工具处理函数

`modelcontextprotocol/go-sdk v1.6.0` 的 `streamable.go:1163` 把 HTTP 头塞进
`RequestExtra`，`ServerRequest.GetExtra()` 可取到：

```go
// shared.go:485
type RequestExtra struct {
    TokenInfo *auth.TokenInfo // bearer token info
    Header    http.Header     // header from HTTP request, if any
    ...
}
// shared.go:518
func (r *ServerRequest[P]) GetExtra() *RequestExtra { return r.Extra }
```

所以「连接头 → 身份 → 绑定实体」不需要改 SDK，只需要在工具处理里读
`req.GetExtra().Header`。这是整个方案的地基，已确认。

### 3.2 WS 可以直接复用现有库

`runtime/monitor/ws` 已用 `github.com/coder/websocket` 做握手 + token 子协议 + 订阅。
新增的工具通道可以沿用它的握手逻辑（Origin 校验、token 子协议），只换消息体。

### 3.3 存储层是唯一需要新增抽象的

现在 `entity.Store` 是**具体类型**（33 个公开方法），被 33 处直接持有：

```
bootstrap 8  flow 6  events 6  engine 3  registry 2
monitor 2  mcpserver 2  function 2  control 1  chat 1
```

没有 `Store` 接口。但注意到一个有利条件：`Entity` 的读写面很窄
（`Get` / `GetOrNone` / `Set` / `Snapshot` / `Has` + 变更监听），
真正需要「多实例」的只有 **Store 的查找面**（`Get` / `ListAll` / `QuerySelector` / `Create`）。

## 4. 目标架构

```
                        ┌──────────────────────────────────────┐
   宿主 A ── HTTP/MCP ─►│                                      │
                        │           neko-mcp（框架）           │
   宿主 B ── WS ───────►│                                      │
                        │  ┌────────────────────────────────┐  │
                        │  │ 连接层：握手 → Principal        │  │
                        │  │   Header: X-Neko-Key / Entity  │  │
                        │  │   Principal{Peer, Entity, DB}  │  │
                        │  └───────────────┬────────────────┘  │
                        │                  │ 注入 context      │
                        │  ┌───────────────▼────────────────┐  │
                        │  │ 工具框架：注册面 + 调度         │  │
                        │  │   Tool{Name, Group, Handler}   │  │
                        │  │   Handler(ctx, in) → Store     │  │
                        │  └───────────────┬────────────────┘  │
                        └──────────────────┼───────────────────┘
                                           │
              ┌────────────────────────────┴─────────────────────┐
              │                                                  │
   ┌──────────▼──────────┐                    ┌──────────────────▼──────┐
   │ 内置工具（engine）   │                    │ 扩展工具（插件注册）      │
   │ 实体/状态/时钟/tick  │                    │ 记忆 / 任务 / 人格 / 流水线│
   └──────────┬──────────┘                    └──────────────────┬───────┘
              │                                                  │
              └──────────────────┬───────────────────────────────┘
                                 │
                    ┌──────────────────────────┐
                    │  StoreRouter             │
                    │  View(entity) =          │
                    │    实体库 ⊕ 全局库        │
                    └────────────┬─────────────┘
                                 │
              ┌──────────────────┼──────────────────┐
              │                  │                  │
     ┌────────▼───────┐  ┌───────▼──────┐  ┌────────▼───────┐
     │ 猫猫.db        │  │ 梦梦.db      │  │ world.db       │
     │ 实体数据        │  │ 实体数据      │  │ 世界 / 场景     │
     │ 记忆 / 任务     │  │ 记忆 / 任务   │  │ 物品账本 / 模板  │
     │ 关系            │  │ 关系          │  │ （全进程一个）   │
     └────────────────┘  └──────────────┘  └────────────────┘
              实体库（每实体一个）              全局库（单例）
```

**一个实体 = 两个库**：`RoleRouter.View("角色:猫猫")` 给出「猫猫视角的数据」——
它自己的库在前，全局库在后。

## 5. 连接绑定：Principal 设计

### 5.1 握手

```http
POST /mcp                       # 或 WS upgrade
X-Neko-Key: <token>
X-Neko-Entity: 角色:猫猫          # 可选；省略时用 key 的默认绑定
```

```go
// internal/session/principal.go
type Principal struct {
    Peer     string   // 调用方身份（key 的 id，不是明钥）
    Entity   string   // 绑定实体（角色:猫猫）
    Scopes   []string // 允许的工具组（engine/script/persona/pipeline）
    DB       Store    // 该实体的数据库句柄
}

// 连接层解析后放进 ctx：
func WithPrincipal(ctx context.Context, p Principal) context.Context
func PrincipalFrom(ctx context.Context) (Principal, bool)
```

工具处理的第一件事：

```go
func (s *Server) handler(ctx context.Context, req *mcp.CallToolRequest, args X) (...) {
    p, ok := session.PrincipalFrom(ctx)
    if !ok {
        return fail("未认证连接")
    }
    if args.Entity == "" {
        args.Entity = p.Entity   // 连接绑定的实体作为默认值
    }
    if args.Entity != p.Entity && !p.CanCrossEntity() {
        return fail("无权访问其它实体")
    }
    store := p.DB
    ...
}
```

### 5.2 为什么绑在「连接」而不是「每次调用」

- **安全**：key → 实体是握手时定死的，工具参数无法越权（现在 `entity` 是自由参数）。
- **语义**：WS 连接是长活的，一个连接就是一个角色的会话；MCP HTTP 无状态时，
  每请求头里带同样的 `X-Neko-Entity`，等价。
- **可审计**：`Principal` 进日志与 journal，一条记录能追溯到「哪个 key、哪个实体」。

### 5.3 兼容性

- 现有 `entity_state_get(entity=...)` 的参数**保留**，缺省时回落到 `Principal.Entity`。
- 未配置任何 key 时：单用户模式，`Principal` = 默认实体 + 默认 DB，行为等同现状。
- 这一步保证「旧客户端不改也能跑」。

## 6. 每实体两个数据库：全局库 + 实体库

> **结构规则（用户设定）**：一个实体有**两个**数据库——一个是**全局数据库**，
> 一个是**实体数据库**。所有工具都以「实体库为主、全局库为辅」读写。

### 6.1 为什么是两个

一个角色不是孤立的：它站在某个场景里、读世界时间、用共享的物品账本、
受同一个物理规则约束。这些**不属于任何一个角色**，但每个角色都要读。

同时，角色的身体、记忆、任务、关系**只属于它自己**，别人不该看见也不该改。

单库会逼出两种坏设计：要么把所有角色塞进一个库（隔离靠 `WHERE entity_id`，
一处漏写就串数据），要么每个角色一个库（世界/场景/物品要么重复存储要么无处安放）。

两个库正好切开：

| | 全局库 | 实体库 |
|---|---|---|
| 内容 | 世界、场景/房间、物品账本、共享模板 | 该角色的实体数据、记忆、任务、关系 |
| 数量 | **每进程一个** | **每实体一个** |
| 谁写 | 引擎维护（世界时钟、在场同步） | 只该实体自己的工具 |
| 谁读 | 所有实体 | 只有绑定的那个实体 |
| 文件 | `data/world.db` | `data/entities/角色_猫猫.db` |

### 6.2 访问顺序：先实体库，后全局库

```go
// internal/store/router.go
type Router struct {
    World  DB                     // 全局库（单例）
    Entity map[string]DB          // entityID → 实体库
}

// Resolve 按「先自己、后全局」找一条路径。
// 返回 (db, owner)：owner 标明这次读到的是哪个库，便于写回时用同一个库。
func (r *Router) Resolve(entityID, path string) (db DB, owner string, err error)
```

三条规则：

1. **读**：`entityID` 的实体库优先；不存在则回落到全局库，命中全局库时
   `owner = "global"`。
2. **写**：写到自己库里有的路径，就写自己的；路径只存在于全局库时**拒绝写**
   （除非是引擎内部的全局写，比如在场同步、世界时钟）。
3. **跨实体读**（脚本里的 `世界.环境.当前时间`）：直接走全局库；
   `角色:梦梦.基础.名字` 这类跨角色读**默认禁止**（现在允许，等于没有隔离）。

这套规则让「角色能不能改世界」变成库里的事实，而不是脚本的自觉。

### 6.3 与现有两套「分层」的区别

仓库里已经有两个名字相似但语义完全不同的东西，**都不是**这里的全局/实体库：

| 现有 | 是什么 | 与本方案的关系 |
|---|---|---|
| `entities.json` + `user/entities.json` | 按 id/type 前缀（`角色`/`用户`）分成两个**文件** | 同一个 Store 的内存，只是落盘分两个文件。**不隔离**——`ListAll()` 返回全部 |
| `config.GlobalEntities`（`场景/世界/时间/天气/全局`） | 脚本**引用语法**：这些名字可以不加 `{e}.` 前缀 | 纯解析层概念，与存储无关 |

本方案的全局库 / 实体库是**存储层隔离**，两者都要重新对上：

- `entities.json` 的双文件分层可以退化成「全局库 = public 部分，实体库 = user 部分」，
  迁移时一一对应，不需要重新设计映射；
- `GlobalEntities` 的名字集合应当**成为全局库的实体白名单**——脚本里能不加前缀引用的，
  正是全局库里有的。这样语法与存储天然一致。

### 6.4 一条路径的归属怎么判定

不需要人工维护映射表，按「谁创建了它」定：

```sql
-- 全局库
CREATE TABLE entity (id TEXT PRIMARY KEY, type TEXT, ...);
CREATE TABLE field  (entity_id TEXT, path TEXT, value TEXT, PRIMARY KEY(entity_id, path));

-- 实体库（同样的 schema，加上本实体专属的表）
CREATE TABLE entity (...);
CREATE TABLE field  (...);
CREATE TABLE memory (...);   -- 扩展工具私有表
CREATE TABLE task   (...);
```

`StoreRouter.Resolve` 的判定就是「这个 entity_id 在哪个库里存在」：

- `世界`、`客厅`、`食物:面包` → 只在全局库
- `角色:猫猫` → 只在实体库（它自己的库）
- **同名冲突**（两个库都有 `角色:猫猫`）→ 实体库优先，并记一条诊断

### 6.5 引擎需要知道的只有一件事

`engine.Tick` / `function` / `events` 现在拿一个 `*entity.Store` 就能跑。
换成 Router 后，它们需要的是**「读合并视图、写回原库」**：

```go
// 合并视图：全局库 + 本实体库，冲突时实体库优先。
// 这就是 engine 眼里「这个角色看到的世界」。
func (r *Router) View(entityID string) Store
```

`View(entityID)` 返回的 Store 实现 §5 定义的接口，内部把读写按 §6.2 的三条规则路由。
**引擎与脚本零改动**——它们仍然以为自己在操作一个 Store。

### 6.6 存储引擎选型

**建议 SQLite**（`modernc.org/sqlite`，纯 Go、无 cgo、跨平台）：

| 候选 | 判断 |
|---|---|
| `modernc.org/sqlite`（纯 Go） | ✅ 无 cgo，`go build` 单文件即可；性能足够 |
| `mattn/go-sqlite3` | ❌ 需要 cgo，交叉编译与部署成本高 |
| 直接 JSON 文件分目录 | ❌ 达不到「数据库」诉求，查询/并发都弱 |
| 外部 Postgres | 过度，单机角色用不到 |

一个实体一个 `.db` 文件（`data/entities/角色_猫猫.db`），
**SQLite 天然支持「一实体一文件」**，隔离干净、备份简单（拷一个文件）。

### 6.7 表结构（最小起步）

```sql
-- 实体元信息
CREATE TABLE entity (id TEXT PRIMARY KEY, type TEXT, types TEXT, keys TEXT, meta TEXT);
-- 实体数据：点分路径一行一个键，值用 JSON 文本
CREATE TABLE field (entity_id TEXT, path TEXT, value TEXT,
                    PRIMARY KEY (entity_id, path));
-- 模板
CREATE TABLE template (name TEXT PRIMARY KEY, data TEXT, parents TEXT);
-- 记忆/任务等扩展表由各自的工具注册时按需建
```

`field` 表是关键的取舍点：

- **选它**：路径级读写天然映射（`Get("代谢.体温")` → 一行），改动面最小，
  `Snapshot()` 可由 `SELECT * WHERE entity_id=?` 拼回。
- **不选它**：拆成强类型列（体温 REAL、疲劳 INT…）——脚本层字段有几千个，
  且 `@定义` 频繁变化，强类型列会让 schema 迁移变成噩梦。

**结论**：先用「路径 → JSON 值」的单表，把「换存储」这件事做通；
将来对高频字段再建**投影表**（物化视图式）优化查询。

### 6.8 接口抽象

新增最小接口（放在 `entity` 包，避免循环依赖）：

```go
// Store is what the engine actually needs. *Store 实现它，SQLite 实现它。
type Store interface {
    Get(id string) *Entity
    ListAll() []*Entity
    QuerySelector(sel Selector) []*Entity
    Create(id, typeName string, data map[string]any, keys map[string]string) (*Entity, error)
    AddTemplate(name string, data map[string]any)
    GetTemplate(name string) map[string]any
    Snapshot() map[string]any  // 持久化视图
    Save() error
}
```

**注意**：`engine`、`function`、`events` 现在持有 `*entity.Store`（33 处）。
改成接口后，这 33 处签名从 `*entity.Store` 变成 `entity.Store`，
编译期一次性暴露所有需要改的地方——这正是接口化的价值。

这一步建议**独立成一个 commit**，且只做接口提取（`*Store` 仍实现它），
不改任何行为。之后再加 `sqlite.Store` 实现，最后才切默认。

## 7. 工具即框架：脚本接入

### 7.1 注册面

```go
// internal/tool/registry.go
type Group string
const (
    GroupEngine   Group = "engine"
    GroupScript   Group = "script"
    GroupMemory   Group = "memory"
    GroupTask     Group = "task"
    GroupPersona  Group = "persona"
    GroupPipeline Group = "pipeline"
)

type Tool struct {
    Name    string
    Group   Group
    Schema  func() *mcp.Tool
    Handler func(ctx context.Context, p session.Principal, args json.RawMessage) (*mcp.CallToolResult, error)
}

type Registry struct{ ... }
func (r *Registry) Register(t Tool) error
func (r *Registry) Bind(mcpServer *mcp.Server, groups ...Group)
```

现有 34 个工具迁移为 `Register` 调用，**行为不变**。

### 7.2 脚本作为工具

`.neko` 里的 `@函数` 可以直接暴露成 MCP 工具——这是「脚本即工具」的落点：

```neko
// scripts/rules/task/taskFunctions.neko
@函数 接受任务(名称:str) -> str {
  ...
}

// 注册声明（新增顶层块，或放在数据层）
@工具 接受任务 {
  组: task
  描述: "接受一个任务"
}
```

`registry` 编译时收集 `@工具`，在 `Registry.Register` 时包装成 `Tool`：
handler 内部调 `funcs.Call("接受任务", args, principalEntity)`。

**代价**：需要一个新顶层块 `@工具` + 参数 schema 从 `@函数` 签名推导
（`Param.Type` 已有 `int`/`str`/`list`，可映射到 JSON Schema）。

### 7.3 记忆 / 任务走数据库

这两类是「扩展工具 + 自己的表」，不进 `实体.field`：

```sql
CREATE TABLE memory (id INTEGER PRIMARY KEY, entity_id TEXT, kind TEXT,
                     text TEXT, weight INT, created_at TEXT, ...);
CREATE TABLE task (id TEXT PRIMARY KEY, entity_id TEXT, stage TEXT, ...);
```

对应工具：`memory_add` / `memory_recall` / `memory_forget`、`task_start` / `task_advance`。
它们是**工具的私有表**，框架只负责给到 `Principal.DB`，不规定内部结构。

## 8. 实施阶段

| 阶段 | 内容 | 风险 | 可独立验证 |
|---|---|---|---|
| **0** | `entity.Store` 接口提取（`*Store` 仍实现） | 低（纯签名） | `go build` 全绿 |
| **1** | `session.Principal` + 连接头解析 + 工具内回落 | 低 | 旧客户端不改也能跑 |
| **2** | WS 工具通道（复用现有握手） | 中 | WS 与 HTTP 调同一工具得同一结果 |
| **3** | SQLite 后端（`sqlite.Store` 实现接口） | 中 | 同一套测试跑两种后端 |
| **3.5** | 全局库 / 实体库拆分 + `Router.View` | 中 | 跨实体读被拒、全局读正常 |
| **4** | `tool.Registry` 注册面，34 个工具迁移 | 低 | 工具清单与现在一致 |
| **5** | `@工具` 块 + 脚本暴露为工具 | 中 | 一个 `.neko` 函数能被 MCP 调用 |
| **6** | 记忆/任务表 + 对应工具 | 低 | — |

**关键顺序**：0 → 1 → 4 是骨架，先做；2、3、5、6 可以并行。
不要先做 3（数据库）——没有接口抽象，SQLite 会绑死在 `*entity.Store` 的 33 处调用上。

## 9. 风险与边界

| 风险 | 说明 | 缓解 |
|---|---|---|
| 接口提取引爆编译错误 | 33 处签名要改 | 单独 commit，机械替换；`*Store` 先实现接口保证行为不变 |
| 「每实体一库」导致跨实体查询困难 | 现在 `QuerySelector` 是全库扫 | 保留一个只读的「索引库」镜像 id→type，跨实体查询走它 |
| SQLite 并发写 | 默认 1 writer | 用 WAL 模式；写走单队列（`Store.Save` 已经是集中入口） |
| 脚本工具 schema 推导不准 | `@函数` 类型有限（int/str/list） | 先只暴露 `str`/`int`/`bool` 参数；复杂类型留待 `@工具` 显式声明 |
| 破坏「数据全在本地文件」的既有备份习惯 | 用户可能直接拷 `entities.json` | 提供 `neko-db export` / `import` 命令做 JSON 往返 |
| 身份模型与 DSH 绑定冲突 | DSH 插件用 `http_token`，新模型用 key→实体 | 两套并存：单 token 模式等价于「所有 key 都绑到默认实体」 |

## 10. 与之前规划的关系

- `workspace-split-plan.md`（多模块）：**先做**。`entity.Store` 接口提取正好在
  kernel 模块里做，模块边界让「哪些包依赖存储」一目了然。
- `mcp-decoupling-plan.md`（能力组）：本方案的第 4 阶段（`tool.Registry`）就是它的
  升级版——从「能力组开关」变成「工具注册面」，能力组只是 `Group` 字段。
  建议本方案落地后废弃那份的阶段 0。

## 11. 待决策

1. **`X-Neko-Entity` 允许客户端指定吗？** 若允许，等于「同一把 key 可切换角色」；
   若不允许，一把 key 死绑一个实体（更安全，但要为每个角色配置一把 key）。
   建议：**默认死绑，显式开启 `X-Neko-Entity` 需该 key 带 `cross_entity` scope**。
2. **全局库与实体库的物理形态**：全局库固定单文件 `world.db`；
   实体库按「一实体一文件」还是「单文件内按 entity_id 分区」？
   我按一实体一文件设计（隔离干净、备份就是拷一个文件）。
   若跨实体管理需求多（比如一次导出所有角色），单文件 + 分区更好维护。
5. **跨角色读要不要保留？** 现在脚本可以读任意实体（`角色:梦梦.基础.名字`）。
   按双库隔离，这应当被拒绝。但「猫猫知道梦梦的名字」在玩法上是合理的——
   建议保留**只读、且仅限显式列出的公共字段**（如 `基础.名字`），
   其它一律走关系表（`relation`）而不是直读。
3. **WS 与 MCP 的关系**：WS 是「另一个传输」还是「订阅/事件通道」？
   你描述的是前者的对等接口，但现有 `/monitor/ws` 是后者。建议两个端点并存：
   `/mcp`（HTTP）、`/ws`（工具，对等）、`/monitor/ws`（只读推送，保留）。
4. **`data/` 目录的处置**：切换到数据库后，`entities.json` 是迁移一次就废弃，
   还是长期保留为「导出格式」？建议后者（`neko-db export`）。
