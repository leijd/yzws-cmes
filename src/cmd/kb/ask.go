package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"clothp/internal/aiclient"
	"clothp/internal/kbsearch"
)

// cmdAsk 检索知识库并把资料交给大模型回答。
// 默认 OpenRouter / Muse Ember 1.1，API Key 读环境变量 OPENROUTER_API_KEY。
//
// 示例：
//
//	$env:OPENROUTER_API_KEY = "sk-or-..."   # 必填
//	$env:HTTPS_PROXY = "http://127.0.0.1:7890"  # 本机经代理访问时可选
//	kb/bin/kb.exe ask "物料入库没有权限怎么办"
func cmdAsk(args []string) error {
	fs := flag.NewFlagSet("ask", flag.ExitOnError)
	manifestPath := fs.String("manifest", "kb/manifest.yaml", "语料清单路径")
	root := fs.String("root", ".", "仓库根目录")
	baseURL := fs.String("base-url", envOr("KB_AI_BASE_URL", "https://openrouter.ai/api/v1"), "OpenAI 兼容接口地址")
	model := fs.String("model", envOr("KB_AI_MODEL", "nvidia/nemotron-3-ultra-550b-a55b:free"), "模型名")
	fallback := fs.String("fallback", envOr("KB_AI_FALLBACK_MODELS", "z-ai/glm-5.3:free,nvidia/nemotron-3.5-lightning:free,recursive/flint-v1.1:free,liquid/lfm-3-1.7b:free"), "备用模型（逗号分隔）")
	keyEnv := fs.String("key-env", "OPENROUTER_API_KEY", "API Key 所在环境变量（可逗号分隔多个；也自动发现 <名字>_2.._9）")
	limit := fs.Int("limit", 5, "送入模型的资料片段数")
	maxTokens := fs.Int("max-tokens", 800, "回复最大 token 数")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	q := strings.Join(fs.Args(), " ")
	if strings.TrimSpace(q) == "" {
		return errors.New("用法: kb ask <问题>")
	}
	envNames := aiclient.EnvNames(*keyEnv)
	if len(envNames) == 0 {
		envNames = []string{*keyEnv}
	}
	hasKey := false
	for _, n := range envNames {
		if os.Getenv(n) != "" {
			hasKey = true
			break
		}
	}
	if !hasKey {
		return fmt.Errorf("环境变量 %s 未设置；请先设置 API Key（本机代理调试可同时设置 HTTPS_PROXY）", *keyEnv)
	}

	store, err := openIndex(*manifestPath, *root)
	if err != nil {
		return err
	}
	hits := kbsearch.NewSearcher(store).Search(q, "", *limit)
	if len(hits) == 0 {
		fmt.Println("知识库没有命中，换个关键词再试。")
		return nil
	}

	var prompt strings.Builder
	prompt.WriteString("问题：" + q + "\n\n资料：\n")
	for i, h := range hits {
		fmt.Fprintf(&prompt, "[%d] 来源：%s", i+1, h.Chunk.DocID)
		if h.Chunk.Heading != "" {
			prompt.WriteString(" › " + h.Chunk.Heading)
		}
		prompt.WriteString("\n" + h.Chunk.Content + "\n\n")
	}
	prompt.WriteString("请只依据以上资料回答，引用时标注 [n]；资料不足时明确说明。")

	client := aiclient.New(aiclient.Config{
		BaseURL: *baseURL, KeyEnv: *keyEnv, KeyEnvs: envNames, Model: *model,
		FallbackModels: splitComma(*fallback),
	})
	answer, err := client.Chat(context.Background(),
		[]aiclient.Message{{Role: "user", Content: prompt.String()}},
		aiclient.Options{Temperature: 0.2, MaxTokens: *maxTokens})
	if err != nil {
		return err
	}
	fmt.Println(answer)
	fmt.Println("\n来源：")
	for i, h := range hits {
		fmt.Printf("[%d] %s › %s\n", i+1, h.Chunk.DocID, h.Chunk.Heading)
	}
	return nil
}

// envOr 读取环境变量，未设置时返回默认值。
func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// splitComma 解析逗号分隔列表，忽略空项。
func splitComma(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
