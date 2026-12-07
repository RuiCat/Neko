// client.go 是 OpenAI 兼容 /v1/embeddings 的客户端。
package embedding

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
)

// ErrNotConfigured 表示没给 model（等于没配置）。
var ErrNotConfigured = errors.New("embedding: 未配置模型")

// ErrEmbed 是所有 embedding 失败的前缀错误。
var ErrEmbed = errors.New("embedding 请求失败")

// MAX_ERROR_BODY 限制错误响应体被引用的长度。
const MAX_ERROR_BODY = 8 << 10

// Client 是一个 embedding 服务客户端。
type Client struct {
	cfg  Config
	http *http.Client

	mu  sync.RWMutex
	dim int
	// disabled 非空表示已自动关闭；值是关闭原因。
	disabled *Failure
}

// New 按配置建客户端。未配置时返回 nil——调用方据此关闭依赖它的功能。
func New(cfg Config) (*Client, error) {
	if !cfg.Configured() {
		return nil, ErrNotConfigured
	}
	normalized, err := cfg.normalize()
	if err != nil {
		return nil, err
	}
	return &Client{
		cfg:  normalized,
		http: &http.Client{Timeout: normalized.timeout()},
		dim:  normalized.Dim,
	}, nil
}

// Model 返回模型名。
func (c *Client) Model() string { return c.cfg.Model }

// Dim 返回向量维度。配置里没给且还没调过接口时返回 0。
func (c *Client) Dim() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.dim
}

// Embed 把一段文本变成向量。
func (c *Client) Embed(ctx context.Context, text string) ([]float32, error) {
	vectors, err := c.EmbedBatch(ctx, []string{text})
	if err != nil {
		return nil, err
	}
	if len(vectors) == 0 {
		return nil, fmt.Errorf("%w: 服务返回了空结果", ErrEmbed)
	}
	return vectors[0], nil
}

// embedRequest 是 OpenAI 兼容的请求体。
type embedRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

// embedResponse 是 OpenAI 兼容的响应体。
type embedResponse struct {
	Data []struct {
		Embedding []float32 `json:"embedding"`
		Index     int       `json:"index"`
	} `json:"data"`
	// Model 是服务实际用的模型（有些网关会改写）。
	Model string `json:"model"`
	// Error 在 HTTP 200 里也可能出现（部分网关这么干）。
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

// EmbedBatch 一次请求多条。超过 Batch 上限会自动分批。
func (c *Client) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	// 已关闭：直接返回原因，不再发请求。
	// 这是「不要反复撞墙」的落地点——欠费的 key 每个 tick 试一次没有意义。
	if failure := c.Disabled(); failure != nil {
		return nil, fmt.Errorf("%w：%s", ErrDisabled, failure.Message)
	}
	out := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += c.cfg.Batch {
		end := start + c.cfg.Batch
		if end > len(texts) {
			end = len(texts)
		}
		vectors, err := c.request(ctx, texts[start:end])
		if err != nil {
			return nil, err
		}
		out = append(out, vectors...)
	}
	return out, nil
}

// request 发一次 HTTP 请求。
func (c *Client) request(ctx context.Context, texts []string) ([][]float32, error) {
	body, err := json.Marshal(embedRequest{Model: c.cfg.Model, Input: texts})
	if err != nil {
		return nil, fmt.Errorf("%w: 请求序列化失败: %v", ErrEmbed, err)
	}
	url := c.cfg.BaseURL + "/embeddings"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%w: 构造请求失败: %v", ErrEmbed, err)
	}
	request.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(c.cfg.APIKey); key != "" {
		request.Header.Set("Authorization", "Bearer "+key)
	}

	response, err := c.http.Do(request)
	if err != nil {
		// 网络层失败一律当暂时性：不关闭。
		return nil, Failure{Kind: KindTransient, Message: fmt.Sprintf("请求 %s 失败: %v", url, err)}
	}
	defer response.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(response.Body, 64<<20))
	if err != nil {
		return nil, Failure{Kind: KindTransient, Message: fmt.Sprintf("读响应失败: %v", err)}
	}
	if len(raw) > MAX_ERROR_BODY && response.StatusCode >= 300 {
		raw = raw[:MAX_ERROR_BODY]
	}

	var parsed embedResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		// 非 JSON 响应（网关错误页之类）——把原文截一段带出去。
		snippet := strings.TrimSpace(string(raw))
		if len(snippet) > 200 {
			snippet = snippet[:200] + "…"
		}
		return nil, c.fail(Failure{
			Kind: kindOfStatus(response.StatusCode), Status: response.StatusCode,
			Message: "响应不是 JSON: " + snippet,
		})
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return nil, c.fail(Failure{
			Kind: kindOfStatus(response.StatusCode), Status: response.StatusCode,
			Message: parsed.Error.Message,
		})
	}
	if response.StatusCode >= 300 {
		return nil, c.fail(Failure{
			Kind: kindOfStatus(response.StatusCode), Status: response.StatusCode,
			Message: http.StatusText(response.StatusCode),
		})
	}
	if len(parsed.Data) != len(texts) {
		return nil, fmt.Errorf("%w: 请求 %d 条，返回 %d 条", ErrEmbed, len(texts), len(parsed.Data))
	}

	// 按 index 归位：有些服务不保证顺序。
	out := make([][]float32, len(texts))
	for position, item := range parsed.Data {
		index := item.Index
		if index < 0 || index >= len(texts) {
			index = position
		}
		out[index] = item.Embedding
	}
	for index, vector := range out {
		if len(vector) == 0 {
			return nil, fmt.Errorf("%w: 第 %d 条没有向量", ErrEmbed, index)
		}
	}

	// 首次调用时锁定维度；配了 dim 就校对，不一致立刻报错并关闭——
	// 维度不符说明配错了模型，继续用只会把索引写坏。
	c.checkDim(len(out[0]))
	if c.cfg.Dim > 0 && len(out[0]) != c.cfg.Dim {
		return nil, c.fail(Failure{
			Kind: KindConfig,
			Message: fmt.Sprintf("配置 dim=%d 但服务返回 %d 维；换模型会让旧索引失效，请确认后改配置",
				c.cfg.Dim, len(out[0])),
		})
	}
	return out, nil
}

// checkDim 记录第一次见到的维度。
func (c *Client) checkDim(dim int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dim == 0 {
		c.dim = dim
	}
}

// Probe 探活：用一条短文本确认服务可用，返回维度。
func (c *Client) Probe(ctx context.Context) (int, error) {
	vector, err := c.Embed(ctx, "ping")
	if err != nil {
		return 0, err
	}
	return len(vector), nil
}

// fail 把失败记下来，必要时关闭客户端，然后原样返回给调用方。
//
// 为什么在这里关：这是唯一知道「失败类别」的地方。让上层去判断
// 「这个 401 该不该关」会让每个调用点都写一遍同样的逻辑。
func (c *Client) fail(failure Failure) error {
	if failure.ShouldDisable() {
		c.mu.Lock()
		if c.disabled == nil {
			c.disabled = &failure
		}
		c.mu.Unlock()
	}
	return failure
}

// Disabled 返回关闭原因；没关闭时返回 nil。
func (c *Client) Disabled() *Failure {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.disabled == nil {
		return nil
	}
	copy := *c.disabled
	return &copy
}

// Enabled 报告客户端是否还能用。
func (c *Client) Enabled() bool { return c.Disabled() == nil }

// Reset 清除关闭状态。用于「改了配置或充了钱之后手动恢复」。
func (c *Client) Reset() {
	c.mu.Lock()
	c.disabled = nil
	c.mu.Unlock()
}
