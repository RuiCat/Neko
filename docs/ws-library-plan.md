# `ws` 库的作用：推送脚本状态与变更

> **状态说明（2026-12-07）**：本文写的「把 `runtime/monitor/ws` 上移成顶层 `ws/` 模块」已完成，
> 且 `runtime/monitor/` 整个目录随后已删除。文中提到 `runtime/monitor` 的地方是**当时的位置**，
> 不是现在的路径。

> 状态：**骨架已实施**（2026-12-07）。核心定位一句话：
> **`ws` 是把「脚本跑出来的状态与变更」实时推给外部客户端的通道。**
>
> 四项决策（用户定）：
> 1. `ws` 独立模块，与 `mcp` 同层
> 2. **按角色分区分发**（一个实体一个 partition）
> 3. 以 Observation v2 为准（字段 listener 只作 tick 内即时来源）
> 4. 订阅接口分全量与差异

## 1. 定位：只推送，不调用

上一版规划把 `ws` 写成「与 MCP 对等的工具调用通道」，方向错了。纠正：

| | MCP | ws |
|---|---|---|
| 方向 | 客户端 → 服务端（调用） | **服务端 → 客户端（推送）** |
| 内容 | 工具执行 | 脚本状态、字段变更、tick 结果、诊断、日志 |
| 谁发起 | 客户端 | 服务端（状态变了就推） |
| 典型客户端 | LLM / IDE / 宿主 | 面板、手机、其他需要「看到角色在动」的程序 |

两者不重叠：MCP 让外部**改**世界，ws 让外部**看**世界。

## 2. 推什么：五类，全部来自脚本层

「脚本状态与变更」具体是这五类，对应 `scripts/` 跑出来的结果：

| 类别 | 来源 | 帧类型 | 频率 |
|---|---|---|---|
| **字段变更** | `Entity` 的 change listener（引擎 op、@函数、事件都在这里落地） | `delta` | 高，每字段每次写 |
| **tick 结果** | `mcpserver.SetTickObserver` → `TickResult`（转移、冲突、错误） | `tick` | 每 tick |
| **状态快照** | 订阅时按 topic 生成的全量视图 | `snapshot` | 订阅时 / 背压降级时 |
| **诊断** | `diagnostics.SetNotify`（脚本 apply 失败、规则求值失败……） | `diagnostics` | 低 |
| **日志** | 状态日志与决策日志 | `log` | 中 |

这五类的共同点：**都是脚本运行的产物，外部只能看不能写**。所以 ws 不需要
工具调用能力，它只需要一条可靠的推送管道。

## 3. 现状：机制已经完整，只是埋在 monitor 里

`runtime/monitor/ws`（585 行）已经解决了推送的全部难点：

```
Hub          连接注册表 + 四个 Publish* 入口（tick/delta/diagnostics/log）
Client       每连接 seq、有界出站队列（256）
帧协议       hello → snapshot(topic) → 事件流
背压         队列满了 → drain 已排队帧 → 重新发 snapshot（不丢状态，只丢中间过程）
resync       降级后由 writeLoop 优先处理重快照请求
过滤         topic + entity + path 前缀
握手         Origin 校验 + subprotocol token
```

**问题不是能力缺，是位置错**：它挂在 `runtime/monitor` 下，只有监控面板能用。
任何别的消费者（手机、桌面客户端、另一个进程）都得复用 monitor 的内部结构。

## 4. 目标：把这套机制提成独立库

```
ws/（库）                     只做推送机制，不认识实体/脚本
├── hub.go        连接注册表 + Publish(topic, filter, payload)
├── client.go     每连接 seq / 队列 / 背压 / 重快照
├── frame.go      hello / snapshot / event / error 帧
├── filter.go     topic + entity + path 过滤
└── handler.go    WebSocket 握手（Origin + token 子协议）

monitor/（业务）              决定「推什么」
└── 注册四个 SnapshotProvider 与四个 Publish 源
```

**库与业务的边界**：

| 归库 | 归业务 |
|---|---|
| 连接生命周期、seq、队列、背压 | 快照内容（哪些实体、哪些字段） |
| 帧的序列化与顺序 | 哪些变化值得推（observation 策略） |
| 订阅/退订/filter 匹配 | topic 的语义（state/tick/logs…） |
| 握手与 token 校验 | token 从哪来 |

关键抽象是 **`SnapshotProvider`**：

```go
// 业务实现：给定 topic，产出该 topic 的全量视图。
type SnapshotProvider func(topic string) (any, error)

// 库调用它：订阅时、背压降级时。
```

库不知道快照里是什么，只知道「这个 topic 需要一份全量」。

## 5. 帧协议（沿用现有，不重设计）

```jsonc
// 握手后第一帧
{"type":"hello","seq":0,"version":"...","serverTime":"..."}

// 每个订阅 topic 一份快照
{"type":"snapshot","seq":1,"topic":"state","data":{"entities":[...]}}

// 增量事件
{"type":"delta","seq":2,"entity":"角色:猫猫","path":"代谢.体温","oldValue":368,"newValue":372}
{"type":"tick","seq":3,"result":{"transitions":[...],"conflicts":[...]}}
{"type":"diagnostics","seq":4,"op":"added","record":{...}}
{"type":"log","seq":5,"kind":"state","line":"..."}

// 客户端可发
{"type":"subscribe","topics":["state"],"entity":"角色:猫猫","paths":["代谢"]}
{"type":"unsubscribe","topics":["logs"]}
{"type":"ping"}
```

**seq 是每连接单调递增的**，客户端据此发现缺口并主动请求重快照。这是现有
设计里最值得保留的一点：不需要服务端保证投递，客户端能自己发现丢了。

## 6. 与实体绑定的关系

推送同样要受「连接绑定实体」约束——否则 `X-Neko-Entity: 猫猫` 的连接
能收到梦梦的字段变更，等于 Header 约束在推送侧漏了个洞。

规则（与读工具一致）：

| 订阅 | 绑定连接 | 未绑定连接 |
|---|---|---|
| 自己 + 全局库（场景/世界） | ✅ 可收 | ✅ 可收 |
| 别的角色 | ❌ 过滤掉 | ✅ 可收 |

实现点：`accepts()` 里加一条 principal 判断，`SnapshotProvider` 也按视图生成。
这与 `mcpserver.resolveStore(ctx)` 是同一套语义。

## 7. 实施顺序

| 步 | 内容 | 依赖 | 风险 |
|---|---|---|---|
| 1 | 把 `monitor/ws` 的机制提到 `ws/` 库，monitor 改当消费者 | 无 | 低（纯搬迁 + 接口抽 `SnapshotProvider`） |
| 2 | `Hub.Publish` 收敛成一个入口（现在有四个） | 1 | 低 |
| 3 | 推送侧接入 Principal 过滤 | 1 | 中（要改 `accepts` 与快照生成） |
| 4 | 给 ws 加 `Principal` 握手（复用 mcp 的 header 语义） | 3 | 中 |
| 5 | Observation v2 的 delta 流接进 ws（现在只有字段 listener） | 1 | 低 |

第 1 步是纯搬迁，可以立刻做，风险最低，且立刻让别的客户端能接。

## 8. 与 `/monitor/ws` 的关系

**`/monitor/ws` 保留为路径，实现换成 `ws` 库**。这样：

- 面板不用改（路径、帧格式都不变）；
- 别的客户端可以用同一个库起第二个端点（例如 `/ws`），推同样的内容；
- 不用维护两份帧协议。

不建新的 `ws` 模块目录，而是把 `runtime/monitor/ws` 的内容上移成顶层
`ws/` 模块——它是基础设施，不该住在 runtime/monitor 里。

## 9. 待决策

1. **`ws` 是独立模块还是 `runtime` 下的包？**
   建议独立模块：它是传输基础设施，与 `mcp` 同层。

2. **推送是否要「可按角色分流到不同端点」？**
   现在一个 Hub 推所有连接，靠 filter 收敛。若将来 100 个角色各连一个客户端，
   可能需要按 entity 分 Hub。**建议先不分**：filter 够用，等真有压力再说。

3. **Observation v2 与字段 listener 是什么关系？**
   现在推送靠 `Entity` 的 change listener（进程内），而 Observation v2 是
   按 scope 的 append-only 流（可跨进程）。两者都在跑，语义重叠。
   **建议以 Observation v2 为准**，字段 listener 只作为 tick 内的即时来源——
   但这需要先确认 Observation 的延迟能接受。

4. **要不要支持「只推差异不推快照」的轻量模式？**
   现有设计是「快照兜底」，客户端断线重连必须能自愈。**不建议去掉快照**。

## 10. 已实施：`ws/` 模块骨架

### 10.1 文件

```
ws/
├── go.mod       module github.com/RuiCat/Neko/ws（依赖 coder/websocket）
├── doc.go       定位与「归库 / 归业务」的边界
├── frame.go     帧词汇（hello / snapshot / event / error）+ SubscribeMode
├── provider.go  Provider 接口：业务提供「这个分区现在的全量」
├── hub.go       分区管理 + Publish / Latest / snapshot
├── client.go    连接：订阅、seq、有界队列、背压重快照
└── handler.go   握手：Origin 校验、分区解析、默认订阅
```

**零业务依赖**：不认识实体、脚本、数据库。快照内容由 `Provider` 提供，
topic 名字由业务给。

### 10.2 按分区分发

```go
hub.Publish("猫猫", "state", deltaPayload)   // 只推给订阅了 猫猫 的连接
```

一次字段变更只遍历那个分区的连接，而不是广播给所有人再过滤。
`Partitions()` 返回当前有连接的分区，便于诊断。

### 10.3 订阅模式

| 模式 | 收到什么 | 用于 |
|---|---|---|
| `snapshot` | 只要全量 | 打开面板、对齐状态 |
| `delta` | 只要增量（附一个对齐事件） | 追帧、容忍丢中间态 |
| `both`（默认） | 先全量后增量 | 断线自愈 |

`delta` 模式的新连接会先拿到该分区每个 topic 的**最近一次事件**作为对齐点——
否则它在第一条增量到达前没有任何基准。

### 10.4 可靠性：seq + 有界队列 + 重快照

发布方**永不阻塞**：队列满了就丢弃已排队的帧，并请求一次重快照。
丢的是中间的增量过程，不是状态本身——客户端从 seq 缺口能发现漏了，
重快照让它重新对齐。

`TestBackpressureResync` 固定了这一点：灌 `OUT_BUFFER+10` 条后，
`resync` 通道必然被请求。

### 10.5 测试（7 个）

| 用例 | 固定了什么 |
|---|---|
| `TestPublishOnlyReachesOwningPartition` | 猫猫的变更不推给梦梦的连接 |
| `TestSnapshotModeSkipsDelta` | `snapshot` 模式不收增量 |
| `TestDeltaModeSkipsSnapshot` | `delta` 模式不取全量，但给对齐点 |
| `TestTopicFilter` | 订阅白名单生效 |
| `TestSnapshotProviderSeesPartition` | 快照按分区名取 |
| `TestDetachStopsFrames` | 退订后不再收帧 |
| `TestBackpressureResync` | 队列溢出请求重快照 |

用「不连 socket 的 fake client」测 hub：分区的正确性是纯数据结构问题，
开真连接只会让断言更难写。

### 10.6 三项收尾（2026-12-07 续）

**① 清理：`runtime/monitor/ws` 已删除（585 行）**

monitor 改当 `ws` 库的消费者：

| 归 `ws` 库 | 归 monitor |
|---|---|
| 连接、seq、队列、背压、重快照 | 快照内容（`provider.go`） |
| 帧序列化与顺序 | topic 的语义（state/diagnostics/tick/log） |
| 分区与订阅授权 | token 从哪来 |
| 握手 | 面板的 URL 参数解析 |

帧格式完全不变——面板与前端 JS 一行没改。

**② 隔离：分区订阅授权**

握手绑定的分区就是这条连接的「身份」。订阅别的分区要过 `PartitionPolicy`：

```go
hub.SetPolicy(nekows.PartitionPolicyFunc(nekows.SelfOnly))   // 只能看自己
```

没有它的话，Header 约束只在读工具上成立：连接绑了猫猫，发一帧
`subscribe{partition:梦梦}` 就能收别人的变更。

`SelfOnly` 是最严的；需要共享分区（场景）时自己写一个策略放行即可。
4 个用例固定：跨分区拒绝、自己放行、不装策略不限、共享分区放行。

**③ Observation v2 接入**

`mcpserver.SetObservationSink` 把观察事件交给下游；monitor 把它转成
`observation` 裸帧推给对应分区与聚合分区。

按 tier 过滤：`TierNoise` 的路径（代谢、循环、器官…）不推——否则一个 tick
会推上千条无意义数值。这份分级本来就在 `observation.json` 里，直接复用。

**与字段 listener 的关系**：两者都推 `state` topic。listener 是「每次写都触发」，
观察事件是「该 tick 的净变化」。前者更实时、后者更准，先并存；将来若发现重复
可以把 listener 退成只用于 tick 内的即时反馈。

### 10.7 顺带修的两个实现缺陷

- **子协议没回显**：浏览器靠 `Sec-WebSocket-Protocol` 传凭据，握手必须原样回显，
  否则浏览器认为握手失败。`Handshake.Subprotocol` 补上。
- **死锁**：`sendInitial` 持有 `c.mu` 却调用了会再加锁的 `topicList()`。
  Go 的 Mutex 不可重入，测试直接挂死 40 秒。拆出 `topicListLocked`。

## 11. 已实施：WS 端点接进 `serve`

### 11.1 装配收拢到 `runtime/push`

monitor 与 `neko-mcp serve` 需要完全一样的推送行为。复制一份会让「面板看到的」
与「客户端看到的」逐渐漂移，所以两者共用同一个包：

```
runtime/push/
├── push.go       Pusher：拥有 hub，暴露 Handler / LatestTickPayload
├── wire.go       四类信号的接线（tick / 诊断 / 观察 / 字段变更）
├── provider.go   快照内容（按 topic 产出）
├── policy.go     订阅授权（自己 + 全局库，聚合分区要没绑定）
└── handshake.go  一次 HTTP 请求 → ws.Handshake
```

monitor 从 2024 行降到 1439 行，再降到 **约 1150 行**——它现在只负责
「面板的 REST + 静态页」，推送全交给 push。

### 11.2 一个端口两种协议

```bash
./bin/neko-mcp serve --transport=http --addr 127.0.0.1:8765
#   MCP: http://127.0.0.1:8765/
#   推送: ws://127.0.0.1:8765/ws?partition=角色:咪咪&topics=state,tick
```

```go
// 先把凭据库装进 pusher，再挂端点。
//
// 这一行曾经漏掉（`SetKeys` 从没被调用），而 Handler 传的又是空串
// （`pusher.Handler("")`），于是两个校验分支都不成立——/ws 上任何请求
// 都能握手成功。详见 docs/known-gaps.md 的「WS 端点曾经完全没有鉴权」。
if hasAnyKey(runtime.Keys) {
    pusher.SetKeys(runtime.Keys)
}
mux := http.NewServeMux()
mux.Handle("/", mcpHandler)
mux.Handle(wsPath, pusher.Handler(""))   // 静态 token 留空：凭据走 SetKeys
```

**教训**：文档里写的 `pusher.Handler(runtime.Config.HttpToken)` 对应的配置项
`HttpToken` 在实现里根本不存在——计划写了一个「静态 token」入口，落地时
既没加配置项、也没装凭据库，两边都空，等于不校验。

### 11.3 tick 是心跳，不是变更通知

第一版按 `result.Transitions` 的实体分流，实测发现**收不到**——因为一个 tick
常常没有任何状态转移（`hint=无状态变化`），分流就空转了。

改为广播到所有**有连接的分区**（`hub.Partitions()`）。tick 是心跳：
每个绑定角色的客户端都该知道「世界又走了一步」，哪怕自己没变化。

### 11.4 实测（真实进程 + 真实 WebSocket）

```
hello                              version=dev readOnly=false
snapshot topic=diagnostics         partition=角色:咪咪
snapshot topic=state               partition=角色:咪咪  实体数=1
snapshot topic=tick                partition=角色:咪咪
delta × 12                         （tick 内的字段变化）
tick                               （心跳，无转移也推）
```

订阅隔离同样生效：

```
绑定 角色:咪咪 的连接 → subscribe{partition: 角色:梦梦}
  → {"type":"error","message":"无权订阅该分区"}
```

### 11.5 踩过的两个坑

**子协议前缀写死。** `push` 初版用 `neko.token.`，面板用 `astrbox.token.`，
握手全部 401。前缀是调用方的事（前端已经约定好了），改成 `Options.SubprotocolPrefix`。

**探针把输出截断了。** 手工验证时把每帧截到 120 字符打印，而 tick 帧的
`type` 字段排在很长的 `result` 之后，被截掉了——看着像「没收到 tick」，
其实收到了。教训：验证工具的显示逻辑本身也要能信任，否则会把探测误差
当成产品缺陷。最后用进程内测试（`TestTickReachesSubscribedPartition`）
锁住行为，不依赖任何手工观察。
