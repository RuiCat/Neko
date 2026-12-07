// Package osfs is the direct pass-through implementation: it forwards every
// call to the host file system. It exists so the engine can be wired to the
// real disk unchanged while the database backend is built.
package osfs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/RuiCat/Neko/vfs"
)

// FS serves one directory subtree from the real file system.
type FS struct {
	// root is the on-disk directory a scope-relative path resolves under.
	root string
}

// New returns an FS rooted at dir. An empty dir means the process working
// directory, matching the historical behaviour of the flag defaults.
func New(dir string) *FS { return &FS{root: dir} }

// Root reports the on-disk directory this FS resolves under.
func (f *FS) Root() string { return f.root }

// resolve maps a scope-relative name to an on-disk path. ".." escapes are
// rejected rather than cleaned away: silently clamping would make a bug in the
// caller look like a successful read of the wrong file.
func (f *FS) resolve(name string) (string, error) {
	name = strings.TrimSpace(name)
	if strings.ContainsRune(name, 0) {
		return "", vfs.ErrInvalidPath
	}
	// 先按原始片段检查，再归一化：filepath.Clean("/" + "../x") 会得到 "/x"，
	// 把越权请求洗成合法路径。必须在清洗之前拒绝。
	for _, segment := range strings.Split(name, "/") {
		if segment == ".." {
			return "", vfs.ErrInvalidPath
		}
	}
	cleaned := filepath.Clean("/" + name)
	relative := strings.TrimPrefix(cleaned, "/")
	if relative == "" {
		return f.root, nil
	}
	return filepath.Join(f.root, filepath.FromSlash(relative)), nil
}

// confine proves the on-disk path still lives under root after symlinks are
// followed. Without this, a symlink planted inside the scope reads and writes
// anything on the host — the ".." check only covers lexical escapes, not the
// file system's own redirections.
//
// The check resolves the deepest existing ancestor (EvalSymlinks needs a real
// path) and then requires it to be root or under root.
func (f *FS) confine(path string) (string, error) {
	root, err := filepath.EvalSymlinks(f.root)
	if err != nil {
		// 根不存在时没有可泄漏的东西；交给实际读写去报 not-exist。
		return path, nil
	}
	root = filepath.Clean(root)

	// 找出 path 上最深的、真实存在的前缀。
	probe := path
	var tail []string
	for {
		resolved, resolveErr := filepath.EvalSymlinks(probe)
		if resolveErr == nil {
			resolved = filepath.Clean(resolved)
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			if !withinRoot(root, resolved) {
				return "", vfs.ErrInvalidPath
			}
			return path, nil
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return path, nil
		}
		tail = append(tail, filepath.Base(probe))
		probe = parent
	}
}

// withinRoot reports whether path is root or sits under it.
func withinRoot(root, path string) bool {
	if path == root {
		return true
	}
	return strings.HasPrefix(path, root+string(filepath.Separator))
}

// ReadFile implements vfs.FS.
func (f *FS) ReadFile(name string) ([]byte, error) {
	path, err := f.resolve(name)
	if err != nil {
		return nil, err
	}
	if path, err = f.confine(path); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// WriteFile implements vfs.FS. Atomicity comes from temp+rename: a reader never
// sees a half-written file, and a crash leaves the old content in place.
func (f *FS) WriteFile(name string, data []byte, opts vfs.WriteOptions) error {
	path, err := f.resolve(name)
	if err != nil {
		return err
	}
	if path, err = f.confine(path); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if opts.CreateParents {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// AppendFile implements vfs.FS.
func (f *FS) AppendFile(name string, data []byte, opts vfs.WriteOptions) error {
	path, err := f.resolve(name)
	if err != nil {
		return err
	}
	if path, err = f.confine(path); err != nil {
		return err
	}
	if opts.CreateParents {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

// Remove implements vfs.FS. A missing file is not an error.
func (f *FS) Remove(name string) error {
	path, err := f.resolve(name)
	if err != nil {
		return err
	}
	if path, err = f.confine(path); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Stat implements vfs.FS.
func (f *FS) Stat(name string) (vfs.Info, error) {
	path, err := f.resolve(name)
	if err != nil {
		return vfs.Info{}, err
	}
	if path, err = f.confine(path); err != nil {
		return vfs.Info{}, err
	}
	raw, err := os.Stat(path)
	if err != nil {
		return vfs.Info{}, err
	}
	return toInfo(name, raw), nil
}

// List implements vfs.FS.
func (f *FS) List(dir string) ([]vfs.Info, error) {
	path, err := f.resolve(dir)
	if err != nil {
		return nil, err
	}
	if path, err = f.confine(path); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	out := make([]vfs.Info, 0, len(entries))
	for _, entry := range entries {
		info, statErr := entry.Info()
		if statErr != nil {
			continue
		}
		out = append(out, toInfo(joinSlash(dir, entry.Name()), info))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// MkdirAll implements vfs.FS.
func (f *FS) MkdirAll(dir string) error {
	path, err := f.resolve(dir)
	if err != nil {
		return err
	}
	if path, err = f.confine(path); err != nil {
		return err
	}
	return os.MkdirAll(path, 0o755)
}

// joinSlash joins two '/'-separated path parts.
func joinSlash(base, name string) string {
	base = strings.TrimSuffix(strings.TrimSpace(base), "/")
	if base == "" || base == "." {
		return name
	}
	return base + "/" + name
}

// toInfo maps os.FileInfo onto the vfs subset.
func toInfo(name string, raw os.FileInfo) vfs.Info {
	mode := vfs.ModeFile
	if raw.IsDir() {
		mode = vfs.ModeDir
	}
	return vfs.Info{
		Path:    name,
		Name:    raw.Name(),
		Size:    raw.Size(),
		Mode:    mode,
		ModTime: raw.ModTime(),
	}
}

var _ vfs.FS = (*FS)(nil)
