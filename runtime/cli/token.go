// token.go 是凭据的生成本体：命令行与 MCP 工具共用。
package cli

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
)

// TOKEN_BYTES 是随机源长度。32 字节 → 43 字符 base64url，约 256 位熵。
const TOKEN_BYTES = 32

// NewToken 生成一个随机凭据。
func NewToken() (string, error) {
	buf := make([]byte, TOKEN_BYTES)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("读随机源失败: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
