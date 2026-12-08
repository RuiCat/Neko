// fsReadChunk_test.go 固定 fs_read 的分块语义：不传参数时尽量一次给完，
// 超过单块上限才截断——而不是一律报错要求重新调用。
package mcpserver

import (
	"strings"
	"testing"
)

// TestFsReadReturnsFirstChunkForLargeFile 是这次修复的主因：
// 40 KB 的文件本来一次就能返回（响应上限是 64 KiB），却被拒，
// 调用方要多跑一次才拿到数据。
func TestFsReadReturnsFirstChunkForLargeFile(t *testing.T) {
	session := boundSession(t, "角色:猫猫")
	content := strings.Repeat("x", MAX_FS_READ_CHUNK+5000)

	callTool(t, session, "fs_write", map[string]any{"path": "self:/big.txt", "content": content})
	view := callTool(t, session, "fs_read", map[string]any{"path": "self:/big.txt"})

	if view["eof"] != false {
		t.Fatalf("大文件应标记 eof=false: %#v", view["eof"])
	}
	if got, _ := view["read"].(float64); int(got) != MAX_FS_READ_CHUNK {
		t.Fatalf("应只返回首块 %d 字节，实际 %v", MAX_FS_READ_CHUNK, view["read"])
	}
	body, _ := view["content"].(string)
	if len(body) != MAX_FS_READ_CHUNK {
		t.Fatalf("内容长度 %d，应为 %d", len(body), MAX_FS_READ_CHUNK)
	}
	if hint, _ := view["hint"].(string); !strings.Contains(hint, "offset=") {
		t.Fatalf("应提示下一次的 offset: %q", hint)
	}
	// 首块 + 继续读，能拼回原文（分块不丢数据）。
	rest := callTool(t, session, "fs_read", map[string]any{
		"path": "self:/big.txt", "offset": MAX_FS_READ_CHUNK, "max_bytes": 8000,
	})
	restBody, _ := rest["content"].(string)
	if rest["eof"] != true {
		t.Fatalf("第二块应读到末尾: %#v", rest)
	}
	if len(body)+len(restBody) != len(content) {
		t.Fatalf("两块拼起来是 %d 字节，原文 %d", len(body)+len(restBody), len(content))
	}
}

// TestFsReadReturnsWholeSmallFile 小文件不该被分块逻辑影响。
func TestFsReadReturnsWholeSmallFile(t *testing.T) {
	session := boundSession(t, "角色:猫猫")
	content := "小文件内容"
	callTool(t, session, "fs_write", map[string]any{"path": "self:/small.txt", "content": content})
	view := callTool(t, session, "fs_read", map[string]any{"path": "self:/small.txt"})
	if body, _ := view["content"].(string); body != content {
		t.Fatalf("小文件应整份返回，得到 %q", body)
	}
	if _, hasEof := view["eof"]; hasEof {
		t.Fatal("小文件不该带分块字段")
	}
}
