// result.go holds the response conventions every tool shares.
package mcp

import (
	"encoding/json"
	"fmt"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Text returns a plain-text tool result.
func Text(text string) (*sdk.CallToolResult, any, error) {
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: text}}}, nil, nil
}

// JSON renders value as a JSON text result.
func JSON(value any) (*sdk.CallToolResult, any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return Text("❌ 序列化失败: " + err.Error())
	}
	return Text(string(raw))
}

// Fail renders a failure as a text result prefixed with ❌.
//
// 返回的是结果而不是 error：MCP 的工具级失败（参数不对、实体不存在）要让
// 客户端看到文字，而不是让协议层报错。
func Fail(format string, args ...any) (*sdk.CallToolResult, any, error) {
	return Text("❌ " + fmt.Sprintf(format, args...))
}
