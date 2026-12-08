package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/script"
)

type scriptApplyArgs struct {
	Name   string `json:"name" jsonschema:"脚本名（字母/数字/下划线/中文/连字符）"`
	Script string `json:"script" jsonschema:"完整的 .neko 脚本原文"`
	Scope  string `json:"scope,omitempty" jsonschema:"应用到哪一层：self（默认，自己实体）或 global（全局，需要 admin）"`
}

// scriptListArgs 是 neko_script_list 的参数。
type scriptListArgs struct {
	Detail bool `json:"detail,omitempty" jsonschema:"填 true 返回每个脚本的元数据；默认只给名字"`
}

type scriptNameArgs struct {
	Name  string `json:"name" jsonschema:"脚本名"`
	Scope string `json:"scope,omitempty" jsonschema:"哪一层的脚本：self（默认）或 global"`
}

func (s *Server) addScriptTools(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "neko_script_apply",
		Description: "解析并应用一段 .neko 脚本（模板 + 规则 + 函数 + 事件），增量注册。" +
			"默认应用到自己实体的脚本层；scope=global 才动全局内核（需要 admin）。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args scriptApplyArgs) (*mcp.CallToolResult, any, error) {
		owner, err := s.resolveScriptOwner(ctx, args.Scope)
		if err != nil {
			return fail("%s", err.Error())
		}
		result := s.registry.Apply(registry.ApplyOptions{
			Owner: owner, Name: args.Name, Text: args.Script,
		})
		return jsonResult(result)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: "neko_script_remove",
		Description: "移除已注册脚本并释放其模板与规则引用。" +
			"默认移除自己实体的脚本；scope=global 移除全局脚本（需要 admin）。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args scriptNameArgs) (*mcp.CallToolResult, any, error) {
		owner, err := s.resolveScriptOwner(ctx, args.Scope)
		if err != nil {
			return fail("%s", err.Error())
		}
		return jsonResult(s.registry.Remove(owner, args.Name))
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: "neko_script_list",
		Description: "列出已注册的脚本名（默认只给名字，够用来挑要看哪个）。" +
			"要 hash / 规则数 / 路径这些元数据就传 detail=true —— 126 个脚本的元数据有 22 KB，" +
			"大多数时候用不上。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args scriptListArgs) (*mcp.CallToolResult, any, error) {
		names := s.registry.List()
		payload := map[string]any{"count": len(names), "scripts": names}
		if args.Detail {
			payload["items"] = s.registry.ListScripts()
		} else {
			payload["提示"] = "要元数据（hash / 规则数 / 路径）就传 detail=true；看内容用 neko_script_read"
		}
		return jsonResult(payload)
	})
	s.addScriptReloadTool(server)
}

// MAX_RULES_PAGE 是 rules_list 单页上限。
//
// 实测 216 条规则里取 100 条要 55 KB —— 虽然还在 64 KB 上限内，但一次
// 拿掉大半上下文不该是「翻一页」的默认代价。50 条约 28 KB，留足余量；
// 真需要更多就用 query 缩小范围，而不是靠翻页硬拉。
const MAX_RULES_PAGE = 50

type inventoryArgs struct{}

func (s *Server) addInventoryTool(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "inventory",
		Description: "查看实体/模板/规则/脚本的库存统计。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args inventoryArgs) (*mcp.CallToolResult, any, error) {
		// 库存统计按这次调用的视图算：绑定连接只统计自己 + 全局库。
		//
		// **只给计数与 id，不给规则/模板全文**。返回全文时实测 162 KB
		// （216 条规则的定义），客户端拼进上下文直接卡死。要明细用
		// rules_list / entity_state_get 这些带分页的专用工具。
		store := s.resolveStore(ctx)
		entities := make([]map[string]any, 0, store.Count())
		for _, ent := range store.ListAll() {
			entities = append(entities, map[string]any{"id": ent.ID, "type": ent.Type})
		}
		rules := s.machine.Rules()
		byPriority := map[string]int{}
		for _, rule := range rules {
			byPriority[fmt.Sprintf("%d", rule.Priority/1000*1000)]++
		}
		return jsonResult(map[string]any{
			"entities": entities, "entity_count": store.Count(),
			"templates": store.ListTemplates(), "template_count": len(store.ListTemplates()),
			"rule_count":    len(rules),
			"rules_by_band": byPriority,
			"scripts":       s.registry.List(), "script_count": len(s.registry.List()),
			"提示": "这里是统计。规则全文用 rules_list（带分页），单个实体数据用 entity_state_get",
		})
	})

	type rulesListArgs struct {
		Limit  int    `json:"limit,omitempty" jsonschema:"最多返回多少条；默认 20，上限 100"`
		Offset int    `json:"offset,omitempty" jsonschema:"从第几条开始；默认 0"`
		Query  string `json:"query,omitempty" jsonschema:"按 id/描述/主体过滤（子串匹配，留空表示全部）"`
	}
	mcp.AddTool(server, &mcp.Tool{
		Name: "rules_list",
		Description: fmt.Sprintf("分页列出规则（含条件与动作）。用 query 过滤到关心的那几条，"+
			"别一次拉全量——全量规则定义有上百 KB。单页上限 %d 条。", MAX_RULES_PAGE),
	}, func(ctx context.Context, req *mcp.CallToolRequest, args rulesListArgs) (*mcp.CallToolResult, any, error) {
		all := s.machine.Rules()
		query := strings.ToLower(strings.TrimSpace(args.Query))
		filtered := make([]engine.Rule, 0, len(all))
		for _, rule := range all {
			if query == "" {
				filtered = append(filtered, rule)
				continue
			}
			haystack := strings.ToLower(rule.ID + " " + rule.Desc + " " + rule.Match)
			if strings.Contains(haystack, query) {
				filtered = append(filtered, rule)
			}
		}
		offset := args.Offset
		if offset < 0 {
			offset = 0
		}
		if offset > len(filtered) {
			offset = len(filtered)
		}
		limit := args.Limit
		if limit <= 0 {
			limit = 20
		}
		if limit > MAX_RULES_PAGE {
			limit = MAX_RULES_PAGE
		}
		end := offset + limit
		if end > len(filtered) {
			end = len(filtered)
		}
		return jsonResult(map[string]any{
			"total":  len(filtered),
			"offset": offset,
			"shown":  end - offset,
			"rules":  filtered[offset:end],
			"提示":     "还有更多就带 offset 继续取",
		})
	})
}
