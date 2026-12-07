// Package push wires the runtime's events into the ws hub: one place that knows
// which runtime signal becomes which frame on which partition.
//
// 为什么单独成包：monitor 与 neko-mcp serve 需要完全一样的推送行为。
// 复制一份会让「面板看到的」与「客户端看到的」逐渐漂移。
package push

import (
	"net/http"
	"sync"

	"github.com/RuiCat/Neko/config"
	"github.com/RuiCat/Neko/runtime/bootstrap"
	"github.com/RuiCat/Neko/runtime/mcpserver"
	nekows "github.com/RuiCat/Neko/ws"
)

// Options 是推送装配的参数。
type Options struct {
	// Version 进 hello 帧。
	Version string
	// ReadOnly 进 hello 帧：客户端据此禁用写操作。
	ReadOnly bool
	// AllowedOrigins 为空表示不校验 Origin（反代已校验的部署）。
	AllowedOrigins func(origin, host string) bool
	// SubprotocolPrefix 是凭据子协议的前缀（如 "astrbox.token."）。
	// 浏览器不能设自定义头，只能靠子协议传 token，所以前缀要与前端一致。
	// 空表示 "neko.token."。
	SubprotocolPrefix string
}

// DEFAULT_SUBPROTOCOL_PREFIX 是未指定前缀时的默认值。
const DEFAULT_SUBPROTOCOL_PREFIX = "neko.token."

// Pusher owns the ws hub and the wiring of runtime events into it.
type Pusher struct {
	hub     *nekows.Hub
	runtime *bootstrap.Runtime
	mcp     *mcpserver.Server
	opts    Options

	latestMu   sync.RWMutex
	latestTick map[string]any
	hasTick    bool
}

// New 建一个 Pusher。调用 Wire 之前不会安装任何钩子。
func New(runtime *bootstrap.Runtime, mcp *mcpserver.Server, opts Options) *Pusher {
	p := &Pusher{runtime: runtime, mcp: mcp, opts: opts}
	p.hub = nekows.NewHub(&snapshotter{
		store: runtime.Store, diagnostics: runtime.Diagnostics,
		latestTick: p.LatestTickPayload,
	}, opts.Version)
	p.hub.SetHelloExtra(map[string]any{"readOnly": opts.ReadOnly})
	// 推送侧同样受连接绑定约束：订阅别人的分区要被拒。
	p.hub.SetPolicy(nekows.PartitionPolicyFunc(partitionPolicy(runtime)))
	return p
}

// Hub 暴露底层 hub（测试与高级装配用）。
func (p *Pusher) Hub() *nekows.Hub { return p.hub }

// LatestTickPayload 返回最近一次 tick 载荷（REST /tick/latest 用）。
func (p *Pusher) LatestTickPayload() (map[string]any, bool) {
	p.latestMu.RLock()
	defer p.latestMu.RUnlock()
	return p.latestTick, p.hasTick
}

// entityResolver 把 ASCII 别名还原成真实实体 id。
//
// 运行时没有配置时原样返回：别名是可选糖，不该成为必需依赖。
func (p *Pusher) entityResolver(name string) string {
	if name == "" {
		return ""
	}
	return config.Current().ResolveEntity(name)
}

// subprotocolPrefix 返回配置的前缀或默认值。
func (p *Pusher) subprotocolPrefix() string {
	if p.opts.SubprotocolPrefix != "" {
		return p.opts.SubprotocolPrefix
	}
	return DEFAULT_SUBPROTOCOL_PREFIX
}

// Handler 返回 WS 端点。
func (p *Pusher) Handler(token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.hub.Serve(w, r, p.handshake(token, r))
	})
}

// CloseAll 关闭所有连接（停机用）。
func (p *Pusher) CloseAll() { p.hub.CloseAll() }
