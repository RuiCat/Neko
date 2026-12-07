package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/coder/websocket"
)

func main() {
	addr := os.Args[1]
	partition := ""
	if len(os.Args) > 2 {
		partition = os.Args[2]
	}
	url := "ws://" + addr + "/ws"
	if partition != "" {
		url += "?partition=" + partition
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		fmt.Println("dial 失败:", err)
		return
	}
	defer conn.CloseNow()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var frame map[string]any
		_ = json.Unmarshal(data, &frame)
		kind, _ := frame["type"].(string)
		topic, _ := frame["topic"].(string)
		partition, _ := frame["partition"].(string)
		if topic != "" {
			fmt.Printf("%s topic=%s partition=%s\n", kind, topic, partition)
		} else {
			fmt.Println(kind)
		}
	}
}
