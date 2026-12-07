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
}
