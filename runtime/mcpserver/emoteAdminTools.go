// emoteAdminTools.go 是表情库的读写工具。
//
// 表情放在**共享文件夹**：全库一份，所有实体共用一个库，所以 emote_find
// 与 emote_list 对所有凭据开放。改库（加/删）动的是共享资产，归 admin。
package mcpserver

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/RuiCat/Neko/workspace"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// emotesOf 返回表情库；未启用时给出明确原因。
func (s *Server) emotesOf() (*workspace.EmoteLibrary, error) {
	if s.roots == nil || s.roots.Shared == nil {
		return nil, fmt.Errorf("共享文件夹未启用，表情库不可用")
	}
	library := s.roots.Emotes(s.emoteSubdir)
	if library == nil {
		return nil, fmt.Errorf("表情库未配置")
	}
	return library, nil
}

// SetEmoteSubdir 设置表情库在共享文件夹下的子目录（默认 emotes）。
func (s *Server) SetEmoteSubdir(dir string) { s.emoteSubdir = dir }

// SetEmotesEnabled 打开/关闭表情工具。
//
// 关闭时 emote_find 与 emote_* 都不注册——它们都依赖 embedding 后端，
// 没有它注册出来只会让调用方反复失败。
func (s *Server) SetEmotesEnabled(enabled bool) { s.emotesEnabled = enabled }

// addEmoteAdminTools 注册表情管理工具。
func (s *Server) addEmoteAdminTools(server *sdk.Server) {
	s.addEmoteList(server)
	s.addEmoteGet(server)
	s.addEmoteAdd(server)
	s.addEmoteRemove(server)
	s.addEmoteStats(server)
	s.addEmoteRebuildTool(server)
}

func (s *Server) addEmoteList(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{
		Name: "emote_list",
		Description: "列出表情库里的表情（文件名、描述、分类、是否已进向量库）。" +
			"可按分类过滤、按关键词搜描述。vectorized=false 的条目 emote_find 检索不到。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args struct {
		Category string `json:"category,omitempty" jsonschema:"只看这个分类"`
		Query    string `json:"query,omitempty" jsonschema:"在描述与关键词里搜"`
		Limit    int    `json:"limit,omitempty" jsonschema:"最多返回几条（默认 50）"`
	}) (*sdk.CallToolResult, any, error) {
		library, err := s.emotesOf()
		if err != nil {
			return fail("%s", err)
		}
		limit := args.Limit
		if limit <= 0 {
			limit = 50
		}
		items, err := library.List(args.Category, args.Query, limit)
		if err != nil {
			return fail("列举失败: %s", err)
		}
		return jsonResult(map[string]any{"count": len(items), "emotes": items})
	})
}

func (s *Server) addEmoteGet(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{
		Name:        "emote_get",
		Description: "取一张表情的完整信息（描述、分类、关键词、文件大小、是否已进向量库）。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args struct {
		Name string `json:"name" jsonschema:"表情文件名（emote_list 里能看到）"`
	}) (*sdk.CallToolResult, any, error) {
		library, err := s.emotesOf()
		if err != nil {
			return fail("%s", err)
		}
		info, err := library.Get(args.Name)
		if err != nil {
			return fail("%s", err)
		}
		return jsonResult(info)
	})
}

func (s *Server) addEmoteAdd(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{
		Name: "emote_add",
		Description: "加一张表情：写图片 + 写索引条目。" +
			"图片用 content_base64 直接给，或用 source_path 指向已有文件（self:/ 或 shared:/）。" +
			"不在这里算向量——加完要调 emote_rebuild，否则 emote_find 检索不到新图。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args struct {
		Name          string   `json:"name" jsonschema:"文件名（含扩展名，如 cat_happy.png）"`
		Desc          string   `json:"desc" jsonschema:"这张表情表达什么（必填，emote_find 靠它匹配）"`
		Categories    []string `json:"categories,omitempty" jsonschema:"分类（如 开心 / 难过）"`
		Keywords      []string `json:"keywords,omitempty" jsonschema:"关键词，用于检索"`
		ContentBase64 string   `json:"content_base64,omitempty" jsonschema:"图片内容（base64）；与 source_path 二选一"`
		SourcePath    string   `json:"source_path,omitempty" jsonschema:"从已有文件导入；self:/ 或 shared:/ 开头"`
	}) (*sdk.CallToolResult, any, error) {
		library, err := s.emotesOf()
		if err != nil {
			return fail("%s", err)
		}
		data, err := s.emoteBytes(ctx, args.ContentBase64, args.SourcePath)
		if err != nil {
			return fail("%s", err)
		}
		info, err := library.Add(args.Name, data, workspace.EmoteEntry{
			Desc: args.Desc, Categories: args.Categories, Keywords: args.Keywords,
		})
		if err != nil {
			return fail("添加失败: %s", err)
		}
		s.notifyWorkspaceEvent("", "emotes", "add", info.Name)
		return jsonResult(map[string]any{
			"name": info.Name, "size": info.Size, "added": true,
			"提示": "向量库已过期，emote_find 暂时检索不到这张；调 emote_rebuild 补上",
		})
	})
}

// emoteBytes 从 base64 或已有文件取图片字节。
func (s *Server) emoteBytes(ctx context.Context, base64Content, sourcePath string) ([]byte, error) {
	hasB64 := strings.TrimSpace(base64Content) != ""
	hasPath := strings.TrimSpace(sourcePath) != ""
	switch {
	case hasB64 && hasPath:
		return nil, fmt.Errorf("content_base64 与 source_path 只能给一个")
	case hasB64:
		data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(base64Content))
		if err != nil {
			return nil, fmt.Errorf("base64 解码失败: %w", err)
		}
		if len(data) > workspace.MAX_EMOTE_BYTES {
			return nil, fmt.Errorf("图片 %d 字节，超过上限 %d", len(data), workspace.MAX_EMOTE_BYTES)
		}
		return data, nil
	case hasPath:
		target, rel, err := s.resolveFS(ctx, sourcePath)
		if err != nil {
			return nil, err
		}
		info, err := target.Stat(rel)
		if err != nil {
			return nil, fmt.Errorf("读不到 %s: %w", sourcePath, err)
		}
		if info.Size > workspace.MAX_EMOTE_BYTES {
			return nil, fmt.Errorf("文件 %s 有 %d 字节，超过上限 %d", sourcePath, info.Size, workspace.MAX_EMOTE_BYTES)
		}
		return target.ReadFile(rel)
	}
	return nil, fmt.Errorf("要给 content_base64 或 source_path")
}

func (s *Server) addEmoteRemove(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{
		Name:        "emote_remove",
		Description: "删一张表情：图片 + 索引条目。向量库里的旧条目要等 emote_rebuild 才清掉。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args struct {
		Name string `json:"name" jsonschema:"表情文件名"`
	}) (*sdk.CallToolResult, any, error) {
		library, err := s.emotesOf()
		if err != nil {
			return fail("%s", err)
		}
		if err := library.Remove(args.Name); err != nil {
			return fail("%s", err)
		}
		s.notifyWorkspaceEvent("", "emotes", "remove", args.Name)
		return jsonResult(map[string]any{"name": args.Name, "removed": true})
	})
}

func (s *Server) addEmoteStats(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{
		Name: "emote_stats",
		Description: "表情库概况：图片数、索引条目数、已入向量库的条数、分类分布，" +
			"以及哪些条目缺图/缺索引/需要重建。排查「emote_find 为什么找不到」时先看它。",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args struct{}) (*sdk.CallToolResult, any, error) {
		library, err := s.emotesOf()
		if err != nil {
			return fail("%s", err)
		}
		stats, err := library.Stats()
		if err != nil {
			return fail("%s", err)
		}
		return jsonResult(stats)
	})
}
