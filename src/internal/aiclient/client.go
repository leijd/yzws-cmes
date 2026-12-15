// Package aiclient OpenAI 兼容的大模型客户端：OpenRouter、Qwen、DeepSeek、Ollama 等
// 只要提供 /chat/completions 接口即可使用。API Key 只从环境变量读取，不落配置文件。
//
// 与 PowerShell 脚本等价的最小用法：
//
//	client := aiclient.New(aiclient.Config{
//		BaseURL: "https://openrouter.ai/api/v1",
//		KeyEnv:  "OPENROUTER_API_KEY",
//		Model:   "nvidia/nemotron-3-ultra-550b-a55b:free",
//		FallbackModels: []string{"recursive/flint-v1.1:free"},
//	})
//	answer, err := client.Chat(ctx,
//		[]aiclient.Message{{Role: "user", Content: "Reply with OK only"}},
//		aiclient.Options{MaxTokens: 16})
package aiclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// ErrDailyQuota 账号级免费额度用完：换模型或重试都无意义。
var ErrDailyQuota = errors.New("OpenRouter 免费模型每日额度已用完（账号限额）：请等待额度重置、充值或改用付费模型")

// ModelSpec 一个可调用的模型及其提供方信息（用于混合多家提供方，如 OpenRouter + 火山方舟）。
type ModelSpec struct {
	Model   string   // 模型名（各提供方自己的 ID）
	BaseURL string   // 提供方接口地址，如 https://ark.cn-beijing.volces.com/api/v3
	KeyEnv  string   // API Key 环境变量名
	KeyEnvs []string // 多 Key 轮换的完整环境变量列表
}

// Config 客户端配置。
type Config struct {
	BaseURL        string        // 例如 https://openrouter.ai/api/v1
	KeyEnv         string        // API Key 所在环境变量名，例如 OPENROUTER_API_KEY
	KeyEnvs        []string      // 多 Key 轮换：按顺序取用，一个限额自动换下一个（如 OPENROUTER_API_KEY、OPENROUTER_API_KEY_2）
	Model          string        // 主模型，例如 nvidia/nemotron-3-ultra-550b-a55b:free
	FallbackModels []string      // 主模型不可用（区域限制/限流/故障）时依次尝试
	Models         []ModelSpec   // 混合提供方时的显式模型链（优先于 Model/FallbackModels）
	Timeout        time.Duration // 单次请求超时，默认 30s
}

// Message 一条对话消息；Content 为 string 或 []ContentPart（多模态）。
type Message struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// ContentPart 多模态消息的一部分（文本或图片）。
type ContentPart struct {
	Type     string    `json:"type"` // text | image_url
	Text     string    `json:"text,omitempty"`
	ImageURL *ImageURL `json:"image_url,omitempty"`
}

// ImageURL 图片地址：http(s) URL 或 data URL。
type ImageURL struct {
	URL string `json:"url"`
}

// Options 单次请求参数（零值表示不传）。
type Options struct {
	Temperature float64
	MaxTokens   int
}

// maxAttempts 单次 Chat 的最大尝试次数（含首次）。
const maxAttempts = 3

// retryBaseDelay 指数退避基数；测试中可改小。
var retryBaseDelay = time.Second

// Client 无内部可变状态，可并发复用。
type Client struct {
	cfg  Config
	http *http.Client
}

func New(cfg Config) *Client {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	return &Client{cfg: cfg, http: &http.Client{Timeout: cfg.Timeout}}
}

// Chat 调用 /chat/completions，返回第一条回复文本。
// 依次尝试主模型与备用模型：单个模型内对瞬时错误（429 上游限流、5xx）退避重试；
// 区域限制/模型不可用等非瞬时错误直接切换下一个模型；账号级“免费模型每日额度”立即终止。
// HTTP(S)_PROXY 环境变量由默认 Transport 自动生效：本机经代理访问时可设 HTTPS_PROXY。
func (c *Client) Chat(ctx context.Context, messages []Message, opts Options) (string, error) {
	specs := c.specs()
	if len(specs) == 0 {
		return "", fmt.Errorf("未配置 AI 模型（ai.chat_model）")
	}
	var lastErr error
	// 有备用模型时快速失败切换（每个模型只试一次），避免在故障模型上等待退避；
	// 只有唯一模型时才做完整重试。
	attempts := maxAttempts
	if len(specs) > 1 {
		attempts = 1
	}
	for _, spec := range specs {
		if spec.BaseURL == "" {
			return "", fmt.Errorf("未配置 AI 接口地址（ai.base_url）")
		}
		answer, err := c.chatModel(ctx, spec, messages, opts, attempts)
		if err == nil {
			return answer, nil
		}
		// 取消/超时是终态；额度用完或 Key 全部冷却时继续尝试下一个模型（可能是另一家提供方）
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return "", err
		}
		lastErr = fmt.Errorf("%s: %w", spec.Model, err)
	}
	return "", lastErr
}

// specs 返回按优先级排序的模型链：显式 Models 优先，否则由 Model/FallbackModels 构造。
func (c *Client) specs() []ModelSpec {
	if len(c.cfg.Models) > 0 {
		return c.cfg.Models
	}
	out := make([]ModelSpec, 0, 1+len(c.cfg.FallbackModels))
	for _, m := range c.models() {
		out = append(out, ModelSpec{Model: m, BaseURL: c.cfg.BaseURL, KeyEnv: c.cfg.KeyEnv, KeyEnvs: c.cfg.KeyEnvs})
	}
	return out
}

// models 返回按优先级排序的模型列表（主模型在前，去重）。
func (c *Client) models() []string {
	out := make([]string, 0, 1+len(c.cfg.FallbackModels))
	seen := make(map[string]bool)
	for _, m := range append([]string{c.cfg.Model}, c.cfg.FallbackModels...) {
		if m = strings.TrimSpace(m); m != "" && !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

// chatModel 对单个模型发起请求，瞬时错误按指数退避重试（attempts 为最大尝试次数）。
func (c *Client) chatModel(ctx context.Context, spec ModelSpec, messages []Message, opts Options, attempts int) (string, error) {
	payload := map[string]any{"model": spec.Model, "messages": messages}
	if opts.Temperature > 0 {
		payload["temperature"] = opts.Temperature
	}
	if opts.MaxTokens > 0 {
		payload["max_tokens"] = opts.MaxTokens
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	url := strings.TrimRight(spec.BaseURL, "/") + "/chat/completions"

	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		answer, retryable, err := c.once(ctx, url, spec, body)
		if err == nil {
			return answer, nil
		}
		lastErr = err
		if !retryable || attempt == attempts {
			break
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(retryDelay(attempt)):
		}
	}
	return "", lastErr
}

// once 发起一次请求（多 Key 轮换：某个 Key 限额/限流/失效时自动换下一个 Key 重试）。
func (c *Client) once(ctx context.Context, url string, spec ModelSpec, body []byte) (answer string, retryable bool, err error) {
	keys := c.keysOf(spec)
	attempts := len(keys)
	if attempts == 0 {
		attempts = 1 // 未配置 Key（如本机 Ollama）时直接请求一次
	}
	quotaHit := false
	for i := 0; i < attempts; i++ {
		key := ""
		if len(keys) > 0 {
			key = keyPool.pickKey(keys)
			if key == "" {
				return "", false, ErrAllKeysLimited
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return "", false, err
		}
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return "", false, err
		}
		data := readLimited(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			if key != "" {
				markKeyFromResponse(key, resp, data)
			}
			if isDailyQuota(data) || (key != "" && (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden)) {
				if isDailyQuota(data) {
					quotaHit = true
				}
				continue // 换下一个 Key
			}
			return "", resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500,
				fmt.Errorf("上游返回 %d：%s", resp.StatusCode, truncate(string(data), 300))
		}
		var out struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(data, &out); err != nil {
			return "", false, fmt.Errorf("解析上游响应失败：%w", err)
		}
		if len(out.Choices) == 0 {
			return "", true, fmt.Errorf("上游未返回 choices")
		}
		return strings.TrimSpace(out.Choices[0].Message.Content), false, nil
	}
	if len(keys) > 0 {
		return "", false, ErrAllKeysLimited
	}
	if quotaHit {
		return "", false, ErrDailyQuota
	}
	return "", false, fmt.Errorf("AI 请求失败")
}

// quotaMessage 识别账号级“免费模型每日额度用完”：重试无意义，给出可操作提示。
func truncate(s string, n int) string {
	rs := []rune(strings.TrimSpace(s))
	if len(rs) <= n {
		return string(rs)
	}
	return string(rs[:n]) + "…"
}

// keyFromEnv 从环境变量读取 API Key（不落配置文件）。
func keyFromEnv(name string) string {
	if name == "" {
		return ""
	}
	return os.Getenv(name)
}

// readLimited 读取响应体（上限 1MB）。
func readLimited(r io.Reader) []byte {
	data, _ := io.ReadAll(io.LimitReader(r, 1<<20))
	return data
}

// isDailyQuota 判断是否为账号级免费额度错误。
func isDailyQuota(body []byte) bool {
	return bytes.Contains(body, []byte("free-models-per-day"))
}

// retryDelay 第 attempt 次失败后的退避时长。
func retryDelay(attempt int) time.Duration {
	return time.Duration(attempt) * retryBaseDelay
}
