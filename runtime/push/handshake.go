// handshake.go 把一次 HTTP 请求翻译成 ws.Handshake。
package push

import (
	"fmt"
	"net/http"
	"strings"

	nekomcp "github.com/RuiCat/Neko/mcp"
	nekows "github.com/RuiCat/Neko/ws"
)

// TokenFromRequest 依次尝试子协议、X-Auth-Token、Authorization: Bearer。
//
// 浏览器不能设自定义头，只能靠子协议（`neko.token.<token>`）；命令行客户端
// 用头更自然。两种都支持，服务端不必区分调用方是谁。
func TokenFromRequest(r *http.Request, prefix string) (token, protocol string) {
	for _, value := range r.Header.Values("Sec-WebSocket-Protocol") {
		for _, part := range strings.Split(value, ",") {
			part = strings.TrimSpace(part)
			if strings.HasPrefix(part, prefix) {
				return strings.TrimPrefix(part, prefix), part
			}
		}
	}
	if provided := strings.TrimSpace(r.Header.Get("X-Auth-Token")); provided != "" {
		return provided, ""
	}
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(auth, "Bearer ")), ""
	}
	return "", ""
}

// handshake 组装一次握手。
func (p *Pusher) handshake(token string, r *http.Request) nekows.Handshake {
	// 分区可以走 query（URL 能安全承载中文）或 header（只允许 ASCII，
	// 中文 id 必须用别名或百分号编码）。
	partition := strings.TrimSpace(r.URL.Query().Get("partition"))
	if partition == "" {
		partition = strings.TrimSpace(r.URL.Query().Get("entity"))
	}
	if partition == "" {
		partition = nekomcp.DecodeHeaderValue(r.Header.Get(nekows.HeaderPartition))
	}
	partition = p.entityResolver(partition)
	if partition == "" {
		partition = PartitionAll
	}
	topics := splitTopics(r.URL.Query().Get("topics"))
	mode := nekowsparseMode(r.URL.Query().Get("mode"))

	given, protocol := TokenFromRequest(r, p.subprotocolPrefix())
	return nekows.Handshake{
		AllowedOrigins: p.opts.AllowedOrigins,
		Topics:         topics,
		Mode:           mode,
		Subprotocol:    protocol,
		Authorize: func(*http.Request) (string, error) {
			if token != "" && given != token {
				return "", fmt.Errorf("token 不匹配")
			}
			return partition, nil
		},
	}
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

// nekowsparseMode 归一化订阅模式；空串走 ParseMode 的默认值（both）。
func nekowsparseMode(raw string) nekows.SubscribeMode {
	return nekows.ParseMode(raw)
}
