// keygen.go 生成足够强的凭据。
//
// 手写 token 是最常见的失败方式：认得出、敲得动、猜得到。
// 这里只做一件事——给出 32 字节随机（base64url，43 字符）。
package cli

import (
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"os"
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

// RunKeygen 是 keygen 子命令：生成一个或多个凭据。
func RunKeygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	count := fs.Int("n", 1, "生成几个")
	quiet := fs.Bool("q", false, "只输出 key 本身（便于脚本取值）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *count < 1 || *count > 64 {
		return fmt.Errorf("-n 必须在 1..64 之间")
	}
	for index := 0; index < *count; index++ {
		token, err := NewToken()
		if err != nil {
			return err
		}
		if *quiet {
			fmt.Println(token)
			continue
		}
		fmt.Printf("%2d. %s  (%d 字符)\n", index+1, token, len(token))
	}
	if !*quiet {
		fmt.Fprintln(os.Stderr, "\n填进 config.json 的 principals[].key（或 http_token），别手写。")
	}
	return nil
}
