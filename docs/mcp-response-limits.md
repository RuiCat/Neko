# MCP 响应的体积约束

## 为什么需要

MCP 客户端会把工具返回的文本**拼进模型上下文**。一份 162 KB 的响应足以
让客户端卡死——实测 `inventory` 返回 216 条规则的完整定义（110 KB）就把
会话撑爆了。

而这类返回在代码里看起来完全正常：`jsonResult(map[string]any{"rules": rules})`
不会报错，只是悄悄把上百 KB 塞进了对话。

## 四层防护

```
① 工具默认返回量合理   统计不返全文、列表默认只给名字
② 单页参数有上限      rules_list 50 / dump_read 32KiB / fs_read 32KiB
③ 结果层兜底         任何路径超过 64 KiB 都落盘 + 给路径
④ 取数工具           dump_search（不占上下文）→ dump_read（分块）
```

任一层失效都还有下一层接住。

## 第 ③ 层：落盘而不是截断

**截断产生的是不可解析的 JSON**，调用方既拿不到完整数据，也看不出缺了
什么——比报错更糟。所以超限响应走「落盘 + 给路径」：

```json
{
  "truncated": true,
  "reason": "响应 127108 字节，超过单条上限 65536 字节",
  "file": "dumps/result-20261208-113236.997-0002.json",
  "bytes": 127108,
  "limit": 65536,
  "hint": "完整数据已写入 dumps/xxx.json。用 dump_search 按关键词检索（不占上下文），或用 dump_read 分块读取"
}
```

三个组件分工：

| 位置 | 职责 |
|---|---|
| `mcp/spill.go` | 策略：超限就落盘、生成提示。**不认识工作区** |
| `mcp.SetSpillHook` | 业务侧注入「写到哪」（`<数据目录>/dumps/`） |
| `runtime/mcpserver/dumpTools.go` | 取数工具 |

框架层不认识文件系统，所以落盘位置必须由业务侧注入——这样 `mcp` 包
保持零业务依赖。

三条出口都受约束，不只是 `JSON`：

| 出口 | 场景 |
|---|---|
| `mcp.JSON` | 结构化结果（正常返回） |
| `mcp.Text` | 纯文本结果 |
| `mcp.Fail` | 错误信息（带「可用实体列表」、序列化失败回显原文都能撑爆） |

`Fail` 超限时仍保留 `IsError=true`：它仍是失败，只是内容被搬走了。

## 第 ④ 层：三个取数工具

| 工具 | 用途 |
|---|---|
| `dump_list` | 找最近的 dump（丢了路径时用） |
| `dump_search` | 按关键词/正则找，只回匹配片段 |
| `dump_read` | 按 `offset` + `max_bytes` 分块读 |

### 检索必须按字节定位，不能按行

JSON 序列化出来是**单行**。按行检索时整个 127 KB 文件只有「第 1 行」，
每次命中都是它，截断后既看不出位置也算不出有用的偏移。

改成找匹配的**字节偏移**、取前后上下文后，同一份 dump 的命中数从 1 变成 4：

```
@2340: …"血钠":140,"血钾":4,"酒精":0,"饥饿":47},"任务":{"奖励好感":0,"奖励…
@3547: …灌注":40,"衰竭":60,"衰退比例":50,"饥饿档":85},"呼吸":{"二氧化碳":55,"呼…
```

`offset` 可以直接传给 `dump_read` 跳过去。

### 切片要对齐 UTF-8 边界

`context` 按字节算，直接切会把中文劈成两半，片段里出现一堆 `�`：

```
切坏: …�注":40,"衰竭":60
修正: …灌注":40,"衰竭":60
```

中文 dump 里这是常态，模型据此判断内容会出错。起点回退到字符开头、
终点前进到字符结尾（UTF-8 单字符最长 4 字节，最多挪 3 次）。

## 第 ① 层：默认返回量

| 工具 | 改前 | 改后 | 做法 |
|---|---|---|---|
| `inventory` | 162 KB | 4.4 KB | 只给计数、id 列表、规则按优先级分桶 |
| `entity_state_get` full | 141 KB | 443 B（落盘） | 保留全量，靠第 ③ 层兜住 |
| `neko_script_list` | 26 KB | 2.6 KB | 默认只给名字，元数据要 `detail=true` |
| 「规则全文」 | 110 KB | — | 拆出 `rules_list`（query 过滤 + 分页） |

`rules_list` 单页上限 50：100 条实测 55 KB，虽然还在限内，但「翻一页」
不该一次拿掉大半上下文。

## dump 的生命周期

只保留最近 **50 份**，按 mtime 清旧的。一份超限响应动辄上百 KB，
不清理会一直涨。清理失败不影响本次调用（数据已经落盘了）。

被清理后再读会得到：

```
dump 文件 "xxx" 不存在。它可能已被清理（只保留最近 50 份）；
重新调用原来那个工具即可生成新的
```

## 实测

```
全工具体积审计（上限 65536）
  inventory                    4449 ✓
  neko_script_list             2640 ✓
  neko_script_list detail     26098 ✓
  rules_list 满页             25513 ✓
  entity_state_get full         443 ✓
  observations / memory / task / talk / fs 全部 < 2 KB

dump 清理：连续 60 次超限响应后稳定在 50 份 / 6.3 MB，最新一份仍可检索
```

## 不是问题的两件事

**`tools/list` 27 KB**：协议层响应，由 SDK 自己序列化，不经过 `mcp.JSON`。
52 个工具各带 JSON schema，这个量级正常且远低于上限。

**并发不阻塞**：10 个并发 tick 串行执行 2.2 秒（`tickMu` 是设计如此），
但读操作不受影响——tick 进行中调 `stats` 只要 86 ms。所以「会话卡死」
不是锁造成的，是数据体积。

## 附录：真正的大头是 tick，不是 inventory

第一轮修完 `inventory`（162 KB）之后，我把常见工具都测了一遍，发现
`state_machine_tick` 单次返回 **948 KB** —— 它是 agent 循环里最常调用的工具，
比 `inventory` 严重得多。

构成：

```
writes          647 KB  68%   745 条，每条带 from/to 的完整嵌套值
transitions     300 KB  31%   单条 l2TraitDerive 就 192 KB
```

单条最大的写入是 `器官性状.肠道.内容`，190 KB —— 一堆食物条目，每个带
5 个浮点、全精度 17 位（`0.07019933149499061`）。

### 三处消费方都不需要完整值

| 消费方 | 真正需要的 |
|---|---|
| state 日志（写盘） | 什么时候谁触发了哪条规则、动了哪些字段 |
| 观察总线（推送） | 渲染成一条给人看的推送（本来就有 12 项 / 1200 字预算） |
| 工具响应 | 动了哪些路径 |

具体值随时 `entity_state_get` 查得到，而且是**结算后**的真值——摘要里的
中间值反而可能误导。

### 修法：从源头限幅，而不是在三个出口各修一遍

`EntityWrite.From/To` 和 operation 的 `value` 在**引擎产生时**就限幅
（`neko/engine/writeValue.go`，单值 4 KiB），所有消费方一起受益。

两条约束必须遵守：

**① 字符串必须仍是字符串**

`publishTick` 对「推送消息」路径做 `change.To.(string)` 断言。换成 map
会让推送**静默失效**。所以大字符串截断后仍是 string，只是加一句「已截断」。

**② 去重要在限幅之前**

`operationKey` 用完整值做键。先限幅会让两个不同的大列表得到同样的预览，
被误判成同一个操作而跳过——那会**改变引擎行为**，不只是少打印几行。

```go
key := operationKey(ent.ID, operation)   // 用完整值
if applied[key] { continue }
applied[key] = true
operations = append(operations, capOperationValue(operation))  // 才限幅
```

顺带踩了个坑：`capWriteValue` 内部用 `capped == value` 判断「有没有改动」，
遇到切片直接 panic（Go 里切片不可比较）。改成返回 `(值, changed bool)`。

### 日志单独再精简一次

限幅后日志仍有 16 KB/tick（25 MB/天）。但 state 日志是**纯写入、无读取方**
的调试产物——仓库里没有任何代码解析它。所以它写 `TickResult.Lean()`：
只留 entity / rule / paths / 状态变化，一个值都不带。

```
state log：62 MB/天 → 5 MB/天
tick 响应：948 KB → 6 KB
```

日志仍然可 grep：

```json
{"tick_id":"...","transitions":[{"entity_id":"角色:猫猫","rule_id":"bAgeMinutes","paths":["基础.年龄分钟"]}],"write_count":748}
```

### 一节教训

`summarizeTick`（响应）和 `TickResult.Lean`（日志）一开始是两份独立实现，
写完发现逻辑几乎一样。改成响应复用 `Lean` 的转换投影——一份实现，不会漂移。
