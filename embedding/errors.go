// errors.go 把 embedding 的失败分类，并决定哪些应当让客户端自我关闭。
//
// 分类的意义：不是所有失败都该「关掉」。网络抖动、5xx 是暂时的，重试就好；
// 而「欠费」「key 无效」这类是**系统性**的——再试一万次也一样失败，而且每次
// 都是一次无谓的往返。对后者自动关闭，比让上层反复撞墙诚实。
package embedding

import (
	"errors"
	"fmt"
	"net/http"
)

// ErrDisabled 表示客户端已自动关闭。包装它的错误带上关闭原因，
// 上层可以直接把原因转述给调用方。
var ErrDisabled = errors.New("embedding: 已自动关闭")

// FailureKind 是一次失败的类别。
type FailureKind string

const (
	// KindTransient 是暂时性失败：超时、连接失败、5xx。可以重试。
	KindTransient FailureKind = "transient"
	// KindAuth 是凭据问题：401 / 403。重试无用，关闭。
	KindAuth FailureKind = "auth"
	// KindQuota 是额度问题：402 / 429 / insufficient_quota。关闭。
	KindQuota FailureKind = "quota"
	// KindBadRequest 是请求本身的问题：400 / 422。可能是一次性（比如超长文本）。
	KindBadRequest FailureKind = "bad_request"
	// KindConfig 是配置问题：模型名错、维度不符。关闭。
	KindConfig FailureKind = "config"
)

// Failure 是一次失败的详细描述。
type Failure struct {
	// Kind 是类别。
	Kind FailureKind `json:"kind"`
	// Status 是 HTTP 状态码（协议错误时为 0）。
	Status int `json:"status,omitempty"`
	// Message 是服务端给的原因（或本地错误）。
	Message string `json:"message"`
}

// Error 实现 error。
func (f Failure) Error() string {
	if f.Status > 0 {
		return fmt.Sprintf("embedding 失败[%s] HTTP %d: %s", f.Kind, f.Status, f.Message)
	}
	return fmt.Sprintf("embedding 失败[%s]: %s", f.Kind, f.Message)
}

// ShouldDisable 报告这类失败是否应当让客户端自我关闭。
//
// 判据：重试不会有不同结果的，就关掉。暂时性的不关——关了反而让一次网络
// 抖动变成「功能永久不可用」。
func (f Failure) ShouldDisable() bool {
	switch f.Kind {
	case KindAuth, KindQuota, KindConfig:
		return true
	}
	return false
}

// shouldDisableStatus 按 HTTP 状态码判断是否属于「重试无用」。
func shouldDisableStatus(status int) bool {
	switch status {
	case http.StatusUnauthorized, // 401 key 无效
		http.StatusForbidden,       // 403 无权限
		http.StatusPaymentRequired, // 402 欠费
		http.StatusTooManyRequests: // 429 限流/额度耗尽
		return true
	}
	// 5xx 不关：服务端可能只是一时过载。
	return false
}

// kindOfStatus 把状态码映射到类别。
func kindOfStatus(status int) FailureKind {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return KindAuth
	case http.StatusPaymentRequired, http.StatusTooManyRequests:
		return KindQuota
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return KindBadRequest
	}
	if status >= 500 {
		return KindTransient
	}
	return KindBadRequest
}

// asFailure 尝试把 error 解释成 Failure。
func asFailure(err error) (Failure, bool) {
	var failure Failure
	if errors.As(err, &failure) {
		return failure, true
	}
	return Failure{}, false
}
