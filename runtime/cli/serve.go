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

	"github.com/RuiCat/Neko/runtime/bootstrap"
	"github.com/RuiCat/Neko/runtime/push"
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
	WSPath        string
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
		if !isLoopbackAddr(options.Addr) && runtime.Config.HttpToken == "" {
			return fmt.Errorf("拒绝在非回环地址 %s 上无 token 启动 HTTP；请配置 http_token 或绑定 127.0.0.1", options.Addr)
		}
		var handler http.Handler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
			return server.MCPServer()
		}, nil)
		if runtime.Config.HttpToken != "" {
			handler = TokenMiddleware(handler, runtime.Config.HttpToken)
		} else {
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
		log.Printf("astrbox: MCP HTTP listening on %s（推送 %s）", options.Addr, wsPath)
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
	journal := fs.Bool("journal", true, "是否写交互日志")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return Serve(ServeOptions{
		DataDir: *dataDir, ScriptsDir: *scriptsDir, StoreKind: *storeKind,
		ConfigPath: *configPath, EmoteDir: *emoteDir, Transport: *transport,
		Addr: *addr, NightlyAt: *nightlyAt, NightlyFactor: *nightlyFactor,
		Journal: *journal, WSPath: *wsPath,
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
