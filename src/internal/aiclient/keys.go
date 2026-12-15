package aiclient

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrAllKeysLimited 所有 API Key 都处于限流/限额冷却期。
var ErrAllKeysLimited = errors.New("所有 AI API Key 均已达到限额或限流，请稍后再试或补充新的 Key")

// keyPool 进程级 Key 冷却表：key 的哈希 → 冷却截止时间。
// 多个请求共用同一张表，某个 Key 触发限额后其他请求立即切换到下一个 Key。
type keyPoolState struct {
	mu     sync.Mutex
	until  map[string]time.Time
	reason map[string]string
}

var keyPool = &keyPoolState{until: map[string]time.Time{}, reason: map[string]string{}}

func keyID(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:8])
}

// available 返回 Key 当前是否可用（不在冷却期）。
func (p *keyPoolState) available(key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	until, ok := p.until[keyID(key)]
	return !ok || time.Now().After(until)
}

// block 标记 Key 在 until 之前不可用。
func (p *keyPoolState) block(key string, until time.Time, reason string) {
	if key == "" {
		return
	}
	if until.Before(time.Now()) {
		until = time.Now().Add(time.Minute)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.until[keyID(key)] = until
	p.reason[keyID(key)] = reason
}

// pickKey 从 Key 列表中选第一个可用的 Key；全部冷却时返回空串。
func (p *keyPoolState) pickKey(keys []string) string {
	for _, k := range keys {
		if k != "" && p.available(k) {
			return k
		}
	}
	return ""
}

// keysOf 返回某个模型提供方配置的全部 Key（KeyEnv + KeyEnvs，去重保序）。
func (c *Client) keysOf(spec ModelSpec) []string {
	var out []string
	seen := map[string]bool{}
	add := func(k string) {
		if k = strings.TrimSpace(k); k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	if spec.KeyEnv != "" {
		add(keyFromEnv(spec.KeyEnv))
	}
	for _, env := range spec.KeyEnvs {
		add(keyFromEnv(env))
	}
	return out
}

// markKeyFromResponse 根据错误响应把当前 Key 置入冷却：账号日限额 → 等到重置时间；
// 上游 429 → 短冷却；401/403（Key 无效/区域限制）→ 较长冷却，避免反复打同一个失效 Key。
func markKeyFromResponse(key string, resp *http.Response, body []byte) {
	if key == "" {
		return
	}
	now := time.Now()
	switch {
	case strings.Contains(string(body), "free-models-per-day"):
		until := nextUTCMidnight(now)
		if v := resp.Header.Get("X-RateLimit-Reset"); v != "" {
			if sec, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && sec > 0 {
				t := time.Unix(sec, 0)
				if t.After(now) {
					until = t
				}
			}
		}
		keyPool.block(key, until, "daily-quota")
	case resp.StatusCode == http.StatusTooManyRequests:
		keyPool.block(key, now.Add(2*time.Minute), "rate-limited")
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		keyPool.block(key, now.Add(30*time.Minute), "key-rejected")
	}
}

func nextUTCMidnight(t time.Time) time.Time {
	u := t.UTC()
	n := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	return n.Add(24 * time.Hour)
}

// EnvNames 解析 Key 环境变量名列表：支持逗号分隔的多个变量名，并自动发现
// 基础名 _2.._9（这些环境变量有值时）。例如配置 OPENROUTER_API_KEY 时，
// 若同时设置了 OPENROUTER_API_KEY_2 / OPENROUTER_API_KEY_3 会自动纳入轮换。
func EnvNames(csv string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(n string) {
		if n = strings.TrimSpace(n); n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	for _, p := range strings.Split(csv, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		add(p)
		for i := 2; i <= 9; i++ {
			n := fmt.Sprintf("%s_%d", p, i)
			if os.Getenv(n) != "" {
				add(n)
			}
		}
	}
	return out
}

// KeyStatus 返回各 Key 的可用状态（用于诊断，Key 以哈希前缀标识，不暴露明文）。
func KeyStatus(envs []string) map[string]string {
	out := map[string]string{}
	now := time.Now()
	keyPool.mu.Lock()
	defer keyPool.mu.Unlock()
	for _, env := range envs {
		k := keyFromEnv(env)
		if k == "" {
			continue
		}
		id := keyID(k)
		if until, ok := keyPool.until[id]; ok && until.After(now) {
			out[env] = "blocked until " + until.Format(time.RFC3339) + " (" + keyPool.reason[id] + ")"
		} else {
			out[env] = "ok"
		}
	}
	return out
}
