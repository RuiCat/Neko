# 功能包盘点：「表情」「记忆」这类该放哪

> 回答一个具体问题：除了已分好的 7 个模块，像**表情**、**记忆**这样的功能
> 该不该各自成包？现状是混在 `runtime/` 里的。

## 1. 先纠正一个前提

排查后发现，两个例子的情况完全不同：

| | 「表情」 | 「记忆」 |
|---|---|---|
| Go 侧有独立实现吗 | **有**，`runtime/emote` 1988 行 8 文件 | **没有** |
| 它的实现是什么 | 索引、向量检索、图片构建 | 脚本层字段 + `persona/memory` 的条目池 |
| 该不该独立成包 | **应该** | **已经分散在正确的位置**，只是无独立包 |

所以「记忆」不需要新建包，需要的是确认它的三块分别在哪：

1. **字段与衰减** → `scripts/kernel/memory/`（`.neko` 脚本，不在 Go 里）
   —— `记忆.短期负荷` / `长期负荷` / `回忆强度` / `情绪印记` / `遗忘速率` 等 17 个字段
2. **条目池与召回** → `persona/memory`（`expert.go` / `recall.go` / `persistence.go`）
   —— 每个实体一个池，五个语义专家（关系/事件/自我/知识边界/…）
3. **Go 侧工具** → 目前**没有**。`runtime/mcpserver/trainingTools.go` 只引用了
   专家名字符串，没有 `memory_add` 这类工具

你在架构规划里说的「记忆、任务注册为工具」，指的是给第 2 部分补上第 3 部分，
而不是把已有的东西再拆一遍。

## 2. 「表情」为什么该独立

`runtime/emote` 是当前唯一**真正独立的功能包**：

```
build.go   435  → 从源目录构建索引（KMeans 聚类）
npz.go     421  → .npz 向量库的读写（自定义格式）
search.go  312  → 向量近邻检索
data.go    268  → 索引加载与元信息
emote.go   205  → 领域类型
client.go  132  → 对外客户端
keyword.go 127  → 关键词匹配
embedder.go 88  → 文本向量化
```

三个判断依据：

| 依据 | 情况 |
|---|---|
| 内部依赖 | **零**（不 import 任何 `github.com/RuiCat/Neko/*`） |
| 消费者 | 只有 4 处（`bootstrap`、`mcpserver/emoteTools`、`cmd/astrbox-emote`） |
| 资源性质 | GB 级二进制（`vec_db.npz`、`img/*.png`），与业务数据不同源 |

按架构规划 §5.4，它本来就该走「DB 索引 + 真实文件」的 `AssetFS` 路线，
独立成 `asset/emote` 模块能让这条边界显式化。

## 3. `runtime/` 里还有多少这种「功能包」

逐个看 `runtime/` 下 7 个子包，性质差别很大：

| 包 | 行数 | 性质 | 建议 |
|---|---|---|---|
| `mcpserver` | 2793 | **混合**：框架（`server.go` 354）+ 业务工具（2440） | 按规划拆成 `mcp` 库 + `tools/*` |
| `monitor` | 2005 | 监控面板（HTTP + WS + 前端资源） | 留 `runtime`，或独立 `ui/` 模块 |
| `emote` | 1988 | **纯功能**，零依赖 | **独立 `asset/emote` 模块** |
| `driver` | 1286 | DSH 专用客户端 | `adapter/dsh` 模块 |
| `bootstrap` | 701 | 装配 | 拆：核心装配留 runtime，DSH 部分进 adapter |
| `llm` | 254 | LLM 客户端 | 留 runtime |
| `chat` | 220 | 本地对话循环 | 留 runtime |

判断标准一句话：**「它是不是只被本仓库的装配代码使用，且有自己的数据类型？」**
是 → 独立模块；否 → 留在 runtime。

按这条：
- `emote`：满足（自己的索引/向量/检索类型）→ **独立**
- `driver`：满足（自己的会话/上下文类型），但它是宿主专用 → **adapter**
- `monitor`：满足（自己的面板/WS 类型），但它是 UI 附属 → 可独立可留
- `llm` / `chat`：不满足（只是薄客户端）→ 留

## 4. 建议的目标形态

```
asset/
└── emote/          module  表情库：索引、向量检索、构建      （≈1988）
adapter/
└── dsh/            module  DSH 适配：driver + 控制面         （≈1286）
runtime/
├── bootstrap/             装配                               （≈701，拆后更小）
├── mcpserver/             框架 + 工具（待拆）
├── monitor/               监控面板                           （≈2005）
├── llm/ chat/             薄客户端                           （≈474）
```

`go.work` 从 8 项变成 10 项：加 `asset`、`adapter`。

依赖方向仍然单向：

```
config ← neko ← store ← persona ← pipeline ← asset ← adapter ← runtime ← cmd
```

注意 `asset` 与 `adapter` 之间没有依赖，可以并列插在 `pipeline` 之后。

## 5. 什么时候做

这两个包的独立**不阻塞**架构主线的任何一步，可以延后：

| 动作 | 依赖 | 优先级 |
|---|---|---|
| `asset/emote` 独立 | 无，纯移动 | 低（随时可做，10 分钟） |
| `adapter/dsh` 独立 | 需要先确认 `driver` 与 `bootstrap` 的拆分点 | 中（和阶段 6 主程序装配一起做） |
| 记忆注册为工具 | 需要 `tool` 层（阶段 4）与实体库（阶段 2-3） | 中（阶段 6） |

**我的判断**：现在做 `asset/emote` 独立只有形式价值（它已经在正确的模块里，
只是位置在 `runtime` 下）；真正有价值的是把 `runtime/mcpserver` 的框架与业务分开——
那才是「表情工具 / 记忆工具」能各自成为独立包的**前提**。

## 6. 如果「记忆」要成为独立包，需要什么

按你的目标（「记忆注册为工具，在数据库里操作」），它需要的不是「拆包」而是**新建**：

```go
// memory 包（新增）
type Store interface {                 // 走实体库，不碰文件
    Remember(ctx context.Context, entityID string, item Item) error
    Recall(ctx context.Context, entityID string, query string, limit int) ([]Item, error)
    Forget(ctx context.Context, entityID string, id string) error
}

type Item struct {
    ID      string
    Kind    string    // 关系 / 事件 / 自我 / 知识边界
    Text    string
    Weight  int
    Created time.Time
}
```

它与现有 `persona/memory` 的关系：`expert` 是「带专家池的召回」，
`memory` 是「带持久化的条目账本」。两者**可以合并**（把 `expert/recall.go`
的召回逻辑作为 `memory` 的一种检索策略），也可以**并存**（`expert` 面向补偿包，
`memory` 面向工具调用）。

这需要你先决定：**记忆是一个独立子系统，还是专家池的一部分？**
- 合并 → `persona/memory` 改名 `memory`，加持久化接口
- 并存 → 新增 `memory` 模块，`expert` 保留

我倾向合并：现在 `expert` 已经做了条目池、召回、持久化三件事，
再加一套 `memory` 会有两份几乎相同的表结构和召回逻辑。
