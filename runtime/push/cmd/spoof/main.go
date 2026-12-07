package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/coder/websocket"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws://127.0.0.1:18999/ws?partition=角色:咪咪", nil)
	if err != nil {
		fmt.Println("dial:", err)
		return
	}
	defer conn.CloseNow()
	// 读掉初始快照
	for i := 0; i < 4; i++ {
		if _, _, err := conn.Read(ctx); err != nil {
			return
		}
	}
	// 尝试订阅别人的分区
	msg, _ := json.Marshal(map[string]any{"type": "subscribe", "partition": "角色:梦梦"})
	_ = conn.Write(ctx, websocket.MessageText, msg)
	for i := 0; i < 3; i++ {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var frame map[string]any
		_ = json.Unmarshal(data, &frame)
		if frame["type"] == "error" {
			fmt.Printf("被拒绝: %v\n", frame["message"])
			return
		}
	}
	fmt.Println("未被拒绝（漏洞）")
}
