# 与 DSH 解耦：改为宿主无关的 MCP 服务

> ⚠️ **已被取代**：本文的结论并入 [architecture-restructure.md](../architecture/architecture-restructure.md)。
> 保留为过程记录（分层与解耦的推导过程）。


> 状态：**规划稿（未实施）**。目标是把当前「为 DSH 定制」的形态改成
> 「任何 MCP 宿主都能接、不接宿主也能单独跑」的形态。

## 1. 结论先行

实测耦合面比预期**小得多**：

| 层 | DSH 泄漏程度 | 结论 |
|---|---|---|
| kernel（语言/实体/引擎/注册表） | **零** | 无需改动即可复用 |
| journal / hardstate | 1 个字符串常量 `SOURCE_DSH_TURN` | 改名即可 |
| blackboard / expert / compensation | 用 `SessionID`/`TurnID`，但语义是「来源隔离」而非 DSH 特有 | 改名为中立概念 |
| mcpserver | 34 个工具里 3 个是宿主专用（`context_list`/`context_send`/`emote_find`） | 拆成可开关的扩展 |
| control（21 个端点） | 3 个宿主专用（`/contexts`、`/context-invoke`、`/session-event`） | 同上，分层注册 |
| driver / chat | 整个包就是 DSH 客户端 | 留在 DSH 适配器里 |
| bootstrap / cmd/dsh-mcp | 装配层 | 拆成「核心装配」+「DSH 装配」 |

也就是说：**核心引擎本身已经是干净的**，问题集中在装配层和少数命名。

真正的解耦工作不是「重写」，而是三件事：

1. **把 SessionID/TurnID 换成中立概念**（`PeerID` / `ExchangeID`，见 §5）；
2. **把宿主专用能力抽成可选插件**（MCP 工具与控制面端点都分层注册）；
3. **拆出「不依赖任何宿主」的独立入口**（`neko-mcp`，纯 MCP stdio/HTTP）。

## 2. 当前形态的问题

```
        ┌─────────────── 一个二进制 dsh-mcp ───────────────┐
        │                                                  │
        │  MCP stdio  ┌──────────────┐  控制面 socket      │
   宿主 ─┼────────────►│  mcpserver   │◄────────── 宿主插件 │
        │              │  34 个工具    │                     │
        │              └──────┬───────┘                     │
        │                     │                             │
        │              ┌──────▼───────┐                     │
        │              │   bootstrap  │  装配了全部子系统    │
        │              └──────┬───────┘                     │
        └─────────────────────┼─────────────────────────────┘
                              │
        driver(DSH 客户端) ────┘   人格补偿 / 流水线 / 监控
```

问题不是「有 DSH 支持」，而是：

- **入口唯一**：`dsh-mcp` 同时承担「MCP 服务」和「DSH 控制面」两个职责，
  想只要前者也得启动后者（socket 冲突、绑定必需）。
- **装配唯一**：`bootstrap.New` 硬编译了 driver、compensation、nightly、experts。
  任何宿主都会拿到一张 DSH 人格化的运行时，即使它只想要「实体状态机」。
- **概念绑定**：`SessionID` / `TurnID` / `SOURCE_DSH_TURN` 写在内核类型里，
  换个宿主（Claude Desktop、IDE 插件、自己的 bot）读代码会以为这是 DSH 专属引擎。

## 3. 目标形态

```
                  ┌────────────── neko-core（库）──────────────┐
                  │  kernel: neko/entity/engine/registry/...   │
                  │  observations / boards / journal           │
                  └───────────────────┬────────────────────────┘
                                      │
                     ┌────────────────┴─────────────────┐
                     │                                  │
        ┌────────────▼───────────┐        ┌─────────────▼──────────────┐
        │  neko-mcp（通用服务）   │        │  dsh-adapter（可选适配器）  │
        │                        │        │                            │
        │  MCP stdio / HTTP      │        │  driver（DSH 客户端）       │
        │  31 个通用工具          │◄───────┤  控制面 socket             │
        │  无外部依赖、零配置可跑  │        │  3 个宿主专用工具/端点      │
        └────────────┬───────────┘        └─────────────┬──────────────┘
                     │                                   │
        ┌────────────▼───────────┐        ┌─────────────▼──────────────┐
        │  persona（可选扩展）    │        │  pipeline（可选扩展）       │
        │  gate/expert/compensation│       │  nightly/triage/repair/... │
        └────────────────────────┘        └────────────────────────────┘
```

四条规则：

1. **neko-mcp 不 import 任何 dsh 包**，也不 import driver/chat。
2. **扩展通过注册而不是编译进核心**：工具与端点按「能力组」注册。
3. **能力组可关**：`--disable=persona,pipeline` 或配置项，默认全开。
4. **dsh-adapter 依赖 neko-mcp，反之不成立**（单向，可编译期验证）。

## 4. 内核零改动可复用的证据

实测 `internal/` 下这些包**完全没有** `dsh`/`DSH` 引用（大小写都查过）：

```
config entity neko compiler engine function events hardstate
observations registry diagnostics flow sessionboard annotations
referenceset candidates learn gate blackboard expert compensation
```

只有两处需要处理：

| 位置 | 问题 | 改法 |
|---|---|---|
| `journal/record.go:27` | `SOURCE_DSH_TURN = "dsh-turn"` | 改为 `SOURCE_EXTERNAL = "external"`，DSH 适配器写入时用这个值 + 一个 `Origin` 字段标明细 |
| `sessionboard/ownership.go:7` | 注释写「DSH session」 | 改注释，概念本身（会话所有权）是通用的 |

其余 `dsh` 字样都在**文档注释**里，不影响行为。

## 5. 概念改名：SessionID → PeerID，TurnID → ExchangeID

这是解耦里**唯一有破坏性**的部分，也最容易被低估。

现在的含义：

```
expert.Entry.SessionID    = 「这条记忆是哪个会话产生的」，用于同会话不回灌自己的话
hardstate.Snapshot.TurnID = 「这个快照属于哪一轮」
journal.Record.Source     = "tick" | "dsh-turn" | "chat"
```

这三个概念**本身是通用的**——任何宿主都有「会话」和「轮次」。问题只是名字叫
`Session`/`Turn`，而 DSH 恰好也这么叫，读起来像绑定。

| 现名 | 新名 | 理由 |
|---|---|---|
| `SessionID` | `PeerID` | 宿主侧的对话方标识（DSH 是 session，QQ bot 是群/用户，IDE 是编辑器会话） |
| `TurnID` | `ExchangeID` | 一次「输入→回应」往返，不预设宿主叫它 turn |
| `SOURCE_DSH_TURN` | `SOURCE_PEER` | 来自宿主侧的输入，与 `SOURCE_TICK`（引擎自发）对立 |

**代价**：涉及 74 个文件、需要一次性全改，且 `experts.json` 的字段名会变（要写迁移）。

**替代方案（低风险）**：只加类型别名与注释，不改字段名：

```go
// PeerID 是宿主侧的对话方标识。历史上叫 SessionID，DSH 是第一个宿主，
// 但语义不限于 DSH：QQ bot 是群/用户，IDE 是编辑器会话。
type PeerID = SessionID
```

我的建议：**先做替代方案（阶段 1），改名留到真接入第二个宿主时再做**。
理由是现在只有 DSH 一个宿主，改名 74 个文件换来的只是「读起来不像 DSH」，
而没有第二个宿主来验证新名字是否选对了。

## 6. 实施阶段

### 阶段 0：能力分层（不改行为）

目标：让「哪些工具/端点属于哪个能力组」变成数据。

1. 在 `mcpserver` 里引入能力组注册：

```go
type ToolGroup string

const (
    GroupEngine   ToolGroup = "engine"    // 14 个：实体/状态/时钟/tick/观测/诊断
    GroupScript   ToolGroup = "script"    // 6 个：neko_script_*
    GroupPersona  ToolGroup = "persona"   // 4 个：gate_*/judge_run
    GroupPipeline ToolGroup = "pipeline"  // 6 个：nightly/candidates/repair/flow_run
    GroupHost     ToolGroup = "host"      // 3 个：context_list/context_send/emote_find
)

// 现有 registerTools 拆成按组建册；Server.EnableGroups([]ToolGroup)
```

2. 控制面同样分层：`engine`(13) / `persona`(2) / `pipeline`(6) / `binding`(3)。

验收：`--disable=host` 启动后 `tools/list` 只有 31 个，且 `go test ./...` 全绿。
这一步**不改任何行为**，只是把「注册什么」变成可配置。

### 阶段 1：拆出 neko-mcp 入口

目标：能在一个**没有 DSH 的机器上**起一个可用的 MCP 服务。

1. 新增 `cmd/neko-mcp`：只用 `mcpserver` + `bootstrap`，不 import driver/control/monitor。
2. `bootstrap.Options` 增加能力开关：`Persona bool`、`Pipeline bool`、`Host bool`；
   关闭时跳过对应子系统的装配（也就不需要 `experts.json`、`gate-mlp-v1.json`）。
3. 保证「零配置可跑」：不传任何 flag 时，`data-dir` 用临时目录或 `./data`，
   `scripts-dir` 用 `./scripts`，缺世界实体时仍然能 tick（已经支持）。

验收：

```bash
./bin/neko-mcp --transport http --addr :8765   # 无 DSH、无 experts.json、无 gate 模型
curl :8765/...                                  # 能 tick、能读写实体、能应用脚本
```

用户配置示例（Claude Desktop / 任意 MCP 客户端）：

```json
{
  "mcpServers": {
    "neko": { "command": "/path/to/neko-mcp", "args": ["--scripts-dir", "/path/to/scripts"] }
  }
}
```

### 阶段 2：把 DSH 专用部分收进适配器

1. `runtime/driver`、`runtime/chat` 移到 `adapter/dsh/`（或保持原位但只被 `cmd/dsh-mcp` import）。
2. `cmd/dsh-mcp` 改成：先建 `mcpserver`（复用 neko-mcp 的装配函数），
   再叠加 host 能力组 + 控制面 + 监控。
3. 用 `go list` 断言：`mcpserver` 与 `bootstrap` 的 import 里不出现 `driver`/`chat`。

验收：`dsh-mcp` 行为不变（现有 e2e 通过）；新增断言脚本进入 CI。

### 阶段 3（可选）：第二个宿主验证

只有真正接了第二个宿主（Claude Desktop / 自己写的 bot / IDE 插件），
才知道抽象是否做对了。这一阶段不做，前三个阶段的价值会打折一半。

## 7. 风险与取舍

| 风险 | 说明 | 缓解 |
|---|---|---|
| 抽象做早 | 只有一个宿主时设计「通用接口」，很可能抽象错 | 用「能力组 + 可关」而非「插件接口 + 动态加载」，后者过度设计 |
| `bootstrap` 变复杂 | 能力开关会让装配分支增多 | 用「注册函数表」而非 if-else 堆叠 |
| 现有 e2e 依赖 DSH 形态 | `cmd/astrbox-mcp` e2e 依赖 `data/` 实体 | 已改为判据「有没有角色」，可复用 |
| 双份装配漂移 | neko-mcp 与 dsh-mcp 各写一遍装配 | 抽公共 `bootstrap.NewCore(...)`，两个入口都调它 |

**不建议做的**：

- 不要引入 Go 的 `plugin` 机制（跨平台差、调试难）；
- 不要在 MCP 层做「协议适配」（MCP 本身就是协议，宿主差异在能力组这一层就够了）；
- 不要现在就把 `SessionID` 全量改名（见 §5）。

## 8. 待决策

1. **`neko-mcp` 是新入口还是把 `astrbox-mcp` 改名？**
   现在 `astrbox-mcp` 已经是不带 DSH 的入口（它没起控制面、没接 driver）。
   但它的名字是历史产品名，且只是「少装配」，不是「能力组可配」。
2. **能力组默认全开还是默认最小？**
   建议默认全开（向后兼容），`--minimal` 关掉 persona/pipeline/host。
3. **`emote_find` 算不算宿主专用？** 它读的是本机表情库（`emote_dir`），
   与 DSH 无关，但也没有第二个消费者。建议归 `persona` 组而非 `host`。
4. **控制面要不要也走 MCP 而不是 HTTP？**
   控制面是给「宿主插件」用的薄 HTTP，与 MCP 的 stdio 不冲突。建议保留 HTTP，
   但把它变成可选（`--control=off` 时不监听 socket）。
