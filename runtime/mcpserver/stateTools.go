package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/RuiCat/Neko/config"
	"github.com/RuiCat/Neko/neko/engine"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type tickArgs struct {
	Scope string `json:"scope,omitempty" jsonschema:"作用范围：* 全部 / 角色基础[*] 只处理 NPC"`
	// AdvanceMinutes 先推进世界时钟再跑 tick（0 = 时钟不动）。
	//
	// 没有它的时候，MCP 客户端只能调 world_clock 单独推进时间，而代谢是按
	// 「本 tick 实际推进的分钟数」结算的——于是时钟走了、饱食却不变。
	AdvanceMinutes int `json:"advance_minutes,omitempty" jsonschema:"先推进的分钟数；填 0 表示不推进时钟。同时驱动代谢结算"`
}

type resolveArgs struct {
	ConflictID  string `json:"conflict_id" jsonschema:"冲突ID（来自 tick 的 conflicts）"`
	TargetState string `json:"target_state" jsonschema:"目标状态（JSON 对象，如 {\"身体\":\"疲惫\"}）"`
	Reason      string `json:"reason,omitempty" jsonschema:"决策理由"`
	SideEffects string `json:"side_effects,omitempty" jsonschema:"附加操作（JSON 数组）"`
}

func (s *Server) addStateMachineTools(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "state_machine_tick",
		Description: "推进状态机一个周期；返回 transitions 与 conflicts。" +
			"传 advance_minutes 会先推进世界时钟再结算，代谢（饱食/饥饿/疲劳）按推进的分钟数变化；" +
			"不传则时钟不动、代谢也不动。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args tickArgs) (*mcp.CallToolResult, any, error) {
		// 参数校验先做，错误信息才对得上原因。
		// 全塞进「状态机执行后保存失败」里会让人以为写盘出了问题，
		// 而实际只是 advance_minutes 超了上限。
		if args.AdvanceMinutes > MAX_CLOCK_ADVANCE_MINUTES {
			return fail("advance_minutes 最多 %d（24 小时）；要跨更多时间请分批调用 tick",
				MAX_CLOCK_ADVANCE_MINUTES)
		}
		result, err := s.RunTick(args.Scope, TickOptions{AdvanceMinutes: args.AdvanceMinutes})
		if err != nil {
			return fail("状态机执行失败: %s", err)
		}
		// 返回摘要而不是完整 TickResult：后者一次 tick 实测 948 KB
		// （writes 里 745 条完整嵌套值占 68%），会把客户端撑爆。
		// 具体值随时可以 entity_state_get 查，而且是结算后的真值。
		return jsonResult(summarizeTick(result))
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "state_machine_resolve",
		Description: "解决 tick 返回的状态冲突（人工/LLM 仲裁）。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args resolveArgs) (*mcp.CallToolResult, any, error) {
		target := map[string]any{}
		if err := json.Unmarshal([]byte(args.TargetState), &target); err != nil {
			return fail("target_state 必须是 JSON 对象: %s", err)
		}
		var effects []engine.Op
		if args.SideEffects != "" {
			if err := json.Unmarshal([]byte(args.SideEffects), &effects); err != nil {
				return fail("side_effects 必须是 JSON 数组: %s", err)
			}
		}
		var entityID string
		for _, conflict := range s.machine.PendingConflicts() {
			if conflict.ConflictID == args.ConflictID {
				entityID = conflict.EntityID
				break
			}
		}
		if err := s.WithStateWrite(func() error {
			if !s.machine.ResolveConflictWithEffects(args.ConflictID, target, args.Reason, effects) {
				return fmt.Errorf("冲突 %s 不存在或已解决", args.ConflictID)
			}
			if s.diagnostics != nil && entityID != "" {
				s.diagnostics.ClearByCodeEntity("tick.conflict.pending", entityID)
			}
			if err := s.resolveStore(ctx).Save(); err != nil {
				return fmt.Errorf("保存失败: %s", err)
			}
			return nil
		}); err != nil {
			return fail("%s", err)
		}
		return textResult("✅ 冲突 " + args.ConflictID + " 已解决")
	})
}

// snapshotStates captures the key states of entities touched by this tick,
// mirroring the Python state logger's snapshot section.
func (s *Server) snapshotStates(result engine.TickResult) map[string]map[string]any {
	cfg := config.Current()
	snapshots := map[string]map[string]any{}
	for _, transition := range result.Transitions {
		if transition.EntityID == "" {
			continue
		}
		if _, seen := snapshots[transition.EntityID]; seen {
			continue
		}
		// tick 结果是跨实体的（一次 tick 可能触及多个角色），所以这里读并集：
		// 快照要覆盖这个 tick 碰到的每一个实体，而不是某个连接绑定的那一个。
		ent := s.store.Get(transition.EntityID)
		if ent == nil {
			continue
		}
		snapshots[transition.EntityID] = map[string]any{
			"体力":   ent.GetOrNone(cfg.DefaultStateSubgroup + ".体力"),
			"身体状态": ent.GetOrNone(cfg.StateGroup + ".身体"),
			"情绪":   ent.GetOrNone(cfg.StateGroup + ".情绪"),
		}
	}
	return snapshots
}
