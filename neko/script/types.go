// types.go 是注册表的全部数据形状：注册项、应用结果、错误、能力接口。
//
// 单独成文件是为了让「注册表长什么样」一眼看完，不用在 600 行实现里翻。
package registry

import (
	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
	neko "github.com/RuiCat/Neko/neko/lang"
)

// Entry is one persisted script registration.
type Entry struct {
	// Owner 是脚本归属：空表示全局脚本，否则是实体 id。
	//
	// 存在注册表里，是因为重启重放需要知道脚本该以谁的身份生效——
	// 规则带着 Owner 才会只作用于属主。
	Owner     string          `json:"owner,omitempty"`
	Hash      string          `json:"hash"`
	Templates map[string]int  `json:"templates"`
	Rules     map[string]int  `json:"rules"`
	Funcs     []string        `json:"funcs"`
	Events    []string        `json:"events"`
	FuncDefs  []FuncDefRecord `json:"func_defs"`
	EventDefs []neko.EventDef `json:"event_defs"`
}

// FuncDefRecord is the persisted form of a function definition. Params use the
// Python-compatible [[name, type], ...] encoding.
type FuncDefRecord struct {
	Name       string     `json:"name"`
	Params     [][]string `json:"params"`
	ReturnType string     `json:"return_type,omitempty"`
	Body       string     `json:"body"`
}

// ApplyError is a JSON-friendly error report.
type ApplyError struct {
	Severity string `json:"severity"`
	Line     int    `json:"line,omitempty"`
	Block    string `json:"block,omitempty"`
	Message  string `json:"message"`
	Hint     string `json:"fix_hint,omitempty"`
}

// ApplyResult mirrors the Python registry result shape.
type ApplyResult struct {
	OK bool `json:"ok"`
	// Owner 是这次应用的归属（""=全局），回给调用方是为了让「我到底改到
	// 哪一层」在结果里看得见，而不是靠推断。
	Owner    string        `json:"owner,omitempty"`
	Script   string        `json:"script"`
	Applied  AppliedCounts `json:"applied"`
	Removed  AppliedCounts `json:"removed"`
	Errors   []ApplyError  `json:"errors"`
	Warnings []ApplyError  `json:"warnings"`
	Noop     bool          `json:"noop"`
}

// AppliedCounts lists the names touched by an apply or remove.
type AppliedCounts struct {
	Templates []string `json:"templates"`
	Rules     []string `json:"rules"`
	Funcs     []string `json:"funcs,omitempty"`
	Events    []string `json:"events,omitempty"`
}

// FunctionSink is the event/function subsystem the registry feeds.
type FunctionSink interface {
	RegisterFuncs(defs []neko.FuncDef)
	UnregisterFuncs(names []string)
	RegisterEvents(defs []neko.EventDef)
	UnregisterEvents(names []string)
	Refresh()
}

// ApplyOptions 是一次脚本应用的全部输入。
//
// Owner 为空就是全局脚本——这是默认，也是历史上唯一存在的形态，所以
// 老调用方把 Owner 留空即可保持原有行为。
type ApplyOptions struct {
	// Owner 是脚本归属："" = 全局；否则是实体 id（如 `角色:猫猫`）。
	Owner string
	Name  string
	Text  string
	// Force 跳过「hash 没变就 noop」的短路。
	Force bool
}

// ReplayResult reports a replay run.
type ReplayResult struct {
	Replayed []string            `json:"replayed"`
	Skipped  []string            `json:"skipped"`
	Failed   []string            `json:"failed"`
	Details  map[string][]string `json:"details,omitempty"`
}

// RegistryStore is what the registry needs from storage: the generic engine
// surface plus the JSON-backend template sidecars it writes when a template
// changes. Declared here rather than on entity.Store so a database backend only
// has to satisfy this when it actually substitutes for the registry's writer.
type RegistryStore interface {
	entity.Store
	entity.TemplatePersister
	entity.TemplateLister
}

// RegistryEngine is what the registry needs from the rule engine: the generic
// Machine surface plus the clamp-cache invalidation it triggers right after a
// template change. Declared here so a backend without such a cache does not have
// to implement it.
type RegistryEngine interface {
	engine.Machine
	engine.BoundsInvalidator
}
