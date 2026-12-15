package aiclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// ChatStream 流式调用 /chat/completions：每收到一段增量文本调用 onDelta，返回完整回答。
// 模型降级策略与 Chat 相同；但一旦已输出内容，后续错误直接返回（不切换模型，避免回答串台）。
func (c *Client) ChatStream(ctx context.Context, messages []Message, opts Options, onDelta func(string) error) (string, error) {
	specs := c.specs()
	if len(specs) == 0 {
		return "", fmt.Errorf("未配置 AI 模型（ai.chat_model）")
	}
	attempts := maxAttempts
	if len(specs) > 1 {
		attempts = 1
	}
	var lastErr error
	for _, spec := range specs {
		if spec.BaseURL == "" {
			return "", fmt.Errorf("未配置 AI 接口地址（ai.base_url）")
		}
		answer, err := c.streamModel(ctx, spec, messages, opts, onDelta, attempts)
		if err == nil {
			return answer, nil
		}
		// 取消/超时是终态；额度用完或 Key 全部冷却时继续尝试下一个模型（可能是另一家提供方）
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return answer, err
		}
		if answer != "" {
			return answer, err
		}
		lastErr = fmt.Errorf("%s: %w", spec.Model, err)
	}
	return "", lastErr
}

// streamModel 对单个模型发起流式请求并解析 SSE 增量。
func (c *Client) streamModel(ctx context.Context, spec ModelSpec, messages []Message, opts Options, onDelta func(string) error, attempts int) (string, error) {
	payload := map[string]any{"model": spec.Model, "messages": messages, "stream": true}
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
		answer, retryable, err := c.onceStream(ctx, url, spec, body, onDelta)
		if err == nil {
			return answer, nil
		}
		lastErr = err
		if !retryable || attempt == attempts || answer != "" {
			break
		}
		select {
		case <-ctx.Done():
			return answer, ctx.Err()
		case <-time.After(retryDelay(attempt)):
		}
	}
	return "", lastErr
}

// onceStream 发起一次流式请求（多 Key 轮换：某个 Key 限额/限流/失效时自动换下一个 Key）。
func (c *Client) onceStream(ctx context.Context, url string, spec ModelSpec, body []byte, onDelta func(string) error) (answer string, retryable bool, err error) {
	keys := c.keysOf(spec)
	attempts := len(keys)
	if attempts == 0 {
		attempts = 1
	}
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
		req.Header.Set("Accept", "text/event-stream")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return "", false, err
		}
		if resp.StatusCode != http.StatusOK {
			data := readLimited(resp.Body)
			resp.Body.Close()
			if key != "" {
				markKeyFromResponse(key, resp, data)
			}
			if isDailyQuota(data) || (key != "" && (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden)) {
				continue // 换下一个 Key
			}
			return "", resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500,
				fmt.Errorf("上游返回 %d：%s", resp.StatusCode, truncate(string(data), 300))
		}

		var b strings.Builder
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "" || data == "[DONE]" {
				if data == "[DONE]" {
					break
				}
				continue
			}
			var chunk struct {
				Choices []struct {
					Delta struct {
						Content string `json:"content"`
					} `json:"delta"`
				} `json:"choices"`
			}
			if err := json.Unmarshal([]byte(data), &chunk); err != nil {
				continue // 忽略心跳/非标准行
			}
			if len(chunk.Choices) == 0 {
				continue
			}
			delta := chunk.Choices[0].Delta.Content
			if delta == "" {
				continue
			}
			b.WriteString(delta)
			if onDelta != nil {
				if err := onDelta(delta); err != nil {
					resp.Body.Close()
					return b.String(), false, err
				}
			}
		}
		scanErr := sc.Err()
		resp.Body.Close()
		if scanErr != nil {
			return b.String(), false, scanErr
		}
		return b.String(), false, nil
	}
	if len(keys) > 0 {
		return "", false, ErrAllKeysLimited
	}
	return "", false, fmt.Errorf("AI 请求失败")
}
