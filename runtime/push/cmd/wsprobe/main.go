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
	url, token := os.Args[1], os.Args[2]
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{
		HTTPHeader: map[string][]string{"Authorization": {"Bearer " + token}},
	})
	if err != nil {
		fmt.Println("dial:", err)
		return
	}
	defer conn.CloseNow()
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var f map[string]any
		_ = json.Unmarshal(data, &f)
		topic, _ := f["topic"].(string)
		part, _ := f["partition"].(string)
		fmt.Printf("%-8s topic=%-12s partition=%s\n", f["type"], topic, part)
	}
}
