// fs.go declares the file-system contract.
package vfs

import (
	"errors"
	"time"
)

// Mode reports what a path is.
type Mode uint8

const (
	// ModeFile is a regular file.
	ModeFile Mode = iota
	// ModeDir is a directory.
	ModeDir
)

// Info describes one path. It is the subset of os.FileInfo the engine uses;
// nothing here mentions symlinks because the virtual tree has none.
type Info struct {
	Path    string
	Name    string
	Size    int64
	Mode    Mode
	ModTime time.Time
}

// IsDir reports whether the entry is a directory.
func (i Info) IsDir() bool { return i.Mode == ModeDir }

// WriteOptions tunes one write.
type WriteOptions struct {
	// Author is who wrote it (audit). Empty means "unknown/system".
	Author string
	// CreateParents makes missing parent directories first.
	CreateParents bool
}

// FS is the file-system interface.
//
// All paths are scope-relative and '/' separated. A leading '/' is accepted and
// means the same thing: "/x" is the file x under the scope root, never the
// host's /x.
//
// # 隔离契约（每个实现都必须满足）
//
//  1. ".." 段一律拒绝（ErrInvalidPath）。虚拟树只有一个根。
//  2. 任何操作都不得触及作用域根之外的路径。这不只是词法检查：
//     os 后端会跟随符号链接，所以它必须在解析后验证路径仍在根内；
//     数据库后端天然满足（没有链接概念），但跨作用域的引用同样要拒绝。
//  3. 作用域由一个 Scope 绑定，实现无法自行扩大。多个实体各持一个 FS 时，
//     它们之间不能互相看见——这正是「按实体隔离」的落地方式。
type FS interface {
	// ReadFile returns the whole file. A missing path returns an error wrapping
	// fs.ErrNotExist.
	ReadFile(name string) ([]byte, error)

	// WriteFile replaces (or creates) one file.
	//
	// The write must be atomic: a reader either sees the old content or the new
	// one, never a partial file. The os backend gets this from temp+rename; a
	// database backend gets it from the transaction. Callers rely on it — the
	// entity store swaps its whole state file on every Save.
	WriteFile(name string, data []byte, opts WriteOptions) error

	// AppendFile appends data to a file, creating it (and missing parents) when
	// absent. It exists because the engine's logs are append-only: rewriting a
	// day's log on every tick would be pointless work, and a database backend
	// can implement this as an insert.
	AppendFile(name string, data []byte, opts WriteOptions) error

	// Remove deletes one file. A missing path is not an error (idempotent), so
	// callers do not have to probe first.
	Remove(name string) error

	// Stat describes one path; a missing path returns fs.ErrNotExist.
	Stat(name string) (Info, error)

	// List returns a directory's direct children, sorted by name. A missing
	// directory returns fs.ErrNotExist.
	List(dir string) ([]Info, error)

	// MkdirAll creates a directory and any missing parents.
	MkdirAll(dir string) error
}

// ErrInvalidPath marks a path the virtual tree cannot represent (for example a
// ".." escape or a NUL byte).
var ErrInvalidPath = errors.New("vfs: 非法路径")
