package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RuiCat/Neko/neko/script"
)

type scriptApplyArgs struct {
	Name   string `json:"name" jsonschema:"脚本名（字母/数字/下划线/中文/连字符）"`
	Script string `json:"script" jsonschema:"完整的 .neko 脚本原文"`
	Scope  string `json:"scope,omitempty" jsonschema:"应用到哪一层：self（默认，自己实体）或 global（全局，需要 admin）"`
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
		Name:        "neko_script_list",
		Description: "列出已注册的脚本名。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args struct{}) (*mcp.CallToolResult, any, error) {
		return jsonResult(map[string]any{
			"scripts": s.registry.List(),
			"items":   s.registry.ListScripts(),
		})
	})
	s.addScriptReloadTool(server)
}

type inventoryArgs struct{}

func (s *Server) addInventoryTool(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "inventory",
		Description: "查看实体/模板/规则/脚本的库存统计。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args inventoryArgs) (*mcp.CallToolResult, any, error) {
		// 库存统计按这次调用的视图算：绑定连接只统计自己 + 全局库。
		store := s.resolveStore(ctx)
		entities := make([]map[string]any, 0, store.Count())
		for _, ent := range store.ListAll() {
			entities = append(entities, map[string]any{"id": ent.ID, "type": ent.Type})
		}
		return jsonResult(map[string]any{
			"entities": entities, "entity_count": store.Count(),
			"templates": store.ListTemplates(), "template_count": len(store.ListTemplates()),
			"rules": s.machine.Rules(), "rule_count": len(s.machine.Rules()),
			"scripts": s.registry.List(), "script_count": len(s.registry.List()),
		})
	})
}
