// scope.go 定义「工具能碰的两种目录」以及路径解析。
//
// 只有两处：
//
//	共享文件夹  全库一份，所有实体可见（表情库、公用资料）
//	实体工作区  每个实体一份，自己的文件/记忆/任务/对话
//
// 除此之外一律不可达——不存在「数据目录随便读」的路径。
package workspace

import (
	"fmt"
	"strings"

	"github.com/RuiCat/Neko/vfs"
)

// 两种根的名字。工具的 path 参数用它们作前缀。
const (
	// SCOPE_SHARED 是共享文件夹。
	SCOPE_SHARED = "shared"
	// SCOPE_SELF 是实体自己的工作区。
	SCOPE_SELF = "self"
)

// ErrBadScope 表示路径前缀不认识。
var ErrBadScope = fmt.Errorf("路径必须以 %q 或 %q 开头", SCOPE_SHARED+":/", SCOPE_SELF+":/")

// Roots 是两种根的实际 FS。
type Roots struct {
	// Shared 是共享文件夹的根（全库一份）。
	Shared vfs.FS
	// Manager 负责实体工作区。
	Manager *Manager
}

// Manager 已经在 workspace.go 里；这里只补「按 scope 取 FS」的逻辑。

// Resolve 把 "scope:rest" 解析成 (该作用域的 FS, 该作用域内的相对路径)。
//
// 用法：fs_write(path="shared:/docs/a.md") 或 fs_write(path="self:notes/a.md")。
// 不带前缀时默认 self——绝大多数调用是在写自己的东西。
//
// 注意返回的 FS 已经是子视图：调用方拿到的路径必须再相对它解释，
// 这样"../../"逃逸由 vfs 的路径校验兜住，不靠这一层做字符串检查。
func (r *Roots) Resolve(entityID, rawPath string) (vfs.FS, string, error) {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return nil, "", fmt.Errorf("路径为空")
	}

	scope, rest := splitScope(rawPath)
	switch scope {
	case SCOPE_SHARED:
		if r.Shared == nil {
			return nil, "", fmt.Errorf("共享文件夹未启用")
		}
		return r.Shared, rest, nil
	case SCOPE_SELF:
		if r.Manager == nil {
			return nil, "", fmt.Errorf("工作区未启用")
		}
		if strings.TrimSpace(entityID) == "" {
			return nil, "", fmt.Errorf("这个连接没有绑定实体")
		}
		ws, err := r.workspaceFor(entityID)
		if err != nil {
			return nil, "", err
		}
		return ws.Files(), rest, nil
	}
	return nil, "", ErrBadScope
}

// workspaceFor 取并准备一个实体工作区。
func (r *Roots) workspaceFor(entityID string) (*Workspace, error) {
	ws := r.Manager.For(entityID)
	if err := ws.Ensure(); err != nil {
		return nil, fmt.Errorf("准备工作区失败: %w", err)
	}
	return ws, nil
}

// splitScope 拆出前缀。没有前缀时按 self 处理。
func splitScope(raw string) (string, string) {
	if index := strings.Index(raw, ":/"); index > 0 {
		prefix := strings.ToLower(strings.TrimSpace(raw[:index]))
		return prefix, strings.TrimPrefix(raw[index+1:], "/")
	}
	// 也接受 "shared/" 这种不带冒号的写法。
	for _, name := range []string{SCOPE_SHARED, SCOPE_SELF} {
		if strings.HasPrefix(raw, name+"/") {
			return name, strings.TrimPrefix(raw, name+"/")
		}
	}
	return SCOPE_SELF, raw
}

// ListScopes 报告两个根是否可用（给 fs_list 之类做提示用）。
func (r *Roots) ListScopes() []string {
	out := []string{}
	if r.Shared != nil {
		out = append(out, SCOPE_SHARED)
	}
	if r.Manager != nil {
		out = append(out, SCOPE_SELF)
	}
	return out
}
