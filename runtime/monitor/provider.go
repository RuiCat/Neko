// provider.go 把 monitor 的快照内容喂给 ws 库。
//
// ws 库只提供推送机制（分区、topic、seq、背压），「快照里装什么」是业务的事
// ——这里就是那个业务实现：按 topic 分别产出，让客户端能按 topic 局部更新。
package monitor

import (
	"sort"

	"github.com/RuiCat/Neko/neko/diagnostics"
	"github.com/RuiCat/Neko/neko/entity"
	nekows "github.com/RuiCat/Neko/ws"
)

// PartitionAll 是所有实体的聚合分区（面板默认订阅它）。
const PartitionAll = "*"

// topic 名字。ws 库不认识它们，只原样放进帧里。
const (
	// TopicState 是实体状态。
	TopicState = "state"
	// TopicDiagnostics 是诊断。
	TopicDiagnostics = "diagnostics"
	// TopicTick 是 tick 结果。
	TopicTick = "tick"
	// TopicLog 是日志行。
	TopicLog = "log"
)

// DIAGNOSTIC_LIMIT 限制一次快照里的诊断条数。
const DIAGNOSTIC_LIMIT = 100

// snapshotter 是 monitor 侧的 ws.Provider 实现。
type snapshotter struct {
	store       entity.Store
	diagnostics diagnostics.StoreAPI
	latestTick  func() (map[string]any, bool)
}

// Snapshot 按 (分区, topic) 产出全量。
//
// 分区为 PartitionAll 时返回所有实体；否则只返回那一个实体。
// 这样面板订阅一次就能看全部，单角色客户端订阅自己的 id 只收自己。
func (p *snapshotter) Snapshot(partition string, topics []string) (nekows.Snapshot, error) {
	wanted := func(topic string) bool {
		if len(topics) == 0 {
			return true
		}
		for _, item := range topics {
			if item == topic {
				return true
			}
		}
		return false
	}

	result := nekows.Snapshot{Topics: map[string]any{}, Errors: map[string]error{}}
	if wanted(TopicState) {
		result.Topics[TopicState] = p.statePayload(partition)
	}
	if wanted(TopicDiagnostics) {
		result.Topics[TopicDiagnostics] = p.diagnosticsPayload()
	}
	if wanted(TopicTick) {
		if p.latestTick != nil {
			if tick, ok := p.latestTick(); ok {
				result.Topics[TopicTick] = map[string]any{"result": tick}
			} else {
				result.Topics[TopicTick] = map[string]any{"result": nil}
			}
		}
	}
	return result, nil
}

// statePayload 是该分区可见的实体快照。
func (p *snapshotter) statePayload(partition string) map[string]any {
	entities := []*entity.Entity{}
	if partition == PartitionAll {
		entities = p.store.ListAll()
	} else if ent := p.store.Get(partition); ent != nil {
		entities = append(entities, ent)
	}
	sort.Slice(entities, func(i, j int) bool { return entities[i].ID < entities[j].ID })

	rows := make([]map[string]any, 0, len(entities))
	for _, ent := range entities {
		rows = append(rows, map[string]any{
			"id": ent.ID, "type": ent.Type, "data": ent.Snapshot(),
		})
	}
	return map[string]any{"entities": rows}
}

// diagnosticsPayload 是诊断视图（与分区无关：诊断是全局的）。
func (p *snapshotter) diagnosticsPayload() map[string]any {
	if p.diagnostics == nil {
		return map[string]any{"generation": 0, "summary": nil, "items": []any{}}
	}
	filter := diagnostics.Filter{}
	return map[string]any{
		"generation": p.diagnostics.Generation(),
		"summary":    p.diagnostics.Summary(filter),
		"items":      p.diagnostics.Snapshot(filter, DIAGNOSTIC_LIMIT),
	}
}
