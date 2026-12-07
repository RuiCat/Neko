package ws

import "encoding/json"

// decodeFrame 解析一帧，测试用。
func decodeFrame(raw []byte) map[string]any {
	var frame map[string]any
	_ = json.Unmarshal(raw, &frame)
	return frame
}
