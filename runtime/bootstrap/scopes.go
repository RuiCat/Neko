// scopes.go 把工具名映射到能力组，供 Principal.Scopes 强制使用。
//
// 这份映射与 mcpserver.Registry 的 AddGroup 是同一套分组，只是换个维度：
// 那边按「注册函数」分，这边按「工具名」分——中间件拿到的只有工具名。
//
// 用前缀而不是逐个列举：工具名的前缀已经是这套约定的分组标记
// （entity_* / neko_script_* / gate_* …）。新增工具只要沿用前缀就自动归类。
package bootstrap

import (
	nekomcp "github.com/RuiCat/Neko/mcp"
)

// toolGroupPrefix 是按前缀归组的规则，按顺序匹配。
var toolGroupPrefix = []struct {
	prefix string
	group  nekomcp.Group
}{
	// 实体、状态、时钟、诊断、观測 —— 任何宿主都需要的基本面。
	{"entity_", nekomcp.GroupEngine},
	{"state_machine_", nekomcp.GroupEngine},
	{"diagnostics_", nekomcp.GroupEngine},
	{"observation_", nekomcp.GroupEngine},
	{"world_clock", nekomcp.GroupEngine},
	{"event_log", nekomcp.GroupEngine},
	{"inventory", nekomcp.GroupEngine},
	{"rules_list", nekomcp.GroupEngine},
	{"behavior_vocabulary", nekomcp.GroupEngine},
	{"entity_state_set_batch", nekomcp.GroupEngine},
	// 大响应落盘后的取数工具：读自己产生的 dump，与 inventory 同组。
	{"dump_", nekomcp.GroupEngine},
	{"stats", nekomcp.GroupEngine},
	{"snapshot", nekomcp.GroupEngine},
	{"snapshot_", nekomcp.GroupEngine},

	// 实体工作区：文件 / 记忆 / 任务 / 对话。
	// 归在 engine 组：任何宿主都需要，和「能用哪些工具」的分级是两件事。
	{"fs_", nekomcp.GroupEngine},
	{"memory_", nekomcp.GroupEngine},
	{"task_", nekomcp.GroupEngine},
	{"talk_", nekomcp.GroupEngine},

	// 凭据管理：需要 admin（由 mcp.IsAdminTool 单独把关），
	// 这里归到 engine 只是让「工具组」这一维度有答案。
	{"key_", nekomcp.GroupEngine},

	// 脚本的读写与校验。
	{"neko_script_", nekomcp.GroupScript},

	// 门控与训练。
	{"gate_", nekomcp.GroupPersona},
	{"judge_run", nekomcp.GroupPersona},

	// 离线流水线。
	{"nightly_run", nekomcp.GroupPipeline},
	{"candidates_", nekomcp.GroupPipeline},
	{"candidate_", nekomcp.GroupPipeline},
	{"repair_", nekomcp.GroupPipeline},
	{"flow_run", nekomcp.GroupPipeline},

	// 宿主专用。
	{"context_", nekomcp.GroupHost},
	{"emote_", nekomcp.GroupHost},
}

// toolGroup 返回一个工具的组；未匹配返回空串（不参与 Scopes 限制）。
func toolGroup(toolName string) nekomcp.Group {
	for _, rule := range toolGroupPrefix {
		if len(toolName) >= len(rule.prefix) && toolName[:len(rule.prefix)] == rule.prefix {
			return rule.group
		}
	}
	return ""
}
