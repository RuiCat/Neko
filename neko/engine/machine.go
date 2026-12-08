// machine.go defines the state-machine interface the rest of the runtime
// programs against. *StateMachine is the implementation; tests and alternative
// runtimes (a replay oracle, a remote engine) can implement the same interface.
package engine

import (
	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/vfs"
)

// Machine is everything the runtime, the script registry and the flow layer
// need from the rule engine.
//
// Included: rule CRUD (the registry applies and removes scripts), Tick (the
// only execution entry), conflict arbitration, and the two wiring setters.
//
// Not included on purpose: the clamp-bounds cache control (InvalidateBounds) —
// it is an implementation optimisation that only the registry touches right
// after a template change. Callers that need it ask for BoundsInvalidator.
type Machine interface {
	// Rules
	AddRule(rule Rule)
	AddRules(rules []Rule)
	RemoveRule(ruleID string) bool
	GetRule(ruleID string) *Rule
	Rules() []Rule

	// Execution
	Tick(scope string) TickResult

	// Conflicts
	PendingConflicts() []Conflict
	ResolveConflict(conflictID string, targetState map[string]any, reason string) bool
	ResolveConflictWithEffects(conflictID string, targetState map[string]any, reason string, effects []Op) bool

	// Judging (candidate validation outside of a tick)
	Judge(candidate Candidate) (Verdict, error)

	// SetSpeaker wires the channel that actually delivers a role's speech.
	// nil keeps the intent in the data without sending (see speech.go).
	SetSpeaker(speaker Speaker)

	// SetReader wires the channel that marks messages read. nil keeps the
	// intent in the data without marking (see mailboxRead.go).
	SetReader(reader Reader)

	// SetMailboxSource wires the source of unread messages the tick projects
	// onto each role (see mailbox.go). nil disables the projection.
	SetMailboxSource(source MailboxSource)

	// ValidateWrite applies the template's declared type and range to a write
	// that does not come from a rule (tools, control plane). Rules already go
	// through clampValue; direct writes would otherwise bypass every constraint.
	ValidateWrite(target *entity.Entity, path string, value any) (any, error)

	// Wiring
	SetFuncCaller(caller FuncCaller)
	// SetDecisionLog points decision persistence at path within fs. A nil fs
	// disables it; the log is written through the same file-system interface as
	// everything else.
	SetDecisionLog(fs vfs.FS, path string)
}

// BoundsInvalidator drops the numeric clamp cache. Separate because a database
// or remote backend has no such cache, and only the script registry needs it.
type BoundsInvalidator interface {
	InvalidateBounds()
}

// MachineStore is the storage a machine needs to construct one. Declared here so
// a caller does not have to know the concrete *entity.MemStore.
type MachineStore interface {
	entity.Store
}

// StateMachine must always satisfy Machine; the assertion keeps the interface
// and the implementation from drifting apart silently.
var _ Machine = (*StateMachine)(nil)
