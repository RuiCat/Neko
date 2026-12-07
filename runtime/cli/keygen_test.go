// 凭据生成与强度校验测试。
package cli

import (
	"testing"

	"github.com/RuiCat/Neko/config"
)

// TestNewTokenIsStrongEnough 固定生成结果能达到配置层要求的下限。
func TestNewTokenIsStrongEnough(t *testing.T) {
	token, err := NewToken()
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if len(token) < config.MIN_TOKEN_LENGTH {
		t.Fatalf("生成的 token 只有 %d 字符，低于下限 %d", len(token), config.MIN_TOKEN_LENGTH)
	}
	// base64url 只用这些字符：不能出现 + / =（那会在 header 或 JSON 里惹麻烦）。
	for _, r := range token {
		ok := (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') ||
			(r >= '0' && r <= '9') || r == '-' || r == '_'
		if !ok {
			t.Fatalf("token 含非法字符 %q", r)
		}
	}
}

// TestNewTokenIsUnique 固定两次生成不重复（极低概率但不该是同一个）。
func TestNewTokenIsUnique(t *testing.T) {
	first, _ := NewToken()
	second, _ := NewToken()
	if first == second {
		t.Fatal("两次生成的 token 相同")
	}
}

// TestConfigRejectsShortToken 固定「短 token 在加载期就报错」。
func TestConfigRejectsShortToken(t *testing.T) {
	cfg := config.Default()
	cfg.Principals = []config.PrincipalRule{{Key: "cat-full", Name: "短"}}
	if err := cfg.Validate(); err == nil {
		t.Fatal("8 字符的 key 应被拒绝")
	}
}

// TestConfigAcceptsGeneratedToken 固定生成的 token 能过校验。
func TestConfigAcceptsGeneratedToken(t *testing.T) {
	token, _ := NewToken()
	cfg := config.Default()
	cfg.Principals = []config.PrincipalRule{{Key: token, Name: "正规"}}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("生成的 token 应该通过: %v", err)
	}
}
