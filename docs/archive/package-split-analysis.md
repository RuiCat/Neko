# 子包拆分分析

> 面向 `architecture-restructure.md` 的落地分析：现有 37 个包 → 目标 9 个模块，
> 每个模块内部怎么划子包、哪些文件该动、哪些是硬骨头。
>
> **状态（2026-12-07）**：§4「目标包结构」的**第一层已实施**——37 个包已按
> `config` / `neko` / `store` / `persona` / `pipeline` / `runtime` / `cmd` 分组，
> 并用 `go.work` 串成 8 个模块，`make build` 与 `make test` 全绿。
> 模块**内部**的子包细分（`engine/condition`、`function/parse` 等）尚未实施，
> 当前每个模块内部仍是原来的包粒度。

## 1. 现状规模

| 包 | 实现行 | 测试行 | 文件 | 导出符号 |
|---|---|---|---|---|
| `flow` | 4885 | 2103 | 6 子包 | 30 |
| `function` | 3524 | 2102 | 15 | 39 |
| `engine` | 3336 | 2650 | 16 | **111** |
| `mcpserver` | 2793 | 4521 | 20 | 59 |
| `control` | 2653 | 2860 | 22 | 94 |
| `neko` | 2089 | 2487 | 9 | 49 |
| `monitor` | 2005 | — | 4 | 21 |
| `emote` | 1988 | — | 8 | 61 |
| `entity` | 1723 | 1900 | 6 | 56 |
| `driver` | 1286 | 1385 | 7 | 55 |
| `registry` | 1240 | 1520 | 5 | 64 |
| `sessionboard` | 1190 | 1186 | 7 | 49 |
| `observation` | 866 | 1100 | 6 | 53 |
| `compiler` | 797 | 837 | 4 | 26 |
| `gate` | 780 | 946 | 5 | 46 |
| `expert` | 704 | 700 | 5 | 40 |
| `bootstrap` | 701 | — | 4 | 25 |
| `learn` | 588 | — | 4 | — |
| `events` | 483 | 560 | 3 | 35 |
| `diagnostics` | 418 | 450 | 3 | 35 |
| `journal` | 412 | 480 | 4 | 24 |
| `hardstate` | 357 | 520 | 4 | 26 |
| `metrics` | 324 | — | 2 | — |
| `repair` | 297 | — | 3 | — |

合计：实现约 36k 行、测试约 28k 行。

## 2. 三个「拆不动」的信号

判断一个包该不该继续拆，看三个指标。任何一项突出就该动手：

| 信号 | 阈值 | 命中 |
|---|---|---|
| 单包实现 > 1500 行 | — | `flow` `function` `engine` `mcpserver` `control` `neko` `monitor` `emote` `entity` |
| 导出符号 > 50 | — | `engine`(111) `control`(94) `registry`(64) `emote`(61) `mcpserver`(59) `entity`(56) `driver`(55) `observation`(53) |
| 文件 > 12 | — | `engine`(16) `function`(15) `mcpserver`(20) `control`(22) |

其中 **`engine` 的 111 个导出符号**是最突出的问题：它同时承担了
「条件求值」「效果应用」「值运算」「规则 CRUD」「Tick 调度」「冲突仲裁」「场景同步」
七件事，全部平铺在一个包里。

## 3. 逐包分析

### 3.1 `engine`（3336 行 / 111 导出）—— 最该拆

| 文件 | 行 | 职责 | 建议子包 |
|---|---|---|---|
| `conditions.go` | 534 | 条件表达式编译与求值 | `engine/condition` |
| `ops.go` | 487 | 动作 op 应用、拼接表达式 | `engine/effect` |
| `effects.go` | 228 | 文本效果解析与应用 | `engine/effect` |
| `assign.go` | 77 | 赋值语义 | `engine/effect` |
| `arithmetic.go` | 215 | 数值运算与类型转换 | `engine/value` |
| `resolver.go` | 225 | 路径解析、clamp | `engine/value` |
| `funcCall.go` | 273 | 函数调用桥接 | `engine/effect` |
| `engine.go` | 605 | Tick 主循环、规则集合 | `engine/tick` |
| `rule.go` | 117 | Rule/Branch/Op 定义 | `engine`（根，只放类型） |
| `conflict.go` | 114 | 冲突收集 | `engine/tick` |
| `judge.go` | 107 | 判定辅助 | `engine/tick` |
| `sceneOccupancy.go` | 93 | 在场同步 | `engine/scene` |
| `sceneOps.go` | 63 | 场景目标解析 | `engine/scene` |
| `stateLogger.go` | 89 | 状态日志（写文件！） | 移出到 `store`/主程序 |
| `decisionLog.go` | 80 | 决策日志（写文件！） | 移出到 `store`/主程序 |

拆后：`engine`(根 ~200) + `engine/condition`(540) + `engine/effect`(1060)
+ `engine/value`(440) + `engine/tick`(830) + `engine/scene`(160)。

顺带解决两处文件 I/O：`stateLogger.go` / `decisionLog.go` 都是写日志文件，
移到 `store` 或主程序，`engine` 就变成纯内存。

### 3.2 `function`（3524 行 / 15 文件）—— 可按编译期/运行期拆

| 文件 | 行 | 阶段 |
|---|---|---|
| `lexer.go` `parser.go` `parserExpr.go` `ast.go` `errors.go` | 1251 | 编译期 |
| `eval.go` `exec.go` `executor.go` `valueOps.go` `strictOps.go` | 1365 | 运行期 |
| `methods*.go` `builtins.go` | 1067 | 运行期内置库 |

建议：`function/parse`（编译期）+ `function/exec`（运行期）+ `function/builtin`（内置库）。

注意 `methodsText.go`(387) + `methods.go`(353) + `methodsFormat.go`(176) 是纯内置函数，
与执行器无耦合，单独成包后可以被其他模块复用（比如 VFS 的路径处理）。

### 3.3 `neko`（2089 行 / 9 文件）—— 已基本合理，建议改名

文件构成已经按职责分好了（`lexer` / `parser` / `parserRule` / `parserMulti` / `runeText`）。
唯一问题：包名 `neko` 与模块名 `neko` 重名，会造成 import 路径奇怪。

建议拆成 `neko/lang`（scan + AST + 基础解析）与
`neko/lang/rule`（`parserRule.go` 484 + `parserMulti.go` 389 —— 规则与多分支解析）。
后者近 900 行、只被 `compiler` 用，独立后边界更清楚。

### 3.4 `flow`（4885 行 / 6 子包）—— 已经拆好，但定位要明确

子包规模：`extract` 2022、`host` 973、`settle` 875、`condition` 571、`step` 242、`spec` 202。

问题不是「要不要再拆」，而是**它属于哪一层**：

- `flow/extract` 是**离线语料抽取**（读文件、写产物），属于 pipeline 而非 kernel；
- `flow/host` / `flow/settle` / `flow/step` 是**运行期结算**，被 `mcpserver` 调用，属于 kernel。

建议：`flow/extract` 单独成模块（离线工具），其余留在 `neko/flow`。
这能把 2022 行（最大的一个子包）挪出 kernel。

### 3.5 `mcpserver`（2793 行 / 20 文件 / 59 导出）—— 框架与业务必须分开

| 文件 | 行 | 归属 |
|---|---|---|
| `server.go` | 354 | **框架**（注册面） |
| `runTick.go` `snapshot.go` `entityOps.go` `stateTools.go` `worldClock.go` `worldClockTool.go` `observations.go` `observationTool.go` `publish.go` `tickJournal.go` `eventKind.go` | 1269 | **业务工具** |
| `trainingTools.go` `flowRunTool.go` `diagnosticsTools.go` `opsTools.go` `scriptTools.go` `scriptFileTools.go` `contextTools.go` `emoteTools.go` | 1170 | **业务工具**（分属不同能力组） |

拆分建议：

```
mcp/server.go          框架：注册面 + 认证钩子 + 连接注册表
tools/entity/          entityOps, stateTools, snapshot
tools/tick/            runTick, worldClock, tickJournal
tools/observation/     observations, observationTool, publish, eventKind
tools/script/          scriptTools, scriptFileTools
tools/persona/         trainingTools
tools/pipeline/        flowRunTool, diagnosticsTools, opsTools
tools/host/            contextTools, emoteTools
```

注意 `mcpserver` 的**测试有 4521 行**（比实现还多），拆分时测试要跟着走，
否则会出现「框架测试里 import 业务包」的反向依赖。

### 3.6 `control`（2653 行 / 22 文件 / 94 导出）—— 是一堆 HTTP handler 的集合

22 个文件每个 33–239 行，逐个都是独立 handler。它的问题不是「拆」，而是**该不该存在**：
按新架构，控制面的能力应当由 `mcp` + `ws` 两个传输承载，`control` 的角色需要重新定义。

短期建议：按能力组拆到 `neko-mcp/control/` 下（不独立成模块），
等 `ws` 库成形后评估是否整个删除。

### 3.7 其余包

| 包 | 行 | 建议 |
|---|---|---|
| `emote` | 1988 | 独立模块 `asset/emote`（61 导出、GB 级资源，天然独立） |
| `driver` | 1286 | `adapter/dsh`（DSH 专用，不进主程序核心） |
| `registry` | 1240 | `neko/script`（脚本应用/重放） |
| `sessionboard` | 1190 | `store/sessionboard`（是存储，不是领域） |
| `observation` | 866 | `neko/observation`（被 engine 依赖，靠上） |
| `compiler` | 797 | 合并进 `neko/lang`（只有 4 文件、26 导出） |
| `gate` / `expert` / `learn` | 2072 | `persona` 模块（已确认单向依赖 kernel） |
| `bootstrap` | 701 | 拆成 `neko-mcp` 的装配 + `runtime` 的可复用部分 |
| `journal` / `hardstate` | 769 | `store`（持久化） |
| `diagnostics` | 418 | `neko/diagnostics` |
| `metrics` / `repair` | 621 | `pipeline` 模块 |

## 4. 目标包结构

```
neko/                          领域库
├── lang/                      neko(9) + compiler(4)        ≈ 2886
│   └── rule/                  parserRule + parserMulti     ≈ 873
├── entity/                    entity(6 减去 store.go)      ≈ 1118
├── engine/                    engine 根（类型）             ≈ 200
│   ├── condition/             conditions.go                ≈ 534
│   ├── effect/                ops+effects+assign+funcCall  ≈ 1065
│   ├── value/                 arithmetic+resolver          ≈ 440
│   ├── tick/                  engine.go+conflict+judge     ≈ 826
│   └── scene/                 sceneOccupancy+sceneOps      ≈ 156
├── function/                  function 根                  ≈ 200
│   ├── parse/                 lexer+parser+ast             ≈ 1251
│   ├── exec/                  eval+exec+executor           ≈ 1365
│   └── builtin/               methods*+builtins            ≈ 1067
├── events/                    events(3)                    ≈ 483
├── script/                    registry(5)                  ≈ 1240
├── observation/               observation(6)               ≈ 866
├── diagnostics/               diagnostics(3)               ≈ 418
└── flow/                      condition+host+settle+step+spec ≈ 2863

store/                         持久化库
├── sqlite/                    新增
├── vfs/                       新增
├── router/                    新增（View = 实体库 ⊕ 全局库）
├── sessionboard/              sessionboard(7)              ≈ 1190
└── persistence/               hardstate+journal            ≈ 769

tool/                          工具接口库
mcp/                           传输库（stdio/http）
ws/                            传输库（websocket）

persona/                       persona 模块                  ≈ 2072
pipeline/                      pipeline 模块                 ≈ 621 + flow/extract(2022)
asset/emote/                   资源模块                      ≈ 1988
adapter/dsh/                   DSH 适配                      ≈ 1286
neko-mcp/                      主程序（装配 + 业务工具 + control）
```

## 5. 拆分顺序建议

按「收益/风险」排序，前四步风险低、收益直接：

| 序 | 动作 | 风险 | 收益 |
|---|---|---|---|
| 1 | `flow/extract` 移出 kernel | 低（无反向依赖） | kernel 瘦身 2022 行 |
| 2 | `engine` 拆 6 个子包 | 中（111 导出要重新分配） | 消除最大单包 |
| 3 | `mcpserver` 框架/业务分离 | 中（测试跟着走） | 框架可复用 |
| 4 | `function` 按阶段拆 | 低（文件已分层） | 内置库可复用 |
| 5 | `emote` / `driver` 独立成模块 | 低（无消费者耦合） | 主程序收窄 |
| 6 | `store` 抽象（接口提取） | 中（33 处签名） | 数据库化的前提 |

**不建议先做的**：`control` 的处置。它现在有 22 个 handler、2860 行测试，
在 `ws` 库成形前动它等于盲改。

## 6. 拆分时的三个陷阱

1. **测试反向依赖**：`mcpserver` 测试（4521 行）import 了大量业务包。
   拆框架时若把测试留在框架包，会立刻形成「框架测试依赖业务」的坏结构。
   **拆之前先按文件把测试也分好类**。

2. **导出符号跨包**：`engine` 的 111 个导出被 10 个包使用。拆成 6 个子包后，
   原来的 `engine.Rule` 可能要变成 `engine.Rule` + `engine/tick.Rule` 两个不同身份。
   **先统计「谁 import 了 engine 的哪些符号」再决定每个符号归哪个子包**。

3. **`entity` 的 `store.go`（605 行）同时含内存结构与持久化**。
   数据库化时它要一分为二：实体模型留 `neko/entity`，持久化进 `store`。
   这是唯一「拆包同时改行为」的地方，要单独一个阶段。

## 7. 与架构文档的阶段对应

`architecture-restructure.md` 的阶段 0–7 是**纵向**（接口 → 实现 → 框架）。
本文是**横向**（包内部怎么切）。两者的交叉点：

- 阶段 0（`vfs.FS` 接口）需要先知道「哪些包会实现它」→ 本文 §3.1 的
  `stateLogger`/`decisionLog` 与 §3.4 的 `flow/extract` 就是第一批。
- 阶段 4（拆 `mcp` 库）依赖本文 §3.5 的 `mcpserver` 框架/业务分离。
- 阶段 5（拆 `ws` 库）依赖 §3.6 对 `control` 的处置决定。

建议执行顺序：**本文第 1–4 步（纯包拆分，行为不变）→ 架构文档阶段 0–1（VFS 接口）
→ 架构文档阶段 2–3（数据库）→ 阶段 4–6（传输库与主程序）**。
