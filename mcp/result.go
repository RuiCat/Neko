// result.go holds the response conventions every tool shares.
package mcp

import (
	"fmt"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Text returns a plain-text tool result.
func Text(text string) (*sdk.CallToolResult, any, error) {
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: text}}}, nil, nil
}

// JSON renders value as a JSON text result.
//
// 超过 MAX_RESULT_BYTES 的响应不会整包返回：落盘并给出访问路径，
// 见 spill.go。不截断是有意的——截断后的 JSON 不可解析，比报错更难处理。
func JSON(value any) (*sdk.CallToolResult, any, error) {
	text, err := jsonOrSpill(value)
	if err != nil {
		return Text("❌ " + err.Error())
	}
	return Text(text)
}

// Fail renders a failure as a text result prefixed with ❌.
//
// 返回的是结果而不是 error：MCP 的工具级失败（参数不对、实体不存在）要让
// 客户端看到文字，而不是让协议层报错。
//
// IsError=true 是关键：协议层有这个字段，客户端据此把「工具失败」和
// 「正常返回了一句话」区分开。不设的话，失败看起来和成功一样——
// 模型会把 ❌ 那句当结论继续往下走。
func Fail(format string, args ...any) (*sdk.CallToolResult, any, error) {
	return &sdk.CallToolResult{
		Content: []sdk.Content{&sdk.TextContent{Text: "❌ " + fmt.Sprintf(format, args...)}},
		IsError: true,
	}, nil, nil
}
