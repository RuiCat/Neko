// handshake.go 把一次 HTTP 请求翻译成 ws.Handshake。
package push

import (
	"fmt"
	"net/http"
	"strings"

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
//
// 分区（订阅谁）**只由凭据决定**：
//
//	凭据库模式  分区 = 该凭据绑定的**全部**实体（主实体 + entities）；
//	            指定 "*" 聚合分区需要 admin
//	静态 token  分区 = query 里的 partition/entity（monitor 面板专用）
//
// 早先这里还会读 X-Neko-Entity 头，那等于让客户端自己选订阅谁——
// 绑定猫猫的连接改个头就能收梦梦的变更。已移除。
func (p *Pusher) handshake(staticToken string, r *http.Request) nekows.Handshake {
	given, protocol := TokenFromRequest(r, p.subprotocolPrefix())
	wanted := strings.TrimSpace(r.URL.Query().Get("partition"))
	if wanted == "" {
		wanted = strings.TrimSpace(r.URL.Query().Get("entity"))
	}
	topics := splitTopics(r.URL.Query().Get("topics"))
	mode := nekowsparseMode(r.URL.Query().Get("mode"))

	return nekows.Handshake{
		AllowedOrigins: p.opts.AllowedOrigins,
		Topics:         topics,
		Mode:           mode,
		Subprotocol:    protocol,
		Authorize: func(*http.Request) ([]string, error) {
			if p.keys != nil {
				return p.partitionsFromKey(given, wanted)
			}
			// ── 静态 token 模式（monitor 面板） ──
			//
			// `staticToken == ""` 曾经等于「不校验」：两个条件都不成立，
			// 于是无凭据、错凭据、跨分区订阅**全部放行**。而装配层那时
			// 传的正是空串（`pusher.Handler("")`）且没装凭据表——
			// 也就是说这条 WS 端点在真实部署里从来没有鉴权。
			//
			// 改成**默认拒绝**：没有凭据表、又没有静态 token，就不许连。
			// 「什么都不配」不能解释成「谁都可以」，那是把默认值当成了授权。
			//
			// 本机调试要匿名连接的话，显式传一个 token（哪怕是空实现）：
			// 显式配置的东西才代表意图。
			if staticToken == "" {
				return nil, fmt.Errorf("WS 端点未配置凭据（既无凭据库也无静态 token），拒绝连接")
			}
			if given != staticToken {
				return nil, fmt.Errorf("token 不匹配")
			}
			// 静态 token 模式是「整机看板」：默认聚合分区。
			if wanted == "" {
				return []string{PartitionAll}, nil
			}
			return []string{wanted}, nil
		},
	}
}

// partitionsFromKey 用凭据决定可订阅的**分区集合**。
//
// 一把凭据可以绑多个实体（api_key.entities）：绑定列表里的每一个都是它
// 能看的分区。返回 nil 报错表示这条连接一个分区都拿不到。
//
// 三条规则：
//   - 没指定 wanted：绑了几个就给几个；一个都没绑的角色化凭据直接拒
//     （不能退回聚合分区——那等于「没绑 = 看全部」）。
//   - wanted == "*"：要聚合分区，必须 admin。
//   - wanted 是具体分区：必须是该凭据绑定集合里的一个。
func (p *Pusher) partitionsFromKey(token, wanted string) ([]string, error) {
	if strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("缺少凭据")
	}
	record, err := p.keys.LookupAPIKey(token)
	if err != nil {
		return nil, fmt.Errorf("凭据不存在")
	}
	if !record.Enabled {
		return nil, fmt.Errorf("凭据已停用")
	}
	bound := boundPartitions(record.Entity, record.Entities)
	if len(bound) == 0 {
		// 没绑实体的凭据只配看聚合分区，而聚合要 admin。
		if wanted == PartitionAll && record.Admin {
			return []string{PartitionAll}, nil
		}
		return nil, fmt.Errorf("这把凭据没有绑定实体，无法订阅角色分区")
	}
	if wanted == "" {
		return bound, nil
	}
	if wanted == PartitionAll {
		if !record.Admin {
			return nil, fmt.Errorf("订阅聚合分区需要管理权")
		}
		return []string{PartitionAll}, nil
	}
	for _, name := range bound {
		if name == wanted {
			return []string{wanted}, nil
		}
	}
	return nil, fmt.Errorf("无权订阅分区 %q（这把凭据绑定的是 %s）", wanted, strings.Join(bound, "、"))
}

// boundPartitions 合并主实体与附加实体，去重保序。
func boundPartitions(primary string, extra []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(extra)+1)
	for _, name := range append([]string{primary}, extra...) {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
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
