package kb

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"clothp/internal/aiclient"
	"clothp/internal/auth"
	"clothp/internal/config"
	"clothp/internal/httpapi"
	"clothp/internal/kbsearch"
)

func testServer() *server {
	store := &kbsearch.Store{
		Version: kbsearch.IndexVersion,
		Docs: map[string]*kbsearch.DocState{
			"help/a.ts":       {Path: "help/a.ts", Kind: "help"},
			"doc/design.md":   {Path: "doc/design.md", Kind: "design"},
			"tenant/own.md":   {Path: "tenant/own.md", Kind: "design"},
			"tenant/other.md": {Path: "tenant/other.md", Kind: "design"},
		},
		Chunks: []kbsearch.Chunk{
			{ID: "help/a.ts#000", DocID: "help/a.ts", Kind: "help", Audience: "tenant", Heading: "帮助", Content: "物料入库没有权限时检查 project:read。"},
			{ID: "doc/design.md#000", DocID: "doc/design.md", Kind: "design", Audience: "internal", Heading: "设计", Content: "物料入库接口的内部设计说明。"},
			{ID: "tenant/own.md#000", DocID: "tenant/own.md", Kind: "design", Audience: "tenant", TenantID: "t1", Heading: "本厂", Content: "本厂物料入库流程。"},
			{ID: "tenant/other.md#000", DocID: "tenant/other.md", Kind: "design", Audience: "tenant", TenantID: "t2", Heading: "他厂", Content: "他厂物料入库流程。"},
		},
	}
	return &server{store: store, all: kbsearch.NewSearcher(store), tenant: kbsearch.NewSearcher(tenantStore(store))}
}

func searchAs(t *testing.T, s *server, searcher *kbsearch.Searcher, keep visible, q string) []hitView {
	t.Helper()
	body := strings.NewReader(`{"q":"` + q + `","limit":10}`)
	req := httptest.NewRequest("POST", "/api/v1/kb/search", body)
	w := httptest.NewRecorder()
	if err := s.doSearch(w, req, searcher, keep); err != nil {
		t.Fatalf("doSearch: %v", err)
	}
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	var resp struct {
		Hits []hitView `json:"hits"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Hits
}

func ids(hits []hitView) map[string]bool {
	out := map[string]bool{}
	for _, h := range hits {
		out[h.ID] = true
	}
	return out
}

// 租户用户：能看到平台帮助与本厂内容，看不到内部文档和其他厂内容。
func TestTenantVisibility(t *testing.T) {
	s := testServer()
	got := ids(searchAs(t, s, s.tenant, visibleToTenant(auth.Principal{TenantID: "t1"}), "物料入库"))
	if !got["help/a.ts#000"] || !got["tenant/own.md#000"] {
		t.Fatalf("应看到平台帮助与本厂内容：%v", got)
	}
	if got["doc/design.md#000"] || got["tenant/other.md#000"] {
		t.Fatalf("不应看到内部文档或其他厂内容：%v", got)
	}
}

// 租户用户缺少权限点时，带 Permission 的块不可见。
func TestTenantPermissionFilter(t *testing.T) {
	s := testServer()
	s.store.Chunks = append(s.store.Chunks, kbsearch.Chunk{
		ID: "help/salary.ts#000", DocID: "help/salary.ts", Kind: "help", Audience: "tenant",
		Permission: "payroll:read", Heading: "工资", Content: "工资单按月生成。",
	})
	s.tenant = kbsearch.NewSearcher(tenantStore(s.store))
	p := auth.Principal{TenantID: "t1", Permissions: map[string]bool{}}
	if got := ids(searchAs(t, s, s.tenant, visibleToTenant(p), "工资单")); got["help/salary.ts#000"] {
		t.Fatalf("缺少 payroll:read 时不应可见：%v", got)
	}
	p.Permissions["payroll:read"] = true
	if got := ids(searchAs(t, s, s.tenant, visibleToTenant(p), "工资单")); !got["help/salary.ts#000"] {
		t.Fatalf("具备 payroll:read 时应可见：%v", got)
	}
}

// 平台人员：能看到内部文档，看不到任何租户私有内容。
func TestPlatformVisibility(t *testing.T) {
	s := testServer()
	got := ids(searchAs(t, s, s.all, visibleToPlatform(auth.PlatformPrincipal{Role: "super"}), "物料入库"))
	if !got["doc/design.md#000"] {
		t.Fatalf("平台管理员应看到内部文档：%v", got)
	}
	if got["tenant/own.md#000"] || got["tenant/other.md#000"] {
		t.Fatalf("平台接口不应暴露租户私有内容：%v", got)
	}
}

// 文档接口同样按可见性过滤；不可见文档返回 404。
func TestDocVisibility(t *testing.T) {
	s := testServer()
	keep := visibleToTenant(auth.Principal{TenantID: "t1"})

	req := httptest.NewRequest("GET", "/api/v1/kb/doc/"+url.PathEscape("tenant/own.md"), nil)
	req.SetPathValue("id", "tenant/own.md")
	w := httptest.NewRecorder()
	if err := s.doDoc(w, req, keep); err != nil {
		t.Fatalf("doDoc: %v", err)
	}
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "本厂物料入库流程") {
		t.Fatalf("本厂文档应可读：%d %s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest("GET", "/api/v1/kb/doc/"+url.PathEscape("tenant/other.md"), nil)
	req.SetPathValue("id", "tenant/other.md")
	w = httptest.NewRecorder()
	if err := s.doDoc(w, req, keep); err == nil {
		t.Fatal("他厂文档应返回 404")
	}
}

// 空查询返回 400。
func TestSearchEmptyQuery(t *testing.T) {
	s := testServer()
	req := httptest.NewRequest("POST", "/api/v1/kb/search", strings.NewReader(`{"q":"  "}`))
	w := httptest.NewRecorder()
	if err := s.doSearch(w, req, s.tenant, visibleToTenant(auth.Principal{})); err == nil {
		t.Fatal("空 q 应返回错误")
	}
}

// AI 问答：检索片段注入提示词、调用上游、返回答案与来源；API Key 从环境变量读取。
func TestAsk(t *testing.T) {
	var gotAuth, gotModel, gotPrompt string
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		var req struct {
			Model    string        `json:"model"`
			Messages []chatMessage `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode: %v", err)
		}
		gotModel = req.Model
		if len(req.Messages) == 2 {
			gotPrompt, _ = req.Messages[1].Content.(string)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "需要 project:read 权限 [1]"}}},
		})
	}))
	defer llm.Close()

	t.Setenv("TEST_AI_KEY", "sk-test")
	s := testServer()
	s.api = &httpapi.API{Config: config.Config{AI: config.AIConfig{
		BaseURL: llm.URL, APIKeyEnv: "TEST_AI_KEY", ChatModel: "test-model", TimeoutMS: 5000,
	}}}
	req := httptest.NewRequest("POST", "/api/v1/kb/ask", strings.NewReader(`{"question":"物料入库没有权限"}`))
	w := httptest.NewRecorder()
	if err := s.doAsk(w, req, s.tenant, visibleToTenant(auth.Principal{TenantID: "t1"}), nil); err != nil {
		t.Fatalf("doAsk: %v", err)
	}
	var resp struct {
		Answer string    `json:"answer"`
		Hits   []hitView `json:"hits"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.Answer, "project:read") {
		t.Fatalf("answer = %q", resp.Answer)
	}
	foundHelp := false
	for _, h := range resp.Hits {
		if h.DocID == "help/a.ts" {
			foundHelp = true
		}
	}
	if !foundHelp {
		t.Fatalf("hits 应包含 help/a.ts：%+v", resp.Hits)
	}
	if gotAuth != "Bearer sk-test" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if gotModel != "test-model" {
		t.Fatalf("model = %q", gotModel)
	}
	if !strings.Contains(gotPrompt, "[1] 来源：help/a.ts") {
		t.Fatalf("提示词未注入资料片段：%s", gotPrompt)
	}
}

// 未配置 AI 时返回 AI_NOT_CONFIGURED 错误，前端据此回退到检索结果。
func TestAskNotConfigured(t *testing.T) {
	s := testServer()
	s.api = &httpapi.API{Config: config.Config{}}
	req := httptest.NewRequest("POST", "/api/v1/kb/ask", strings.NewReader(`{"question":"物料入库"}`))
	w := httptest.NewRecorder()
	if err := s.doAsk(w, req, s.tenant, visibleToTenant(auth.Principal{TenantID: "t1"}), nil); err == nil {
		t.Fatal("未配置 AI 时应返回错误")
	}
}

// 缺少 API Key 时错误信息应包含环境变量名，便于运维排查。
func TestAskMissingKey(t *testing.T) {
	s := testServer()
	s.api = &httpapi.API{Config: config.Config{AI: config.AIConfig{
		BaseURL: "http://127.0.0.1:1", ChatModel: "m", APIKeyEnv: "KB_TEST_UNSET_KEY",
	}}}
	req := httptest.NewRequest("POST", "/api/v1/kb/ask", strings.NewReader(`{"question":"物料入库"}`))
	w := httptest.NewRecorder()
	err := s.doAsk(w, req, s.tenant, visibleToTenant(auth.Principal{TenantID: "t1"}), nil)
	if err == nil || !strings.Contains(err.Error(), "KB_TEST_UNSET_KEY") {
		t.Fatalf("err = %v", err)
	}
}

// 没有可见知识时返回空 answer（前端继续回退到检索/本地知识），且不调用 LLM。
func TestAskNoHits(t *testing.T) {
	called := false
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	defer llm.Close()
	s := testServer()
	s.api = &httpapi.API{Config: config.Config{AI: config.AIConfig{BaseURL: llm.URL, ChatModel: "m", TimeoutMS: 5000}}}
	req := httptest.NewRequest("POST", "/api/v1/kb/ask", strings.NewReader(`{"question":"xyzzy 不存在的术语"}`))
	w := httptest.NewRecorder()
	if err := s.doAsk(w, req, s.tenant, visibleToTenant(auth.Principal{TenantID: "t1"}), nil); err != nil {
		t.Fatalf("doAsk: %v", err)
	}
	var resp struct {
		Answer string `json:"answer"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Answer != "" {
		t.Fatalf("answer = %q，应为空以便前端回退", resp.Answer)
	}
	if called {
		t.Fatal("无命中时不应调用 LLM")
	}
}

// 流式问答：SSE 依次输出 hits、delta、done。
func TestAskStream(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"需要 project:read [1]\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer llm.Close()
	s := testServer()
	s.api = &httpapi.API{Config: config.Config{AI: config.AIConfig{BaseURL: llm.URL, ChatModel: "m", TimeoutMS: 5000}}}
	req := httptest.NewRequest("POST", "/api/v1/kb/ask/stream", strings.NewReader(`{"question":"物料入库"}`))
	w := httptest.NewRecorder()
	if err := s.doAskStream(w, req, s.tenant, visibleToTenant(auth.Principal{TenantID: "t1"}), nil); err != nil {
		t.Fatalf("doAskStream: %v", err)
	}
	body := w.Body.String()
	for _, want := range []string{`"type":"hits"`, `"type":"delta"`, `"type":"done"`, "project:read"} {
		if !strings.Contains(body, want) {
			t.Fatalf("流式响应缺少 %q：\n%s", want, body)
		}
	}
}

// 当前账号的权限点会注入提示词，便于助手准确指出缺少的权限。
func TestAskGrantedPermissions(t *testing.T) {
	var gotPrompt string
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []chatMessage `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Messages) > 1 {
			gotPrompt, _ = req.Messages[len(req.Messages)-1].Content.(string)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "缺少 cutting:write [1]"}}},
		})
	}))
	defer llm.Close()
	s := testServer()
	s.api = &httpapi.API{Config: config.Config{AI: config.AIConfig{BaseURL: llm.URL, ChatModel: "m", TimeoutMS: 5000}}}
	req := httptest.NewRequest("POST", "/api/v1/kb/ask", strings.NewReader(`{"question":"物料入库没有权限"}`))
	w := httptest.NewRecorder()
	p := auth.Principal{TenantID: "t1", Permissions: map[string]bool{"cutting:read": true}}
	if err := s.doAsk(w, req, s.tenant, visibleToTenant(p), grantedPermissions(p.Permissions)); err != nil {
		t.Fatalf("doAsk: %v", err)
	}
	if !strings.Contains(gotPrompt, "cutting:read") {
		t.Fatalf("提示词未包含当前权限：%s", gotPrompt)
	}
	if strings.Contains(gotPrompt, "cutting:write") {
		t.Fatalf("提示词不应包含未授予的权限：%s", gotPrompt)
	}
}

func TestGrantedPermissions(t *testing.T) {
	got := grantedPermissions(map[string]bool{"b:read": true, "a:write": true, "c:read": false})
	if strings.Join(got, ",") != "a:write,b:read" {
		t.Fatalf("got %v", got)
	}
}

// 页面上下文会注入提示词，帮助模型聚焦当前模块。
func TestAskPageContext(t *testing.T) {
	var gotPrompt string
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []chatMessage `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Messages) > 1 {
			gotPrompt, _ = req.Messages[len(req.Messages)-1].Content.(string)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "ok"}}},
		})
	}))
	defer llm.Close()
	s := testServer()
	s.api = &httpapi.API{Config: config.Config{AI: config.AIConfig{BaseURL: llm.URL, ChatModel: "m", TimeoutMS: 5000}}}
	req := httptest.NewRequest("POST", "/api/v1/kb/ask", strings.NewReader(`{"question":"物料入库没有权限","page":"产品订单管理（/orders/C03）"}`))
	w := httptest.NewRecorder()
	if err := s.doAsk(w, req, s.tenant, visibleToTenant(auth.Principal{TenantID: "t1"}), nil); err != nil {
		t.Fatalf("doAsk: %v", err)
	}
	if !strings.Contains(gotPrompt, "用户当前所在页面：产品订单管理（/orders/C03）") {
		t.Fatalf("提示词未包含页面上下文：%s", gotPrompt)
	}
}

// 图片以多模态内容注入请求；非 data URL 被拒绝。
func TestAskWithImages(t *testing.T) {
	var rawBody string
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		rawBody = string(b)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "看到了 [1]"}}},
		})
	}))
	defer llm.Close()
	s := testServer()
	s.api = &httpapi.API{Config: config.Config{AI: config.AIConfig{BaseURL: llm.URL, ChatModel: "m", TimeoutMS: 5000}}}
	img := "data:image/png;base64," + strings.Repeat("A", 64)
	body := `{"question":"物料入库没有权限","images":["` + img + `"]}`
	req := httptest.NewRequest("POST", "/api/v1/kb/ask", strings.NewReader(body))
	w := httptest.NewRecorder()
	if err := s.doAsk(w, req, s.tenant, visibleToTenant(auth.Principal{TenantID: "t1"}), nil); err != nil {
		t.Fatalf("doAsk: %v", err)
	}
	if !strings.Contains(rawBody, `"type":"image_url"`) || !strings.Contains(rawBody, "data:image/png;base64,") {
		t.Fatalf("请求未包含图片内容：%.300s", rawBody)
	}

	// 非 data URL 的图片被拒绝
	req = httptest.NewRequest("POST", "/api/v1/kb/ask", strings.NewReader(`{"question":"x","images":["http://example.com/a.png"]}`))
	if err := s.doAsk(w, req, s.tenant, visibleToTenant(auth.Principal{TenantID: "t1"}), nil); err == nil {
		t.Fatal("非法图片应被拒绝")
	}
}

// 页面类问题优先返回操作手册条目。
func TestRetrievePrefersManual(t *testing.T) {
	s := testServer()
	store := s.store
	store.Chunks = append(store.Chunks,
		kbsearch.Chunk{ID: "kb/generated/page-manual.md#000", DocID: "kb/generated/page-manual.md", Kind: "manual", Audience: "tenant", Heading: "平台操作手册（按页面，自动生成） > 产品订单管理（/orders/C03）", Content: "产品订单管理页面：GET /api/v1/work-orders（work_order:read）。"},
		kbsearch.Chunk{ID: "doc/a.md#002", DocID: "doc/a.md", Kind: "design", Audience: "internal", Heading: "产品订单管理", Content: "产品订单管理模块的总体设计说明。"},
	)
	se := kbsearch.NewSearcher(store)
	hits := retrieve("产品订单管理有什么功能", "", se, func(kbsearch.Chunk) bool { return true })
	if len(hits) == 0 || hits[0].Kind != "manual" {
		t.Fatalf("首条应为手册条目：%+v", hits)
	}
}

// 当前页面提问：通用问题也应优先命中当前页面的操作手册条目（按路径精确匹配）。
func TestRetrieveCurrentPageManual(t *testing.T) {
	s := testServer()
	s.store.Chunks = append(s.store.Chunks,
		kbsearch.Chunk{ID: "manual/attendance", DocID: "kb/generated/page-manual.md", Kind: "manual", Audience: "tenant", Heading: "制衣厂操作手册（按页面，自动生成） > 简单考勤（/attendance/records）", Content: "简单考勤页面，记录员工出勤。"},
		kbsearch.Chunk{ID: "manual/backups", DocID: "kb/generated/page-manual.md", Kind: "manual", Audience: "tenant", Heading: "制衣厂操作手册（按页面，自动生成） > 数据库备份与恢复（/tenant/backups）", Content: "数据库备份页面，备份与恢复数据。"},
		kbsearch.Chunk{ID: "manual/d01", DocID: "kb/generated/page-manual.md", Kind: "manual", Audience: "tenant", Heading: "制衣厂操作手册（按页面，自动生成） > 生产工单管理（/tasks/D01）", Content: "- 简介：列出全部生产工单；按订单安排车间/生产线并分配裁床单。\n- 页面构成：列表字段含「工单编号」「订单号」；可执行操作有「+新建生产工单」「下发」。"},
		kbsearch.Chunk{ID: "permission/x", DocID: "kb/generated/permission-catalog.md", Kind: "permission", Audience: "tenant", Heading: "权限点", Content: "task:read 对应 任务与派工 页面。"},
	)
	se := kbsearch.NewSearcher(s.store)
	q := "当前页面是什么，简单介绍该页面的功能"
	if got := extractPagePath("生产工单管理（/tasks/D01）"); got != "/tasks/D01" {
		t.Fatalf("extractPagePath = %q", got)
	}
	hits := retrieve(q, "生产工单管理（/tasks/D01）", se, func(kbsearch.Chunk) bool { return true })
	if len(hits) == 0 || hits[0].ID != "manual/d01" {
		t.Fatalf("应优先命中当前页面手册条目：%+v", hits)
	}
	if !strings.Contains(hits[0].Content, "工单编号") {
		t.Fatalf("手册内容不完整：%q", hits[0].Content)
	}
}

// 指定模型时只使用该模型；未知模型返回 400。
func TestAskModelSelection(t *testing.T) {
	var gotModels []string
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotModels = append(gotModels, req.Model)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "ok [1]"}}},
		})
	}))
	defer llm.Close()
	s := testServer()
	t.Setenv("TEST_K1", "k1")
	t.Setenv("TEST_K2", "k2")
	s.api = &httpapi.API{Config: config.Config{AI: config.AIConfig{Providers: []config.AIProviderConfig{
		{Name: "openrouter", BaseURL: llm.URL, APIKeyEnv: "TEST_K1", Models: []string{"model-a:free"}},
		{Name: "volc", BaseURL: llm.URL, APIKeyEnv: "TEST_K2", Models: []string{"model-b"}},
	}}}}
	req := httptest.NewRequest("POST", "/api/v1/kb/ask", strings.NewReader(`{"question":"物料入库没有权限","model":"model-b"}`))
	w := httptest.NewRecorder()
	if err := s.doAsk(w, req, s.tenant, visibleToTenant(auth.Principal{TenantID: "t1"}), nil); err != nil {
		t.Fatalf("doAsk: %v", err)
	}
	if len(gotModels) != 1 || gotModels[0] != "model-b" {
		t.Fatalf("指定模型时应只调用该模型：%v", gotModels)
	}

	// 未知模型 → 400
	req = httptest.NewRequest("POST", "/api/v1/kb/ask", strings.NewReader(`{"question":"物料入库没有权限","model":"nope"}`))
	if err := s.doAsk(w, req, s.tenant, visibleToTenant(auth.Principal{TenantID: "t1"}), nil); err == nil {
		t.Fatal("未知模型应返回错误")
	}
}

// specsForModel：auto/空 = 完整链；指定模型 = 仅该模型；未知 = ok=false。
func TestSpecsForModel(t *testing.T) {
	all := []aiclient.ModelSpec{{Model: "a"}, {Model: "b"}, {Model: "a"}}
	if got, ok := specsForModel(all, "auto"); !ok || len(got) != 3 {
		t.Fatalf("auto: %v %v", got, ok)
	}
	if got, ok := specsForModel(all, ""); !ok || len(got) != 3 {
		t.Fatalf("empty: %v %v", got, ok)
	}
	if got, ok := specsForModel(all, "a"); !ok || len(got) != 2 {
		t.Fatalf("a: %v %v", got, ok)
	}
	if _, ok := specsForModel(all, "zzz"); ok {
		t.Fatal("未知模型应返回 ok=false")
	}
}

// 多轮对话：历史按 user/assistant 角色注入，当前问题（含资料）在最后。
func TestAskHistory(t *testing.T) {
	var gotMessages []chatMessage
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []chatMessage `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotMessages = req.Messages
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "好的 [1]"}}},
		})
	}))
	defer llm.Close()
	s := testServer()
	s.api = &httpapi.API{Config: config.Config{AI: config.AIConfig{BaseURL: llm.URL, ChatModel: "m", TimeoutMS: 5000}}}
	body := `{"question":"那物料入库呢","history":[{"role":"user","text":"物料入库没权限"},{"role":"bot","text":"检查 project:read"}]}`
	req := httptest.NewRequest("POST", "/api/v1/kb/ask", strings.NewReader(body))
	w := httptest.NewRecorder()
	if err := s.doAsk(w, req, s.tenant, visibleToTenant(auth.Principal{TenantID: "t1"}), nil); err != nil {
		t.Fatalf("doAsk: %v", err)
	}
	if len(gotMessages) != 4 {
		t.Fatalf("messages = %+v", gotMessages)
	}
	if gotMessages[1].Role != "user" || gotMessages[2].Role != "assistant" {
		t.Fatalf("历史角色应映射为 user/assistant：%+v", gotMessages)
	}
	if prompt, _ := gotMessages[3].Content.(string); !strings.HasPrefix(prompt, "问题：那物料入库呢") {
		t.Fatalf("最后一条应为当前问题：%q", gotMessages[3].Content)
	}
}

// 聊天记录保存：只保留最后 100 条；非数组/非对象项报 400；空 messages 存为 []。
func TestDecodeHistory(t *testing.T) {
	items := make([]string, 0, 105)
	for i := 0; i < 105; i++ {
		items = append(items, fmt.Sprintf(`{"id":%d,"role":"user","text":"q%d"}`, i, i))
	}
	body := `{"messages":[` + strings.Join(items, ",") + `]}`
	w := httptest.NewRecorder()
	req := httptest.NewRequest("PUT", "/api/v1/kb/history", strings.NewReader(body))
	got, err := decodeHistory(w, req)
	if err != nil {
		t.Fatalf("decodeHistory: %v", err)
	}
	var list []map[string]any
	if err := json.Unmarshal([]byte(got), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != maxHistoryMessages {
		t.Fatalf("应只保留 %d 条，实际 %d", maxHistoryMessages, len(list))
	}
	if list[0]["text"] != "q5" || list[len(list)-1]["text"] != "q104" {
		t.Fatalf("应保留最后 100 条：%v ... %v", list[0]["text"], list[len(list)-1]["text"])
	}

	empty, err := decodeHistory(httptest.NewRecorder(), httptest.NewRequest("PUT", "/api/v1/kb/history", strings.NewReader(`{}`)))
	if err != nil || empty != "[]" {
		t.Fatalf("空 messages 应为 []：%q %v", empty, err)
	}

	for _, bad := range []string{`{"messages":"x"}`, `{"messages":[1]}`, `not-json`} {
		if _, err := decodeHistory(httptest.NewRecorder(), httptest.NewRequest("PUT", "/api/v1/kb/history", strings.NewReader(bad))); err == nil {
			t.Fatalf("非法请求体应报错：%s", bad)
		}
	}
}
