# 文档索引

按主题分了子目录。**从这四篇开始**：

| 文档 | 讲什么 |
|---|---|
| [ARCHITECTURE.md](ARCHITECTURE.md) | 13 个模块的分层、启动流程、双库存储、认证与工作区、一次调用的数据流 |
| [development.md](development.md) | 构建 / 测试 / 检查的约定 |
| [architecture/architecture-restructure.md](architecture/architecture-restructure.md) | 多模块改造的完整记录（§1–§22），含决策过程 |
| [notes/](notes/) | 近期逐轮的修复记录（见下节） |

## 目录一览

```
docs/
  ARCHITECTURE.md  development.md  README.md     ← 入口（留根）
  language/    .neko 语言
  architecture/ 架构 / 仿真 / 数据层
  tools/      MCP 工具与接口
  behavior/   行为 / 作息 / 自主
  notes/      逐轮修复记录（按时间）
  archive/    历史文档（已失效，只作过程记录）
  examples/   示例脚本
```

## language/ — `.neko` 语言

| 文档 | 讲什么 |
|---|---|
| [neko-grammar.md](language/neko-grammar.md) | 完整 EBNF |
| [neko-script.md](language/neko-script.md) | 语言概览 |
| [neko-semantics.md](language/neko-semantics.md) | 语义规则 |

## architecture/ — 架构与仿真

| 文档 | 讲什么 |
|---|---|
| [architecture-restructure.md](architecture/architecture-restructure.md) | 多模块改造的完整记录（§1–§22） |
| [bodysim-architecture.md](architecture/bodysim-architecture.md) | 人体生理 / 代谢模拟 |
| [metabolism-architecture.md](architecture/metabolism-architecture.md) | 代谢底层分层脚本架构 |
| [container-kernel-design.md](architecture/container-kernel-design.md) | 容器 / 器官 / 躯体 底层内核 |
| [material-layer.md](architecture/material-layer.md) | L6 物品 / 交互层 |
| [cognition-layers.md](architecture/cognition-layers.md) | L7–L11 认知 / 社会层 |
| [inner-layers.md](architecture/inner-layers.md) | L12 内心层：情感 / 人设 |
| [model-gate.md](architecture/model-gate.md) | 门控模型（gate-mlp） |
| [base-data-definition.md](architecture/base-data-definition.md) | 基础数据层定义（`@实例` 组合模型） |
| [scripts-layers.md](architecture/scripts-layers.md) | 脚本层总览：内核 + 内容两层 |
| [script-scope.md](architecture/script-scope.md) | 全局脚本与实体脚本的分层隔离：三道边界、目录、权限 |
| [scripts-content.md](architecture/scripts-content.md) | `scripts/` 目录分层与内容层 |
| [schema-sync-and-reload.md](architecture/schema-sync-and-reload.md) | 模板对齐（补字段）与脚本重载（不重启生效） |
| [workspace-plan.md](architecture/workspace-plan.md) | 实体工作区：`shared/` `self/` 两类根、工具、隔离 |
| [WORKSPACE_LAYOUT.md](architecture/WORKSPACE_LAYOUT.md) | 工作区目录布局与「孤儿工作区」 |
| [ws-library-plan.md](architecture/ws-library-plan.md) | `ws` 库：只推送、按分区订阅、订阅授权 |
| [config.md](architecture/config.md) | 域词汇配置；示例见 [config.example.json](architecture/config.example.json) |

## tools/ — MCP 工具与接口

| 文档 | 讲什么 |
|---|---|
| [mcp-tools.md](tools/mcp-tools.md) | MCP 工具参考（参数与语义） |
| [mcp-response-limits.md](tools/mcp-response-limits.md) | 响应体积约束：四层防护、落盘与检索、dump 生命周期 |
| [BATCH_WRITE.md](tools/BATCH_WRITE.md) | `entity_state_set_batch`：跨实体原子批写 |
| [SNAPSHOT_RESTORE.md](tools/SNAPSHOT_RESTORE.md) | 快照的读回侧：`snapshot_list` / `snapshot_restore` |
| [BEHAVIOR_VOCABULARY.md](tools/BEHAVIOR_VOCABULARY.md) | `behavior_vocabulary`：从规则反解 `行为.主动` 词表 |
| [SHARED_ENTITY_WRITE.md](tools/SHARED_ENTITY_WRITE.md) | 共享实体（世界/场景）对普通凭据只读 |
| [observation-v2-design.md](tools/observation-v2-design.md) | Observation v2 的设计 |
| [observation-v2-api.md](tools/observation-v2-api.md) | Observation v2 的冻结接口契约 |
| [batch-query.md](tools/batch-query.md) | 多目标批量查询 |
| [changes-only.md](tools/changes-only.md) | 只取变更（delta）的读法 |
| [script-push.md](tools/script-push.md) | 脚本把消息写成可观测状态（推送目标 `ws` 库） |
| [rule-lint.md](tools/rule-lint.md) | 规则静态检查：启动/apply 时发现「引用了不存在的东西」 |
| [stress-testing.md](tools/stress-testing.md) | 压力测试：不变量、稀缺、重启、竞争、数据腐化 |
| [contexts.md](tools/contexts.md) | `neko-context` 的驱动配置；示例见 [contexts.example.json](tools/contexts.example.json) |

## behavior/ — 行为 / 作息 / 自主

| 文档 | 讲什么 |
|---|---|
| [autonomy.md](behavior/autonomy.md) | 自主行为：不等模型指示，自己把吃解决掉；四层找饭链与四个坑 |
| [routine-plan.md](behavior/routine-plan.md) | 日常作息：按时间段兜底的行为（不强制） |
| [fallback-behavior.md](behavior/fallback-behavior.md) | 兜底行为：需求越线 → 请求大模型补全 |
| [known-gaps.md](behavior/known-gaps.md) | 已知功能缺口（2026-12-21 已清空，只留「有意的设计边界」） |
| [schedule-merge-plan.md](behavior/schedule-merge-plan.md) | 日程合并 |
| [world-items-plan.md](behavior/world-items-plan.md) | 世界物件：食物、水、玩具 |
| [interaction-plan.md](behavior/interaction-plan.md) | 双角色互动与世界的延伸 |
| [male-layer-plan.md](behavior/male-layer-plan.md) | 男性侧底层实现：器官 / 勃起 / 射精 / 精液与受孕 / 尿道与排尿（已落地，含拍板与验收） |

## notes/ — 逐轮修复记录

按时间写的工作记录：做了什么、为什么、实测数字、踩到的坑。
**看「现在怎么改」以架构文档为准**；要看「为什么改成这样」翻这里。

| 文档 | 主题 |
|---|---|
| [AROUSAL_RULES.md](notes/AROUSAL_RULES.md) | 唤起 → 润滑与腔道充血 |
| [AROUSAL_SENSITIVITY.md](notes/AROUSAL_SENSITIVITY.md) | 敏感度 → 唤起增长；插入应力 → 疼痛 |
| [CLIMAX.md](notes/CLIMAX.md) | 高潮：触发 / 冷却 / 次数 → 台词、记忆、成长 |
| [SPEECH.md](notes/SPEECH.md) | 状态机台词：状态驱动 + 占位符 + 内嵌标记 |
| [THROAT_RULES.md](notes/THROAT_RULES.md) | 进入深度 → 咽反射 / 进食道 / 呕吐 |
| [PATH_TYPE.md](notes/PATH_TYPE.md) | `路径.类型` 按深度派生；L3 参数层唤醒 |
| [ORGAN_STRESS.md](notes/ORGAN_STRESS.md) | 28 个器官的应力来源全表（缺血 / 过食 / 体温 / 疲劳 …） |
| [TICK_GRANULARITY.md](notes/TICK_GRANULARITY.md) | 「每 tick 不按分钟」的漏网复查（出血衰减 / 完整性 / 糖原） |
| [DEAD_FIELDS.md](notes/DEAD_FIELDS.md) | 只写没人读的字段盘点（188 条）与已接上的若干条 |
| [STATE_CLEANUP_CHECKLIST.md](notes/STATE_CLEANUP_CHECKLIST.md) | 状态复位步骤与当时未修的项（**已全部完成**） |
| [KNOWN_GAPS_FIXED.md](notes/KNOWN_GAPS_FIXED.md) | 曾经的「已知缺口」里已修掉的那些（过程留档） |

## archive/ — 历史文档

已完成的规划、已被取代的设计、历史扫描报告。清单与「为什么归档」见
[archive/README.md](archive/README.md)。**不要照着归档文档改代码。**

## examples/

`character_schedule.neko` / `scene_events.neko`：作息与场景事件的脚本样例。

## 验证工具

`tools/` 下是对着**真跑着的服务**做黑盒验证的脚本。它们守的都是「看代码
看不出来」的性质：

| 脚本 | 守什么 |
|---|---|
| `realtimeTicker.py` | 长时间真实时钟：内存泄漏、日志膨胀、数据腐化 |
| `wsMultiClient.py` | WebSocket 多客户端：帧一致、分区路由、慢客户端隔离、越权拒绝 |
| `setAudit.py` | 静态：哪些 `Set*` 方法定义了却没人调用 |

见 [../tools/README.md](../tools/README.md)。
