// keyTools.go 是凭据管理工具：创建、列出、改权限、停用、删除、轮换。
//
// 这些工具本身受 admin 保护（见 mcp.IsAdminTool）：能管别人的凭据，
// 比「能用某个工具」危险得多，所以必须显式授予。
package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/RuiCat/Neko/store/sqlite"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// KEY_BYTES 是生成凭据的随机源长度（32 字节 → 43 字符 base64url）。
const KEY_BYTES = 32

// addKeyTools 注册凭据管理工具。
func (s *Server) addKeyTools(server *sdk.Server) {
	s.addKeyCreate(server)
	s.addKeyList(server)
	s.addKeyUpdate(server)
	s.addKeyDelete(server)
	s.addKeyRotate(server)
}

// keysOf 返回凭据表；没有时给出明确原因。
func (s *Server) keysOf() (*sqlite.Store, error) {
	if s.keys == nil {
		return nil, errors.New("凭据表未启用（需要 -store=sqlite）")
	}
	return s.keys, nil
}

// SetKeys 安装凭据表（装配时调用一次）。
func (s *Server) SetKeys(keys *sqlite.Store) { s.keys = keys }

// newToken 生成一条随机凭据。
func newToken() (string, error) {
	buf := make([]byte, KEY_BYTES)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("读随机源失败: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// keyCreateArgs 是 key_create 的参数。
type keyCreateArgs struct {
	Name     string   `json:"name" jsonschema:"这条凭据的名字（列表里显示）"`
	Entity   string   `json:"entity,omitempty" jsonschema:"主实体 id；留空表示该凭据不绑定实体"`
	Entities []string `json:"entities,omitempty" jsonschema:"额外绑定的实体 id 列表（看板同时看多个角色时用）；MCP 工具的默认作用域仍是 entity"`
	Scopes   []string `json:"scopes,omitempty" jsonschema:"允许的工具组（engine/script/persona/pipeline/host/workspace）；留空表示全部"`
	Tools    []string `json:"tools,omitempty" jsonschema:"精确的工具白名单；留空表示不额外限制"`
	Admin    bool     `json:"admin,omitempty" jsonschema:"true 表示这把凭据能管理其他凭据"`
	Note     string   `json:"note,omitempty" jsonschema:"备注"`
}

func (s *Server) addKeyCreate(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{
		Name: "key_create",
		Description: "创建一把新凭据。**明文只在这一次返回**——库里存的是哈希，" +
			"之后再也拿不到，丢了只能轮换。entity 决定它能看哪个实体的数据，" +
			"scopes 决定能用哪些工具组，tools 可再精确到单个工具。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args keyCreateArgs) (*sdk.CallToolResult, any, error) {
		keys, err := s.keysOf()
		if err != nil {
			return fail("%s", err)
		}
		if strings.TrimSpace(args.Name) == "" {
			return fail("缺少 name")
		}
		token, err := newToken()
		if err != nil {
			return fail("%s", err)
		}
		record, err := keys.AddAPIKey(sqlite.APIKey{
			Name: strings.TrimSpace(args.Name), Entity: strings.TrimSpace(args.Entity),
			Entities: normalizeEntities(args.Entities),
			Scopes:   args.Scopes, Tools: args.Tools, Admin: args.Admin,
			Enabled: true, Note: args.Note,
		}, token)
		if err != nil {
			return fail("创建失败: %s", err)
		}
		return jsonResult(map[string]any{
			"id": record.ID, "name": record.Name, "entity": record.Entity,
			"entities": record.Entities,
			"scopes":   record.Scopes, "tools": record.Tools, "admin": record.Admin,
			"prefix": record.Prefix,
			// 明文只在这里出现一次
			"token": token,
			"警告":    "这是唯一一次显示明文，请立刻保存；丢了只能用 key_rotate 换一把",
		})
	})
}

func (s *Server) addKeyList(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{
		Name: "key_list",
		Description: "列出全部凭据（只显示前缀，不显示明文）。用来看清了哪些凭据、" +
			"各自绑了哪个实体、有哪些权限、最近有没有在用。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args struct{}) (*sdk.CallToolResult, any, error) {
		keys, err := s.keysOf()
		if err != nil {
			return fail("%s", err)
		}
		records, err := keys.ListAPIKeys()
		if err != nil {
			return fail("列举失败: %s", err)
		}
		return jsonResult(map[string]any{"count": len(records), "keys": records})
	})
}

// keyUpdateArgs 是 key_update 的参数。
//
// 全部用指针：区分「没传」和「传了空值」。比如 scopes 传 [] 表示
// 「清空限制」，不传表示「保持不变」——这两件事完全不同。
type keyUpdateArgs struct {
	ID      string    `json:"id" jsonschema:"凭据 id（key_list 里能看到）"`
	Name    *string   `json:"name,omitempty" jsonschema:"新名字"`
	Entity  *string   `json:"entity,omitempty" jsonschema:"新绑定的实体 id；传空串表示解除绑定"`
	Scopes  *[]string `json:"scopes,omitempty" jsonschema:"新的工具组列表；传空数组表示不限制"`
	Tools   *[]string `json:"tools,omitempty" jsonschema:"新的工具白名单；传空数组表示不限制"`
	Admin   *bool     `json:"admin,omitempty" jsonschema:"是否授予管理权"`
	Enabled *bool     `json:"enabled,omitempty" jsonschema:"false 表示停用（保留记录但拒绝认证）"`
	Note    *string   `json:"note,omitempty" jsonschema:"备注"`
}

func (s *Server) addKeyUpdate(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{
		Name: "key_update",
		Description: "改一把凭据的权限、绑定实体或状态。只传要改的字段。" +
			"传空数组给 scopes/tools 表示「不限制」，不传表示「保持不变」。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args keyUpdateArgs) (*sdk.CallToolResult, any, error) {
		keys, err := s.keysOf()
		if err != nil {
			return fail("%s", err)
		}
		if strings.TrimSpace(args.ID) == "" {
			return fail("缺少 id")
		}
		// 保护：不允许把最后一把可用的管理凭据降权。
		// 否则一次误操作之后谁也管不了凭据了，只能改数据库文件。
		if args.Admin != nil && !*args.Admin {
			if err := s.ensureAnotherAdmin(keys, args.ID); err != nil {
				return fail("%s", err)
			}
		}
		record, err := keys.UpdateAPIKey(args.ID, sqlite.APIKeyPatch{
			Name: args.Name, Entity: args.Entity, Scopes: args.Scopes,
			Tools: args.Tools, Admin: args.Admin, Enabled: args.Enabled, Note: args.Note,
		})
		if err != nil {
			return fail("更新失败: %s", err)
		}
		return jsonResult(record)
	})
}

func (s *Server) addKeyDelete(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{
		Name:        "key_delete",
		Description: "彻底删除一把凭据（不可恢复）。会被「不能删掉最后一把管理凭据」的检查拦住。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args struct {
		ID string `json:"id" jsonschema:"凭据 id"`
	}) (*sdk.CallToolResult, any, error) {
		keys, err := s.keysOf()
		if err != nil {
			return fail("%s", err)
		}
		if strings.TrimSpace(args.ID) == "" {
			return fail("缺少 id")
		}
		if err := s.ensureAnotherAdmin(keys, args.ID); err != nil {
			return fail("%s", err)
		}
		if err := keys.DeleteAPIKey(args.ID); err != nil {
			if errors.Is(err, sqlite.ErrNoSuchKey) {
				return fail("没有 id 为 %s 的凭据", args.ID)
			}
			return fail("删除失败: %s", err)
		}
		return jsonResult(map[string]any{"id": args.ID, "deleted": true})
	})
}

func (s *Server) addKeyRotate(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{
		Name: "key_rotate",
		Description: "换掉一把凭据的明文，权限与绑定保持不变。旧 key 立即失效——" +
			"适合「怀疑泄露」或「明文丢了」两种情况。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args struct {
		ID string `json:"id" jsonschema:"凭据 id"`
	}) (*sdk.CallToolResult, any, error) {
		keys, err := s.keysOf()
		if err != nil {
			return fail("%s", err)
		}
		if strings.TrimSpace(args.ID) == "" {
			return fail("缺少 id")
		}
		current, err := keys.GetAPIKey(args.ID)
		if err != nil {
			if errors.Is(err, sqlite.ErrNoSuchKey) {
				return fail("没有 id 为 %s 的凭据", args.ID)
			}
			return fail("查询失败: %s", err)
		}
		token, err := newToken()
		if err != nil {
			return fail("%s", err)
		}
		// 先删后建：hash 上有 UNIQUE 约束，直接改哈希需要额外接口，
		// 而「删掉再按同样权限建一条」语义完全等价，且不会漏字段。
		if err := keys.DeleteAPIKey(args.ID); err != nil {
			return fail("轮换失败: %s", err)
		}
		replaced := current
		replaced.Uses = 0
		record, err := keys.AddAPIKey(replaced, token)
		if err != nil {
			return fail("轮换失败（旧凭据已删除，请重新创建）: %s", err)
		}
		return jsonResult(map[string]any{
			"id": record.ID, "name": record.Name, "entity": record.Entity,
			"entities": record.Entities,
			"scopes":   record.Scopes, "tools": record.Tools, "admin": record.Admin,
			"prefix": record.Prefix, "token": token,
			"警告": "旧明文已失效；这是新明文唯一一次显示",
		})
	})
}

// ensureAnotherAdmin 确认「除了 targetID 之外还有可用的管理凭据」。
//
// 它拦的是两种误操作：把最后一把管理 key 降权、把它删掉。两者都会让
// 系统再也没法管理凭据——只能停机去改数据库。
func (s *Server) ensureAnotherAdmin(keys *sqlite.Store, targetID string) error {
	records, err := keys.ListAPIKeys()
	if err != nil {
		return fmt.Errorf("检查管理凭据失败: %w", err)
	}
	others := 0
	for _, record := range records {
		if record.ID == targetID || !record.Admin || !record.Enabled {
			continue
		}
		others++
	}
	if others == 0 {
		return fmt.Errorf("这是最后一把可用的管理凭据，不能删或降权——" +
			"先给别的凭据开 admin，再来动它")
	}
	return nil
}

// normalizeEntities 规整附加实体列表：去空白、去重、去掉与主实体重复的项。
//
// 主实体单独存在 `entity` 列里（MCP 默认作用域要用），附加列表只放「额外的」，
// 两处都写同一个 id 会让列表里出现重复行。
func normalizeEntities(names []string) []string {
	out := make([]string, 0, len(names))
	seen := map[string]bool{}
	for _, name := range names {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}
