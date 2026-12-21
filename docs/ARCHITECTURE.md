# 架构

## 总览

```
cmd/neko-mcp（及 9 个其它入口）
      │
      ▼
runtime/bootstrap ──► store/router ──► store/sqlite（world.db + 每实体一库）
      │                    │
      │                    └──► vfs（osfs 实现，工作区与共享区）
      ▼
runtime/mcpserver ──► mcp（认证 + 授权 + 作用域）
      │
      ├──► neko/script ──► neko/compile ──► neko/lang
      ├──► neko/engine ◄── neko/entity
      ├──► neko/function ◄── neko/events
      ├──► persona（记忆与人格）
      └──► workspace（记忆 / 任务 / 对话 / 表情）
```

模块级依赖（`go.work` 13 个模块，`go list -deps` 实测无环）：

```
config ← neko ← store ← persona ← pipeline ← runtime ← cmd
            ↑        ↑          ↑
            vfs ─────┴──────────┘
workspace → vfs
mcp、embedding、ws 是横向层，不被业务模块依赖
```

## 各模块职责

| 模块 | 职责 | 边界 |
|---|---|---|
| `config` | 三项域词汇（状态组 / 状态定义字段 / 默认子组）的进程级配置 | 不持有实体或规则 |
| `embedding` | OpenAI 兼容 `/v1/embeddings` 客户端；失败按「重试会不会有不同结果」分类，authentication/quota/config 类失败自动关闭自身 | 不认识表情或记忆 |
| `mcp` | 调用框架：`Principal`、作用域中间件、能力组、结果约定 | 零业务依赖，只被 `runtime` 用 |
| `vfs` | 文件系统接口 + `osfs` 直通实现 + `Sub` 子树视图 | 不做权限，权限在 `workspace` |
| `ws` | 推送框架：分区、订阅模式、订阅授权 | 只推送，不改世界 |
| `workspace` | 实体工作区（`shared/` `self/` 两类根）+ 记忆 / 任务 / 跨实体对话 / 表情 | 不定义状态机语义 |
| `neko/lang` | `.neko` 顶层块扫描（`ScanBlocks`）、AST、`Parse`，fail-soft 收集错误 | 不编译、不解析条件语义 |
| `neko/entity` | 实体模型与模板继承、点分路径读写、选择器/查询 | 不做事件与规则 |
| `neko/engine` | 条件编译/求值、效果文本应用、规则 CRUD、`Tick`、冲突收集、限幅 | 不解析 `.neko`、不落盘 |
| `neko/compile` | AST → 模板（展开注解）、规则（条件重写、动作降级、分支）、函数/事件透传 | 不注册、不执行 |
| `neko/function` | `@函数` 解释执行：变量、分支、循环、列表/字符串操作、实体路径读写、函数互调 | 不做事件分发 |
| `neko/events` | 从模板注解构建 schema，字段变化触发 `@事件`，按条件调 `@函数` | 不定义规则语义 |
| `neko/diagnostics` | 有界诊断环形存储：去重、严重级、按实体/脚本作用域查询 | 不持有实体/规则、不主动扫描 |
| `neko/script` | 脚本 hash、增量应用、引用计数、源文件落盘、重启重放；**全局/实体两层归属与隔离**（见 [script-scope.md](architecture/script-scope.md)） | 不定义规则语义 |
| `store/sqlite` | 双库（`world.db` + 每实体一库）、域子表、凭据表、原子写 | 不做库路由 |
| `store/router` | `View(entity)`：这次调用能看见哪个库（两库合并去重） | 不做认证 |
| `persona` | 记忆与人格：gate / memory / learn / blackboard / compensation | 不碰文件系统 |
| `pipeline` | 离线流水线：nightly / triage / repair / regression / replay | 不参与在线请求 |
| `runtime` | 装配与服务：bootstrap / cli / mcpserver / push / emote | 无领域逻辑 |
| `cmd` | 10 个二进制入口，只做装配 | 无业务逻辑 |

## 启动流程

`runtime/bootstrap.New` 按序做这些事，可恢复的失败记日志跳过，致命才返回错误：

1. `config.Load` 读域词汇配置；缺文件用默认值（`状态` / `状态定义` / `身体`）。
2. `embedding.New` 建 embedding 客户端；**模型名为空即未配置**，不报错。
3. `config.Set` 校验并原子替换进程级配置。
4. 打开 SQLite：全局库 `world.db`；实体库 `entities/<转义 id>.db`。
5. `engine.New(store)`、`function.New(store)`。
6. `registry.New(...)`，脚本目录挂成 vfs 视图。
7. `ReplayAll()` 从 `scripts.json` 重放每个脚本；注册表为空时 `BootstrapFromSources()` 扫描 `scripts/*.neko` 引导。
8. `ScanConsistency()` 检查缺源 / 孤儿 / hash 不一致，写进诊断。
9. 返回 `*Runtime`；`NewMCPServer()` 再把它接成工具服务。

重放是必需的：规则只活在内存里，`scripts.json` 只记录每个脚本引用了哪些模板与规则 id。

## 存储

两个库，按实体路由：

```
data/
├── world.db                 全局库（世界、共享实体、凭据表 api_key）
├── entities/
│   ├── 角色_x003a_猫猫.db    每个实体一个库（冒号等字符转义成 _x003a_）
│   └── 角色_x003a_猫猫/      这个实体的私有目录
│       └── scripts/          实体脚本（与 .db 并列，不进版本库）
├── world.files/             vfs 内容（脚本、shared/、workspaces/、logs/）
├── journal/                 轮次记录
└── archives/                实体快照
```

**域子表**：字段按顶层域名拆表（`代谢.体温` 进 `field_代谢`），不塞进一张通用表。
表是脚本推导出来的，代码里没有任何写死的业务域名。

**双库查询**：`router.View(entity)` 把两个库合并去重——所以 `entity_query("世界")`
能查到，不会因为只查了实体库而返回 0 条。

**凭据表**：`api_key` 存 sha256 哈希，不存明文；`prefix` 是哈希前 8 位，仅供列表辨认。
「配了表但 key 不在表里 → 拒绝」——反过来写会让漏配一把变成万能钥匙。

## 认证与授权

只剩一条路，连接头不参与身份判定：

```
凭据 → Principal{Entity, Scopes, Tools, Admin}
        ├→ router.View(entity)   能看哪个库
        └→ ScopeMiddleware       能用哪些工具
```

判定顺序：`Tools` 白名单 → `Admin`（`key_` 前缀）→ `Scopes`。

中间件注册序就是执行序（SDK 用 `slices.Backward` 包装），**认证必须最先注册**。
`acceptLegacyKeyHeader` 必须包在 `RequireBearerToken` **外层**，否则自定义头到不了 verifier。
错误必须包 `auth.ErrInvalidToken`，否则 SDK 判 500、客户端会反复重试。

## 工作区：两类根

工具能碰的只有两处，其余一律拒绝：

```
shared:/  共享文件夹（全库一份）→ <dataDir>/world.files/shared
self:/    自己的实体工作区      → <dataDir>/world.files/workspaces/<转义 id>/
```

不写前缀按 `self:/`。`data:/world.db` 之类的路径直接报错。
`vfs.Sub` 做越界检测时**不能用 `path.Join`**——它会洗掉 `..`，让检查形同虚设。

## 一次工具调用的数据流

```
MCP 请求
  └─► 认证中间件（凭据 → Principal）
        └─► 作用域中间件（tools / admin / scopes 三道）
              └─► 作用域把 View 放进 ctx
                    └─► 工具处理器
                          ├─ 读：store.Get / entity.Get（双库合并）
                          ├─ 写：entity.Set → OnChange → events.Bridge
                          │        ├─ schema 校验（模板注解）
                          │        ├─ 命中 @事件 → 条件用 变化量/旧值/新值
                          │        └─ 调 @函数 → 可能继续写实体
                          │           （深度 20 / 步数 100000 / 在途事件 256）
                          ├─ 规则：engine.Tick(scope) → 调用方负责 store.Save
                          └─ 脚本：registry.Apply → Parse → Compile
                                   → 模板 / 规则 / 函数 / 事件注册
```

`engine.Tick` **不落盘**（与 Python 版不同）：服务端在 Tick 成功后显式 `store.Save()`。

诊断是**派生数据**：脚本 apply/remove/replay、tick 错误与冲突、schema 校验都写进容量 512
的环形缓冲区，不落盘、不参与规则语义。

## 并发与一致性

- `entity.Store` 用 `sync.RWMutex` 保护模板与实体表；`Entity` 自带读写锁保护 `Data`。
- `registry.Registry` 串行化应用/移除。
- 规则表注册阶段加锁、Tick 读取；当前假设 Tick 不被并发调用。
- 事件触发是同步递归，`events.Bus` 用深度计数（上限 10）阻断循环。
- 推送侧：持 `c.mu` 时不能回调订阅查询（Go 的 Mutex 不可重入，会死锁）——
  `sendInitial` 曾因此挂死 40 秒，拆出 `topicListLocked` 才修好。
- SQLite 写入走事务；文件写入走「临时文件 + rename」。

## 代码约束

- 每个源码文件只承载一个功能；单功能文件 < 500 有效代码行，多功能文件 < 1000。
- 文件名 / 函数 / 方法 / 参数 / 变量用 `camelCase`，类型 `PascalCase`，常量 `UPPER_SNAKE`。
- 每个文件头一句话职责；导出符号有文档注释。
- 构建 / 测试 / 检查统一走 `make`（见 [development.md](development.md)）。

## 唯一的 vfs 例外

`emote_rebuild` 直接写 OS 文件：`RunBuild` 要写 `.npz`（numpy 的 zip 二进制），
而 `vfs.FS` 只有 `[]byte` 接口。为一个二进制格式改造 8 处文件操作不划算，
所以承认例外——但把写入范围锁死在 `<共享区>/emotes` 内（见 [workspace-plan.md](architecture/workspace-plan.md)）。
