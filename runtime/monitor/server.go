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
	"sync"
	"sync/atomic"
	"time"

	"github.com/RuiCat/Neko/neko/diagnostics"
	"github.com/RuiCat/Neko/neko/engine"
	"github.com/RuiCat/Neko/neko/entity"
	"github.com/RuiCat/Neko/neko/observation"
	"github.com/RuiCat/Neko/runtime/bootstrap"
	"github.com/RuiCat/Neko/runtime/mcpserver"
	"github.com/RuiCat/Neko/runtime/monitor/api"
	"github.com/RuiCat/Neko/runtime/monitor/auth"
	nekows "github.com/RuiCat/Neko/ws"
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
	hub     *nekows.Hub
	// latestTick 缓存最近一次 tick 载荷，供 REST /tick/latest 读取。
	latestTickMu sync.RWMutex
	latestTick   map[string]any
	hasTick      bool
	token        string
	webFS        fs.FS
	startedAt    time.Time
	closing      atomic.Bool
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
	// ws 库提供推送机制，monitor 提供快照内容（provider.go）。
	hub := nekows.NewHub(&snapshotter{
		store: runtime.Store, diagnostics: runtime.Diagnostics,
		latestTick: server.LatestTickPayload,
	}, options.Version)
	// hello 帧要带 readOnly，前端据此禁用写操作。
	hub.SetHelloExtra(map[string]any{"readOnly": readOnly})
	server.hub = hub
	audit := auth.NewAudit(filepath.Join(runtime.DataDir, "logs"), options.AuditKeepDays)
	server.api = api.New(api.Deps{
		Runtime: runtime, MCP: mcp, ReadOnly: readOnly, Version: options.Version,
		StartedAt: startedAt, Tick: server, Audit: audit,
	})
	server.wireHooks()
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
func (s *Server) wireHooks() {
	// tick 结果：缓存一份给 REST，同一条再推给订阅 tick 的连接。
	s.mcp.SetTickObserver(func(result engine.TickResult) {
		payload := mcpserver.TickPayload(result)
		s.latestTickMu.Lock()
		s.latestTick = payload
		s.hasTick = true
		s.latestTickMu.Unlock()
		// 裸帧：面板期望 {"type":"tick","result":...}，不是 event 包装。
		s.hub.PublishTyped(PartitionAll, TopicTick, nekows.TypedEvent{
			Type: TopicTick, Fields: map[string]any{"result": payload},
		})
	})
	s.runtime.Diagnostics.SetNotify(func(record diagnostics.Record, op string) {
		frame := map[string]any{"op": op, "generation": record.Generation}
		if op == "removed" {
			frame["id"] = record.ID
		} else {
			frame["record"] = record
		}
		// 诊断按实体分流：有 entity 的推给该实体，没有的推给聚合分区。
		target := record.Entity
		if target == "" {
			target = PartitionAll
		}
		event := nekows.TypedEvent{Type: TopicDiagnostics, Fields: frame}
		s.hub.PublishTyped(target, TopicDiagnostics, event)
		if target != PartitionAll {
			s.hub.PublishTyped(PartitionAll, TopicDiagnostics, event)
		}
	})
	// 观察事件（Observation v2）：tick 内所有写入的 net 变化。
	// 它比字段 listener 更准——listener 每个字段写一次就触发一次，
	// 而观察事件是「这个 tick 结束时该字段的净变化」。
	s.mcp.SetObservationSink(func(entityID string, events []observation.Event) {
		for _, event := range events {
			// 噪声层不推：observation 策略已经在外层标好 tier，这里按 tier 过滤。
			if s.runtime.ObservationRule != nil && s.runtime.ObservationRule.TierOf(event.Path) == observation.TierNoise {
				continue
			}
			payload := map[string]any{
				"path": event.Path, "from": event.From, "to": event.To,
				"tickId": event.TickID, "at": event.At,
			}
			typed := nekows.TypedEvent{Type: "observation", Fields: map[string]any{
				"entity": entityID, "data": payload,
			}}
			s.hub.PublishTyped(entityID, TopicState, typed)
			s.hub.PublishTyped(PartitionAll, TopicState, typed)
		}
	})
	listener := func(ent *entity.Entity, path string, oldValue, newValue any) {
		// 裸帧：面板期望 {"type":"delta","entity":...}。
		event := nekows.TypedEvent{Type: "delta", Fields: map[string]any{
			"entity": ent.ID, "path": path, "oldValue": oldValue, "newValue": newValue,
		}}
		// 一次变更推两个分区：该实体自己的（单角色客户端），与聚合分区（面板）。
		s.hub.PublishTyped(ent.ID, TopicState, event)
		s.hub.PublishTyped(PartitionAll, TopicState, event)
	}
	previous := s.runtime.Store.OnCreate()
	s.runtime.Store.SetOnCreate(func(ent *entity.Entity) {
		if previous != nil {
			previous(ent)
		}
		ent.AddChangeListener(listener)
	})
	for _, ent := range s.runtime.Store.ListAll() {
		ent.AddChangeListener(listener)
	}
}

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
		s.serveWS(w, r)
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
	s.hub.CloseAll()
}

// StartedAt is the process-assembly time reported by health.
func (s *Server) StartedAt() time.Time { return s.startedAt }

// LatestTickPayload 实现 api 需要的 tick 读取接口。
func (s *Server) LatestTickPayload() (map[string]any, bool) {
	s.latestTickMu.RLock()
	defer s.latestTickMu.RUnlock()
	return s.latestTick, s.hasTick
}

// serveWS 处理 /monitor/ws 的握手。
//
// token 用子协议传（浏览器的 WebSocket 不能设自定义头），分区默认聚合分区：
// 面板要看所有实体。单角色客户端可以连上后 subscribe 自己的 id。
func (s *Server) serveWS(w http.ResponseWriter, r *http.Request) {
	partition := r.URL.Query().Get("partition")
	if partition == "" {
		partition = PartitionAll
	}
	// 子协议由浏览器提供，我们要原样回显，它才知道凭据被接受。
	protocol := ""
	if s.token != "" {
		if _, offered, ok := auth.TokenFromProtocols(r.Header.Values("Sec-WebSocket-Protocol")); ok {
			protocol = offered
		}
	}
	// 面板用 ?topics=state,diagnostics 声明订阅；空表示全收。
	topics := splitTopics(r.URL.Query().Get("topics"))
	s.hub.Serve(w, r, nekows.Handshake{
		AllowedOrigins: auth.OriginAllowed,
		Topics:         topics,
		Subprotocol:    protocol,
		Authorize: func(request *http.Request) (string, error) {
			if s.token == "" {
				return partition, nil
			}
			offered, _, ok := auth.TokenFromProtocols(request.Header.Values("Sec-WebSocket-Protocol"))
			if !ok || !auth.TokenEqual(offered, s.token) {
				return "", errWSToken
			}
			return partition, nil
		},
	})
}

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
