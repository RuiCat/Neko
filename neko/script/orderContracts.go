// orderContracts.go 是「同一 tick 内谁必须先跑」的声明式清单。
//
// 为什么不是自动分析：试过全量静态分析（找出「A 清空字段 F，B 在更高
// 优先级读 F」），244 条规则里报出 165 对，其中绝大多数是**有意的**
// 互斥动作链——`ixEatHeld` 与 `ixEatNearby` 都处理「吃」这个动作值，
// 但一个针对手持、一个针对脚边，条件靠 `持有人` 区分，互不冲突。
//
// 判定「两条规则的条件是否可能同时成立」需要可满足性分析，代价远超收益。
//
// 反过来做：把**踩过的每个顺序 bug** 固化成一条契约。零误报，
// 而且契约本身就是文档——写明「为什么这条必须先跑」。
// 将来谁调优先级，启动时就报、测试立刻失败。
package registry

import (
	"fmt"
	"sort"

	"github.com/RuiCat/Neko/neko/diagnostics"
)

// OrderContract 声明「A 必须先于 B 跑」。
type OrderContract struct {
	// Earlier 是先跑的规则 id。
	Earlier string
	// Later 是后跑的规则 id。
	Later string
	// Shared 是两者共享的字段（读/写同一个字段，顺序才有意义）。
	Shared string
	// Why 说明为什么顺序重要——写在诊断与测试失败信息里。
	Why string
}

// ORDER_CONTRACTS 是全部已知的顺序契约。
//
// 每一条都对应一个真实踩过的 bug。没有踩过的不要往这里加：
// 这份清单的价值在于「每条都有血」，加了推测性的条目会让它变成噪音，
// 之后没人愿意维护。
var ORDER_CONTRACTS = []OrderContract{
	{
		Earlier: "rlPetBond",
		Later:   "rlPassiveGood",
		Shared:  "行为.主动",
		Why:     "关系累计要用 行为.主动 认出「对谁产生好感」，而 rlPassiveGood 会清空它。后者先跑则前者永远读不到。",
	},
	{
		Earlier: "rlPraiseBond",
		Later:   "rlPassiveGood",
		Shared:  "行为.主动",
		Why:     "同上：被夸的关系累计要赶在被动结果清空之前。",
	},
	{
		Earlier: "rlHurtBond",
		Later:   "rlPassiveBad",
		Shared:  "行为.主动",
		Why:     "被凶的关系下降要赶在 rlPassiveBad 清空之前。实测这两条顺序反了之后，被凶 5 次关系一点没动。",
	},
	{
		Earlier: "auDrink",
		Later:   "auEat",
		Shared:  "交互.动作",
		Why:     "渴死比饿死快，同一 tick 里两者都成立时先喝水。auDrink 会占用 交互.动作。",
	},
	{
		Earlier: "auSpeak",
		Later:   "auSpoken",
		Shared:  "自主.想说话对象",
		Why:     "auSpeak 写意图、auSpoken 清理它。顺序反了会先清后写，意图永远清不掉。",
	},
	{
		Earlier: "acStart",
		Later:   "acAdvance",
		Shared:  "行动.阶段",
		Why:     "acStart 把阶段置为「执行」，acAdvance 只在「执行」时推进进度。反了则进度永不前移。",
	},
	{
		Earlier: "lcRoomArrive",
		Later:   "lcRoomReset",
		Shared:  "行动.当前",
		Why:     "lcRoomArrive 要用 行动.目标 落到新房间，lcRoomReset 会清空 行动.当前/目标。后者先跑则永远到不了。",
	},
}

// CheckOrderContracts 检查全部契约，返回违反项。
//
// 规则不存在时跳过（脚本可能没加载），避免把「不存在的规则」当成顺序错误。
func (r *Registry) CheckOrderContracts() []OrderContract {
	if r.engine == nil {
		return nil
	}
	priority := map[string]int{}
	exists := map[string]bool{}
	for _, rule := range r.engine.Rules() {
		priority[rule.ID] = rule.Priority
		exists[rule.ID] = true
	}
	violated := make([]OrderContract, 0, 2)
	for _, contract := range ORDER_CONTRACTS {
		if !exists[contract.Earlier] || !exists[contract.Later] {
			continue
		}
		earlyAt := priority[contract.Earlier]
		lateAt := priority[contract.Later]
		if earlyAt >= lateAt {
			violated = append(violated, contract)
		}
	}
	sort.SliceStable(violated, func(i, j int) bool { return violated[i].Earlier < violated[j].Earlier })
	return violated
}

// reportOrderViolations 把违反的契约写进诊断。
func (r *Registry) reportOrderViolations() int {
	if r.diagnostics == nil {
		return 0
	}
	violated := r.CheckOrderContracts()
	for _, contract := range violated {
		emitOrderDiagnostic(r.diagnostics, contract)
	}
	return len(violated)
}

// emitOrderDiagnostic 写一条顺序违约的诊断。
func emitOrderDiagnostic(store diagnostics.StoreAPI, contract OrderContract) {
	store.Add(diagnostics.Record{
		Code:     "rule.order.violated",
		Severity: diagnostics.SEVERITY_ERROR,
		Source:   "rule-lint",
		Script:   contract.Earlier,
		Message: fmt.Sprintf("%s 的优先级必须小于 %s（共享字段 %s）",
			contract.Earlier, contract.Later, contract.Shared),
		Hint: contract.Why,
	})
}
