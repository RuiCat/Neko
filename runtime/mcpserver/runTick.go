// Tick execution shared by the MCP tool, the control plane and the monitor API.
package mcpserver

import (
	"fmt"
	"log"
	"time"

	"github.com/RuiCat/Neko/config"
	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
)

const (
	// OBSERVER_SLOW_THRESHOLD warns about an observer slower than this; it
	// never delays the tick itself.
	OBSERVER_SLOW_THRESHOLD = 100 * time.Millisecond
	// STATE_GATE_POLL_INTERVAL is the bounded-wait polling step for writes.
	STATE_GATE_POLL_INTERVAL = 10 * time.Millisecond
)

// TickOptions controls side effects of one tick run.
type TickOptions struct {
	// SkipSaveWhenUnchanged skips the store save when the tick produced neither
	// transitions nor conflicts. MCP state_machine_tick leaves it false so its
	// historical "always save" behavior is preserved.
	SkipSaveWhenUnchanged bool
	// SkipJournal suppresses the per-tick TurnRecord. The chat loop sets it
	// because it writes one complete record (input + answer) for the turn.
	SkipJournal bool
	// AdvanceMinutes advances the in-world clock before the tick runs (0 keeps
	// the clock frozen). The DSH bridge sets it only while a session has recent
	// activity, so the world clock follows interaction instead of wall time.
	AdvanceMinutes int
}

// RunTick executes one state-machine tick, blocking until the shared gate is
// free. scope is normalized to "*" when empty, matching the MCP tool. All side
// effects of the tick (diagnostics, state log, optional save) happen under
// tickMu so only one tick is ever in flight per process. The tick observer is
// told after tickMu is released.
func (s *Server) RunTick(scope string, options TickOptions) (engine.TickResult, error) {
	s.tickMu.Lock()
	result, err := s.runTickLocked(scope, options)
	s.tickMu.Unlock()
	s.notifyTick(result)
	return result, err
}

// TryRunTick runs one tick without queueing: when another tick or state write
// holds the gate it reports busy immediately and returns a zero TickResult with
// a nil error. On success it returns RunTick's result and error plus busy=true.
func (s *Server) TryRunTick(scope string, options TickOptions) (engine.TickResult, bool, error) {
	if !s.tickMu.TryLock() {
		return engine.TickResult{}, false, nil
	}
	result, err := s.runTickLocked(scope, options)
	s.tickMu.Unlock()
	s.notifyTick(result)
	return result, true, err
}

// runTickLocked is the tick body shared by RunTick and TryRunTick. Callers must
// hold tickMu.
func (s *Server) runTickLocked(scope string, options TickOptions) (engine.TickResult, error) {
	if scope == "" {
		scope = "*"
	}
	advanced := 0
	if options.AdvanceMinutes > 0 {
		// 超限必须报错，不能静默继续。
		//
		// 以前超限时 AdvanceWorldClock 返回错误、wrote=false，这里就把 advanced
		// 留成 0 接着跑：时钟不动、syncTickMinutes(0) 让所有 `流逝分钟 > 0` 的
		// 守卫失效、代谢与物品结算全部冻结，最后还返回 status=ok。
		// 调用方看到「成功」以为自己推进了 2000 分钟，实际一分钟都没走。
		if options.AdvanceMinutes > MAX_CLOCK_ADVANCE_MINUTES {
			return engine.TickResult{}, fmt.Errorf(
				"单次最多推进 %d 分钟（24 小时）；要跨更多时间请分批调用 tick",
				MAX_CLOCK_ADVANCE_MINUTES)
		}
		// In-world clock: only the tick path advances it, before rules evaluate.
		if _, wrote := s.AdvanceWorldClock(options.AdvanceMinutes); wrote {
			advanced = options.AdvanceMinutes
		}
	}
	// 时间轴对齐：时钟这一 tick 实际走了多少分钟，生理与物品变质就按多少分钟结算。
	// 时钟没走（手动 tick / 推进失败）时显式写 0，让 `流逝分钟 > 0` 的守卫全部失效，
	// 而不是沿用模板里那个不会变化的常量。
	minutesChanged := s.syncTickMinutes(advanced)
	result := s.machine.Tick(scope)
	s.recordTick(result)
	if s.logger != nil {
		_ = s.logger.Log(result, scope, s.snapshotStates(result))
	}
	if !options.SkipJournal {
		s.appendTurnRecord(result)
	}
	// Record this tick's net changes on the observation bus before the store
	// save; the bus cannot fail the tick.
	s.observeTick(result)
	s.publishTick(result)
	if options.SkipSaveWhenUnchanged && len(result.Transitions) == 0 && len(result.Conflicts) == 0 &&
		len(result.Writes) == 0 && !minutesChanged {
		return result, nil
	}
	if err := s.store.Save(); err != nil {
		return result, err
	}
	return result, nil
}

// notifyTick delivers one finished tick outside tickMu. Delivery is
// fire-and-forget: a slow or panicking observer never delays or breaks the
// tick, it only produces a stderr warning.
func (s *Server) notifyTick(result engine.TickResult) {
	s.tickObserverMu.RLock()
	observer := s.tickObserver
	s.tickObserverMu.RUnlock()
	if observer == nil {
		return
	}
	go func() {
		started := time.Now()
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("mcpserver: tick 观察者 panic: %v", recovered)
			}
			if elapsed := time.Since(started); elapsed > OBSERVER_SLOW_THRESHOLD {
				log.Printf("mcpserver: tick 观察者阻塞 %s（已异步投递，不影响 tick）", elapsed)
			}
		}()
		observer(result)
	}()
}

// WithStateWrite runs one state mutation under the same gate as RunTick, so
// control-plane writes (for example /session-event effects plus their save)
// serialize with in-flight ticks. It returns the callback error unchanged.
// The gate is not reentrant: the callback must not call RunTick or
// WithStateWrite, which would deadlock.
func (s *Server) WithStateWrite(run func() error) error {
	s.tickMu.Lock()
	defer s.tickMu.Unlock()
	return run()
}

// WithStateWriteTimeout acquires the state gate with a bounded wait. It returns
// acquired=false when the gate stays busy past timeout; the callback never runs
// in that case, so a timed-out write leaves no side effect behind.
func (s *Server) WithStateWriteTimeout(timeout time.Duration, run func() error) (bool, error) {
	deadline := time.Now().Add(timeout)
	for {
		if s.tickMu.TryLock() {
			defer s.tickMu.Unlock()
			return true, run()
		}
		if !time.Now().Before(deadline) {
			return false, nil
		}
		time.Sleep(STATE_GATE_POLL_INTERVAL)
	}
}

// TickPayload builds the single K1 tick payload used by the monitor REST tick,
// the monitor tick/latest endpoint and the WebSocket tick frame. Its field set
// must stay equal to the control-plane /tick payload (asserted by tests).
func TickPayload(result engine.TickResult) map[string]any {
	return map[string]any{
		"tickId":          result.TickID,
		"tick_id":         result.TickID,
		"status":          result.Status,
		"transitions":     nonNilSlice(result.Transitions),
		"conflicts":       nonNilSlice(result.Conflicts),
		"errors":          nonNilSlice(result.Errors),
		"hint":            result.ReplyHint,
		"rules_evaluated": result.RulesEvaluated,
	}
}

// nonNilSlice keeps JSON arrays as [] instead of null when nothing was produced.
func nonNilSlice[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return values
}

// elapsedMinutePath is the per-character field every time-driven script reads
// as "本 tick 走了几分钟" (metabolism, sleep, memory, education...). Syncing it
// with the world clock is what keeps one time axis.
func elapsedMinutePath() string { return config.Current().ElapsedMinutePath }

// ElapsedMinutePath exposes the configured elapsed-minute field for callers
// that need to read or assert it.
func ElapsedMinutePath() string { return elapsedMinutePath() }

// syncTickMinutes pins every time-driven reader to the minutes this tick
// actually advanced. 0 is written on purpose, not skipped: when the clock did
// not move, physiology and item spoilage must not move either, and the
// `流逝分钟 > 0` guards are what enforce that.
//
// It reports whether any value actually changed, so a steady 0 costs neither a
// write nor a save.
func (s *Server) syncTickMinutes(minutes int) bool {
	if s.store == nil {
		return false
	}
	changed := setIfChanged(s.store.Get(worldEntityID()), config.Current().WorldStepPath, minutes)
	for _, ent := range s.store.ListAll() {
		if setIfChanged(ent, elapsedMinutePath(), minutes) {
			changed = true
		}
	}
	return changed
}

// setIfChanged writes path only when the stored value differs. Unknown paths are
// left alone: an entity that does not compose the time kernel has nothing to
// sync, and creating the field would invent state the template never declared.
func setIfChanged(ent *entity.Entity, path string, value any) bool {
	if ent == nil || path == "" {
		return false
	}
	current, err := ent.Get(path)
	if err != nil {
		return false
	}
	if fmt.Sprint(current) == fmt.Sprint(value) {
		return false
	}
	return ent.Set(path, value) == nil
}
