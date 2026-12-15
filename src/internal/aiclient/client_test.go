package aiclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// 请求体与鉴权头符合 OpenAI 兼容约定，并能解析回复。
func TestChat(t *testing.T) {
	var gotAuth, gotModel, gotPath string
	var gotMessages []Message
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		var req struct {
			Model     string    `json:"model"`
			Messages  []Message `json:"messages"`
			MaxTokens int       `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode: %v", err)
		}
		gotModel, gotMessages = req.Model, req.Messages
		if req.MaxTokens != 16 {
			t.Errorf("max_tokens = %d", req.MaxTokens)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "OK"}}},
		})
	}))
	defer srv.Close()

	t.Setenv("TEST_AI_KEY", "sk-or-test")
	c := New(Config{BaseURL: srv.URL, KeyEnv: "TEST_AI_KEY", Model: "meta/muse-ember-1.1:free", Timeout: 5 * time.Second})
	got, err := c.Chat(context.Background(),
		[]Message{{Role: "user", Content: "Reply with OK only"}}, Options{MaxTokens: 16})
	if err != nil {
		t.Fatal(err)
	}
	if got != "OK" {
		t.Fatalf("回复 = %q", got)
	}
	if gotPath != "/chat/completions" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotAuth != "Bearer sk-or-test" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if gotModel != "meta/muse-ember-1.1:free" || len(gotMessages) != 1 || gotMessages[0].Content != "Reply with OK only" {
		t.Fatalf("model=%q messages=%+v", gotModel, gotMessages)
	}
}

// 环境变量没有 Key 时不发 Authorization 头（兼容本地 Ollama 等无需鉴权的服务）。
func TestChatWithoutKey(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "ok"}}},
		})
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, KeyEnv: "TEST_AI_KEY_UNSET", Model: "m"})
	if _, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{}); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "" {
		t.Fatalf("不应发送 Authorization：%q", gotAuth)
	}
}

// 上游错误码透传为错误信息。
func TestChatUpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"message":"invalid api key"}}`, http.StatusUnauthorized)
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, Model: "m"})
	_, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "x"}}, Options{})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("err = %v", err)
	}
}

// 缺少地址或模型时直接报错，不发请求。
func TestChatMissingConfig(t *testing.T) {
	c := New(Config{})
	if _, err := c.Chat(context.Background(), nil, Options{}); err == nil {
		t.Fatal("缺少 base_url 应报错")
	}
	c = New(Config{BaseURL: "http://example.invalid"})
	if _, err := c.Chat(context.Background(), nil, Options{}); err == nil {
		t.Fatal("缺少 model 应报错")
	}
}

// 瞬时 429/5xx 自动退避重试，最终成功。
func TestChatRetriesOn429(t *testing.T) {
	old := retryBaseDelay
	retryBaseDelay = 5 * time.Millisecond
	defer func() { retryBaseDelay = old }()

	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls < 3 {
			http.Error(w, `{"error":{"message":"upstream rate limited"}}`, http.StatusTooManyRequests)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "OK"}}},
		})
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, Model: "m"})
	got, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got != "OK" || calls != 3 {
		t.Fatalf("got=%q calls=%d", got, calls)
	}
}

// 流式：逐段解析 SSE 增量并回调，最终返回完整回答。
func TestChatStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream bool `json:"stream"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if !req.Stream {
			t.Error("请求应带 stream=true")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, piece := range []string{"你", "好", "！"} {
			p, _ := json.Marshal(piece)
			_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", p)
			w.(http.Flusher).Flush()
		}
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	c := New(Config{BaseURL: srv.URL, Model: "m"})
	var got strings.Builder
	answer, err := c.ChatStream(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{}, func(d string) error {
		got.WriteString(d)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if answer != "你好！" || got.String() != "你好！" {
		t.Fatalf("answer=%q deltas=%q", answer, got.String())
	}
}

// 流式同样支持模型降级：主模型 403 时切备用模型。
func TestChatStreamFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Model == "blocked" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"message":"not available in your region"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"OK\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, Model: "blocked", FallbackModels: []string{"good"}})
	answer, err := c.ChatStream(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if answer != "OK" {
		t.Fatalf("answer = %q", answer)
	}
}
// 混合提供方：OpenRouter 与火山方舟各自的路由/Key，按模型链依次降级。
func TestMixedProviders(t *testing.T) {
	keyPool.mu.Lock()
	keyPool.until = map[string]time.Time{}
	keyPool.reason = map[string]string{}
	keyPool.mu.Unlock()
	t.Setenv("TEST_OR_KEY", "or-key")
	t.Setenv("TEST_ARK_KEY", "ark-key")

	var orSeen, arkSeen []string
	orSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		orSeen = append(orSeen, r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusForbidden) // 模拟区域限制 → 切下一个模型
		_, _ = w.Write([]byte(`{"error":{"message":"not available in your region"}}`))
	}))
	defer orSrv.Close()
	arkSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		arkSeen = append(arkSeen, r.Header.Get("Authorization")+"|"+req.Model)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "OK"}}},
		})
	}))
	defer arkSrv.Close()

	c := New(Config{Models: []ModelSpec{
		{Model: "meta/muse-ember-1.1:free", BaseURL: orSrv.URL, KeyEnv: "TEST_OR_KEY"},
		{Model: "glm-5-3-flash-260828", BaseURL: arkSrv.URL, KeyEnv: "TEST_ARK_KEY"},
	}})
	got, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got != "OK" {
		t.Fatalf("got = %q", got)
	}
	if len(orSeen) != 1 || orSeen[0] != "Bearer or-key" {
		t.Fatalf("OpenRouter 调用 = %v", orSeen)
	}
	if len(arkSeen) != 1 || arkSeen[0] != "Bearer ark-key|glm-5-3-flash-260828" {
		t.Fatalf("火山方舟调用 = %v", arkSeen)
	}
}

// 有备用模型时快速失败切换：主模型 429 只试一次，立即切到备用模型。
func TestChatFastFailover(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		seen = append(seen, req.Model)
		if req.Model == "m1" {
			http.Error(w, `{"error":{"message":"upstream rate limited"}}`, http.StatusTooManyRequests)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "OK"}}},
		})
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, Model: "m1", FallbackModels: []string{"m2"}})
	got, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got != "OK" {
		t.Fatalf("got = %q", got)
	}
	if len(seen) != 2 || seen[0] != "m1" || seen[1] != "m2" {
		t.Fatalf("调用序列 = %v（有备用模型时主模型不应重试）", seen)
	}
}

// 多 Key 轮换：第一个 Key 触发免费额度上限后自动换下一个 Key，并记住冷却状态。
func TestKeyRotationOnQuota(t *testing.T) {
	keyPool.mu.Lock()
	keyPool.until = map[string]time.Time{}
	keyPool.reason = map[string]string{}
	keyPool.mu.Unlock()
	t.Setenv("TEST_KEY_A", "key-a")
	t.Setenv("TEST_KEY_B", "key-b")

	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		seen = append(seen, auth)
		if auth == "Bearer key-a" {
			w.Header().Set("X-RateLimit-Reset", "4102444800") // 2100-01-01
			http.Error(w, `{"error":{"message":"Rate limit exceeded: free-models-per-day."}}`, http.StatusTooManyRequests)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "OK"}}},
		})
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, Model: "m", KeyEnvs: []string{"TEST_KEY_A", "TEST_KEY_B"}})
	got, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got != "OK" {
		t.Fatalf("got = %q", got)
	}
	if len(seen) != 2 || seen[0] != "Bearer key-a" || seen[1] != "Bearer key-b" {
		t.Fatalf("Key 调用顺序 = %v", seen)
	}
	// 第二次请求：key-a 仍在冷却，直接用 key-b
	seen = nil
	if _, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0] != "Bearer key-b" {
		t.Fatalf("冷却后的调用 = %v", seen)
	}
}

// 所有 Key 都在冷却时报错，不再发请求。
func TestKeyRotationAllBlocked(t *testing.T) {
	keyPool.mu.Lock()
	keyPool.until = map[string]time.Time{}
	keyPool.reason = map[string]string{}
	keyPool.mu.Unlock()
	t.Setenv("TEST_KEY_A", "key-a")
	t.Setenv("TEST_KEY_B", "key-b")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"message":"Rate limit exceeded: free-models-per-day."}}`, http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, Model: "m", KeyEnvs: []string{"TEST_KEY_A", "TEST_KEY_B"}})
	if _, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{}); !errors.Is(err, ErrAllKeysLimited) {
		t.Fatalf("err = %v, want ErrAllKeysLimited", err)
	}
	if _, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{}); !errors.Is(err, ErrAllKeysLimited) {
		t.Fatalf("二次调用 err = %v, want ErrAllKeysLimited", err)
	}
}

// EnvNames：逗号分隔 + 自动发现 _2.._9。
func TestEnvNames(t *testing.T) {
	t.Setenv("MY_KEY_2", "x")
	t.Setenv("MY_KEY_3", "")
	got := EnvNames("MY_KEY")
	want := []string{"MY_KEY", "MY_KEY_2"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("EnvNames = %v, want %v", got, want)
	}
}

// 账号级“免费模型每日额度”：同一模型/Key 不重试，但会切换到下一个模型（可能是另一家提供方）。
func TestChatDailyQuotaNoRetry(t *testing.T) {
	keyPool.mu.Lock()
	keyPool.until = map[string]time.Time{}
	keyPool.reason = map[string]string{}
	keyPool.mu.Unlock()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, `{"error":{"message":"Rate limit exceeded: free-models-per-day."}}`, http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, Model: "m1", FallbackModels: []string{"m2"}})
	_, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{})
	if err == nil || !strings.Contains(err.Error(), "每日额度") {
		t.Fatalf("err = %v", err)
	}
	if calls != 2 {
		t.Fatalf("同一 Key 不应重试，但应切换到下一个模型：calls=%d", calls)
	}
}

// 主模型区域受限（403）时自动切换到备用模型。
func TestChatFallbackOn403(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		seen = append(seen, req.Model)
		if req.Model == "blocked/model" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"message":"This model is not available in your region."}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "OK"}}},
		})
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, Model: "blocked/model", FallbackModels: []string{"good/model"}})
	got, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got != "OK" {
		t.Fatalf("回复 = %q", got)
	}
	if len(seen) != 2 || seen[0] != "blocked/model" || seen[1] != "good/model" {
		t.Fatalf("调用顺序 = %v", seen)
	}
}
