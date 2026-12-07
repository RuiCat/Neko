// scriptFileTools.go 是脚本文件的三个工具：读、校验、写。
//
// 三个工具都带 scope 参数（默认 self）：写脚本默认落到**自己**的实体层，
// 要改所有角色共享的内核必须显式 scope=global 且凭据有 admin 权限。
// 理由很直接：默认写全局的话，一次手滑就改到全部角色。
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type scriptReadArgs struct {
	Name  string `json:"name" jsonschema:"脚本名"`
	Scope string `json:"scope,omitempty" jsonschema:"归属：self（默认，自己实体的脚本）或 global（全局内核）"`
}

type scriptValidateArgs struct {
	Name   string `json:"name,omitempty" jsonschema:"脚本名（可选，用于安全检查上下文）"`
	Script string `json:"script" jsonschema:"完整的 .neko 脚本原文"`
	Scope  string `json:"scope,omitempty" jsonschema:"按哪个归属校验：self（默认）或 global"`
}

type scriptWriteArgs struct {
	Name         string `json:"name" jsonschema:"脚本名"`
	Script       string `json:"script" jsonschema:"完整的 .neko 脚本原文"`
	ExpectedHash string `json:"expected_hash,omitempty" jsonschema:"当前脚本 hash；覆盖已有脚本时必填"`
	Scope        string `json:"scope,omitempty" jsonschema:"写到哪里：self（默认，自己实体的脚本）或 global（全局，需要 admin）"`
}

// addScriptFileTools registers the transactional script-file tools.
func (s *Server) addScriptFileTools(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "neko_script_read",
		Description: "读取脚本源码与注册元数据（只读）。" +
			"默认读自己实体的脚本；scope=global 读全局内核（全局对所有凭据可读）。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args scriptReadArgs) (*mcp.CallToolResult, any, error) {
		owner, err := s.resolveScriptReadOwner(ctx, args.Scope)
		if err != nil {
			return fail("%s", err.Error())
		}
		view, err := s.registry.ReadScript(owner, args.Name)
		if err != nil {
			return fail("%s", err.Error())
		}
		return jsonResult(view)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: "neko_script_validate",
		Description: "编译校验脚本但不注册、不落盘（dry-run）。" +
			"按 scope 对应的归属检查隔离规则：实体脚本不能重名、不能碰别的角色。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args scriptValidateArgs) (*mcp.CallToolResult, any, error) {
		owner, err := s.resolveScriptReadOwner(ctx, args.Scope)
		if err != nil {
			return fail("%s", err.Error())
		}
		return jsonResult(s.registry.ValidateScript(owner, args.Name, args.Script))
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: "neko_script_write",
		Description: "带 hash 校验地写入并注册脚本；编译失败不落盘。" +
			"默认写自己实体的脚本；scope=global 写全局内核（需要 admin）。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args scriptWriteArgs) (*mcp.CallToolResult, any, error) {
		owner, err := s.resolveScriptOwner(ctx, args.Scope)
		if err != nil {
			return fail("%s", err.Error())
		}
		result := s.registry.WriteScript(owner, args.Name, args.Script, args.ExpectedHash)
		s.registry.CheckScript(qualifyScriptKey(owner, args.Name))
		return jsonResult(result)
	})
}

// qualifyScriptKey 和 registry 的键规则一致：实体脚本是 `实体/名`。
func qualifyScriptKey(owner, name string) string {
	if owner == "" {
		return name
	}
	return owner + "/" + name
}
