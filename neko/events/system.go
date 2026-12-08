package events

import (
	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/neko/lang"
)

// FuncRegistry is the function-executor subset managed by the system.
type FuncRegistry interface {
	Caller
	Register(def neko.FuncDef) error
	Unregister(name string)
}

// System owns the event bus, the schema bridge and the function registry.
type System struct {
	store  entity.Store
	funcs  FuncRegistry
	bus    *Bus
	bridge *Bridge
	// onFuncError 报告函数注册失败。nil 时不报（测试与最小装配）。
	//
	// 注册失败是**必须可见**的：函数体解析不了时函数根本不存在，但脚本
	// 照样"应用成功"，直到某条规则调用它才报「函数未定义」——错误出现在
	// 离原因很远的地方。
	onFuncError func(name string, err error)
}

// SetFuncErrorHandler wires the reporter for function registration failures.
func (s *System) SetFuncErrorHandler(handler func(name string, err error)) {
	s.onFuncError = handler
}

// recordFuncError forwards a registration failure to the reporter.
func (s *System) recordFuncError(name string, err error) {
	if s.onFuncError != nil {
		s.onFuncError(name, err)
	}
}

// NewSystem wires the bus and bridge around a function registry.
func NewSystem(store entity.Store, funcs FuncRegistry) *System {
	bus := NewBus(store, funcs)
	bridge := NewBridge(store, bus)
	store.SetOnCreate(func(ent *entity.Entity) { bridge.Attach(ent) })
	return &System{store: store, funcs: funcs, bus: bus, bridge: bridge}
}

// RegisterFuncs adds @函数 definitions to the executor.
func (s *System) RegisterFuncs(defs []neko.FuncDef) {
	if s.funcs == nil {
		return
	}
	for _, def := range defs {
		// 注册失败必须说出来。
		//
		// 原来 `_ =` 把错误吞了：函数体解析失败时函数根本不存在，但脚本
		// 照样"应用成功"，直到某条规则调用它才报「函数未定义」——错误
		// 出现在离原因很远的地方。实测一个多行的字典字面量就踩了这个坑。
		if err := s.funcs.Register(def); err != nil {
			s.recordFuncError(def.Name, err)
		}
	}
}

// UnregisterFuncs removes functions by name.
func (s *System) UnregisterFuncs(names []string) {
	if s.funcs == nil {
		return
	}
	for _, name := range names {
		s.funcs.Unregister(name)
	}
}

// RegisterEvents adds @事件 definitions to the bus.
func (s *System) RegisterEvents(defs []neko.EventDef) { s.bus.Register(defs) }

// UnregisterEvents removes events by name.
func (s *System) UnregisterEvents(names []string) { s.bus.Unregister(names) }

// Refresh rebuilds schemas and re-attaches entities after template changes.
func (s *System) Refresh() { s.bridge.Refresh() }

// Bus exposes the underlying event bus (for tests and inventory).
func (s *System) Bus() *Bus { return s.bus }

// Bridge exposes the change bridge (for tests and inventory).
func (s *System) Bridge() *Bridge { return s.bridge }
