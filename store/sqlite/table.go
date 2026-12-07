// table.go maps a field path to its domain sub-table.
//
// 为什么不把所有字段塞进一张 field 表：脚本层的字段天然按顶层域分组
// （代谢、睡眠、器官、记忆、任务…），一个角色就有上千行。单表的后果是
// 「查代谢要全表扫」「删记忆要按路径前缀 LIKE」，而按域拆开后每个域是独立的
// 表：单域查询走本表主键、清理按表、扩展数据（记忆/任务）将来可以直接长成
// 自己的表结构而不必挤在通用表里。
//
// 表名从域名派生，所以必须安全化：域名来自脚本，绝不能让它拼进 DDL 原样执行。
// 非 [字母/数字/_] 的字符用 _x<hex>_ 转义，避免 "甲-乙" 与 "甲_乙" 撞表。
package sqlite

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// fieldTablePrefix marks every per-domain field table.
const fieldTablePrefix = "field_"

// miscDomain holds fields whose path has no dot (a top-level scalar).
const miscDomain = "misc"

// domainOf returns the top-level segment of a dotted path.
func domainOf(path string) string {
	if index := strings.IndexByte(path, '.'); index > 0 {
		return path[:index]
	}
	return miscDomain
}

// safeDomain turns a domain name into a table-name suffix that is safe to embed
// in DDL. Only letters, digits and '_' survive; everything else is escaped.
func safeDomain(domain string) string {
	var out strings.Builder
	for _, r := range domain {
		if r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
			out.WriteRune(r)
		} else {
			fmt.Fprintf(&out, "_x%04x_", r)
		}
	}
	if out.Len() == 0 {
		return miscDomain
	}
	return out.String()
}

// tableFor returns the sub-table name for one domain.
func tableFor(domain string) string {
	return fieldTablePrefix + safeDomain(domain)
}

// fieldTableDDL is the shape every domain sub-table shares: one row per dotted
// path, value as JSON text so the dynamic typing of the script layer survives.
func fieldTableDDL(table string) string {
	return `CREATE TABLE IF NOT EXISTS ` + table + ` (
		entity_id TEXT NOT NULL,
		path      TEXT NOT NULL,
		value     TEXT NOT NULL,
		PRIMARY KEY (entity_id, path)
	);
	CREATE INDEX IF NOT EXISTS ` + table + `_by_path ON ` + table + `(path);`
}

// ensureFieldTable creates one domain sub-table when missing.
func ensureFieldTable(tx *sql.Tx, table string) error {
	_, err := tx.Exec(fieldTableDDL(table))
	return err
}

// fieldTables lists every domain sub-table that currently exists, sorted.
//
// 必须能在事务内调用：SetMaxOpenConns(1) 下事务占着唯一连接，事务里再用
// db.sql.Query 会等自己释放连接而永久阻塞。所以拆出 tx 版本，内部统一走它。
func (d *DB) fieldTables() ([]string, error) {
	return fieldTablesQuery(d.sql)
}

// fieldTablesTx is the transaction-scoped form. Use this from inside InTx.
func fieldTablesTx(tx *sql.Tx) ([]string, error) {
	return fieldTablesQuery(tx)
}

// fieldTablesQuery is the shared body; *sql.DB and *sql.Tx both satisfy it.
type tableQuerier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

func fieldTablesQuery(q tableQuerier) ([]string, error) {
	rows, err := q.Query(
		`SELECT name FROM sqlite_master
		 WHERE type = 'table' AND name LIKE ? ESCAPE '\' ORDER BY name`,
		fieldTablePrefix+`%`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Strings(names)
	return names, nil
}
