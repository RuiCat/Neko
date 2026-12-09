# 文档索引

先看这三篇：

| 文档 | 讲什么 |
|---|---|
| [ARCHITECTURE.md](ARCHITECTURE.md) | 13 个模块的分层、启动流程、双库存储、认证与工作区、一次调用的数据流 |
| [development.md](development.md) | 构建 / 测试 / 检查的约定 |
| [architecture-restructure.md](architecture-restructure.md) | 多模块改造的完整记录（§1–§22），含决策过程 |

## 服务与接口

| 文档 | 讲什么 |
|---|---|
| [mcp-tools.md](mcp-tools.md) | MCP 工具参考（参数与语义） |
| [mcp-response-limits.md](mcp-response-limits.md) | 响应体积约束：四层防护、落盘与检索、dump 生命周期 |
| [routine-plan.md](routine-plan.md) | 日常作息：按时间段兜底的行为（不强制） |
| [autonomy.md](autonomy.md) | 自主行为：不等模型指示，自己把吃解决掉；四层找饭链与四个坑 |
| [rule-lint.md](rule-lint.md) | 规则静态检查：启动/apply 时发现「引用了不存在的东西」 |
| [stress-testing.md](stress-testing.md) | 压力测试：不变量、稀缺、重启、竞争、数据腐化 |
| [known-gaps.md](known-gaps.md) | 已知功能缺口：建模了但没实现的部分（关系系统等） |
| [workspace-plan.md](workspace-plan.md) | 实体工作区：`shared/` `self/` 两类根、工具、隔离、`emote_rebuild` 的 vfs 例外 |
| [ws-library-plan.md](ws-library-plan.md) | `ws` 库：只推送、按分区订阅、订阅授权 |
| [observation-v2-design.md](observation-v2-design.md) | Observation v2 的设计 |
| [observation-v2-api.md](observation-v2-api.md) | Observation v2 的冻结接口契约 |
| [config.md](config.md) | 域词汇配置；示例见 [config.example.json](config.example.json) |
| [contexts.md](contexts.md) | `neko-context` 的驱动配置（DSH 已移除，driver 作为独立 CLI 保留） |
| [script-push.md](script-push.md) | 脚本把消息写成可观测状态（推送目标已改为 `ws` 库） |

## `.neko` 语言

| 文档 | 讲什么 |
|---|---|
| [neko-grammar.md](neko-grammar.md) | 完整 EBNF |
| [neko-script.md](neko-script.md) | 语言概览 |
| [neko-semantics.md](neko-semantics.md) | 语义规则 |

## 脚本与内容

| 文档 | 讲什么 |
|---|---|
| [scripts-layers.md](scripts-layers.md) | 脚本层总览：内核 + 内容两层 |
| [script-scope.md](script-scope.md) | 全局脚本与实体脚本的分层隔离：三道边界、目录、权限 |
| [schema-sync-and-reload.md](schema-sync-and-reload.md) | 模板对齐（补字段）与脚本重载（不重启生效） |
| [scripts-content.md](scripts-content.md) | `scripts/` 目录分层与内容层 |
| [base-data-definition.md](base-data-definition.md) | 基础数据层定义（`@实例` 组合模型） |
| [fallback-behavior.md](fallback-behavior.md) | 兜底行为：需求越线 → 请求大模型补全 |

## 仿真与认知

| 文档 | 讲什么 |
|---|---|
| [bodysim-architecture.md](bodysim-architecture.md) | 人体生理 / 代谢模拟 |
| [metabolism-architecture.md](metabolism-architecture.md) | 代谢底层分层脚本架构 |
| [container-kernel-design.md](container-kernel-design.md) | 容器 / 器官 / 躯体 底层内核 |
| [material-layer.md](material-layer.md) | L6 物品 / 交互层 |
| [cognition-layers.md](cognition-layers.md) | L7–L11 认知 / 社会层 |
| [inner-layers.md](inner-layers.md) | L12 内心层：情感 / 人设 |
| [model-gate.md](model-gate.md) | 门控模型（gate-mlp） |

## 历史文档

已完成的规划、已被取代的设计、历史扫描报告都在 [archive/](archive/)，
清单与「为什么归档」见 [archive/README.md](archive/README.md)。**不要照着归档文档改代码。**

## 验证工具

`tools/` 下是对着**真跑着的服务**做黑盒验证的脚本。它们守的都是「看代码
看不出来」的性质：

| 脚本 | 守什么 |
|---|---|
| `realtimeTicker.py` | 长时间真实时钟：内存泄漏、日志膨胀、数据腐化 |
| `wsMultiClient.py` | WebSocket 多客户端：帧一致、分区路由、慢客户端隔离、越权拒绝 |
| `setAudit.py` | 静态：哪些 `Set*` 方法定义了却没人调用 |

见 [tools/README.md](../tools/README.md)。
