// emoteTools.go exposes the emote lookup as the emote_find MCP tool. The tool
// always registers; a missing data directory becomes a ❌ answer on the first
// call instead of a startup failure.
package mcpserver

import (
	"context"
	"strings"

	"github.com/RuiCat/Neko/runtime/emote"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// emoteFindArgs is the emote_find schema.
type emoteFindArgs struct {
	Text string `json:"text" jsonschema:"想表达的内容/情感，如 主人我好想你呀"`
	Top  int    `json:"top,omitempty" jsonschema:"返回数量（默认 3，最多 20）"`
}

// addEmoteTools registers emote_find.
func (s *Server) addEmoteTools(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "emote_find",
		Description: "表情查找工具：按想表达的内容语义匹配 QQ 表情库（向量检索 + 意图融合），" +
			"返回表情图片路径，可直接交给 qqbot_send_file 发送。" +
			`用法: emote_find(text="主人我好想你呀", top=3)`,
	}, func(ctx context.Context, req *mcp.CallToolRequest, args emoteFindArgs) (*mcp.CallToolResult, any, error) {
		text := strings.TrimSpace(args.Text)
		if text == "" {
			return fail("text 不能为空")
		}
		if s.emoteClient == nil {
			return fail("表情库未配置（需要 config 里的 embedding.model 或 -emotes 打开）")
		}
		// embedding 已自动关闭时直接说清楚，不让模型去猜。
		if status := s.emoteClient.EmbeddingStatus(); status != nil {
			return fail("表情检索不可用: %s。这不是用法问题，不要重试；"+
				"需要修复 embedding 配置或额度后重启服务。", status)
		}
		result, err := s.emoteClient.Find(ctx, text, args.Top)
		if err == nil && result.Source == "keyword" && len(result.Results) == 0 {
			// 没有向量库时只有关键词层，语义检索完全不工作。
			// 说清楚比返回一个空列表好——后者看起来像「没这张表情」。
			return fail("语义检索不可用：表情向量库还没建（只有关键词层，且这次没命中）。" +
				"这不是用法问题：需要先 emote_rebuild 建向量库。跨语义的查询现在查不到。")
		}
		if err != nil {
			// 把失败原因原样交给模型。如果 embedding 已自动关闭，
			// 原因里会带「已自动关闭 + 为什么」——模型据此知道
			// 不是自己用法不对，而是服务不可用，不该反复重试。
			return fail("表情匹配失败: %s", err)
		}
		return jsonResult(result)
	})
}

// SetEmoteClient wires the emote lookup backend.
func (s *Server) SetEmoteClient(client *emote.Client) {
	s.emoteClient = client
}
