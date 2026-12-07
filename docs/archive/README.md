# 归档文档

这里的文档都**不再是现行依据**，保留是为了查「当时为什么这么做」。
改代码请以 [../ARCHITECTURE.md](../ARCHITECTURE.md) 和 [../README.md](../README.md) 为准。

| 文档 | 状态 |
|---|---|
| [mcp-decoupling-plan.md](mcp-decoupling-plan.md) | 已完成：`mcp` 模块已独立，零业务依赖 |
| [package-split-analysis.md](package-split-analysis.md) | 已完成：`go.work` 13 个模块已建立 |
| [workspace-split-plan.md](workspace-split-plan.md) | 已完成：多模块工作区已落地 |
| [bound-entity-db-plan.md](bound-entity-db-plan.md) | 已被取代：连接头绑定实体已删除，身份只来自 `api_key` 表 |
| [legacy-extraction-plan.md](legacy-extraction-plan.md) | 已完成：`legacy/` 已删除 |
| [emote-tool-migration.md](emote-tool-migration.md) | 已完成：表情工具已迁到 `workspace` + `runtime/emote` |
| [parity.md](parity.md) | 已失效：Python 基线（`legacy/python-astrbox/`）已删除，对照不再可做 |
| [state-push-research.md](state-push-research.md) | 已被取代：`paths` 白名单已删，统一走 Observation v2 |
| [push-blackboard-analysis.md](push-blackboard-analysis.md) | 已被取代：旧推送/黑板实现已删，切到 Observation v2 |
| [data-layer-analysis.md](data-layer-analysis.md) | 已过时：数据层已改为 SQLite 域子表 |
| [feature-packages.md](feature-packages.md) | 已决策：表情与记忆归 `workspace` / `persona` |
| [defect-scan.md](defect-scan.md) | 历史报告：2026-11-03 的缺陷扫描 |
| [web-monitor.md](web-monitor.md) | 已删除：监控台随 `cmd/dsh-mcp` 一起移除 |
