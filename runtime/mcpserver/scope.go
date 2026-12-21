// scope.go resolves which storage a tool call may see.
//
// 数据读取的约束在这里落地：连接绑定的实体来自 HTTP 头（mcp.AuthMiddleware
// 注入 ctx），工具用 resolveStore(ctx) 取到「那个实体眼里的世界」——
// 它自己的库 ⊕ 全局库。没有绑定时回落到并集视图（stdio 单机模式）。
package mcpserver

import (
	"context"
	"errors"

	nekomcp "github.com/RuiCat/Neko/mcp"
	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/store/router"
)

// SetRouter wires the 全局库 ⊕ 实体库 router. 没有它时所有调用都看并集视图，
// 等价于单库——单机部署不需要改配置。
func (s *Server) SetRouter(r *router.Router) { s.router = r }

// resolveStore returns the storage one request may read and write.
//
// 规则（docs/archive/bound-entity-db-plan.md §5.1）：
//
//	有绑定实体 → Router.View(entity)：自己的库优先，回落全局库
//	无绑定     → 并集视图，与历史单机行为一致
func (s *Server) resolveStore(ctx context.Context) entity.Store {
	// 业务代码通过 ScopeMiddleware 注入的作用域优先：那是装配时定好的，
	// 工具不该再自己推断一遍。
	if scope, ok := nekomcp.ScopeFrom(ctx); ok {
		if store, isStore := scope.(entity.Store); isStore && store != nil {
			return store
		}
	}
	principal, ok := nekomcp.PrincipalFrom(ctx)
	if !ok || !principal.HasEntity() || s.router == nil {
		return s.store
	}
	return s.router.View(principal.Entity)
}

// boundEntity reports the connection's bound entity, or "" when unbound.
func (s *Server) boundEntity(ctx context.Context) string {
	principal, ok := nekomcp.PrincipalFrom(ctx)
	if !ok {
		return ""
	}
	return principal.Entity
}

// checkEntityAccess reports whether the caller may touch entityID.
//
// 有绑定时只允许碰自己和全局库里可见的实体；跨角色读取直接拒绝。
// 这是「连接绑定实体」的安全意义：entity 参数不再是自由参数。
// ErrSharedEntityReadOnly 表示想写一个共享实体（世界/场景/物品）。
//
// 共享实体对所有连接可见，但改动会影响所有角色——只有管理凭据能写。
// 用独立错误值而不是拼字符串：调用方要能区分「没权限看」和「能看不能写」，
// 这两件事的处置方式完全不同。
var ErrSharedEntityReadOnly = errors.New("共享实体（世界/场景）对普通凭据只读；" +
	"要改它请用管理凭据，或走 world_clock 这类专门工具")

// checkEntityWrite 是 write 路径的额外约束：**共享实体只读**。
//
// 实测踩过：给梦梦的凭据加了 世界 的 entities 之后，它能直接把
// 世界.状态.阶段 写成任意字符串，而世界是所有人的共享实体——
// 猫猫那边立刻读到被改的值。`checkEntityAccess` 判的是「看不看得见」，
// 全局库对所有人可见，所以那道检查放行了。
//
// 只有管理凭据能写共享实体。普通角色要看天气/时辰，读就够了。
func (s *Server) checkEntityWrite(ctx context.Context, entityID string) error {
	principal, ok := nekomcp.PrincipalFrom(ctx)
	if !ok || !principal.HasEntity() || principal.Admin {
		return nil
	}
	if entityID == "" {
		return nil
	}
	// **共享实体的判断必须在 Binds 之前。**
	//
	// 实测踩过：给梦梦的凭据加了 世界 的 entities 之后，Binds("世界") 返回
	// true，这个函数提前 return nil，于是它能直接写 世界.状态.阶段——
	// 而世界是所有人的共享实体，猫猫那边立刻读到被改的值。
	//
	// 「绑定了它」和「它是私有的」是两件事：前者只说明这条连接**看得见**
	// 它，后者才决定能不能独占着改。共享实体永远只有管理凭据能写。
	if s.router != nil {
		if owner, _ := s.router.Resolve(principal.Entity, entityID); owner == "world" {
			return ErrSharedEntityReadOnly
		}
	}
	// 没有 router 的装配（测试、单库模式）下没有「全局库」的概念，
	// 但世界/场景仍然是所有人共享的，按名字兜一层。
	if isSharedEntityName(entityID) {
		return ErrSharedEntityReadOnly
	}
	return nil
}

// sharedEntityNames 是不属于任何角色、所有连接共享的实体。
//
// 名字兜底只用于没有 router 的装配：正常装配下由 router 判 owner=="world"，
// 那个判据才是权威的（能覆盖任意新增场景）。这里列的是目前实际存在的三个。
func isSharedEntityName(entityID string) bool {
	switch entityID {
	case "世界", "房子":
		return true
	}
	// 场景实体（卧室/客厅/厨房/浴室）同样是共享的。
	for _, room := range []string{"卧室", "客厅", "厨房", "浴室"} {
		if entityID == room {
			return true
		}
	}
	return false
}

func (s *Server) checkEntityAccess(ctx context.Context, entityID string) error {
	principal, ok := nekomcp.PrincipalFrom(ctx)
	if !ok || !principal.HasEntity() {
		return nil
	}
	if entityID == "" || principal.Binds(entityID) {
		// 一把凭据可以绑多个角色（entities），它们都算「自己的」。
		return nil
	}
	if s.router == nil {
		return nil
	}
	owner, store := s.router.Resolve(principal.Entity, entityID)
	switch {
	case owner == "world":
		// 全局库里的东西（场景/世界/物品）对所有连接**可见**。
		//
		// 注意这里**不能**拦写。本函数也被读路径（batchQuery / observation）
		// 调用，拦在这里等于连读都不许了。写侧的约束在 checkEntityWrite。
		return nil
	case store != nil:
		// 在自己的库里 —— 前面已判过与绑定实体相等，走到这里说明是别名实体，
		// 仍然算自己的东西。
		return nil
	case s.router.Get(entityID) != nil:
		// 存在于别的实体的库里：这才是真正的越权。
		return router.ErrCrossEntityRead
	default:
		// 任何库都没有：交给业务层报 not-exist。
		// 在这里报「无权访问」会把「拼错了名字」误导成「被拒绝」。
		return nil
	}
}

// Use chains middleware onto this server's registry. 认证、作用域注入这类
// 横切逻辑由装配方注册，Server 只负责把它们带上。
func (s *Server) Use(middleware ...nekomcp.Middleware) {
	s.middleware = append(s.middleware, middleware...)
}

// ScopeMiddleware turns a Principal into the storage this call may use and puts
// it in the context.
//
// 它接在 AuthMiddleware 之后：认证先给出 Principal，这一步再把「绑定实体 →
// 自己的库 ⊕ 全局库」翻译出来。工具拿到的库因此是装配时定死的，
// 不是每次调用现算的。
func ScopeMiddleware(pick func(nekomcp.Principal) entity.Store) nekomcp.Middleware {
	return func(next nekomcp.MethodHandler) nekomcp.MethodHandler {
		return func(ctx context.Context, method string, req nekomcp.Request) (nekomcp.Result, error) {
			if pick != nil {
				principal, _ := nekomcp.PrincipalFrom(ctx)
				if store := pick(principal); store != nil {
					ctx = nekomcp.WithScope(ctx, store)
				}
			}
			return next(ctx, method, req)
		}
	}
}

// entityByID 全局按 id 找实体：先问 router（它会遍历所有库），
// 没有 router 时退回当前视图。
func (s *Server) entityByID(id string) *entity.Entity {
	if s.router != nil {
		if ent := s.router.Get(id); ent != nil {
			return ent
		}
	}
	return s.store.Get(id)
}
