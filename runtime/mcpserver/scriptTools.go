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
	s.addVocabularyTool(server)
}

// vocabularyArgs 是 behavior_vocabulary 的参数。
type vocabularyArgs struct {
	Query string `json:"query,omitempty" jsonschema:"按词筛选（子串匹配，留空表示全部）"`
	// Explain 为真时附带每条词由哪条规则、按什么优先级结算。
	Explain bool `json:"explain,omitempty" jsonschema:"填 true 附带认领规则与结果文案"`

	// Path 允许换成别的字段（如 行为.类型），默认 行为.主动。
	//
	// 留这个口子是因为同样的「静默丢弃」问题不止出现在 行为.主动 上，
	// 但当前只有 行为.主动 有 bfUnknown 这种兜底清理规则。
	Path string `json:"path,omitempty" jsonschema:"要查的字段路径，默认 行为.主动"`
}

// addVocabularyTool 注册 behavior_vocabulary。
//
// 存在的理由：`bfUnknown`（8990）会把任何没被认领的 `行为.主动` 静默清掉，
// 只留一句「不知道怎么做「X」」。调用方想写对动作，唯一的办法是知道词表
// 里有什么——而这个词表散在 behaviorRules / dailyRules / relationRules /
// routineTick 好几个文件里，靠读脚本猜出来的成本很高（实测踩了四次）。
//
// 这里不维护第二份词表：直接从已加载的规则反解。脚本改了词表，输出跟着变。
func (s *Server) addVocabularyTool(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "behavior_vocabulary",
		Description: "列出被规则认领的动作词（`行为.主动` 能写什么），以及每个词由哪条规则结算、" +
			"结算后 行动.结果 会变成什么。写动作前先查这里，避免词写错被 bfUnknown 静默清掉。" +
			"不维护第二份词表，直接从已加载的规则反解——脚本改了词表，这里跟着变。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args vocabularyArgs) (*mcp.CallToolResult, any, error) {
		if s.machine == nil {
			return fail("状态机未初始化，读不到规则")
		}
		path := strings.TrimSpace(args.Path)
		if path == "" {
			path = engine.ActionPath
		}
		if path != engine.ActionPath {
			// 目前只有 行为.主动 有兜底清理规则，别的字段反解没有意义。
			// 与其返回一份「看着像答案的空表」，不如直接说清楚。
			return fail("目前只支持 %s（其它字段没有 bfUnknown 这种兜底清理规则，反解没有意义）", engine.ActionPath)
		}

		doc := engine.BuildVocabulary(s.machine.Rules())
		query := strings.TrimSpace(args.Query)
		words := make([]map[string]any, 0, len(doc.Words))
		for _, word := range doc.Words {
			if query != "" && !strings.Contains(word.Word, query) {
				continue
			}
			item := map[string]any{"word": word.Word}
			if args.Explain {
				item["rules"] = word.Rules
				if word.Result != "" {
					item["result"] = word.Result
				}
			}
			words = append(words, item)
		}

		payload := map[string]any{
			"field": path,
			"count": len(words),
			"words": words,
		}
		if doc.Fallback != "" {
			payload["fallback"] = doc.Fallback
			payload["note"] = fmt.Sprintf(
				"没被上面任何一条认领的值会被 %s 静默清空（只留「不知道怎么做「X」」）。"+
					"写动作前先用这里的词；要扩词就改脚本里对应规则的 in {...} 集合。",
				doc.Fallback)
		} else {
			// 没有兜底规则是更危险的情况：写错的词会永远卡在 行为.主动 上，
			// 导致 rqFire 再也不触发、角色一动不动（历史上出过这个 bug）。
			payload["note"] = "**没有找到兜底清理规则**：写错的动作不会失效，会永久卡在 " +
				path + " 上，兜底请求从此不再触发。建议补一条 in 之外的兜底规则。"
		}
		if len(words) == 0 && query != "" {
			payload["提示"] = fmt.Sprintf("没有匹配 %q 的词。去掉 query 看全部。", query)
		} else if !args.Explain {
			payload["提示"] = "要了解每个词由哪条规则结算、结果文案是什么，传 explain=true"
		}
		return jsonResult(payload)
	})
}
