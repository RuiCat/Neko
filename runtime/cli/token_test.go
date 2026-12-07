// 凭据生成测试：长度与字符集。
package cli

import (
	"testing"
)

// TOKEN_MIN_LENGTH 是凭据的下限。与数据库里的实现保持一致：
// 短 token 在离线爆破面前基本等于没有。
const TOKEN_MIN_LENGTH = 24

// TestNewTokenIsStrongEnough 固定生成结果达到下限且字符集安全。
func TestNewTokenIsStrongEnough(t *testing.T) {
	token, err := NewToken()
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if len(token) < TOKEN_MIN_LENGTH {
		t.Fatalf("生成的 token 只有 %d 字符，低于下限 %d", len(token), TOKEN_MIN_LENGTH)
	}
	// base64url 只用这些字符：不能出现 + / =（会在 header 或 JSON 里惹麻烦）。
	for _, r := range token {
		ok := (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') ||
			(r >= '0' && r <= '9') || r == '-' || r == '_'
		if !ok {
			t.Fatalf("token 含非法字符 %q", r)
		}
	}
}

// TestNewTokenIsUnique 固定两次生成不重复。
func TestNewTokenIsUnique(t *testing.T) {
	first, _ := NewToken()
	second, _ := NewToken()
	if first == second {
		t.Fatal("两次生成的 token 相同")
	}
}
