// registry.go groups tool registration so a server can expose a subset of its
// capabilities.
package mcp

import (
	"fmt"
	"sort"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Group is one switchable capability set.
type Group string

const (
	// GroupEngine is entity/state/clock/tick/observation: what any host needs.
	GroupEngine Group = "engine"
	// GroupScript is .neko script apply/read/validate.
	GroupScript Group = "script"
	// GroupPersona is the gate/training surface.
	GroupPersona Group = "persona"
	// GroupPipeline is nightly/candidates/repair/flow.
	GroupPipeline Group = "pipeline"
	// GroupHost is the host-specific surface (cross-context, emote).
	GroupHost Group = "host"
)

// ALL_GROUPS lists every group in bind order; Bind with no arguments enables
// all of them.
var ALL_GROUPS = []Group{GroupEngine, GroupScript, GroupPersona, GroupPipeline, GroupHost}

// RegisterFunc registers one capability set into an SDK server. Tools keep
// their existing shape (a method that calls sdk.AddTool), so this framework
// adds grouping without touching tool bodies.
type RegisterFunc func(*sdk.Server)

// Entry is one registered capability set.
type Entry struct {
	Group    Group
	Name     string
	Register RegisterFunc
}

// Registry collects capability sets and binds a chosen subset to a server.
//
// 它还累积中间件：认证、作用域注入这些横切逻辑由业务代码在装配时链式注册，
// 框架只负责按注册顺序套在方法处理器外面。
type Registry struct {
	entries    []Entry
	middleware []sdk.Middleware
}

// Use appends middleware. 后注册的在内层，与 SDK 的 AddReceivingMiddleware
// 语义一致（先注册的先执行）。
func (r *Registry) Use(middleware ...sdk.Middleware) *Registry {
	for _, mw := range middleware {
		if mw != nil {
			r.middleware = append(r.middleware, mw)
		}
	}
	return r
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{} }

// AddGroup registers one capability set. A duplicate (group, name) replaces the
// previous entry, so tests can swap a set without rebuilding the registry.
func (r *Registry) AddGroup(group Group, name string, register RegisterFunc) *Registry {
	if register == nil {
		return r
	}
	for i, existing := range r.entries {
		if existing.Group == group && existing.Name == name {
			r.entries[i].Register = register
			return r
		}
	}
	r.entries = append(r.entries, Entry{Group: group, Name: name, Register: register})
	return r
}

// Groups returns the distinct groups currently registered, sorted.
func (r *Registry) Groups() []Group {
	seen := map[Group]bool{}
	for _, entry := range r.entries {
		seen[entry.Group] = true
	}
	out := make([]Group, 0, len(seen))
	for group := range seen {
		out = append(out, group)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Names returns the registered capability set names, sorted, for diagnostics.
func (r *Registry) Names() []string {
	out := make([]string, 0, len(r.entries))
	for _, entry := range r.entries {
		out = append(out, string(entry.Group)+"/"+entry.Name)
	}
	sort.Strings(out)
	return out
}

// Bind creates an SDK server and registers the enabled groups. An empty
// enabled list means "all groups". Unknown groups are reported as an error
// instead of being silently skipped: a typo in a group name must not produce a
// server that quietly serves fewer tools than intended.
func (r *Registry) Bind(options *sdk.ServerOptions, enabled ...Group) (*sdk.Server, error) {
	if len(enabled) == 0 {
		enabled = ALL_GROUPS
	}
	known := map[Group]bool{}
	for _, group := range ALL_GROUPS {
		known[group] = true
	}
	wanted := map[Group]bool{}
	for _, group := range enabled {
		if !known[group] {
			return nil, fmt.Errorf("mcp: 未知的能力组 %q（可用：%v）", group, ALL_GROUPS)
		}
		wanted[group] = true
	}
	server := sdk.NewServer(&sdk.Implementation{Name: "astrbox", Version: "1.0.0"}, options)
	for _, entry := range r.entries {
		if wanted[entry.Group] {
			entry.Register(server)
		}
	}
	if len(r.middleware) > 0 {
		server.AddReceivingMiddleware(r.middleware...)
	}
	return server, nil
}
