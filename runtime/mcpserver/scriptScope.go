// scriptScope.go 把 MCP 的 scope 参数翻译成脚本归属。
//
// 默认 self：一个凭据绑定了某个实体时，写脚本的默认目标是**它自己的**
// 工作区，而不是全局内核。默认写全局太危险——一次手滑就改到所有角色。
// 要动全局必须显式 scope=global，并且要 admin 权限。
package mcpserver

import (
	"context"
	"fmt"
	"strings"

	nekomcp "github.com/RuiCat/Neko/mcp"
)

// SCOPE_SELF 写进自己（凭据绑定的实体）的脚本层。
const SCOPE_SELF = "self"

// SCOPE_GLOBAL 写全局脚本层（所有实体共享的内核与规则）。
const SCOPE_GLOBAL = "global"

// resolveScriptOwner 把 scope 参数解析成注册表里的归属。
//
// 返回值 owner 为空表示全局。三条规则：
//   - scope 省略或 "self"：用凭据绑定的实体；没绑定就报错，而不是悄悄
//     退回全局——那等于把「写错了」变成「改到所有人」。
//   - scope "global"：要求 admin。全局脚本影响每个角色，只读凭据不该碰。
//   - 其它值：当作实体 id 直接指定。同样要求 admin，否则一个绑定猫猫的
//     凭据就能改梦梦的脚本。
func (s *Server) resolveScriptOwner(ctx context.Context, scope string) (string, error) {
	principal, ok := nekomcp.PrincipalFrom(ctx)
	if !ok {
		return "", fmt.Errorf("缺少身份信息，无法判定脚本归属")
	}
	trimmed := strings.TrimSpace(scope)
	switch {
	case trimmed == "" || trimmed == SCOPE_SELF:
		if strings.TrimSpace(principal.Entity) == "" {
			return "", fmt.Errorf("这把凭据没有绑定实体，无法写实体脚本；" +
				"要改全局脚本请显式传 scope=global")
		}
		return principal.Entity, nil
	case trimmed == SCOPE_GLOBAL:
		if err := requireAdmin(principal); err != nil {
			return "", err
		}
		return "", nil
	default:
		if err := requireAdmin(principal); err != nil {
			return "", fmt.Errorf("指定别的实体（%s）需要管理权限: %w", trimmed, err)
		}
		return trimmed, nil
	}
}

// resolveScriptReadOwner 是读取侧的归属解析：读取不要求 admin。
//
// 全局脚本对所有凭据可读（内核是公共知识，不看它就没法写正确的脚本）；
// 实体脚本只给属主自己读。
func (s *Server) resolveScriptReadOwner(ctx context.Context, scope string) (string, error) {
	principal, ok := nekomcp.PrincipalFrom(ctx)
	if !ok {
		return "", fmt.Errorf("缺少身份信息，无法判定脚本归属")
	}
	trimmed := strings.TrimSpace(scope)
	switch {
	case trimmed == SCOPE_GLOBAL:
		return "", nil
	case trimmed == "" || trimmed == SCOPE_SELF:
		if strings.TrimSpace(principal.Entity) == "" {
			return "", fmt.Errorf("这把凭据没有绑定实体；读全局脚本请传 scope=global")
		}
		return principal.Entity, nil
	default:
		if trimmed != principal.Entity {
			if err := requireAdmin(principal); err != nil {
				return "", fmt.Errorf("读取别的实体的脚本（%s）需要管理权限: %w", trimmed, err)
			}
		}
		return trimmed, nil
	}
}

// requireAdmin 拒绝没有管理权的调用方。
func requireAdmin(principal nekomcp.Principal) error {
	if principal.Admin {
		return nil
	}
	return fmt.Errorf("需要管理权限（这把凭据没有 admin）")
}
