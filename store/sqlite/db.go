// db.go opens a database, applies the schema and exposes the low-level helpers
// the Store builds on.
package sqlite

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// DB is one open database file.
type DB struct {
	sql  *sql.DB
	path string
}

// Open opens (or creates) the database file at path and applies the schema.
// Parent directories are created as needed.
//
// WAL is on so a reader is not blocked by the single writer; busy_timeout keeps
// a concurrent writer waiting instead of failing with SQLITE_BUSY.
func openDB(path string) (*DB, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("sqlite: 建目录失败: %w", err)
		}
	}
	handle, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("sqlite: 打开失败: %w", err)
	}
	// 单连接：SQLite 的写是串行的，多连接只会增加 BUSY 概率。
	handle.SetMaxOpenConns(1)
	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA foreign_keys=ON",
	} {
		if _, err := handle.Exec(pragma); err != nil {
			_ = handle.Close()
			return nil, fmt.Errorf("sqlite: %s 失败: %w", pragma, err)
		}
	}
	db := &DB{sql: handle, path: path}
	if err := db.migrate(); err != nil {
		_ = handle.Close()
		return nil, err
	}
	return db, nil
}

// Close releases the handle.
func (d *DB) Close() error { return d.sql.Close() }

// Path reports the file this DB lives in.
func (d *DB) Path() string { return d.path }

// migrate applies every schema statement, then records the version.
func (d *DB) migrate() error {
	for _, statement := range migrations {
		if _, err := d.sql.Exec(statement); err != nil {
			return fmt.Errorf("sqlite: 迁移失败: %w", err)
		}
	}
	if _, err := d.sql.Exec(
		`INSERT INTO meta(key, value) VALUES('schema_version', ?)
		 ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		fmt.Sprint(schemaVersion),
	); err != nil {
		return fmt.Errorf("sqlite: 写版本号失败: %w", err)
	}
	return nil
}

// InTx runs fn inside one transaction. A panic rolls back and re-panics so a
// half-applied write can never be committed.
func (d *DB) InTx(fn func(tx *sql.Tx) error) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
			panic(r)
		}
	}()
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
