# 实体工作区：目录结构、工具与隔离

## 目标

每个实体（角色）有自己的工作区，数据存在工作区里，不是散在数据库字段中。
工作区按功能分目录，四类工具（文件 / 记忆 / 任务 / 对话）都只在自己的工作区内读写。

## 目录结构

实际落点跟随存储后端：sqlite 模式下 `store.FileSystem()` 指向侧车目录，
所以工作区就在 `<data>/world.files/workspaces/<转义实体id>/`（和 scripts.json
同一个侧车，备份时一起带走）。json 后端则直接在 `<data>/workspaces/`。

```
<侧车>/workspaces/<转义实体id>/
├── meta.json            创建时间、实体类型、schema 版本
├── files/               自由文件（fs_* 的唯一根）
├── memory/              记忆条目，一条一个 .json
│   └── <记忆id>.json    {id, 摘要, 正文, 标签, 重要度, 创建时间, 来源}
├── tasks/               任务，一条一个 .json
│   └── <任务id>.json    {id, 标题, 状态, 优先级, 截止, 备注, 证据, 时间线}
├── talk/
│   ├── inbox/           收到的消息 <从>-<时间>.json
│   └── outbox/          发出的消息
└── logs/                工作区内的操作记录（追加写）
```

**为什么一个条目一个文件**：单文件追加会不断重写整份数据（和之前
`entities.json` 的老问题一样）；一个条目一个文件的话，写入只碰一个文件，
删改都是原子的，也方便直接 `cat` 查看。

## 为什么工作区是文件，而不是数据库

| | 数据库字段 | 工作区文件 |
|---|---|---|
| 大文本 | 挤在同一行，读一次全出来 | 按需读 |
| 人的可读性 | 要工具才能看 | `ls` / `cat` |
| 备份/迁移 | 导表 | 拷目录 |
| 实体删除 | 删行 | 删目录 |

实体状态（饱食、疲劳这些 tick 会改的）仍留在数据库——它们是高频小字段，
放进文件会变成每 tick 重写。工作区装的是**低频、大块、人要看**的东西。

## 目录 → 工具 的对应

| 目录 | 工具 | 说明 |
|---|---|---|
| `files/` | `fs_list` `fs_read` `fs_write` `fs_delete` | 路径只能落在 `files/` 下 |
| `memory/` | `memory_save` `memory_recall` `memory_list` | 按标签/关键度检索 |
| `tasks/` | `task_add` `task_list` `task_update` | 状态机 todo/doing/done/blocked |
| `talk/` | `talk_send` `talk_inbox` | 写对方 outbox 与自己 inbox |

## 隔离

三层，任何一层单独失效都不至于串数据：

1. **路径**：`workspace.FS` 用 `vfs` 的 confine 语义，`..` 与符号链接都逃不出实体目录
2. **绑定**：工具从 `Principal.Entity` 取工作区，不认参数里传的实体 id
3. **目录名**：实体 id 转义（`角色:猫猫` → `角色_x003a_猫猫`），不会因为 id 里有斜杠跳到别人家

## 跨实体对话怎么走

`talk_send` 写进**对方**的 `talk/inbox/`，自己留一份在 `talk/outbox/`。
接收方用 `talk_inbox` 读自己的。

不直接 push 到对方连接，理由是：对方可能没在线。消息落盘之后再推一条
ws 事件，在线就即时收到，离线就下次 `talk_inbox` 捞到。

## 与现有工具的关系

- `entity_*`（状态读写）**不动**——那是高频字段，继续走数据库
- `context_send` / `context_list` 是「对话上下文」层面的，保留不动
  新的 `talk_*` 是「实体之间」，两者不冲突
- `persona/memory` 是 LLM 提示用的内存上下文，不持久化；新的 `memory/`
  目录是实体自己的长期记忆，落盘

## 与推送的关系

工作区变化推 `workspace` 帧到该实体分区：

```
{"type":"workspace","entity":"角色:猫猫","area":"memory","op":"save","id":"m-..."}
```

## 装配

工作区根目录跟随数据目录：`<data>/workspaces/`。sqlite 后端下和
`entities/` 并列——一个装状态，一个装工作区，互不干扰。

## 迁移

现有工具不动，新工具是**新增**。`examples/content` 里的示例角色首次
访问工作区时自动建目录（懒创建），不需要提前 `apply`。

## 两类根：工具只能碰这两处

```
shared:/        共享文件夹（全库一份）
self:/          自己的工作区（每个实体一份）
```

`fs_*` 的 path 参数以它们开头；不写前缀按 `self:/`。除这两类之外一律拒绝
（`data:/world.db` 这种直接报错），所以不存在"数据目录随便读"的路径。

**为什么共享区要独立**：表情库、公用资料是**共享资产**——全库一份，
所有实体共用。塞进某个实体的 `files/` 会让每个角色各存一份副本，
而 `emote_find` 读的是共享库，两边就脱节了。

## 表情库工具（5 个）

| 工具 | 作用 | 权限 |
|---|---|---|
| `emote_list` | 列出（可按分类/关键词过滤） | 所有凭据 |
| `emote_get` | 单张详情 | 所有凭据 |
| `emote_stats` | 库概况 + 漂移报告 | 所有凭据 |
| `emote_add` | 加一张（base64 或 source_path） | **admin** |
| `emote_remove` | 删一张 | **admin** |

表情库在 `shared/emotes/` 下：

```
emotes/
├── emote_index.json   文件名 → {desc, categories, keywords}
├── img/               图片本体
├── vec_db.npz         向量库（emote_find 用）
└── vec_db.json        向量库元信息
```

### 为什么 emote_add 不算向量

算向量要调 embedding 模型（Ollama/OpenAI）——慢，且依赖外部服务。
批量加表情时更明显。所以：

- `emote_add` 只写图片 + 索引，毫秒级完成，返回「向量库已过期」的提示
- 由 `emote_rebuild`（就是 `astrbox-emote build` 的 MCP 版）统一补

`emote_stats` 的 `needs_rebuild` 就是这个状态的判据，`emote_list` 里每条也有
`vectorized` 标记——`false` 说明 `emote_find` 检索不到它。

### 没描述的表情不让加

```go
if strings.TrimSpace(entry.Desc) == "" {
    return fmt.Errorf("缺少 desc：没有描述的表情无法被语义检索到")
}
```

没有 `desc` 的表情 `emote_find` 永远匹配不到，等于加了个摆设。与其让它
静默失效，不如当场拒绝。

## 实测

```
emote_stats（空库）    ready=true, images=0
emote_add              added=true, size=70, "向量库已过期"
emote_list             count=1, vectorized=false
emote_get              完整信息
emote_stats（加完）     needs_rebuild=true
emote_add（缺 desc）    拒绝
emote_add（source_path）从 shared:/tmp/pic.png 导入成功
emote_remove           清理成功
fs_list shared:/       能看到 emotes/ 与 docs/
fs_write shared:/docs/readme.md  可写
fs_write 笔记/private.md         走 self:/
```

## embedding 独立包 + 自动关闭

### 为什么独立

表情检索与以后的记忆索引都要把文本变向量，两处不该各写一套 HTTP 客户端。

```
embedding/
├── config.go   连接参数（base_url / api_key / model / dim / timeout / batch）
├── client.go   OpenAI 兼容 /v1/embeddings 客户端
└── errors.go   失败分类 + 「该不该关闭」
```

**协议选 OpenAI 兼容而不是 Ollama 私有**：`/v1/embeddings` 已成事实标准，
OpenAI、Ollama、vLLM、LM Studio、自建网关都认。绑死某一家等于换后端就要改代码。

配置留空即未配置（判据是 **model**，不是 base_url——地址有默认值，模型没有）。

### 自动关闭

不是所有失败都该关。判据是「重试会不会有不同结果」：

| 类别 | 状态码 | 关闭 | 理由 |
|---|---|---|---|
| transient | 超时 / 连接失败 / 5xx | ✗ | 一时过载，重试就好 |
| auth | 401 / 403 | ✓ | key 无效，重试一万次也一样 |
| quota | 402 / 429 | ✓ | 欠费/额度耗尽 |
| bad_request | 400 / 422 | ✗ | 可能只是这一条太长 |
| config | 维度不符 | ✓ | 配错模型，继续用会写坏索引 |

关闭之后 `EmbedBatch` 直接返回 `ErrDisabled` + 原因，**不再发 HTTP 请求**——
欠费的 key 每个 tick 试一次没有意义。

`Reset()` 可手动恢复（改配置或充钱之后）。

### 失败原因怎么到模型手里

三层透明：

```
embedding.Failure{Kind, Status, Message}   ← 服务端原文 + 分类
        ↓
emote.EmbeddingStatus()                    ← 转成人话
        ↓
emote_find 的 fail(...)                     ← 直接进工具结果
```

实测的模型看到的东西：

```
表情检索不可用: embedding 已自动关闭（quota）：insufficient_quota。
这不是用法问题，不要重试；需要修复 embedding 配置或额度后重启服务。
```

**「这不是用法问题，不要重试」这句是给模型看的**——不写的话它会换着参数
反复试，把一次额度耗尽放大成几十次无谓调用。

### 工具级失败一律回给模型

所有工具失败都走 `fail(...)`，它设 `IsError=true` 并附明确原因。
早期版本只返回带 ❌ 的文本、不设 `IsError`，客户端分不清「失败」和
「正常返回了一句话」——模型会把 ❌ 那句当结论继续往下走。

## emote_rebuild：唯一绕过 vfs 的工具

### 它做什么

```
emote_index.json 里的 desc  →  逐条调 embedding API  →  KMeans 聚类  →  vec_db.npz + vec_db.json
```

有了向量库，`emote_find` 才能做语义检索：

```
"笑眯眯"  →  happy.png（desc 里没有「笑眯眯」，靠向量匹配）
"伤心"    →  sad.png
```

没建向量库时只有关键词层，语义查询会明确报「向量库还没建」。

### 为什么它是例外

`RunBuild` 要写 `.npz`（numpy 的 zip 二进制），而 `vfs.FS` 只有 `[]byte`
接口，`emote` 包的读代码也用 `os.Open` 直接解析。为了一个二进制格式
改造 8 处文件操作不划算，所以承认这条例外——但把它锁死：

```go
// emoteDirOnDisk：把路径交给 RunBuild 之前必须证明它在共享区内
if resolved != root && !strings.HasPrefix(resolved, root+os.PathSeparator) {
    return "", fmt.Errorf("表情库路径 %s 不在共享区 %s 内，拒绝写入", resolved, root)
}
if filepath.IsAbs(subdir) {
    return "", fmt.Errorf("表情库子目录 %q 不能是绝对路径", subdir)
}
```

绝对路径单独拒绝：`filepath.Join` 会把它当相对段拼进去，结果虽然落在共享区
内，但那不是调用方想表达的东西——静默改写比报错更容易踩坑。

### 超时保护

```go
const REBUILD_MAX_ENTRIES = 500
```

不是技术限制，是**超时保护**：MCP 调用有超时，每条要一次 embedding 请求。
按 4 并发、每条 200ms 估算，500 条约 25 秒。超过就报错让人分批，
比超时后不知道做到哪一步好。

### 增量：已有的向量会跳过

`BuildReport.Skipped` 就是这个数。只加了一张新图时，重建只算那一张——
省钱也省时间。

**但反过来要小心**：换了 embedding 模型时，旧向量不会自动作废。
`embedding.dim` 配了的话会在启动时发现维度不符并拒绝；
没配的话只能靠人记得「换模型要清 vec_db」。

### 成本

N 张表情 = N 次 embedding 调用。一条 desc 约 10-20 token，
`text-embedding-3-small` 约 $0.02/百万 token——**一万张也就几分钱**。

### 实测（假 embedding 服务）

```
emote_add × 2              happy.png / sad.png
emote_rebuild dry_run      entries=2, embedded=0（只报告）
emote_rebuild              embedded=2, rows=2, dim=8, clusters=2, skipped=0
emote_stats                vectorized=2, needs_rebuild=false
emote_find "笑眯眯"        → happy.png，score=0.9，intent_bonus=0.8
emote_find "伤心"          → sad.png，score=0.9，intent_bonus=0.8
```

两个查询的字面关键词都不在描述里，靠向量命中——语义检索真的通了。

### 踩到的一个坑

`bootstrap` 里有两处 `SetEmoteClient`，第二处无条件覆盖第一处，
把注入的 `EmbedClient` 丢了。结果 `emote_find` 走到兜底路径
（`127.0.0.1:11434`）并拼出 `.../embeddings/embeddings` 两个斜杠。
已删掉重复赋值。
