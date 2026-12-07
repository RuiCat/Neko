// scope.go 按 Principal.Scopes 强制限制工具组。
//
// 认证只回答「你是谁」，Scopes 才回答「你能用哪些工具」。没有这一步的话，
// 一把只读 key 也能调 entity_delete —— 认证了但不授权。
package mcp

import (
	"context"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// METHOD_TOOLS_CALL 是工具调用的方法名。
const METHOD_TOOLS_CALL = "tools/call"

// GroupOf 把一个工具名映射到它所属的组。业务实现它，因为「工具名怎么分组」
// 是业务知识（前缀约定、白名单、表驱动都行）。
//
// 返回空字符串表示「不属于任何组」——这种工具不参与 Scopes 限制，总是放行。
type GroupOf func(toolName string) Group

// ScopeMiddleware 按 Principal.Scopes 限制工具调用。
//
// 三条规则：
//
//	没有 Principal      → 放行（stdio 单机，或没装认证中间件）
//	Scopes 为空         → 放行（不限组）
//	工具的组不在 Scopes → 拒绝，返回 error
//
// 只拦 tools/call；list_tools 之类仍放行，客户端能看到工具清单但不一定能调，
// 这在协议上比「藏起来」更友好（调用方拿到明确的拒绝原因，而不是找不到工具）。
func ScopeMiddleware(groupOf GroupOf) Middleware {
	return func(next MethodHandler) MethodHandler {
		return func(ctx context.Context, method string, req Request) (Result, error) {
			if method != METHOD_TOOLS_CALL || groupOf == nil {
				return next(ctx, method, req)
			}
			principal, ok := PrincipalFrom(ctx)
			if !ok {
				return next(ctx, method, req)
			}
			toolName := toolNameOf(req)
			if toolName == "" {
				return next(ctx, method, req)
			}

			// ① 工具白名单：最细的一层。设了就只给这几个。
			if !principal.AllowsTool(toolName) {
				return nil, fmt.Errorf("工具 %q 不在这把凭据的工具白名单里", toolName)
			}

			// ② 管理权：key_* 这类工具必须显式授予 Admin。
			//    单独判它是因为「能管别人的凭据」和「能用工具」是两件事，
			//    不该靠 scope 组合去推导。
			if IsAdminTool(toolName) && !principal.Admin {
				return nil, fmt.Errorf("工具 %q 需要管理权（admin）", toolName)
			}

			// ③ 能力组：粗粒度的一层。
			if len(principal.Scopes) == 0 {
				return next(ctx, method, req)
			}
			group := groupOf(toolName)
			if group == "" {
				return next(ctx, method, req)
			}
			if !principal.Allows(string(group)) {
				return nil, fmt.Errorf("工具 %q 属于 %q 组，不在 %v 允许范围内", toolName, group, principal.Scopes)
			}
			return next(ctx, method, req)
		}
	}
}

// toolNameOf 从请求参数里取工具名。
//
// SDK 把 tools/call 的参数解析成 CallToolParamsRaw，Name 就是工具名。
// 参数类型不符（理论不该发生）时返回空串，让调用走原路径——中间件不该
// 因为解析不了就把请求挡下来。
func toolNameOf(req Request) string {
	params := req.GetParams()
	if params == nil {
		return ""
	}
	if raw, ok := params.(*sdk.CallToolParamsRaw); ok {
		return raw.Name
	}
	if call, ok := params.(*sdk.CallToolParams); ok {
		return call.Name
	}
	return ""
}

// ADMIN_TOOL_PREFIX 是管理类工具的名字前缀。
//
// 用前缀而不是维护清单：新增一个 key_* 管理工具时会自动被这条规则覆盖，
// 不会出现「新加的管理工具忘了加进保护名单」这种漏。
const ADMIN_TOOL_PREFIX = "key_"

// IsAdminTool 报告一个工具是否属于管理类。
func IsAdminTool(toolName string) bool {
	return strings.HasPrefix(toolName, ADMIN_TOOL_PREFIX)
}
