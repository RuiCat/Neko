// embedding 客户端测试：用 httptest 起一个假服务，验证协议与错误处理。
package embedding_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/RuiCat/Neko/embedding"
)

// fakeServer 起一个 OpenAI 兼容的假服务。
func fakeServer(t *testing.T, dim int, handler func(w http.ResponseWriter, req map[string]any) bool) (*httptest.Server, *int32) {
	t.Helper()
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if handler != nil && handler(w, body) {
			return
		}
		inputs, _ := body["input"].([]any)
		data := make([]map[string]any, 0, len(inputs))
		for index := range inputs {
			vector := make([]float32, dim)
			vector[0] = float32(index)
			data = append(data, map[string]any{"embedding": vector, "index": index})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data, "model": body["model"]})
	}))
	t.Cleanup(server.Close)
	return server, &calls
}

// TestEmbedHappyPath 固定请求/响应格式。
func TestEmbedHappyPath(t *testing.T) {
	server, _ := fakeServer(t, 4, nil)
	client, err := embedding.New(embedding.Config{
		BaseURL: server.URL, Model: "test-model", APIKey: "sk-test",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	vector, err := client.Embed(context.Background(), "你好")
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if len(vector) != 4 {
		t.Fatalf("维度 = %d", len(vector))
	}
	if client.Dim() != 4 {
		t.Fatalf("Dim() = %d", client.Dim())
	}
}

// TestNotConfiguredReturnsError 固定「没给 model 就是没配」。
func TestNotConfiguredReturnsError(t *testing.T) {
	if _, err := embedding.New(embedding.Config{BaseURL: "http://x"}); !errors.Is(err, embedding.ErrNotConfigured) {
		t.Fatalf("应返回 ErrNotConfigured, got %v", err)
	}
	var cfg embedding.Config
	if cfg.Configured() {
		t.Fatal("空配置不该算已配置")
	}
}

// TestBatchSplitsByLimit 固定「超过 batch 上限自动分批」。
func TestBatchSplitsByLimit(t *testing.T) {
	server, calls := fakeServer(t, 2, nil)
	client, _ := embedding.New(embedding.Config{
		BaseURL: server.URL, Model: "m", Batch: 3,
	})
	texts := make([]string, 7)
	for index := range texts {
		texts[index] = "x"
	}
	vectors, err := client.EmbedBatch(context.Background(), texts)
	if err != nil {
		t.Fatalf("EmbedBatch: %v", err)
	}
	if len(vectors) != 7 {
		t.Fatalf("返回 %d 条", len(vectors))
	}
	// 7 条按 3 条一批 → 3 次请求
	if got := atomic.LoadInt32(calls); got != 3 {
		t.Fatalf("请求次数 = %d，期望 3", got)
	}
}

// TestDimMismatchFails 固定「配置 dim 与服务不符时当场报错」。
//
// 换模型会让旧索引全部失效，晚报不如早报。
func TestDimMismatchFails(t *testing.T) {
	server, _ := fakeServer(t, 4, nil)
	client, _ := embedding.New(embedding.Config{
		BaseURL: server.URL, Model: "m", Dim: 8,
	})
	if _, err := client.Embed(context.Background(), "x"); err == nil {
		t.Fatal("维度不符应报错")
	} else if !strings.Contains(err.Error(), "dim=8") {
		t.Fatalf("错误信息应指出配置的维度: %v", err)
	}
}

// TestAuthHeader 固定 API key 走 Bearer。
func TestAuthHeader(t *testing.T) {
	var seen string
	server, _ := fakeServer(t, 2, func(w http.ResponseWriter, req map[string]any) bool {
		return false
	})
	// 单独起一个抓头的服务
	capture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("Authorization")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"embedding": []float32{1, 2}, "index": 0}},
		})
	}))
	defer capture.Close()
	_ = server
	client, _ := embedding.New(embedding.Config{
		BaseURL: capture.URL, Model: "m", APIKey: "sk-abc123",
	})
	if _, err := client.Embed(context.Background(), "x"); err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if seen != "Bearer sk-abc123" {
		t.Fatalf("Authorization = %q", seen)
	}
}

// TestServerErrorSurfaces 固定服务端错误会被带出来。
func TestServerErrorSurfaces(t *testing.T) {
	server, _ := fakeServer(t, 2, func(w http.ResponseWriter, req map[string]any) bool {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{"message": "invalid api key", "type": "auth"},
		})
		return true
	})
	client, _ := embedding.New(embedding.Config{BaseURL: server.URL, Model: "m"})
	_, err := client.Embed(context.Background(), "x")
	if err == nil {
		t.Fatal("401 应报错")
	}
	if !strings.Contains(err.Error(), "invalid api key") {
		t.Fatalf("错误信息应带上服务端原因: %v", err)
	}
}

// TestCountMismatchFails 固定「返回条数不符时报错而不是错位」。
func TestCountMismatchFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 请求 2 条，只返回 1 条
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"embedding": []float32{1}, "index": 0}},
		})
	}))
	defer server.Close()
	client, _ := embedding.New(embedding.Config{BaseURL: server.URL, Model: "m"})
	if _, err := client.EmbedBatch(context.Background(), []string{"a", "b"}); err == nil {
		t.Fatal("条数不符应报错")
	}
}

// TestProbe 固定探活返回维度。
func TestProbe(t *testing.T) {
	server, _ := fakeServer(t, 6, nil)
	client, _ := embedding.New(embedding.Config{BaseURL: server.URL, Model: "m"})
	dim, err := client.Probe(context.Background())
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if dim != 6 {
		t.Fatalf("dim = %d", dim)
	}
}
