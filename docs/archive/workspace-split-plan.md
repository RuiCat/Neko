# 多模块工作区拆分规划

> ⚠️ **已被取代**：本文的结论并入 [architecture-restructure.md](../architecture/architecture-restructure.md)。
> 保留为过程记录（分层与解耦的推导过程）。


> 状态：**规划稿（未实施）**。目标是把当前「单模块 + 37 个 internal 包 + 10 个 cmd」的仓库
> 按职责拆成若干子项目目录，并用 Go 1.18+ 的 workspace（`go.work`）把它们串起来。

## 1. 现状

| 项 | 数值 |
|---|---|
| 模块 | 单模块 `github.com/RuiCat/Neko` |
| Go 版本 | `go 1.25.0` |
| `internal/` 包 | 37 个（含子包共 47 个 import path） |
| `cmd/` 二进制 | 10 个 |
| Go 文件 / 行数 | 460 / 66427 |
| 外部依赖 | 仅 2 个直接依赖（`coder/websocket`、`modelcontextprotocol/go-sdk`） |
| CI | 无 |

现在的「分离」只靠两个约定：

1. `internal/` 让外部无法 import（对**模块外**有效，模块内无约束）；
2. `docs/ARCHITECTURE.md` 里写的依赖方向，靠人守。

两者都不是编译器强制的。

## 2. 「项目」指什么

当前 `cmd/` 下 10 个二进制并不是 10 个项目，它们共享同一套实现。按职责归并，
真正的产品面只有 4 类（外加数据）：

| 项目 | 是什么 | 消费者 |
|---|---|---|
| **kernel** | `.neko` 语言实现 + 实体模型 + 状态机 + 注册表 | 其余全部 |
| **persona** | 人格补偿：门控 → 专家 → 补偿包 | runtime、pipeline |
| **pipeline** | 离线：夜间衰减、分类、修复、回归、回放、指标 | runtime（bootstrap 挂定时器） |
| **runtime** | 装配与服务：MCP 服务、控制面、监控面板、会话驱动、表情、聊天 | `cmd/*` |

## 3. 包归属（完整表）

### kernel —— 语言与引擎

```
config  entity  neko  compiler  engine  function  events
hardstate  journal  observation  registry  diagnostics  flow  testutil
```

规模：实现 20436 行 / 测试 12341 行 / 14 包。

`kernel` 内部依赖深度只有 5 层（`neko`/`entity`/`config` 打底，`engine` 居中，
`registry`/`observation` 收口），包级边界已经清晰，**不建议再拆子模块**——
模块粒度应该比包粒度粗，再切只会让 import path 变长而收益递减。

### persona —— 人格补偿

```
learn/mlp  learn/samples  gate  blackboard  expert  compensation
```

规模：实现 2405 / 测试 1477 / 5 包。

这一组是**横切关注点**：`chat`、`control`、`monitor`、`replay`、`triage`、`bootstrap`
都要用 `compensation`。把它单独成模块，是为了让「谁都能依赖它、它只依赖 kernel」
这条约束变成编译期事实。

### pipeline —— 离线流水线

```
nightly  triage  repair  regression  replay  metrics  annotations  referenceset  candidates
```

规模：实现 1551 / 测试 911 / 9 包。

注意 `annotations`、`referenceset`、`candidates` 现在是通用设施的样子（无内部依赖），
但真实消费者只有流水线（外加 `control/ops` 用 `candidates`）。按**实际消费者**归到
pipeline，而不是留在 kernel 当无人使用的公共设施。

### runtime —— 装配与服务

```
bootstrap  mcpserver  control  control/ops  monitor  monitor/api  monitor/ws
driver  emote  chat  llm
```

规模：实现 11900 / 测试 9026 / 11 包。

`driver`、`emote`、`llm` 目前是叶子包（无内部依赖），本可以各自独立成模块，
但它们只被 runtime 用、没有第二个消费者，先留在 runtime 里（见 §8 待决策）。

### 应用层 —— 二进制

```
cmd/astrbox-mcp  cmd/dsh-mcp  cmd/neko-chat  cmd/neko-context  cmd/neko-data
cmd/astrbox-emote  cmd/astrbox-metrics  cmd/astrbox-nightly
cmd/astrbox-replay  cmd/astrbox-train
```

## 4. 依赖方向已证实单向

用 `go list` 导出真实 import 图后按上面四组归并，组间边只有这些：

```
runtime  → pipeline   (4 条：bootstrap→nightly, bootstrap→repair,
                              control/ops→regression, control/ops→repair)
runtime  → persona    (17 条)
runtime  → kernel     (45 条)
pipeline → persona    (5 条：nightly→expert, replay→compensation/gate, triage→compensation)
pipeline → kernel     (13 条)
persona  → kernel     (3 条：blackboard→hardstate, compensation→hardstate/journal)
```

**没有任何反向边**，所以四模块切分不存在循环依赖。分层是：

```
runtime
  ↑
pipeline
  ↑
persona
  ↑
kernel
```

一个容易误判的点：`bootstrap`（runtime）→ `nightly`（pipeline）→ `triage` → `compensation`
看起来像环，但 `compensation` 已归入 persona，而 pipeline→persona 是单向的，
所以 `runtime → pipeline → persona → kernel` 一路向下，不构成环。

## 5. 关键约束：`internal/` 跨模块失效

这是整个拆分里最容易踩的坑：

> Go 的 `internal` 规则是「只有 parent 目录树下的包能 import」。一旦 `kernel` 成为独立模块，
> `kernel/neko/entity` 就**无法**被 `runtime` 模块 import，即使写了
> `require github.com/RuiCat/Neko/kernel` 也不行。

所以拆模块**必须同时**把 `internal/xxx` 改名为平级目录 `kernel/xxx`。
好处是「谁能 import 我」的判据从「目录树位置」变成「模块边界」，更明确；
代价是失去了 `internal` 那层「外人别碰」的保护——但那层保护本来就是给模块外看的，
模块内一直是开放的。

不拆模块、只分目录的话，`internal/` 可以保留。

## 6. 目标目录结构

```
Neko/
├── go.work                      Go 1.25 workspace
├── Makefile                     多模块构建入口
├── kernel/
│   ├── go.mod                   module github.com/RuiCat/Neko/kernel
│   ├── config/  entity/  neko/  compiler/  engine/  function/
│   ├── events/  hardstate/  journal/  observation/  registry/
│   ├── diagnostics/  flow/  testutil/
│   └── scripts-layers 相关说明见 docs/
├── persona/
│   ├── go.mod                   module github.com/RuiCat/Neko/persona
│   └── learn/  gate/  blackboard/  expert/  compensation/
├── pipeline/
│   ├── go.mod                   module github.com/RuiCat/Neko/pipeline
│   └── nightly/  triage/  repair/  regression/  replay/  metrics/
│       annotations/  referenceset/  candidates/
├── runtime/
│   ├── go.mod                   module github.com/RuiCat/Neko/runtime
│   └── bootstrap/  mcpserver/  control/  monitor/  driver/  emote/  chat/  llm/
├── app/                         或保留 cmd/
│   ├── go.mod                   module github.com/RuiCat/Neko/app
│   └── astrbox-mcp/  dsh-mcp/  neko-chat/  ...
├── scripts/                     .neko 脚本（数据，不进模块）
├── data/                        运行数据（gitignored）
├── plugins/                     DSH 插件（JS，独立生态）
├── design/  docs/  tools/
```

`go.work`：

```go
go 1.25.0

use (
    ./kernel
    ./persona
    ./pipeline
    ./runtime
    ./app
)
```

`app/go.mod` 对四个模块用 `require` + `replace ../xxx`（或依赖 workspace 的隐式解析）。

## 7. 迁移步骤

### 阶段 0：边界体检（不改目录）

目标：确认「边界真的是干净的」，为后续拆分提供保险。

1. 把 §4 的四组归属写成 `tools/checkLayers.sh`：用 `go list -f '{{.ImportPath}}|{{join .Imports ","}}'`
   导出图，断言「低层不得引用高层」。
2. 跑现有全量测试，确认当前无违规。
3. 把 `docs/ARCHITECTURE.md` 的依赖图更新成四层版本。

验收：脚本退出码 0；`go test ./...` 全绿。

> 这一步就算最终决定不拆模块也值得做——它把「靠人守」变成「可自动检查」。

### 阶段 1：目录分组（不拆模块）

目标：让目录结构反映产品面，但仍是单模块。

1. `git mv internal/{config,entity,...} kernel/`（14 个）
2. `git mv internal/{learn,gate,...} persona/`
3. `git mv internal/{nightly,...} pipeline/`
4. `git mv internal/{bootstrap,...} runtime/`
5. 全量替换 import path：`github.com/RuiCat/Neko/internal/X` → `github.com/RuiCat/Neko/{组}/X`
6. 更新 `Makefile` 的 `GO_SOURCES`（现在是 `find cmd internal -name '*.go'`）

验收：`go build ./...` + `go test ./...` 全绿；10 个二进制都能产出。

这一步是纯移动，`git mv` + `sed` 即可，`git log --follow` 仍可追踪历史。

**实际改动量（已统计）**：

| 项 | 数量 |
|---|---|
| 需要改 import 的 `.go` 文件 | 262 |
| 需要改的 import 行 | 568 |
| 需要同步的文档行（`docs/*.md` + README） | 213 |

替换是机械的：把 `github.com/RuiCat/Neko/internal/X` 按 §3 的归属表映射到
`github.com/RuiCat/Neko/{组}/X`。建议用一个脚本一次跑完，再 `goimports -w` 收尾。

### 阶段 2：拆 kernel 为独立模块

目标：验证 go.work 机制，同时切出最有复用价值的部分。

1. 建 `kernel/go.mod`，`module github.com/RuiCat/Neko/kernel`
2. 根 `go.mod` 加 `require github.com/RuiCat/Neko/kernel v0.0.0` + `replace => ./kernel`
3. 建 `go.work`，把两个模块都 `use` 进来
4. 修 `Makefile`：`GOCACHE` 等已有，新增 `go work sync`
5. 跑全量测试

验收：`go build ./kernel/... ./internal/... ./cmd/...` 全绿；`go work sync` 无冲突。

### 阶段 3：拆 persona + pipeline

沿用阶段 2 的模式。因为 §4 证实无环，两个模块可以并行落地。

验收：同上；额外断言「pipeline 不 import runtime」（由阶段 0 的脚本覆盖）。

### 阶段 4：拆 runtime + app

1. `runtime/go.mod`
2. `cmd/` → `app/`（或保留 `cmd/` 作为 app 模块的子目录）
3. 根目录 `go.mod` 删除或退化为「只放 go.work 的伞」——**注意**：如果根目录没有 `go.mod`，
   `go build ./...` 在根目录会报错，Makefile 必须改成显式路径列表

验收：10 个二进制可产出；`plugins/dsh-mcp-client` 里默认路径
`~/.dsh-neko/Neko/bin/dsh-mcp` 不受影响（产物位置不变，仍是 `bin/`）。

## 8. 代价与收益（诚实评估）

### 收益

1. **边界从约定变事实**：kernel 不可能偷偷 import runtime，违反会编译失败。
2. **kernel 可独立复用**：`.neko` 语言 + 引擎本身有独立价值，能 `go get` 给别的项目。
3. **构建/测试可局部化**：只改 pipeline 时不必担心动到 runtime 的编译单元
   （Go 的增量缓存已经解决了大部分，收益中等）。
4. **目录即文档**：新人一眼看出产品面，而不是在 37 个 `internal/xxx` 里找线索。

### 代价

1. **`internal/` 失效**，必须改名（见 §5），改动面 460 个文件。
2. **`go build ./...` 语义变化**：根目录不再是单一模块，Makefile / 文档 / 习惯都要改。
3. **版本管理**：模块间用 `replace` + workspace 只在本地有效；一旦要给别人 `go get`，
   就得打 tag（`kernel/v0.1.0` 之类）并维护版本约束。这是持续的维护成本。
4. **CI 缺失的放大效应**：当前没有 CI，拆模块后「哪个模块挂了」需要更细的流水线。
   建议**先补 CI 再拆**。
5. **git blame / PR review**：纯移动的大 commit 会淹没在历史里，需要 `--follow` 才能追踪。

### 判断

如果目标只是「目录更清晰」，**阶段 0 + 阶段 1 就能拿到 80% 的收益**，
且风险极低（纯移动，单模块不变）。

真正的模块化收益集中在两点：kernel 能被外部复用、边界由编译器强制。
如果这两点对你没价值（比如 kernel 永远只服务本仓库、单人开发），
阶段 2–4 的成本可能高于收益。

## 9. 风险与回滚

| 风险 | 缓解 |
|---|---|
| 一次性大改引入错误 | 阶段 1 只做 `git mv` + import 替换，不改逻辑；逐阶段 `go test ./...` |
| 中途某个阶段不可编译 | 每个阶段结束时必须是绿的，否则不进入下一阶段 |
| `replace` 路径写错导致用到旧副本 | `go work sync` + `go list -m all` 核对实际解析位置 |
| 插件默认路径失效 | 产物仍在 `bin/`，路径不变；但需确认 `Makefile` 产出目录未改 |
| 历史难追踪 | `git mv` 保留 rename 检测；大迁移单独一个 commit，不加逻辑改动 |

回滚：每个阶段一个 commit，`git revert` 即可。阶段 1 的移动是可逆的纯操作。

## 10. 待决策

1. **要不要拆模块，还是只分目录？** 取决于 kernel 是否需要被外部复用。
2. **`cmd/` 还是 `app/`？** 拆模块后 `cmd` 不再是 Go 惯用位置（`cmd` 通常指「同模块的二进制」）。
3. **`driver` / `emote` / `llm` 是否独立成模块？** 现在各自无内部依赖、只有一个消费者，
   独立后 import path 变长、收益不明显。建议留在 runtime。
4. **`flow` 归哪一组？** 它是最大的包（4885 行），已经核实**只被 `mcpserver` 用**
   （58 处内部自引用 + 6 处外部引用）。语义上是「流量抽取/结算」，
   既像 kernel 又像 pipeline。当前规划归 kernel，若将来要独立跑离线任务应移到 pipeline；
   也可以考虑跟着它的唯一消费者进 runtime。
5. **CI 先补还是后补？** 建议先补（阶段 0 一起做），否则拆完更难定位问题。
