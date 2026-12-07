// 自动关闭测试：哪些失败该关、哪些不该关，以及关闭后是否还发请求。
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

// statusServer 起一个固定返回某个状态码的服务。
func statusServer(t *testing.T, status int, body string) (*httptest.Server, *int32) {
	t.Helper()
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server, &calls
}

// TestAuthFailureDisables 固定：401 关闭，且之后不再发请求。
func TestAuthFailureDisables(t *testing.T) {
	server, calls := statusServer(t, http.StatusUnauthorized,
		`{"error":{"message":"invalid api key","type":"auth"}}`)
	client, _ := embedding.New(embedding.Config{BaseURL: server.URL, Model: "m"})

	_, err := client.Embed(context.Background(), "x")
	if err == nil {
		t.Fatal("401 应报错")
	}
	if client.Enabled() {
		t.Fatal("401 之后应自动关闭")
	}
	failure := client.Disabled()
	if failure == nil || failure.Kind != embedding.KindAuth {
		t.Fatalf("关闭原因 = %+v", failure)
	}
	if !strings.Contains(failure.Message, "invalid api key") {
		t.Fatalf("原因应带上服务端原文: %q", failure.Message)
	}

	// 再调一次：不该再发 HTTP 请求
	before := atomic.LoadInt32(calls)
	_, err = client.Embed(context.Background(), "y")
	if !errors.Is(err, embedding.ErrDisabled) {
		t.Fatalf("关闭后应返回 ErrDisabled, got %v", err)
	}
	if atomic.LoadInt32(calls) != before {
		t.Fatal("关闭后不该再发请求")
	}
}

// TestQuotaFailureDisables 固定：402/429（欠费/额度）也关闭。
func TestQuotaFailureDisables(t *testing.T) {
	for _, status := range []int{http.StatusPaymentRequired, http.StatusTooManyRequests} {
		server, _ := statusServer(t, status, `{"error":{"message":"insufficient_quota"}}`)
		client, _ := embedding.New(embedding.Config{BaseURL: server.URL, Model: "m"})
		if _, err := client.Embed(context.Background(), "x"); err == nil {
			t.Fatalf("%d 应报错", status)
		}
		if client.Enabled() {
			t.Fatalf("%d 之后应自动关闭", status)
		}
		if kind := client.Disabled().Kind; kind != embedding.KindQuota {
			t.Fatalf("%d 的类别 = %s", status, kind)
		}
	}
}

// TestServerErrorDoesNotDisable 固定：5xx 不关闭（可能只是一时过载）。
func TestServerErrorDoesNotDisable(t *testing.T) {
	server, _ := statusServer(t, http.StatusInternalServerError, `{"error":{"message":"boom"}}`)
	client, _ := embedding.New(embedding.Config{BaseURL: server.URL, Model: "m"})
	if _, err := client.Embed(context.Background(), "x"); err == nil {
		t.Fatal("500 应报错")
	}
	if !client.Enabled() {
		t.Fatal("5xx 不该关闭——一时过载重试就好")
	}
}

// TestBadRequestDoesNotDisable 固定：400 不关闭（可能只是这一条太长）。
func TestBadRequestDoesNotDisable(t *testing.T) {
	server, _ := statusServer(t, http.StatusBadRequest, `{"error":{"message":"input too long"}}`)
	client, _ := embedding.New(embedding.Config{BaseURL: server.URL, Model: "m"})
	if _, err := client.Embed(context.Background(), "x"); err == nil {
		t.Fatal("400 应报错")
	}
	if !client.Enabled() {
		t.Fatal("400 不该关闭")
	}
}

// TestDimMismatchDisables 固定：维度不符关闭（配错了模型）。
func TestDimMismatchDisables(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"embedding": []float32{1, 2, 3}, "index": 0}},
		})
	}))
	defer server.Close()
	client, _ := embedding.New(embedding.Config{BaseURL: server.URL, Model: "m", Dim: 8})
	if _, err := client.Embed(context.Background(), "x"); err == nil {
		t.Fatal("维度不符应报错")
	}
	if client.Enabled() {
		t.Fatal("维度不符应关闭——配错了模型，继续用会写坏索引")
	}
	if kind := client.Disabled().Kind; kind != embedding.KindConfig {
		t.Fatalf("类别 = %s", kind)
	}
}

// TestResetReenables 固定：能手动恢复。
func TestResetReenables(t *testing.T) {
	server, _ := statusServer(t, http.StatusUnauthorized, `{"error":{"message":"bad key"}}`)
	client, _ := embedding.New(embedding.Config{BaseURL: server.URL, Model: "m"})
	_, _ = client.Embed(context.Background(), "x")
	if client.Enabled() {
		t.Fatal("应先被关闭")
	}
	client.Reset()
	if !client.Enabled() {
		t.Fatal("Reset 之后应恢复")
	}
}

// TestFailureErrorText 固定错误文案能被模型读懂。
func TestFailureErrorText(t *testing.T) {
	failure := embedding.Failure{Kind: embedding.KindQuota, Status: 402, Message: "insufficient_quota"}
	text := failure.Error()
	for _, want := range []string{"quota", "402", "insufficient_quota"} {
		if !strings.Contains(text, want) {
			t.Fatalf("错误文案 %q 缺 %q", text, want)
		}
	}
}
