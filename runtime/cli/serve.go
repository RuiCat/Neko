// Package cli holds the command bodies shared by neko-mcp and the historical
// single-purpose binaries. 逻辑在这里，入口只负责解析参数并调用。
package cli

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"

	"github.com/RuiCat/Neko/config"
	"github.com/RuiCat/Neko/runtime/bootstrap"
	"github.com/RuiCat/Neko/runtime/push"
	"github.com/RuiCat/Neko/store/sqlite"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ServeOptions 是 serve 子命令的参数。
type ServeOptions struct {
	DataDir    string
	ScriptsDir string
	StoreKind  string
	ConfigPath string
	EmoteDir   string
	Transport  string
	Addr       string
	// WSPath 是 WebSocket 推送端点路径（默认 /ws）。空表示不启用。
	WSPath string
	// CertFile / KeyFile 非空时自己跑 TLS（HTTPS + WSS）。
	// 留空表示明文；对外部署建议用 TLS（自己的证书或前面挂反代）。
	CertFile string
	KeyFile  string

	NightlyAt     string
	NightlyFactor float64
	Journal       bool
}

// Version 是构建期注入的版本（hello 帧与 MCP Implementation 都用它）。
var Version = "dev"

// Serve 跑 MCP 服务（stdio 或 http）。
func Serve(options ServeOptions) error {
	runtime, err := bootstrap.New(bootstrap.Options{
		DataDir: options.DataDir, StoreKind: options.StoreKind,
		ScriptsDir: options.ScriptsDir, ConfigPath: options.ConfigPath,
		Journal: options.Journal, NightlyAt: options.NightlyAt,
		NightlyFactor: options.NightlyFactor, EmoteDir: options.EmoteDir,
	})
	if err != nil {
		return err
	}
	defer func() { _ = runtime.Close() }()

	server := runtime.NewMCPServer()
	// 推送：ws 端点与 MCP 共用一个进程、一份运行时。
	pusher := push.New(runtime, server, push.Options{
		Version: Version,
		// 命令行客户端用头传 token，所以子协议前缀保持默认。
	})
	pusher.Wire()
	defer pusher.CloseAll()

	ctx := context.Background()
	if strings.EqualFold(options.Transport, "http") {
		// 对外监听必须配了某种凭据：单 token 或 principals 表都算。
		// 只看 http_token 的话，只用 principals 的部署会被误拦。
		if !isLoopbackAddr(options.Addr) && !runtime.Config.HasAuth() {
			return fmt.Errorf("拒绝在非回环地址 %s 上无凭据启动 HTTP；请配置 http_token 或 principals，或绑定 127.0.0.1", options.Addr)
		}
		var handler http.Handler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
			return server.MCPServer()
		}, nil)
		switch {
		// 优先看凭据库：库里只要有一条，就完全按库来——
		// 配置文件里的 principals 不再参与，避免「两套凭据并存、谁也说不清」。
		case runtime.Keys != nil && hasAnyKey(runtime.Keys):
			handler = BearerAuthFromDB(handler, runtime.Keys)
			log.Printf("astrbox: HTTP 按凭据库鉴权（Bearer）")
		case runtime.Config.HttpToken != "":
			handler = TokenMiddleware(handler, runtime.Config.HttpToken)
		case len(runtime.Config.Principals) > 0:
			// 用 SDK 官方的 Bearer 中间件，而不是手写比对：
			//   · 它按标准返回 401 + WWW-Authenticate
			//   · 它用 errors.Is(err, auth.ErrInvalidToken) 区分「凭据错」与
			//     「服务端错」——自己写很容易全判成 500，让客户端反复重试
			//   · 它把 TokenInfo 放进请求 ctx，会话劫持防护也依赖它
			handler = BearerAuth(handler, runtime.Config)
			log.Printf("astrbox: HTTP 按 principals 表鉴权（%d 把 key，Bearer）", len(runtime.Config.Principals))
		default:
			log.Printf("astrbox: 警告：HTTP 无鉴权，仅建议本机使用")
		}
		wsPath := options.WSPath
		if wsPath == "" {
			wsPath = "/ws"
		}
		// MCP 与 WS 挂在同一个 mux 上：一个端口，两种协议。
		mux := http.NewServeMux()
		mux.Handle("/", handler)
		mux.Handle(wsPath, pusher.Handler(runtime.Config.HttpToken))
		scheme := "http"
		if options.CertFile != "" && options.KeyFile != "" {
			scheme = "https"
		}
		log.Printf("astrbox: MCP %s listening on %s（推送 %s）", strings.ToUpper(scheme), options.Addr, wsPath)
		if scheme == "https" {
			// 握手/推送共用同一个 mux，所以 WSS 也一并支持了。
			return http.ListenAndServeTLS(options.Addr, options.CertFile, options.KeyFile, mux)
		}
		return http.ListenAndServe(options.Addr, mux)
	}
	return server.RunStdio(ctx)
}

// RunServe 是 serve 子命令的入口（解析参数）。
func RunServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	dataDir := fs.String("data-dir", DefaultDataDir(), "数据目录（entities.json / world.db / logs/）")
	scriptsDir := fs.String("scripts-dir", DefaultScriptsDir(), "脚本目录（scripts.json / *.neko / rules.json）")
	storeKind := fs.String("store", "", "存储后端：json（默认）或 sqlite")
	configPath := fs.String("config", "config.json", "域配置 JSON（缺失即默认）")
	emoteDir := fs.String("emote-dir", "", "表情库目录（空 = $ASTRBOX_EMOTE_DIR > config emote_dir > 内置默认）")
	transport := fs.String("transport", "stdio", "传输：stdio 或 http")
	addr := fs.String("addr", "127.0.0.1:8765", "http 监听地址")
	nightlyAt := fs.String("nightly-at", "", "夜间衰减时间 HH:MM（空 = 关闭）")
	nightlyFactor := fs.Float64("nightly-factor", 0.5, "夜间衰减系数（0<factor<1）")
	wsPath := fs.String("ws-path", "/ws", "WebSocket 推送端点路径（空 = 不启用）")
	certFile := fs.String("cert", "", "TLS 证书链（PEM）；与 -key 一起给出才启用 HTTPS")
	keyFile := fs.String("key", "", "TLS 私钥（PEM）；与 -cert 一起给出才启用 HTTPS")
	journal := fs.Bool("journal", true, "是否写交互日志")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if (*certFile == "") != (*keyFile == "") {
		return fmt.Errorf("-cert 与 -key 必须成对给出")
	}
	return Serve(ServeOptions{
		DataDir: *dataDir, ScriptsDir: *scriptsDir, StoreKind: *storeKind,
		ConfigPath: *configPath, EmoteDir: *emoteDir, Transport: *transport,
		Addr: *addr, NightlyAt: *nightlyAt, NightlyFactor: *nightlyFactor,
		Journal: *journal, WSPath: *wsPath,
		CertFile: *certFile, KeyFile: *keyFile,
	})
}

// DefaultDataDir 读 $ASTRBOX_DATA_DIR，缺省 "data"。
func DefaultDataDir() string {
	if value := strings.TrimSpace(os.Getenv("ASTRBOX_DATA_DIR")); value != "" {
		return value
	}
	return "data"
}

// DefaultScriptsDir 读 $ASTRBOX_SCRIPTS_DIR，缺省 "scripts"。
func DefaultScriptsDir() string {
	if value := strings.TrimSpace(os.Getenv("ASTRBOX_SCRIPTS_DIR")); value != "" {
		return value
	}
	return "scripts"
}

// isLoopbackAddr 判断监听地址是否只在回环上。
func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// TokenMiddleware 校验 X-Auth-Token 或 Authorization: Bearer。
func TokenMiddleware(next http.Handler, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provided := strings.TrimSpace(r.Header.Get("X-Auth-Token"))
		if provided == "" {
			if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(auth, "Bearer ") {
				provided = strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
			}
		}
		if provided != token {
			// 与旧实现一致：告诉客户端用 Bearer。
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// BearerAuth 用 SDK 官方的 Bearer 中间件校验 principals 表。
//
// 凭据位置：Authorization: Bearer <token>（标准），回落 X-Neko-Key（兼容）。
// 具体权限（Scopes / Entity）不在这里判——那是 mcp 中间件链里
// headerResolver 的事。两层分工：这一层只回答「你是谁」，下一层回答「你能做什么」。
// hasAnyKey 报告凭据库里是否有记录。
func hasAnyKey(keys *sqlite.Store) bool {
	records, err := keys.ListAPIKeys()
	return err == nil && len(records) > 0
}

// BearerAuthFromDB 按凭据库校验 Bearer token。
//
// 与 BearerAuth（配置文件版）的区别只是数据来源；返回给 SDK 的 TokenInfo
// 结构一样，所以下游（会话劫持防护、审计）不需要区分。
func BearerAuthFromDB(next http.Handler, keys *sqlite.Store) http.Handler {
	verifier := func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		record, err := keys.LookupAPIKey(token)
		if err != nil {
			// 必须包 auth.ErrInvalidToken，否则 SDK 判成 500，
			// 客户端会把一次 401 放大成一串重试。
			return nil, fmt.Errorf("%w: 凭据不存在", auth.ErrInvalidToken)
		}
		if !record.Enabled {
			return nil, fmt.Errorf("%w: 凭据已停用", auth.ErrInvalidToken)
		}
		name := record.Name
		if name == "" {
			name = record.Entity
		}
		if name == "" {
			name = record.ID
		}
		return &auth.TokenInfo{
			Scopes:     append([]string(nil), record.Scopes...),
			UserID:     name,
			Expiration: time.Now().AddDate(10, 0, 0),
		}, nil
	}
	return auth.RequireBearerToken(verifier, nil)(next)
}

func BearerAuth(next http.Handler, cfg config.Config) http.Handler {
	verifier := func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		rule, found := cfg.PrincipalByKey(token)
		if !found {
			// 必须包 auth.ErrInvalidToken，否则 SDK 判成 500。
			return nil, fmt.Errorf("%w: key 未注册", auth.ErrInvalidToken)
		}
		name := rule.Name
		if name == "" {
			name = rule.Entity
		}
		return &auth.TokenInfo{
			Scopes: append([]string(nil), rule.Scopes...),
			UserID: name,
			// 0 会被直接判 401，必须给个远期值。
			Expiration: time.Now().AddDate(10, 0, 0),
		}, nil
	}
	return auth.RequireBearerToken(verifier, nil)(next)
}
