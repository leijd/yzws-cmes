package kb

import (
	"context"
	"strings"
	"time"

	"clothp/internal/aiclient"
)

// chatMessage 对话消息；Content 为文本或 []aiclient.ContentPart（带图片时）。
type chatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// aiConfig 把业务配置转换为 aiclient 配置（含多 Key 环境变量轮换与混合提供方模型链）。
func (s *server) aiConfig() aiclient.Config {
	cfg := s.api.Config.AI
	ac := aiclient.Config{
		BaseURL:        cfg.BaseURL,
		KeyEnv:         cfg.APIKeyEnv,
		KeyEnvs:        aiclient.EnvNames(cfg.APIKeyEnv),
		Model:          cfg.ChatModel,
		FallbackModels: cfg.FallbackModels,
		Timeout:        time.Duration(cfg.TimeoutMS) * time.Millisecond,
	}
	// 混合提供方：按 providers 配置顺序展开（如 OpenRouter 在前、火山方舟在后做备用）
	for _, p := range cfg.Providers {
		envs := aiclient.EnvNames(p.APIKeyEnv)
		for _, m := range p.Models {
			if m = strings.TrimSpace(m); m == "" {
				continue
			}
			ac.Models = append(ac.Models, aiclient.ModelSpec{Model: m, BaseURL: p.BaseURL, KeyEnv: p.APIKeyEnv, KeyEnvs: envs})
		}
	}
	return ac
}

// allSpecs 返回完整的模型链（无论来自 providers 还是旧的单提供方配置）。
func (s *server) allSpecs() []aiclient.ModelSpec {
	ac := s.aiConfig()
	if len(ac.Models) > 0 {
		return ac.Models
	}
	var out []aiclient.ModelSpec
	seen := map[string]bool{}
	for _, m := range append([]string{ac.Model}, ac.FallbackModels...) {
		if m = strings.TrimSpace(m); m != "" && !seen[m] {
			seen[m] = true
			out = append(out, aiclient.ModelSpec{Model: m, BaseURL: ac.BaseURL, KeyEnv: ac.KeyEnv, KeyEnvs: ac.KeyEnvs})
		}
	}
	return out
}

// specsForModel 按前端选择的模型过滤模型链。
// model 为空或 auto 表示自动混用（完整链，按提供方优先级降级）；
// 指定模型时只使用该模型（尊重用户选择，不静默换模型）；未知模型返回 ok=false。
func specsForModel(all []aiclient.ModelSpec, model string) ([]aiclient.ModelSpec, bool) {
	model = strings.TrimSpace(model)
	if model == "" || model == "auto" {
		return all, true
	}
	var out []aiclient.ModelSpec
	for _, sp := range all {
		if sp.Model == model {
			out = append(out, sp)
		}
	}
	if len(out) == 0 {
		return all, false
	}
	return out, true
}

// aiConfigFor 返回指定模型的 aiclient 配置；ok=false 表示模型未知。
func (s *server) aiConfigFor(model string) (aiclient.Config, bool) {
	ac := s.aiConfig()
	specs, ok := specsForModel(s.allSpecs(), model)
	if !ok {
		return ac, false
	}
	ac.Models = specs
	return ac, true
}

// chatStream 流式调用模型（model 为空/auto 时自动混用），每段增量交给 onDelta。
func (s *server) chatStream(ctx context.Context, messages []chatMessage, model string, onDelta func(string) error) (string, error) {
	ac, ok := s.aiConfigFor(model)
	if !ok {
		return "", errUnknownModel(model)
	}
	msgs := make([]aiclient.Message, 0, len(messages))
	for _, m := range messages {
		msgs = append(msgs, aiclient.Message{Role: m.Role, Content: m.Content})
	}
	return aiclient.New(ac).ChatStream(ctx, msgs, aiclient.Options{Temperature: 0.2, MaxTokens: 3000}, onDelta)
}

// chat 非流式调用模型（model 为空/auto 时自动混用）。
func (s *server) chat(ctx context.Context, messages []chatMessage, model string) (string, error) {
	ac, ok := s.aiConfigFor(model)
	if !ok {
		return "", errUnknownModel(model)
	}
	msgs := make([]aiclient.Message, 0, len(messages))
	for _, m := range messages {
		msgs = append(msgs, aiclient.Message{Role: m.Role, Content: m.Content})
	}
	return aiclient.New(ac).Chat(ctx, msgs, aiclient.Options{Temperature: 0.2, MaxTokens: 3000})
}
