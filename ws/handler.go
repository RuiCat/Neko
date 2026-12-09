// handler.go 负责 WebSocket 握手：Origin 校验、身份提取、分区解析。
package ws

import (
	"net/http"
	"strings"

	"github.com/coder/websocket"
)

// Handshake 收集一次握手需要的全部输入。
type Handshake struct {
	// AllowedOrigins 为空表示不校验 Origin（反代已校验的部署）。
	AllowedOrigins func(origin, host string) bool
	// Authorize 校验凭据并返回**允许订阅的分区集合**；返回 error 则握手被拒。
	//
	// 第一个元素是主分区（写进 hello 的 partition 字段，也用于诊断）。
	// 返回多个就是「一条连接看多个实体」：默认把这些分区全订上。
	// 返回 nil 表示不限制（单机/stdio），此时按 query 里的分区走。
	//
	// **分区只由这里决定**：库不读任何请求头里的分区名。早先有个
	// X-Neko-Entity 头能覆盖它，等于让客户端自己选订阅谁的分区——
	// 绑定猫猫的连接改个头就能收梦梦的变更。已移除。
	//
	// token 从哪来（header / 子协议 / query）仍由业务决定。
	Authorize func(r *http.Request) (partitions []string, err error)
	// Mode 是握手时的默认订阅模式。
	Mode SubscribeMode
	// Topics 是默认订阅的 topic（空表示全收）。
	Topics []string
	// Paths 是默认的字段前缀过滤。
	Paths []string
	// Subprotocol 是握手成功后要回显的子协议（浏览器只能靠它传凭据）。
	Subprotocol string
}

// Serve 完成握手并服务这一条连接直到断开。
//
// 分区完全由 Authorize 给出：没有它就拒绝，不猜、不回落请求头。
func (h *Hub) Serve(w http.ResponseWriter, r *http.Request, handshake Handshake) {
	if handshake.AllowedOrigins != nil {
		origin := r.Header.Get("Origin")
		if origin != "" && !handshake.AllowedOrigins(origin, r.Host) {
			http.Error(w, "origin 不合法", http.StatusForbidden)
			return
		}
	}

	var partitions []string
	var allowed PartitionSet
	if handshake.Authorize != nil {
		resolved, err := handshake.Authorize(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		partitions = resolved
		allowed = ParsePartitions(resolved)
	}
	primary := ""
	if len(partitions) > 0 {
		primary = strings.TrimSpace(partitions[0])
	}
	if primary == "" && allowed == nil {
		// 没有分区就没有可推送的域：直接拒绝比默默连上、什么都不推好。
		http.Error(w, "缺少分区（由凭据绑定实体决定）", http.StatusBadRequest)
		return
	}

	mode := handshake.Mode
	if mode == "" {
		mode = ModeBoth
	}
	options := &websocket.AcceptOptions{}
	if handshake.Subprotocol != "" {
		options.Subprotocols = []string{handshake.Subprotocol}
	}
	conn, err := websocket.Accept(w, r, options)
	if err != nil {
		return
	}
	client := newClient(h, conn, primary, allowed, mode, handshake.Topics, handshake.Paths)
	client.Run(r.Context())
}

// SubprotocolOrigin 是一个便捷的 Origin 校验：同源放行。
func SubprotocolOrigin(origin, host string) bool {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return true
	}
	// 去掉 scheme 后比较 host。
	for _, scheme := range []string{"http://", "https://", "ws://", "wss://"} {
		if strings.HasPrefix(origin, scheme) {
			return strings.TrimSuffix(strings.TrimPrefix(origin, scheme), "/") == host
		}
	}
	return false
}
