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
// means the same thing. ".." segments are rejected with ErrInvalidPath — a
// virtual tree has a single root and no way to escape it.
type FS interface {
	// ReadFile returns the whole file. A missing path returns an error wrapping
	// fs.ErrNotExist.
	ReadFile(name string) ([]byte, error)

	// WriteFile replaces (or creates) one file.
	WriteFile(name string, data []byte, opts WriteOptions) error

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
