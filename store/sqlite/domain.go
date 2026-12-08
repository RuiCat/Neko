// domain.go owns the domain catalog: which top-level namespaces exist and which
// sub-table each one lives in.
//
// 域不是代码里的常量，而是从脚本推导出来的：把一张模板的所有叶子路径摊平，
// 取每条的顶层段，就得到这批模板声明的域。所以「有哪些表」完全由 scripts/
// 决定——新增一个 @定义 带新的顶层键，重启后自动多一张表，不用改一行 Go。
//
// 目录（field_domain）持久化「域 → 表名」，因为表名是转义过的，不能靠反推。
package sqlite

import (
	"database/sql"
	"fmt"

	"github.com/RuiCat/Neko/neko/entity"
)

// reservedRootTable holds leaf paths that have no domain segment (a top-level
// scalar). 这是结构性的保留表名，不是业务数据。
const reservedRootTable = fieldTablePrefix + "root"

// tableNameFor maps a domain to its sub-table. 空域名指向保留表。
func tableNameFor(domain string) string {
	if domain == "" {
		return reservedRootTable
	}
	return fieldTablePrefix + safeDomain(domain)
}

// domainsOfTemplate returns the distinct domains one template declares.
// 只看叶子路径：中间层只是命名空间容器，不是表。
func domainsOfTemplate(data map[string]any) []string {
	seen := map[string]bool{}
	var out []string
	for path := range entity.TemplateLeafPaths(data) {
		domain := domainOf(path)
		if demo := domain; false {
			_ = demo
		}
		if seen[domain] {
			continue
		}
		seen[domain] = true
		out = append(out, domain)
	}
	return out
}

// ensureDomain registers one domain and creates its table when missing. It is
// idempotent and safe to call from a transaction or from a plain connection.
func ensureDomain(tx *sql.Tx, domain string) (string, error) {
	table := tableNameFor(domain)
	var existing string
	err := tx.QueryRow(`SELECT table_name FROM field_domain WHERE domain = ?`, domain).Scan(&existing)
	switch {
	case err == nil:
		// 已登记：表名以目录为准（理论上与推导一致，但目录是权威）。
		return existing, nil
	case err != sql.ErrNoRows:
		return "", err
	}
	if _, err := tx.Exec(
		`INSERT INTO field_domain(domain, table_name) VALUES(?, ?)`,
		domain, table,
	); err != nil {
		return "", err
	}
	if _, err := tx.Exec(fieldTableDDL(table)); err != nil {
		return "", err
	}
	return table, nil
}

// ensureDomainsOfTemplate creates every sub-table a template needs. Called when
// a script is applied, so the schema follows the scripts instead of following
// the first entity write.
func (s *Store) ensureDomainsOfTemplate(tx *sql.Tx, data map[string]any) error {
	for _, domain := range domainsOfTemplate(data) {
		if _, err := ensureDomain(tx, domain); err != nil {
			return fmt.Errorf("建域表失败（域 %q）: %w", domain, err)
		}
	}
	return nil
}

// domainTables returns domain → table for every registered domain.
func domainTablesQuery(q tableQuerier) (map[string]string, error) {
	rows, err := q.Query(`SELECT domain, table_name FROM field_domain`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var domain, table string
		if err := rows.Scan(&domain, &table); err != nil {
			return nil, err
		}
		out[domain] = table
	}
	return out, rows.Err()
}

// domainTablesTx is the transaction-scoped form.
func domainTablesTx(tx *sql.Tx) (map[string]string, error) { return domainTablesQuery(tx) }

// fieldTableNames returns the table of every registered domain, sorted.
func fieldTableNamesQuery(q tableQuerier) ([]string, error) {
	tables, err := domainTablesQuery(q)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(tables))
	for _, table := range tables {
		out = append(out, table)
	}
	sortStrings(out)
	return out, nil
}

// seedDomainCatalog rebuilds catalog rows for sub-tables that exist on disk but
// are not registered. 只在新旧版本混杂的库上会命中；正常情况下目录已经完整。
func (s *Store) seedDomainCatalog() error {
	existing, err := s.db.fieldTables()
	if err != nil {
		return err
	}
	if len(existing) == 0 {
		return nil
	}
	return s.db.InTx(func(tx *sql.Tx) error {
		known, err := domainTablesTx(tx)
		if err != nil {
			return err
		}
		registered := map[string]bool{}
		for _, table := range known {
			registered[table] = true
		}
		for _, table := range existing {
			if registered[table] {
				continue
			}
			// 表名转义是有损的（_x002d_ 可能本来就是字面量），所以这里把表名
			// 本身当作域登记：至少保证「这张表被管理」，读路径能枚举到它。
			if _, err := tx.Exec(
				`INSERT OR IGNORE INTO field_domain(domain, table_name) VALUES(?, ?)`,
				table, table,
			); err != nil {
				return err
			}
		}
		return nil
	})
}

// fieldTableNames lists every registered domain's table via a plain connection.
func fieldTableNames(db *DB) ([]string, error) { return fieldTableNamesQuery(db.sql) }

// fieldTableName is the catalog table's own name. It shares the field_ prefix so
// domain tables stay in one namespace, which is why every enumeration filters it
// out explicitly.
const fieldTableName = "field_domain"

// loadDomainCatalog 读一次全量域目录（域 → 表名）。
//
// 供 saveLocked 复用：原来每个字段都查一次 field_domain（N+1），
// 一个角色一千多个叶子字段就是上千次查询，单次 tick 22 秒基本都花在那儿。
func loadDomainCatalog(tx *sql.Tx) (map[string]string, error) {
	rows, err := tx.Query(`SELECT domain, table_name FROM field_domain`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	catalog := map[string]string{}
	for rows.Next() {
		var domain, table string
		if err := rows.Scan(&domain, &table); err != nil {
			return nil, err
		}
		catalog[domain] = table
	}
	return catalog, rows.Err()
}
