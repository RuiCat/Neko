# AstrBox

猫娘「猫猫」角色引擎：实体状态机 + `.neko` 脚本方言 + MCP 服务。

本仓库是原 AstrBot Python 插件的 **Go 重写版**：引擎核心（实体存储、`.neko` 词法/语法/编译、状态机、注册表）用 Go 实现，通过 [MCP](https://modelcontextprotocol.io) 暴露工具，不再依赖 AstrBot 运行时。原 Python 实现完整保留在 `legacy/python-astrbox/` 作为只读参考。

> 仓库名是 **Neko**，Go module 路径为 `github.com/RuiCat/Neko`；二进制与 DSH 插件沿用历史产品名 AstrBox（`astrbox-mcp`、`dsh-mcp`、`dsh-astrbox`），两者不是同一个命名轴。

## 模块结构（go.work）

根目录没有 `go.mod`，而是用 `go.work` 串联 8 个模块。**`go build ./...` 在根目录不可用**
（`./...` 必须在某个模块内），请用 `make build` / `make test`，或对单个模块跑 `go test ./neko/...`。

```text
go.work
├── config/     域词汇配置（所有模块的种子）
├── mcp/        MCP 框架层：能力组注册 + 结果约定（零业务依赖）
├── vfs/        文件系统接口 + osfs 直通实现（去文件化的接缝）
├── ws/         推送库：脚本状态与变更，按分区（实体）分发
├── neko/       领域层：.neko 语言、实体、引擎、脚本、flow
├── store/      持久化：hardstate / journal / sessionboard
├── persona/    人格补偿与记忆：gate / memory / learn / blackboard / compensation
├── pipeline/   离线流水线：nightly / triage / repair / regression / replay
├── runtime/    装配与服务：bootstrap / mcpserver / control / monitor / driver
├── cmd/        10 个二进制入口
└── internal/   仅剩 testutil（测试辅助）
```

依赖方向单向：`config ← neko ← store ← persona ← pipeline ← runtime ← cmd`
`mcp` 是横向框架层，不依赖任何业务模块，只被 `runtime` 依赖。
（方向从右到左依赖，无环；实测于 `go list`）。

常用命令：

```bash
make build        # 产出 bin/ 下 10 个二进制
make test         # 逐模块跑测试（根目录 ./... 不可用）
make lint         # 逐模块 vet + gofmt 检查
make workspace    # go work sync
```

## 仓库布局

| 路径 | 内容 |
|---|---|
| `cmd/astrbox-mcp/` | MCP 服务入口（stdio / HTTP） |
| `neko/lang/` | `.neko` 词法分析、语法分析、AST |
| `neko/compile/` | AST → 模板 / 规则 / 函数 / 事件 |
| `neko/script/` | 脚本注册表：增量应用、引用计数、重启重放 |
| `neko/entity/` | 实体模型、模板继承、路径解析、持久化 |
| `neko/engine/` | 条件求值、效果应用、状态机 Tick、冲突 |
| `neko/function/` | `@函数` 解释器（变量/分支/循环/实体读写） |
| `neko/events/` | 字段变化 → `@事件` → `@函数` 的桥接与事件总线 |
| `config/` | 基础配置层：状态词汇、全局实体、默认场景/事件字段/分类字段、HTTP token |
| `neko/diagnostics/` | 诊断环形存储：脚本/tick/校验告警的去重与作用域查询 |
| `runtime/mcpserver/` | MCP 工具注册与处理器 |
| `data/` | **本地运行数据（不进版本库）**：`entities.json`（环境实体）、`user/entities.json`（NPC）、`scripts.json`、`templates/`、`archives/`、`logs/`、`emotes/`（表情库，路径见 `docs/config.md` 的 `emote_dir`） |
| `scripts/` | `.neko` 脚本源文件：手写按 `core/behavior/rules/scene/r18/meta/` 归档；机器生成放 `generated/{auto,derive,repair}/`；工具放 `tools/`。未注册的旧副本归档在 `archive/scripts-orphans/`（不在 `scripts/` 下，不参与引导） |
| `legacy/python-astrbox/` | 原 Python 实现（冻结参考，不参与构建） |
| `docs/` | 架构、脚本语言、MCP 工具、迁移对照、开发说明 |
| `runs/astrbox-go/` | 本次迁移的范围与验证证据 |

## 快速开始

```bash
make build                      # 产物: bin/astrbox-mcp + bin/dsh-mcp
make test                       # 全量 Go 测试
./bin/astrbox-mcp -data-dir data -scripts-dir scripts          # stdio MCP 服务
./bin/astrbox-mcp -data-dir data -scripts-dir scripts -config config.json
./bin/astrbox-mcp -data-dir data -scripts-dir scripts -transport http -addr 127.0.0.1:8765
```

配置层默认读当前目录的 `config.json`（缺失即用默认词汇），见 [docs/config.md](docs/config.md)。

MCP 客户端（stdio）配置示例：

```json
{
  "mcpServers": {
    "astrbox": {
      "command": "/path/to/Neko/bin/astrbox-mcp",
      "args": ["-data-dir", "/path/to/Neko/data", "-scripts-dir", "/path/to/Neko/scripts"]
    }
  }
}
```

工具清单与参数见 [docs/mcp-tools.md](docs/mcp-tools.md)。

## 数据兼容性

- `data/entities.json`、`data/templates/*.json`、`data/scripts.json`、`scripts/*.neko` 格式与 Python 版一致（Python 版把这些放在同一目录，Go 版拆成数据与脚本两处）。
- `data/` 是本地运行状态，已加入 `.gitignore`；注册表缺失时启动会从 `scripts/*.neko` 自动引导注册（`BootstrapFromSources`）。
- 启动时按 `data/scripts.json` 的条目从 `scripts/*.neko` 重放（replay）全部脚本，恢复规则、函数与事件到内存；字段注解（`@事件`）在写入时触发对应 `@函数`。
- **规则 id 与 Python 一致**：Go 复刻了 Python 的 canonical repr（含自动兜底分支的 `then: []`），186 个脚本逐 id 比对通过。只读启动不写 `scripts.json`；显式 apply/remove 落盘时 id 也不变。

## 验证

```bash
make test        # 单元 + 集成测试（真实数据：186 脚本重放、1808 条规则、Tick）
make lint        # go vet + gofmt 检查
```

迁移完整度、与 Python 的逐项对照和已知缺口见 [docs/parity.md](docs/parity.md)。

## 文档

- [架构](docs/ARCHITECTURE.md)
- [.neko 脚本语言](docs/neko-script.md)
- [MCP 工具参考](docs/mcp-tools.md)
- [基础配置层](docs/config.md)
- [与 Python 版对照](docs/parity.md)
- [开发与测试](docs/development.md)
- [DSH 插件安装与验证](docs/dsh-plugin.md)
- [DSH 上下文驱动](docs/contexts.md)
- [L12 内心层（情感/人设/九型人格）](docs/inner-layers.md)
