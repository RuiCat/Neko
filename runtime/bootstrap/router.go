// router.go wires the 全局库 ⊕ 实体库 split into the runtime.
//
// 装配策略（数据驱动，不写死实体名）：
//
//   - 全局库：非角色实体（场景/世界/物品）与全部模板
//   - 实体库：每个角色一个 <dataDir>/entities/<id>.db
//
// 「谁是角色」由 config 的全局实体列表反推：不在全局列表里的就是本地实体。
// 这与 entity.isLocalEntity 的判定口径一致（角色/用户前缀），但更宽松——
// 只看配置，不认硬编码前缀。
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/RuiCat/Neko/config"
	nekomcp "github.com/RuiCat/Neko/mcp"
	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/store/router"
	"github.com/RuiCat/Neko/store/sqlite"
)

// entityStoreDir is where per-entity databases live, relative to DataDir.
const entityStoreDir = "entities"

// buildRouter wraps the global store in a router and splits off one database per
// local entity when the backend is sqlite.
//
// JSON 后端不做拆分：它的 dual-file 布局已经把角色和公开实体分开了，
// 再拆一层只会多出一堆小文件而没有隔离收益（两者都在同一个进程互信）。
func buildRouter(global entity.Store, dataDir, storeKind string) (*router.Router, error) {
	r := router.New(global)
	if !strings.EqualFold(strings.TrimSpace(storeKind), "sqlite") {
		return r, nil
	}
	cfg := config.Current()
	// 放置策略：本地实体放进它自己的库；其余进全局库。
	r.SetCreateIn(func(id, typeName string) string {
		if isGlobalEntity(cfg, id, typeName) {
			return ""
		}
		return id
	})

	// 按需开库：策略指定了一个还没有库的实体时，就地建库。
	r.SetOpenStore(func(entityID string) (entity.Store, error) {
		path := filepath.Join(dataDir, entityStoreDir, safeFileName(entityID)+".db")
		own, err := sqlite.Open(path)
		if err != nil {
			return nil, err
		}
		copyTemplates(cfg, global, own)
		return own, nil
	})

	// 把已经在全局库里的本地实体搬进各自的库（旧库迁移路径）。
	for _, ent := range global.ListAll() {
		if isGlobalEntity(cfg, ent.ID, ent.Type) {
			continue
		}
		if err := splitEntity(global, r, dataDir, cfg, ent); err != nil {
			return nil, err
		}
	}
	// 挂回已有的实体库。没有这一步，进程重启后所有角色都会「消失」——
	// 数据还在 entities/*.db 里，但 router 不知道它们存在。
	if err := attachExistingStores(r, dataDir, cfg, global); err != nil {
		return nil, err
	}
	return r, nil
}

// attachExistingStores 扫描实体库目录，把每个已有库挂到 router 上。
//
// 库文件名是转义过的实体 id（角色:咪咪 → 角色_x003a_咪咪），无法逆推，
// 所以以**库内的实体 id** 为准：一个实体库只装一个实体，读出来就是它的 key。
func attachExistingStores(r *router.Router, dataDir string, cfg config.Config, global entity.Store) error {
	dir := filepath.Join(dataDir, entityStoreDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("读实体库目录失败: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".db") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		own, err := sqlite.Open(path)
		if err != nil {
			return fmt.Errorf("打开实体库 %s 失败: %w", path, err)
		}
		for _, ent := range own.ListAll() {
			if r.OwnOf(ent.ID) != nil {
				continue
			}
			// 模板跟着走：库里的模板可能比全局库旧（脚本改过），
			// 但先以库内的为准，避免覆盖角色自己的历史字段。
			r.Attach(ent.ID, own)
			break
		}
	}
	return nil
}

// isGlobalEntity reports whether an entity belongs in the global library.
//
// 判据是「有没有角色模板」，而不是「id 叫什么」：全局库装的是被所有角色共享的
// 东西（世界、场景、房屋、物品），角色才有自己独立的库。这样加一个新容器类型
// 不需要改这里。
func isGlobalEntity(cfg config.Config, id, typeName string) bool {
	for _, name := range cfg.GlobalEntities {
		if id == name || typeName == name {
			return true
		}
	}
	return !composesRoleKernel(cfg, typeName)
}

// composesRoleKernel reports whether a template chain includes 角色基础 —— 也就是
// 这个类型是不是一个角色。角色才能有独立的库。
func composesRoleKernel(cfg config.Config, typeName string) bool {
	if typeName == "" {
		return false
	}
	if typeName == cfg.RoleKernelTemplate {
		return true
	}
	// 组合类型（角色定义:猫娘）的名字里带角色内核的，也算角色。
	return strings.HasPrefix(typeName, cfg.RoleKernelTemplate+":")
}

// splitEntity moves one entity out of the global store into its own database.
//
// 先建目标库、写入、再从全局库删掉——顺序保证中途失败时数据还在全局库，
// 不会两边都没有。
func splitEntity(global entity.Store, r *router.Router, dataDir string, cfg config.Config, ent *entity.Entity) error {
	path := filepath.Join(dataDir, entityStoreDir, safeFileName(ent.ID)+".db")
	own, err := sqlite.Open(path)
	if err != nil {
		return fmt.Errorf("打开实体库 %s 失败: %w", path, err)
	}
	copyTemplates(cfg, global, own)
	types := ent.Types
	if len(types) == 0 && ent.Type != "" {
		types = []string{ent.Type}
	}
	if _, err := own.CreateWithTypes(ent.ID, types, ent.Snapshot(), keysOf(ent)); err != nil {
		_ = own.Close()
		return fmt.Errorf("搬移实体 %q 失败: %w", ent.ID, err)
	}
	global.Delete(ent.ID)
	r.Attach(ent.ID, own)
	return nil
}

// keysOf copies an entity's key map for CreateWithTypes.
func keysOf(ent *entity.Entity) map[string]string {
	if len(ent.Keys) == 0 {
		return nil
	}
	out := make(map[string]string, len(ent.Keys))
	for key, value := range ent.Keys {
		out[key] = value
	}
	return out
}

// safeFileName turns an entity id into a file name. 冒号等路径分隔符必须转义，
// 否则「角色:猫猫」会被当成子目录。
func safeFileName(id string) string {
	var out strings.Builder
	for _, r := range id {
		if r == '_' || r == '-' || (r >= '0' && r <= '9') ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r > 127 {
			out.WriteRune(r)
			continue
		}
		fmt.Fprintf(&out, "_x%04x_", r)
	}
	return out.String()
}

// copyTemplates copies every template into a new entity store.
//
// 实体库没有模板就没法解析自己的字段（ResolveOrder / clamp / 投影都靠它）。
// 全量复制而不是只复制这个实体的类型链：角色组合链随时会变，缺一个模板
// 就是运行期静默失败，代价远大于几百 KB 的重复。
func copyTemplates(cfg config.Config, global, own entity.Store) {
	_ = cfg
	for _, typeName := range global.ListTemplates() {
		template := global.GetTemplate(typeName)
		if template == nil {
			continue
		}
		own.AddTemplate(typeName, template)
		if parents := global.GetTemplateParents(typeName); len(parents) > 0 {
			own.SetTemplateParents(typeName, parents)
		}
	}
}

// headerResolver turns请求头 into a Principal, verifying the key against the
// configured http_token when one is set.
//
// 只在 http_token 非空时校验：单机/stdio 部署不配 token，不该被强制认证。
// Peer 记成实体的名字而不是明钥——日志与 journal 里不该出现凭据。
func headerResolver() nekomcp.Resolver {
	return nekomcp.ResolverFunc(func(ctx context.Context, header http.Header) (nekomcp.Principal, error) {
		principal, _ := nekomcp.HeaderPrincipal(ctx, header)
		cfg := config.Current()
		// 支持 Authorization: Bearer 与 X-Neko-Key 两种位置。
		provided := nekomcp.TokenFromHeader(header)

		// ① 配了 principals：key 必须在表里，权限按表来。
		//    「不在表里就拒绝」比「不在表里就放行」安全——否则漏配一把
		//    key 会变成万能钥匙。
		if len(cfg.Principals) > 0 {
			if provided == "" {
				// 没带 key：允许（stdio 单机、面板只读），但没有任何组权限。
				return principal, nil
			}
			rule, found := cfg.PrincipalByKey(provided)
			if !found {
				// 包哨兵错误：让 HTTP 层判 401 而不是 500。
				return nekomcp.Principal{}, fmt.Errorf("%w: key 未注册", nekomcp.ErrUnauthorized)
			}
			out := nekomcp.Principal{Peer: rule.Name, Scopes: rule.Scopes}
			if out.Peer == "" {
				out.Peer = rule.Entity
			}
			// 连接头指定的实体优先，其次才是这把 key 的默认实体。
			// 两处都要过别名：配置里写 "maomao"，客户端也发 "maomao"。
			if principal.Entity != "" {
				out.Entity = cfg.ResolveEntity(principal.Entity)
			} else {
				out.Entity = cfg.ResolveEntity(rule.Entity)
			}
			return out, nil
		}

		// ② 没配 principals：退回单 token 模式（历史行为）。
		if token := strings.TrimSpace(cfg.HttpToken); token != "" {
			if provided == "" {
				// 没带 key 的连接不拒绝：它只是没绑定实体，走并集视图。
				return principal, nil
			}
			if provided != token {
				return nekomcp.Principal{}, fmt.Errorf("%w: key 不匹配", nekomcp.ErrUnauthorized)
			}
			principal.Entity = cfg.ResolveEntity(principal.Entity)
			// 别把明钥留在 Principal 里。
			principal.Peer = principal.Entity
			if principal.Peer == "" {
				principal.Peer = "token"
			}
		}
		return principal, nil
	})
}
