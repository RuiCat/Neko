// scriptReloadTool.go 是 neko_script_reload：把磁盘上改过的脚本重新装进运行态。
//
// 存在的理由：改完 .neko 之后重启服务要十几秒（sqlite 打开 + bootstrap +
// 全量重放），而真正需要重做的往往只是一个脚本。这个工具逐条比对源文件
// hash，只重放变了的那些——同内容跳过只要几十微秒。
//
// 用法对应两种场景：
//
//	· 外部编辑（编辑器、rsync、git checkout）把文件改了 → 调本工具生效
//	· 用 neko_script_write 写过 → 那条已经生效，本工具会跳过它
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type scriptReloadArgs struct {
	Scope string `json:"scope,omitempty" jsonschema:"重载哪一层：self（默认，自己的脚本）或 global（全局内核）"`
}

// addScriptReloadTool registers neko_script_reload.
func (s *Server) addScriptReloadTool(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "neko_script_reload",
		Description: "把磁盘上改过的脚本重新载入运行态，只重放内容变了的那些（内容未变的跳过）。" +
			"用于绕过「改完脚本要重启服务」——默认重载自己的脚本；scope=global 重载全局内核。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args scriptReloadArgs) (*mcp.CallToolResult, any, error) {
		// 读权限即可：重载不是「改脚本」，只是把磁盘上已有的内容重新装进来。
		// 真正的写入权限在 neko_script_write / apply 那里把关。
		owner, err := s.resolveScriptReloadOwner(ctx, args.Scope)
		if err != nil {
			return fail("%s", err.Error())
		}
		result := s.registry.ReplayChanged(owner)
		return jsonResult(map[string]any{
			"owner":    ownerLabel(owner),
			"replayed": result.Replayed,
			"skipped":  result.Skipped,
			"failed":   result.Failed,
			"details":  result.Details,
			"提示":       reloadHint(len(result.Replayed), len(result.Failed)),
		})
	})
}

// resolveScriptReloadOwner 决定这次重载作用于哪一层。
//
// 与读取权限同一套判据：全局脚本对所有凭据可重载（它本来就对所有凭据可读，
// 且重放的内容来自磁盘，调用方无法借此注入新东西）；实体脚本只能重载自己的。
func (s *Server) resolveScriptReloadOwner(ctx context.Context, scope string) (string, error) {
	return s.resolveScriptReadOwner(ctx, scope)
}

// ownerLabel 把归属转成给人看的样子。
func ownerLabel(owner string) string {
	if owner == "" {
		return "global"
	}
	return owner
}

// reloadHint 给一句跟结果对得上的话，避免调用方误判。
func reloadHint(replayed, failed int) string {
	switch {
	case failed > 0:
		return "部分脚本重载失败，见 failed / details；运行态仍是失败前的版本"
	case replayed == 0:
		return "没有脚本需要重载（源文件与注册表一致）"
	default:
		return "已从磁盘重新载入；规则表已更新"
	}
}
