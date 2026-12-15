package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"clothp/internal/kbsearch"
)

// testStore 构造一个不依赖磁盘索引的小型知识库。
func testStore() *kbsearch.Store {
	return &kbsearch.Store{
		Version: kbsearch.IndexVersion,
		Docs: map[string]*kbsearch.DocState{
			"doc/a.md":  {Path: "doc/a.md", Kind: "design", SHA256: "x", Chunks: 2},
			"help/b.ts": {Path: "help/b.ts", Kind: "help", SHA256: "y", Chunks: 1},
		},
		Chunks: []kbsearch.Chunk{
			{ID: "doc/a.md#000", DocID: "doc/a.md", Kind: "design", Audience: "internal", Heading: "架构 > 权限", Ord: 0, Content: "物料入库接口需要 project:read 权限。"},
			{ID: "doc/a.md#001", DocID: "doc/a.md", Kind: "design", Audience: "internal", Heading: "工资", Ord: 1, Content: "工资单按月生成。"},
			{ID: "help/b.ts#000", DocID: "help/b.ts", Kind: "help", Audience: "tenant", Heading: "帮助", Ord: 0, Content: "物料入库没有权限时，请检查项目权限。"},
		},
	}
}

func TestTokenize(t *testing.T) {
	got := kbsearch.Tokenize("物料入库 API")
	want := []string{"物料", "料入", "入库", "api"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("tokenize = %v, want %v", got, want)
	}
}

func TestSplitMarkdown(t *testing.T) {
	chunks := splitMarkdown("# 一\n内容A\n## 二\n内容B\n")
	if len(chunks) != 2 {
		t.Fatalf("期望 2 块，实际 %d: %+v", len(chunks), chunks)
	}
	if chunks[1].Heading != "一 > 二" {
		t.Fatalf("标题路径 = %q", chunks[1].Heading)
	}
	if !strings.Contains(chunks[1].Content, "内容B") {
		t.Fatalf("块内容 = %q", chunks[1].Content)
	}
}

func TestKBServeSearch(t *testing.T) {
	h := newKBHandler(testStore())
	req := httptest.NewRequest("GET", "/api/v1/kb/search?q="+url.QueryEscape("物料入库 权限"), nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	var resp struct {
		Count int          `json:"count"`
		Hits  []hitPayload `json:"hits"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Count == 0 {
		t.Fatal("期望有命中")
	}
	ids := make(map[string]bool)
	for _, h := range resp.Hits {
		ids[h.ID] = true
	}
	if !ids["doc/a.md#000"] || !ids["help/b.ts#000"] {
		t.Fatalf("期望同时命中文档与帮助块，实际 %v", ids)
	}
}

func TestKBServeSearchKindFilter(t *testing.T) {
	h := newKBHandler(testStore())
	req := httptest.NewRequest("GET", "/api/v1/kb/search?q="+url.QueryEscape("权限")+"&kind=help", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var resp struct {
		Hits []hitPayload `json:"hits"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	for _, hit := range resp.Hits {
		if hit.Kind != "help" {
			t.Fatalf("kind 过滤失效：%s", hit.Kind)
		}
	}
}

func TestKBServeSearchMissingQuery(t *testing.T) {
	h := newKBHandler(testStore())
	req := httptest.NewRequest("GET", "/api/v1/kb/search", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestKBServeDoc(t *testing.T) {
	h := newKBHandler(testStore())
	req := httptest.NewRequest("GET", "/api/v1/kb/doc/doc/a.md", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "工资单按月生成") || !strings.Contains(body, "## 架构 > 权限") {
		t.Fatalf("文档内容不完整：%s", body)
	}

	req = httptest.NewRequest("GET", "/api/v1/kb/doc/not-exist.md", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("不存在文档 status = %d, want 404", w.Code)
	}
}

func TestKBServeStats(t *testing.T) {
	h := newKBHandler(testStore())
	req := httptest.NewRequest("GET", "/api/v1/kb/stats", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	body := w.Body.String()
	if !strings.Contains(body, `"design"`) || !strings.Contains(body, `"help"`) {
		t.Fatalf("统计缺少类型：%s", body)
	}
}

func TestMCPTools(t *testing.T) {
	store := testStore()
	se := kbsearch.NewSearcher(store)

	res, err := callMCPTool(se, store, "kb_search", json.RawMessage(`{"query":"物料入库","limit":2}`))
	if err != nil {
		t.Fatal(err)
	}
	text := mcpText(t, res)
	if !strings.Contains(text, "chunk:") {
		t.Fatalf("检索结果缺少块ID：%s", text)
	}

	res, err = callMCPTool(se, store, "kb_get", json.RawMessage(`{"id":"doc/a.md#001"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(mcpText(t, res), "工资单按月生成") {
		t.Fatalf("kb_get 内容错误：%s", mcpText(t, res))
	}

	res, err = callMCPTool(se, store, "kb_stats", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(mcpText(t, res), "合计") {
		t.Fatalf("kb_stats 输出错误：%s", mcpText(t, res))
	}

	if _, err := callMCPTool(se, store, "kb_nope", json.RawMessage(`{}`)); err == nil {
		t.Fatal("未知工具应返回错误")
	}
}

func mcpText(t *testing.T, res map[string]any) string {
	t.Helper()
	content, ok := res["content"].([]map[string]any)
	if !ok || len(content) == 0 {
		t.Fatalf("MCP 结果格式错误：%+v", res)
	}
	text, _ := content[0]["text"].(string)
	return text
}
