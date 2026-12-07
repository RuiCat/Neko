// wire.go 把运行时的四类信号接进 hub。
//
// 帧形状一律用「裸帧」（type = topic），与面板既有的前端契约一致：
//
//	{"type":"tick","result":…} / {"type":"delta","entity":…} / {"type":"observation","entity":…}
package push

import (
	"github.com/RuiCat/Neko/neko/diagnostics"
	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/neko/observation"
	"github.com/RuiCat/Neko/runtime/mcpserver"
	nekows "github.com/RuiCat/Neko/ws"
)

// Wire 把运行时事件接进 hub。只能调一次。
func (p *Pusher) Wire() {
	p.wireTick()
	p.wireDiagnostics()
	p.wireObservation()
	p.wireEntityChanges()
	p.wireWorkspace()
}

// wireWorkspace 接工作区变化：推一条轻量事件到该实体分区与聚合分区。
//
// 只推「哪个区域、什么操作、哪个 id」——客户端要细节自己来读。
// 推送里塞整份数据会让帧体积失控（一个记事本可能几百 KB）。
func (p *Pusher) wireWorkspace() {
	if p.mcp == nil {
		return
	}
	p.mcp.SetWorkspaceObserver(func(entityID, area, op, id string) {
		fields := map[string]any{"entity": entityID, "area": area, "op": op, "id": id}
		p.publishTyped(entityID, TopicState, "workspace", fields)
		p.publishTyped(PartitionAll, TopicState, "workspace", fields)
	})
}

// wireTick 接 tick 结果：缓存一份给 REST，同一条再推给订阅 tick 的连接。
func (p *Pusher) wireTick() {
	if p.mcp == nil {
		return
	}
	p.mcp.SetTickObserver(func(result engine.TickResult) {
		payload := mcpserver.TickPayload(result)
		p.latestMu.Lock()
		p.latestTick = payload
		p.hasTick = true
		p.latestMu.Unlock()
		fields := map[string]any{"result": payload}
		// 聚合分区：面板/总览要看到所有 tick。
		p.publishTyped(PartitionAll, TopicTick, TopicTick, fields)
		// 每个**有连接的分区**也收到：绑定单角色的客户端只订阅自己的分区，
		// 而一个 tick 常常没有任何状态转移（hint=无状态变化），
		// 按转移实体分流就会漏推。tick 是心跳，不是变更通知。
		for _, partition := range p.hub.Partitions() {
			if partition == PartitionAll {
				continue
			}
			p.publishTyped(partition, TopicTick, TopicTick, fields)
		}
	})
}

// wireDiagnostics 接诊断：有实体归属的推给该实体与聚合分区。
func (p *Pusher) wireDiagnostics() {
	if p.runtime.Diagnostics == nil {
		return
	}
	p.runtime.Diagnostics.SetNotify(func(record diagnostics.Record, op string) {
		fields := map[string]any{"op": op, "generation": record.Generation}
		if op == "removed" {
			fields["id"] = record.ID
		} else {
			fields["record"] = record
		}
		target := record.Entity
		if target == "" {
			target = PartitionAll
		}
		p.publishTyped(target, TopicDiagnostics, TopicDiagnostics, fields)
		if target != PartitionAll {
			p.publishTyped(PartitionAll, TopicDiagnostics, TopicDiagnostics, fields)
		}
	})
}

// wireObservation 接观察事件（Observation v2）：tick 内所有写入的净变化。
//
// 它比字段 listener 更准——listener 每写一个字段触发一次，而观察事件是
// 「这个 tick 结束时该字段的净变化」。噪声层按策略过滤掉，否则一个 tick
// 会推上千条无意义数值。
func (p *Pusher) wireObservation() {
	if p.mcp == nil {
		return
	}
	policy := p.runtime.ObservationRule
	p.mcp.SetObservationSink(func(entityID string, events []observation.Event) {
		for _, event := range events {
			if policy != nil && policy.TierOf(event.Path) == observation.TierNoise {
				continue
			}
			fields := map[string]any{
				"entity": entityID,
				"data": map[string]any{
					"path": event.Path, "from": event.From, "to": event.To,
					"tickId": event.TickID, "at": event.At,
				},
			}
			p.publishTyped(entityID, TopicState, TopicObservation, fields)
			p.publishTyped(PartitionAll, TopicState, TopicObservation, fields)
		}
	})
}

// wireEntityChanges 接字段 listener：即时（不等 tick 结束）。
func (p *Pusher) wireEntityChanges() {
	if p.runtime.Store == nil {
		return
	}
	listener := func(ent *entity.Entity, path string, oldValue, newValue any) {
		fields := map[string]any{
			"entity": ent.ID, "path": path, "oldValue": oldValue, "newValue": newValue,
		}
		p.publishTyped(ent.ID, TopicState, "delta", fields)
		p.publishTyped(PartitionAll, TopicState, "delta", fields)
	}
	previous := p.runtime.Store.OnCreate()
	p.runtime.Store.SetOnCreate(func(ent *entity.Entity) {
		if previous != nil {
			previous(ent)
		}
		ent.AddChangeListener(listener)
	})
	for _, ent := range p.runtime.Store.ListAll() {
		ent.AddChangeListener(listener)
	}
}

// publishTyped 发一条裸帧。topic 决定「谁订阅能收到」，frameType 决定
// 帧的 type 字段（observation 与 delta 都归 state topic，但帧类型不同）。
func (p *Pusher) publishTyped(partition, topic, frameType string, fields map[string]any) {
	p.hub.PublishTyped(partition, topic, nekows.TypedEvent{Type: frameType, Fields: fields})
}
