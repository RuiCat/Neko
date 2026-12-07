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
	// 字段不在这里建表：它们按顶层域拆成 field_<域> 子表，由 table.go 在
	// 第一次写入时惰性创建。见 table.go 的文件头注释。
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
