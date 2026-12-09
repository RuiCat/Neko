// principal.go turns request headers into a connection identity and puts it in
// the request context.
//
// 连接的「身份」与「绑定实体」来自**凭据记录**，不是请求头，也不是每次调用的
// 参数——这是数据读取能被约束的前提：工具拿到的实体由凭据决定，调用方无法自己
// 指定。早先允许请求头带 X-Neko-Entity，等于让调用方自己选库，已移除。
//
// 框架层只知道字符串，不知道「实体」是什么：
//
//	Authorization: Bearer <key>  → Principal（实体、scopes、tools、admin 全跟着 key）
//	X-Neko-Key: <key>            → 同上（自定义位置，兼容已用惯的客户端）
//
// 把 Entity 换成「某个数据库的视图」是业务侧 Resolver 的实现细节。
package mcp

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/auth"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// HeaderKey carries the caller identity.
	HeaderKey = "X-Neko-Key"
)

// Principal is who is calling and what they are bound to.
type Principal struct {
	// Peer is the caller identity (a key id, never the secret).
	Peer string
	// Entity is the entity this connection is bound to. 空串表示没有绑定，
	// 这时工具走默认作用域（单机模式，与历史行为一致）。
	Entity string
	// Entities 是额外的绑定实体（一把凭据绑多个角色时用）。
	// Entity 是主实体：默认作用域、写脚本的默认归属都落在它身上；
	// Entities 只放宽「能读/能碰哪些实体」的检查。
	Entities []string
	// Scopes limits which tool groups this caller may use. Empty means all.
	Scopes []string
	// Tools 是精确的工具白名单。非空时只在白名单里的工具可用——
	// 它比 Scopes 更细：Scopes 管「哪一组」，Tools 管「具体哪一个」。
	// 两者同时生效（先过 Scopes 再过 Tools）。
	Tools []string
	// Admin 表示这把凭据能管理其他凭据（key_* 工具）。
	// 必须显式授予：默认 false 意味着「拿不到管理权」比「误给管理权」安全。
	Admin bool
}

// HasEntity reports whether the connection is bound to an entity.
func (p Principal) HasEntity() bool { return strings.TrimSpace(p.Entity) != "" }

// BoundEntities 返回这条连接绑定的全部实体（主实体在前）。
func (p Principal) BoundEntities() []string {
	out := make([]string, 0, len(p.Entities)+1)
	seen := map[string]bool{}
	for _, name := range append([]string{p.Entity}, p.Entities...) {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}

// Binds 报告某个实体是否在这条连接绑定的集合里。
func (p Principal) Binds(entityID string) bool {
	target := strings.TrimSpace(entityID)
	for _, name := range p.BoundEntities() {
		if name == target {
			return true
		}
	}
	return false
}

// Allows reports whether one tool group is permitted. 空 Scopes 表示不限制。
func (p Principal) Allows(group string) bool {
	if len(p.Scopes) == 0 {
		return true
	}
	for _, scope := range p.Scopes {
		if scope == group {
			return true
		}
	}
	return false
}

// AllowsTool reports whether one tool name is permitted.
//
// 空 Tools 表示不额外限制（只受 Scopes 约束）。非空时要求精确命中：
// 白名单的意义就是「只给这几个」，模糊匹配会让它失去作用。
func (p Principal) AllowsTool(toolName string) bool {
	if len(p.Tools) == 0 {
		return true
	}
	for _, name := range p.Tools {
		if name == toolName {
			return true
		}
	}
	return false
}

// Resolver maps request headers to a Principal. 业务侧实现它：认哪些 key、
// 每把 key 绑哪个实体，都是配置/数据库的事，不是框架的事。
type Resolver interface {
	Resolve(ctx context.Context, header http.Header) (Principal, error)
}

// ResolverFunc adapts a function to Resolver.
type ResolverFunc func(context.Context, http.Header) (Principal, error)

// Resolve implements Resolver.
func (f ResolverFunc) Resolve(ctx context.Context, header http.Header) (Principal, error) {
	return f(ctx, header)
}

// principalKey is the context key type (unexported so nothing collides).
type principalKey struct{}

// WithPrincipal returns a context carrying p.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom reads the Principal installed by AuthMiddleware.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	value, ok := ctx.Value(principalKey{}).(Principal)
	return value, ok
}

// AuthMiddleware parses the request headers into a Principal and installs it in
// the context before the tool handler runs.
//
// 没有 header 的连接（stdio）不会被拒绝：它没有 Principal，工具走默认作用域。
// 拒绝与否是业务侧的决定（Resolver 返回 error 即可），框架不预设策略。
func AuthMiddleware(resolver Resolver) sdk.Middleware {
	return func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			if resolver != nil {
				if extra := req.GetExtra(); extra != nil && extra.Header != nil {
					principal, err := resolver.Resolve(ctx, extra.Header)
					if err != nil {
						return nil, fmt.Errorf("认证失败: %w", err)
					}
					ctx = WithPrincipal(ctx, principal)
				}
			}
			return next(ctx, method, req)
		}
	}
}

// ErrUnauthorized 表示凭据无效。
//
// 它就是 SDK 的 auth.ErrInvalidToken：HTTP 层用 errors.Is 判断它来决定
// 401 还是 500。自己造一个 error 会被当成服务端故障，把一次 401 放大成
// 客户端的重试风暴。
var ErrUnauthorized = auth.ErrInvalidToken

// TokenFromHeader 取调用方带的凭据。
//
// 优先标准位置 Authorization: Bearer <token>——这样通用 MCP 客户端不用配置
// 自定义头就能连。回落 X-Neko-Key 是给已经用惯它的客户端留的路。
func TokenFromHeader(header http.Header) string {
	if raw := strings.TrimSpace(header.Get("Authorization")); raw != "" {
		// 允许大小写不同的 "bearer"，但字段必须只有两段。
		if fields := strings.Fields(raw); len(fields) == 2 && strings.EqualFold(fields[0], "bearer") {
			return strings.TrimSpace(fields[1])
		}
	}
	return strings.TrimSpace(header.Get(HeaderKey))
}

// HeaderPrincipal 只从请求头取凭据，不取实体。
//
// 实体（以及 scopes/tools/admin）**只来自凭据记录**：让请求头能指定实体，
// 等于让调用方自己选库——一把只读 key 改个头就能读别人的数据。
func HeaderPrincipal(_ context.Context, header http.Header) (Principal, error) {
	return Principal{Peer: TokenFromHeader(header)}, nil
}

// scopeKey is the context key for the injected scope value.
type scopeKey struct{}

// WithScope stores an arbitrary scope value in the context. 框架不解释它——
// 业务代码在组合调用流程时用它挂「这次调用能看哪个库」这类东西。
func WithScope(ctx context.Context, scope any) context.Context {
	return context.WithValue(ctx, scopeKey{}, scope)
}

// ScopeFrom reads the value installed by WithScope.
func ScopeFrom(ctx context.Context) (any, bool) {
	value, ok := ctx.Value(scopeKey{}).(any)
	return value, ok
}

// 框架把中间件相关的 SDK 类型在这里转出，业务代码写中间件时不用再 import SDK。
type (
	// Middleware wraps a method handler.
	Middleware = sdk.Middleware
	// MethodHandler is the inner handler a middleware wraps.
	MethodHandler = sdk.MethodHandler
	// Request is what a middleware receives.
	Request = sdk.Request
	// Result is what a middleware returns.
	Result = sdk.Result
)
