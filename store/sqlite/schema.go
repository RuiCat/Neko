// schema.go owns the on-disk shape. It is applied on open and is additive: new
// tables/columns are created, nothing is dropped.
package sqlite

// schemaVersion is bumped when the shape changes in a way readers must know
// about. migrations holds one entry per version, applied in order.
const schemaVersion = 1

// migrations[0] creates the initial shape.
var migrations = []string{
	`CREATE TABLE IF NOT EXISTS meta (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);`,
	`CREATE TABLE IF NOT EXISTS entity (
		id    TEXT PRIMARY KEY,
		type  TEXT NOT NULL DEFAULT '',
		types TEXT NOT NULL DEFAULT '[]'
	);`,
	// 域目录：域名 → 子表名。域名与表名都是脚本推导出来的，不是代码常量，
	// 所以必须持久化——重启后要知道「哪些域存在」「各自落在哪张表」。
	`CREATE TABLE IF NOT EXISTS field_domain (
		domain     TEXT PRIMARY KEY,
		table_name TEXT NOT NULL
	);`,
	`CREATE TABLE IF NOT EXISTS entity_key (
		entity_id TEXT NOT NULL,
		key       TEXT NOT NULL,
		value     TEXT NOT NULL,
		PRIMARY KEY (entity_id, key)
	);`,
	`CREATE TABLE IF NOT EXISTS template (
		name    TEXT PRIMARY KEY,
		data    TEXT NOT NULL,
		parents TEXT NOT NULL DEFAULT '[]'
	);`,
	// api_key：凭据表。存的是**哈希**，不是明文。
	//
	// 为什么不存明文：配置文件和数据库都可能被翻出来（备份、误提交、
	// 容器镜像），明文 key 一旦泄露等于全部失守。存哈希之后即使整库泄露，
	// 也拿不到可用凭据。
	//
	// prefix 是哈希的前几位，只用于列表展示时区分是哪一把（"nk_7f3a..."），
	// 不足以还原完整 key。
	`CREATE TABLE IF NOT EXISTS api_key (
		id         TEXT PRIMARY KEY,
		name       TEXT NOT NULL DEFAULT '',
		hash       TEXT NOT NULL UNIQUE,
		prefix     TEXT NOT NULL DEFAULT '',
		entity     TEXT NOT NULL DEFAULT '',
		entities   TEXT NOT NULL DEFAULT '[]',
		scopes     TEXT NOT NULL DEFAULT '[]',
		tools      TEXT NOT NULL DEFAULT '[]',
		admin      INTEGER NOT NULL DEFAULT 0,
		enabled    INTEGER NOT NULL DEFAULT 1,
		note       TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL DEFAULT 0,
		last_used  INTEGER NOT NULL DEFAULT 0,
		uses       INTEGER NOT NULL DEFAULT 0
	);`,
	`CREATE INDEX IF NOT EXISTS api_key_hash ON api_key(hash);`,
}
