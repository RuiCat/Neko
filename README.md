# Neko

猫娘「猫猫」角色引擎：实体状态机 + `.neko` 脚本方言 + MCP 服务。

引擎核心（实体存储、`.neko` 词法/语法/编译、状态机、注册表）全用 Go 实现，通过
[MCP](https://modelcontextprotocol.io) 暴露成工具。仓库名是 **Neko**，module 路径
`github.com/RuiCat/Neko`；部分二进制沿用历史产品名 AstrBox（`astrbox-mcp` 等），
两者不是同一个命名轴。

## 模块结构

根目录没有 `go.mod`，用 `go.work` 串联 **13 个模块**。`go build ./...` 在根目录
不可用（`./...` 只能在模块内），请用 `make build` / `make test` / `make lint`。

```
基础层（零内部依赖）
├── config/      域词汇配置（所有模块的种子）
├── embedding/   OpenAI 兼容 /v1/embeddings 客户端 + 失败分类
├── mcp/         调用框架：认证 + 授权 + 作用域 + 能力组
├── vfs/         文件系统接口 + osfs 直通实现
└── ws/          推送框架（分区 + 订阅模式 + 授权）

领域层
├── workspace/   实体工作区（shared/self 两类根）+ 记忆/任务/对话/表情
├── neko/        .neko 语言、实体、引擎、脚本、flow
├── store/       SQLite（域子表 + 双库路由）
├── persona/     记忆与人格
└── pipeline/    离线流水线：nightly / triage / repair / regression / replay

装配层
├── runtime/     服务装配：bootstrap / cli / mcpserver / push / emote …
└── cmd/         10 个二进制入口
```

实测依赖方向（`go list -deps`，无环）：

```
config ← neko ← store ← persona ← pipeline ← runtime ← cmd
            ↑        ↑          ↑
            vfs ─────┴──────────┘
workspace → vfs
mcp、embedding、ws 是横向层，不被业务模块依赖
```

## 常用命令

```bash
make build     # 产出 bin/ 下 10 个二进制
make test      # 逐模块跑测试（根目录 ./... 不可用）
make lint      # 逐模块 vet + gofmt + 模块化检查
make workspace # go work sync
make clean     # 只删 bin/；data/ 是本机运行态，永不清理
```

## 认证

只有一条路：`api_key` 表里的**哈希**换成一个 `Principal`。

```
凭据（api_key 表）→ Principal{Entity, Scopes, Tools, Admin}
                    ├→ Router.View(entity)   能看哪个库
                    └→ ScopeMiddleware       能用哪些工具
```

- 表里存 sha256，不存明文；`prefix` 只是哈希前 8 位，用来在列表里辨认。
- **连接头不参与身份判定**——实体只来自 key 的绑定。
- `Authorization: Bearer` 优先，回落 `X-Neko-Key`。
- 管理工具能管理其余 key（`Admin` + `key_` 前缀）。

建第一把凭据：

```bash
./bin/neko-mcp key -data-dir data add -name 管理 -admin -entity "角色:猫猫"
```

## 工作区：两类根

工具能碰的路径只有两处，其余一律拒绝（`data:/world.db` 直接报错）：

```
shared:/   共享文件夹（全库一份），表情库在 shared/emotes/
self:/     自己的实体工作区，按实体隔离
```

不写前缀按 `self:/` 处理。

## 跑起来

```bash
# HTTP + WS 同端口（-stateful 可切回有状态会话，默认 stateless）
./bin/neko-mcp serve --store=sqlite --data-dir ./data --scripts-dir ./scripts \
  --config ./data/config.json --transport=http --addr 0.0.0.0:9233 --emotes
```

配置文件见 [docs/config.example.json](docs/architecture/config.example.json)。

## 文档

全部文档的索引与状态（现行 / 历史）见 [docs/archive/README.md](docs/archive/README.md)。
入门三篇：

- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) — 架构与数据流
- [docs/development.md](docs/development.md) — 开发约定
- [docs/architecture/architecture-restructure.md](docs/architecture/architecture-restructure.md) — 多模块改造的完整记录

## 许可

见 [LICENSE](LICENSE)。
