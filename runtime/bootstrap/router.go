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
	"log"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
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
		if isGlobalEntity(cfg, global, id, typeName) {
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
	//
	// 类型要连同 Types 一起看：`@实例 角色:猫猫 [角色基础, 角色定义:猫娘]`
	// 建出来的实体 Type 是空的，只看 Type 会把它判成全局实体，永远搬不进
	// 自己的库。
	for _, ent := range global.ListAll() {
		if isGlobalEntity(cfg, global, ent.ID, entityTypeOf(ent)) {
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
		// 模板是**派生数据**，world.db 是权威源：老实体库里的那份是建库时的
		// 快照，内核结构一变就过时（实测 17 个模板内容比 world.db 旧、少了
		// 直肠内核）。这里每次挂库时对齐一次，只补/改、不删（实体库独有的
		// 修饰模板如「关系」不能被删）。
		if n := syncTemplates(global, own); n > 0 {
			log.Printf("astrbox: 实体库 %s 模板同步 %d 个", entry.Name(), n)
		}
		// 库里的**每个**实体都挂上，不是只挂第一个。
		//
		// 早先这里有个 break，假设「一个实体库只装一个实体」——在
		// entity_create 往角色库里写新实体之前这成立。之后就不成立了：
		// 库里有 测试房间 和 角色:猫猫，按 id 排序 测试房间 在前，
		// 于是它被挂上、真正的库主人 角色:猫猫 反而没挂上，重启后
		// 角色在自己的视图里"消失"。
		for _, ent := range own.ListAll() {
			if r.OwnOf(ent.ID) != nil {
				continue
			}
			r.Attach(ent.ID, own)
		}
	}
	return nil
}

// entityTypeOf 取实体用于放置判定的类型：优先 Type，退回 Types 的第一项。
//
// 放置策略只需要「一个能解析出模板链的类型名」，组合列表里任意一项都够
// （角色定义:猫娘 的链里有 角色基础）。Type 为空是 @实例 的正常形态。
func entityTypeOf(ent *entity.Entity) string {
	if ent == nil {
		return ""
	}
	if strings.TrimSpace(ent.Type) != "" {
		return ent.Type
	}
	if len(ent.Types) > 0 {
		return ent.Types[0]
	}
	return ""
}

// isGlobalEntity reports whether an entity belongs in the global library.
//
// 判据是「有没有角色模板」，而不是「id 叫什么」：全局库装的是被所有角色共享的
// 东西（世界、场景、房屋、物品），角色才有自己独立的库。这样加一个新容器类型
// 不需要改这里。
func isGlobalEntity(cfg config.Config, store entity.Store, id, typeName string) bool {
	for _, name := range cfg.GlobalEntities {
		if id == name || typeName == name {
			return true
		}
	}
	return !composesRoleKernel(cfg, store, typeName)
}

// composesRoleKernel reports whether a template chain includes 角色基础 —— 也就是
// 这个类型是不是一个角色。角色才能有独立的库。
// composesRoleKernel reports whether a type's chain includes the role kernel.
//
// 判据是**模板链**，不是类型名的字面形式。
//
// 旧实现只认 `角色基础` 和 `角色基础:xxx` 前缀，而内容层的角色类型叫
// `角色定义:猫娘` —— 前缀完全对不上，于是它被当成全局实体，直接建进
// world.db（没有自己独立的库）。实测用 entity_create 建 `角色:梦梦`
// 就落到了全局库，生理数据全被钳在下限（血糖 20、能量 0）。
//
// 注释原本就写着「组合类型（角色定义:猫娘）也算角色」，只是实现没跟上。
func composesRoleKernel(cfg config.Config, store entity.Store, typeName string) bool {
	if typeName == "" {
		return false
	}
	if typeName == cfg.RoleKernelTemplate {
		return true
	}
	if strings.HasPrefix(typeName, cfg.RoleKernelTemplate+":") {
		return true
	}
	if store == nil {
		return false
	}
	// 模板链里出现角色内核就说明这是个角色（角色定义:猫娘 → [角色基础, 猫娘]）。
	for _, ancestor := range store.ResolveOrder(typeName) {
		if ancestor == cfg.RoleKernelTemplate {
			return true
		}
	}
	return false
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

// syncTemplates 把 global 的模板同步到已有实体库（只补/改，不删）。
//
// 为什么需要它：新库走 copyTemplates 拿一份全量拷贝，但**之后内核再变**
// 没人管 —— world.db 有新模板、新字段，实体库里还是建库那一刻的样子。
// 症状不是报错，而是「脚本 apply 了但实体上没有这个字段」（entity_sync_schema
// 会报一堆悬空字段），或者同一个字段在 world 和角色库里解析出不同的约束。
//
// 只删不删：实体库可能带 world 没有的模板（内容层/角色专属的 @定义），
// 那是合法数据，不能因为它们 world 没有就删掉。
//
// 返回改动数（新增 + 更新），0 表示已经一致 —— 启动日志用它看是否有漂移。
func syncTemplates(global, own entity.Store) int {
	changed := 0
	for _, typeName := range global.ListTemplates() {
		gt := global.GetTemplate(typeName)
		if gt == nil {
			continue
		}
		ot := own.GetTemplate(typeName)
		if ot == nil || !reflect.DeepEqual(ot, gt) {
			own.AddTemplate(typeName, gt)
			changed++
		}
		// 父列表单独比：模板内容一样但父类型集合变了也要更。
		gp := global.GetTemplateParents(typeName)
		op := own.GetTemplateParents(typeName)
		if len(gp) > 0 || len(op) > 0 {
			if !reflect.DeepEqual(op, gp) {
				own.SetTemplateParents(typeName, gp)
				if ot != nil && reflect.DeepEqual(ot, gt) {
					changed++
				}
			}
		}
	}
	return changed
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

// KeyLookup 是按明文凭据查记录的能力（由 sqlite store 提供）。
//
// 抽成接口而不是直接依赖 *sqlite.Store：JSON 后端没有数据库，测试也想
// 用一个内存实现代替。nil 表示这个部署没有凭据表。
type KeyLookup interface {
	LookupAPIKey(token string) (sqlite.APIKey, error)
	TouchAPIKey(id string)
}

// headerResolver 把一次请求翻译成 Principal。
//
// **只有一条路：查凭据库。**
//
// 早先这里有三条分支（凭据库 / 配置文件 principals / 单 http_token），
// 而且允许 X-Neko-Entity 头覆盖 key 绑定的实体。两条都是隐患：
//
//	· 多分支 → 「改了配置没生效」，因为库里优先，谁也说不清哪套在跑
//	· 头能改实体 → 一把只读 key 改个头就能读别人的库
//
// 现在：凭据决定一切。没有凭据表（JSON 后端）就没有认证——那是单机模式，
// 也不需要认证。
func headerResolver(keys KeyLookup) nekomcp.Resolver {
	return nekomcp.ResolverFunc(func(ctx context.Context, header http.Header) (nekomcp.Principal, error) {
		provided := nekomcp.TokenFromHeader(header)
		if provided == "" {
			// 没带凭据：允许（stdio 单机、面板只读），但没有绑定也没有权限。
			return nekomcp.Principal{}, nil
		}
		if keys == nil {
			// 没有凭据表：这个部署根本没启用认证（JSON 后端 / 测试）。
			return nekomcp.Principal{}, fmt.Errorf("%w: 这个部署没有凭据表", nekomcp.ErrUnauthorized)
		}
		record, err := keys.LookupAPIKey(provided)
		if err != nil {
			if errors.Is(err, sqlite.ErrNoSuchKey) {
				return nekomcp.Principal{}, fmt.Errorf("%w: 凭据不存在", nekomcp.ErrUnauthorized)
			}
			return nekomcp.Principal{}, fmt.Errorf("%w: 查询凭据失败: %v", nekomcp.ErrUnauthorized, err)
		}
		if !record.Enabled {
			return nekomcp.Principal{}, fmt.Errorf("%w: 凭据已停用", nekomcp.ErrUnauthorized)
		}
		// 记一次使用（不影响请求）。
		go keys.TouchAPIKey(record.ID)
		return nekomcp.Principal{
			Peer:     firstNonEmpty(record.Name, record.Entity, record.ID),
			Entity:   record.Entity,
			Entities: record.Entities,
			Scopes:   record.Scopes,
			Tools:    record.Tools,
			Admin:    record.Admin,
		}, nil
	})
}

// firstNonEmpty 返回第一个非空值。
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
