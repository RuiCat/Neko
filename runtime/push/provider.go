// provider.go 把运行时的快照喂给 ws 库。
//
// ws 库只提供推送机制（分区、topic、seq、背压）；「快照里装什么」是业务的事。
// 这里就是那个业务实现：分区 = 实体 id（或 PartitionAll 聚合），topic 决定内容。
package push

import (
	"sort"

	"github.com/RuiCat/Neko/neko/diagnostics"
	"github.com/RuiCat/Neko/neko/entity"
	nekows "github.com/RuiCat/Neko/ws"
)

// PartitionAll 是聚合分区：订阅它能看到所有实体（面板、总览用）。
const PartitionAll = "*"

// topic 名字。ws 库不认识它们，只原样放进帧里。
const (
	// TopicState 是实体状态与字段变更。
	TopicState = "state"
	// TopicDiagnostics 是诊断。
	TopicDiagnostics = "diagnostics"
	// TopicTick 是 tick 结果。
	TopicTick = "tick"
	// TopicLog 是日志行。
	TopicLog = "log"
	// TopicObservation 是观察事件（Observation v2 的净变化）。
	// 它归在 TopicState 下推送——客户端订阅 state 就能同时收到 delta 与 observation。
	TopicObservation = "observation"
)

// DIAGNOSTIC_LIMIT 限制一次快照里的诊断条数。
const DIAGNOSTIC_LIMIT = 100

// snapshotter 是 push 侧的 ws.Provider 实现。
type snapshotter struct {
	store       entity.Store
	diagnostics diagnostics.StoreAPI
	latestTick  func() (map[string]any, bool)
}

// Snapshot 按 (分区, topic) 产出全量。
//
// 分区为实体 id 时只返回那个实体；这也是「一个连接只看自己的库」在推送侧的
// 落地——订阅别人的分区会被 PartitionPolicy 拦在握手/订阅阶段。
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

	result := nekowssnapshot()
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

// diagnosticsPayload 是诊断视图（全局的，与分区无关）。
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

// nekowssnapshot 建一个空的 Snapshot 载体。
func nekowssnapshot() nekows.Snapshot {
	return nekows.Snapshot{Topics: map[string]any{}, Errors: map[string]error{}}
}
