// Package workspace 给每个实体一块独立的工作区：目录按功能划分，
// 数据落在文件里，四类工具（文件 / 记忆 / 任务 / 对话）都只在自己的
// 工作区内读写。
//
// 布局（相对 <data>/workspaces/<转义实体id>/）：
//
//	meta.json      创建时间、实体类型、schema 版本
//	files/         自由文件 —— fs_* 的唯一根
//	memory/        记忆条目，一条一个 .json
//	tasks/         任务，一条一个 .json
//	talk/inbox/    收到的消息
//	talk/outbox/   发出的消息
//	logs/          工作区内的操作记录（追加写）
//
// 为什么状态不放这里：饱食、疲劳这些字段每个 tick 都会变，放进文件会变成
// 每 tick 重写。工作区装的是低频、大块、人要看的东西（笔记、记忆、任务、
// 对话），实体状态继续留在数据库里。
package workspace
