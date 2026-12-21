// Package sqlite is the database-backed implementation of entity.Store.
//
// 为什么是 SQLite：单文件、无服务进程、事务与 WAL 都是现成的。驱动用
// modernc.org/sqlite（纯 Go，无 cgo），交叉编译与单文件部署都不受影响。
//
// 表结构只有一个取舍点：entity data 用「路径 → JSON 值」的单表，而不是把
// 体温/疲劳这些拆成强类型列。原因在 docs/architecture/architecture-restructure.md §6.7：
// 脚本层字段上千个、@定义 随时增删，强类型 schema 的迁移成本远高于一次
// JSON 解码。将来对高频字段再建投影表优化查询。
package sqlite
