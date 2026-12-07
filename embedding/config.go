// config.go 定义连接参数。全部字段都可留空：留空即未配置。
package embedding

import (
	"fmt"
	"strings"
	"time"
)

// 默认值。只在对应字段留空时生效。
const (
	// DEFAULT_BASE_URL 是本地 Ollama 的 OpenAI 兼容端点。
	DEFAULT_BASE_URL = "http://127.0.0.1:11434/v1"
	// DEFAULT_TIMEOUT 限制单次请求。
	DEFAULT_TIMEOUT = 60 * time.Second
	// DEFAULT_BATCH 是批量请求的默认条数上限。
	//
	// 不是越大越好：一次 100 条会让单个请求变成几十秒，一旦超时整批白干。
	// 16 是在「少往返」和「失败重试代价」之间的折中。
	DEFAULT_BATCH = 16
)

// Config 是 embedding 服务的连接参数。
//
//	{
//	  "embedding": {
//	    "base_url": "https://api.openai.com/v1",
//	    "api_key":  "sk-...",
//	    "model":    "text-embedding-3-small",
//	    "dim":      1536
//	  }
//	}
type Config struct {
	// BaseURL 是服务根地址（不含 /embeddings）。留空用 DEFAULT_BASE_URL。
	BaseURL string `json:"base_url"`
	// APIKey 是 Bearer 凭据。留空表示不带 Authorization 头（本地服务）。
	APIKey string `json:"api_key"`
	// Model 是模型名。留空表示未配置。
	Model string `json:"model"`
	// Dim 是向量维度。留空表示由服务返回的长度决定。
	//
	// 显式给它的意义：换模型会让旧索引失效，配了 dim 就能在启动时当场
	// 发现不一致，而不是等检索结果全错才发现。
	Dim int `json:"dim"`
	// TimeoutSecs 是单次请求超时（秒）。留空用 DEFAULT_TIMEOUT。
	TimeoutSecs int `json:"timeout_secs"`
	// Batch 是批量请求的条数上限。留空用 DEFAULT_BATCH。
	Batch int `json:"batch"`
}

// Configured 报告这份配置是否可用（至少给了 model）。
//
// 判据是 model 而不是 base_url：本地 Ollama 有默认地址，但没指定模型时
// 服务端不知道用哪个——那仍然是「没配」。
func (c Config) Configured() bool {
	return strings.TrimSpace(c.Model) != ""
}

// normalize 补齐默认值并校验。
func (c Config) normalize() (Config, error) {
	if !c.Configured() {
		return Config{}, ErrNotConfigured
	}
	if strings.TrimSpace(c.BaseURL) == "" {
		c.BaseURL = DEFAULT_BASE_URL
	}
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if c.TimeoutSecs <= 0 {
		c.TimeoutSecs = int(DEFAULT_TIMEOUT / time.Second)
	}
	if c.Batch <= 0 {
		c.Batch = DEFAULT_BATCH
	}
	if c.Dim < 0 {
		return Config{}, fmt.Errorf("embedding.dim 不能为负")
	}
	return c, nil
}

// timeout 返回 timeout 的 Duration 形式。
func (c Config) timeout() time.Duration { return time.Duration(c.TimeoutSecs) * time.Second }

// Describe 返回一句话描述（日志用，不泄露 key）。
func (c Config) Describe() string {
	if !c.Configured() {
		return "embedding: 未配置"
	}
	key := "无"
	if strings.TrimSpace(c.APIKey) != "" {
		key = "已设置"
	}
	return fmt.Sprintf("embedding: %s model=%s dim=%d key=%s",
		c.BaseURL, c.Model, c.Dim, key)
}
