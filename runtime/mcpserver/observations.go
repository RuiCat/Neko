// observations.go wires the observation bus into the tick pipeline and the
// direct-write path; it replaces the retired per-entity event boards.
package mcpserver

import (
	"time"

	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/observation"
)

// SetObservations wires the shared observation bus and its policy. Without it
// the tick behaves exactly as before, with no observation side effect.
func (s *Server) SetObservations(bus observation.BusAPI, policy observation.PolicyAPI) {
	s.observations = bus
	s.observationPolicy = policy
}

// SetObservationSink 安装观察事件的下游消费者（ws 推送）。
//
// Observation v2 是 append-only 流，本身不通知；谁要实时收到就注册在这里。
// 回调在 tick 内被调用，必须自己保证非阻塞——它的实现方（ws）用有界队列。
func (s *Server) SetObservationSink(sink func(entityID string, events []observation.Event)) {
	s.observationSink = sink
}

// observeTick records one finished tick's net changes on the observation bus.
// The bus never fails a tick: a broken observation stream only loses detail.
func (s *Server) observeTick(result engine.TickResult) {
	if s.observations == nil {
		return
	}
	at := time.Now()
	for _, group := range observation.ChangesFromWrites(result.Writes) {
		events := observation.EventsForEntity(group.Entity, group.Changes, result.TickID, at)
		s.observations.AppendAll(events)
		s.emitObservation(group.Entity, events)
	}
}

// emitObservation 把事件交给下游（如果有）。
func (s *Server) emitObservation(entityID string, events []observation.Event) {
	if s.observationSink == nil || len(events) == 0 {
		return
	}
	s.observationSink(entityID, events)
}

// observeDirect records writes that bypass the tick (MCP tools and the control
// plane), so subscription pushes see them too.
func (s *Server) observeDirect(entityID string, changes []observation.Change, source string) {
	if s.observations == nil || len(changes) == 0 {
		return
	}
	events := observation.EventsForEntity(entityID, changes, "direct:"+source, time.Now())
	s.observations.AppendAll(events)
	s.emitObservation(entityID, events)
}

// seedObservations records one entity's current non-noise state as the
// baseline of its stream, so a state card has content before the first change.
func (s *Server) seedObservations(entityID string, state map[string]any) {
	if s.observations == nil || entityID == "" {
		return
	}
	observation.SeedEntity(s.observations, s.ObservationPolicy(), entityID, state)
}

// Observations returns the observation bus, or nil when the server was built
// without one (tests and embedders).
func (s *Server) Observations() observation.BusAPI { return s.observations }

// ObservationPolicy returns the active policy, falling back to the built-in one
// so read paths never have to guard against nil.
func (s *Server) ObservationPolicy() observation.PolicyAPI {
	if s.observationPolicy == nil {
		return observation.DefaultPolicy()
	}
	return s.observationPolicy
}
