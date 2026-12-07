// Package monitor serves the local web monitor inside bin/dsh-mcp: /monitor/
// static assets, /monitor/api/* REST and /monitor/ws, all over one runtime.
package monitor

import (
	"embed"
	"errors"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/RuiCat/Neko/runtime/bootstrap"
	"github.com/RuiCat/Neko/runtime/mcpserver"
	"github.com/RuiCat/Neko/runtime/monitor/api"
	"github.com/RuiCat/Neko/runtime/monitor/auth"
	"github.com/RuiCat/Neko/runtime/push"
)

// webTree is the versioned page tree written by m5/m6 (K6 go:embed).
//
//go:embed web
var webTree embed.FS

const (
	// PREFIX is the page/static prefix.
	PREFIX = "/monitor"
	// API_PREFIX is the REST prefix from K1.
	API_PREFIX = api.PREFIX
	// WS_PATH 是推送端点。
	WS_PATH = PREFIX + "/ws"
)

// errWSToken 是 WS 握手鉴权失败。
var errWSToken = errors.New("WS 缺少或错误的 token 子协议")

// Options configures one monitor server; empty values keep the safe defaults.
type Options struct {
	// Token protects /monitor/api/* and /monitor/ws; empty means read-only.
	Token string
	// Version is reported by health and the WS hello frame.
	Version string
	// WebFS is the embedded page tree (K6 go:embed wiring lands with m6).
	WebFS fs.FS
	// AuditKeepDays overrides the 7-day audit retention.
	AuditKeepDays int
}

// Server is the /monitor HTTP handler and the owner of the process-wide
// observe hooks (tick, diagnostics, entity create/change).
type Server struct {
	runtime *bootstrap.Runtime
	mcp     *mcpserver.Server
	api     *api.Handler
	// pusher 拥有 ws hub 与全部推送装配（tick / 诊断 / 观察 / 字段变更）。
	// 与 neko-mcp serve 共用同一套实现，避免两边行为漂移。
	pusher *push.Pusher
	// wsHandler 是 /monitor/ws 的处理器（push.Pusher 提供）。
	wsHandler http.Handler
	token     string
	webFS     fs.FS
	startedAt time.Time
	closing   atomic.Bool
}

// New assembles the monitor server and installs every observe hook exactly once.
func New(runtime *bootstrap.Runtime, mcp *mcpserver.Server, options Options) *Server {
	startedAt := time.Now()
	readOnly := options.Token == ""
	webFS := options.WebFS
	if webFS == nil {
		webFS = embeddedPage()
	}
	server := &Server{
		runtime: runtime, mcp: mcp,
		token: options.Token, webFS: webFS, startedAt: startedAt,
	}
	server.pusher = push.New(runtime, mcp, push.Options{
		Version: options.Version, ReadOnly: readOnly,
		AllowedOrigins: auth.OriginAllowed,
		// 面板的前端用 astrbox.token.<token> 子协议传凭据。
		SubprotocolPrefix: auth.WS_PROTOCOL_PREFIX,
	})
	server.wsHandler = server.pusher.Handler(options.Token)
	audit := auth.NewAudit(filepath.Join(runtime.DataDir, "logs"), options.AuditKeepDays)
	server.api = api.New(api.Deps{
		Runtime: runtime, MCP: mcp, ReadOnly: readOnly, Version: options.Version,
		StartedAt: startedAt, Tick: server.pusher, Audit: audit,
	})
	server.pusher.Wire()
	return server
}

// embeddedPage returns the compiled-in web subtree, or nil when the tree is
// empty or unreadable.
func embeddedPage() fs.FS {
	sub, err := fs.Sub(webTree, "web")
	if err != nil {
		return nil
	}
	return sub
}

// wireHooks installs the process-wide observers. mcpserver and diagnostics
// define the hook types themselves, so they never import this package.

// ServeHTTP enforces the Host allowlist on every /monitor request, then routes
// WS before the REST token middleware, API behind it and static without a token.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !auth.LocalAddrAllowed(r) || !auth.HostAllowed(r.Host) {
		auth.WriteError(w, http.StatusForbidden, auth.CODE_FORBIDDEN, "Host 或连接地址不在回环白名单")
		return
	}
	path := r.URL.Path
	switch {
	case path == WS_PATH:
		s.wsHandler.ServeHTTP(w, r)
	case path == PREFIX:
		http.Redirect(w, r, PREFIX+"/", http.StatusMovedPermanently)
	case path == API_PREFIX || strings.HasPrefix(path, API_PREFIX+"/"):
		auth.Middleware(s.api, s.token).ServeHTTP(w, r)
	case strings.HasPrefix(path, PREFIX+"/"):
		s.serveStatic(w, r, path)
	default:
		api.WriteFailure(w, http.StatusNotFound, api.CODE_NOT_FOUND, "未知端点 "+path)
	}
}

// serveStatic serves one embedded page asset; an unconfigured tree answers 404
// until the m6 page is embedded.
func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request, path string) {
	if s.webFS == nil {
		api.WriteFailure(w, http.StatusNotFound, api.CODE_NOT_FOUND, "监视器页面尚未内嵌")
		return
	}
	name := strings.TrimPrefix(path, PREFIX+"/")
	if name == "" {
		name = "index.html"
	}
	if strings.Contains(name, "..") {
		api.WriteFailure(w, http.StatusNotFound, api.CODE_NOT_FOUND, "非法静态资源路径")
		return
	}
	http.ServeFileFS(w, r, s.webFS, name)
}

// Close stops accepting work and force-closes every live WebSocket connection.
func (s *Server) Close() {
	if s.closing.Swap(true) {
		return
	}
	s.pusher.CloseAll()
}

// StartedAt is the process-assembly time reported by health.
func (s *Server) StartedAt() time.Time { return s.startedAt }

// serveWS 处理 /monitor/ws 的握手。
//
// token 用子协议传（浏览器的 WebSocket 不能设自定义头），分区默认聚合分区：
// 面板要看所有实体。单角色客户端可以连上后 subscribe 自己的 id。

// splitTopics 解析逗号分隔的 topic 列表；空串返回 nil（全收）。
func splitTopics(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	out := []string{}
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
