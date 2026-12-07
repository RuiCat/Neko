// sub.go 在现有 FS 上开一个子树视图。
//
// 用途：一个实体一个工作区目录，而底层可能只有一个数据目录 FS。
// 有了 Sub 就不用为每个工作区新建一个 osfs——任何后端（os、数据库、
// 内存）都能被切成子树，隔离语义由底层的路径校验统一保证。
package vfs

import (
	"strings"
)

// subFS 把每个路径都挂到 prefix 下面。
type subFS struct {
	parent FS
	prefix string
}

// Sub 返回 root 下的子树视图。root 为空时返回原 FS。
//
// 传进来的路径仍然按「相对于子树根」解释：sub.ReadFile("a.txt")
// 实际读的是 parent 的 "<root>/a.txt"。
func Sub(parent FS, root string) FS {
	root = strings.Trim(strings.TrimSpace(root), "/")
	if root == "" {
		return parent
	}
	return &subFS{parent: parent, prefix: root}
}

// join 把子树内路径拼到前缀上。
//
// **不能用 path.Join**：它会先把 ".." 规范化掉，于是
// Sub(base,"ws/a").ReadFile("../../secret") 变成 base.ReadFile("secret")——
// 越界检测形同虚设。所以这里只做字符串拼接，把 ".." 原样交给底层，
// 由底层按真实路径判定越界。
func (s *subFS) join(name string) string {
	name = strings.TrimPrefix(name, "/")
	if name == "" {
		return s.prefix
	}
	return s.prefix + "/" + name
}

// ReadFile 实现 FS。
func (s *subFS) ReadFile(name string) ([]byte, error) { return s.parent.ReadFile(s.join(name)) }

// WriteFile 实现 FS。
func (s *subFS) WriteFile(name string, data []byte, opts WriteOptions) error {
	if err := s.ensureParent(name); err != nil {
		return err
	}
	return s.parent.WriteFile(s.join(name), data, opts)
}

// AppendFile 实现 FS。
func (s *subFS) AppendFile(name string, data []byte, opts WriteOptions) error {
	if err := s.ensureParent(name); err != nil {
		return err
	}
	return s.parent.AppendFile(s.join(name), data, opts)
}

// ensureParent 保证目标文件的父目录存在。
//
// 为什么放在 Sub 而不是底层：vfs.FS 的 WriteFile 契约只承诺「写入该文件」，
// 建父目录是调用方的责任。Sub 是给「按目录组织的工作区」用的，自动建父目录
// 才符合它的用途；底层保持原语义不动，免得影响已有调用方。
func (s *subFS) ensureParent(name string) error {
	joined := s.join(name)
	if index := strings.LastIndex(joined, "/"); index > 0 {
		return s.parent.MkdirAll(joined[:index])
	}
	return nil
}

// Remove 实现 FS。
func (s *subFS) Remove(name string) error { return s.parent.Remove(s.join(name)) }

// Stat 实现 FS。
func (s *subFS) Stat(name string) (Info, error) { return s.parent.Stat(s.join(name)) }

// List 实现 FS。
func (s *subFS) List(dir string) ([]Info, error) { return s.parent.List(s.join(dir)) }

// MkdirAll 实现 FS。
func (s *subFS) MkdirAll(dir string) error { return s.parent.MkdirAll(s.join(dir)) }
