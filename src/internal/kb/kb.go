// Package kb 平台知识库服务：启动时加载 kb-index.json（kb 工具生成、部署时随包上传），
// 按登录身份（租户用户 / 平台人员）做可见性过滤后提供检索与原文接口。
//
// 可见性规则（与 doc/知识库设计方案.md 第 4 节一致）：
//   - 租户用户：audience 为 public/tenant，且租户归属为空或等于本厂，并按权限点过滤；
//   - 平台人员：可见平台共享内容（tenant_id 为空），租户私有内容不经此接口暴露；
//   - 索引文件不存在时接口返回空结果，前端自动回退到本地静态知识。
package kb

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"clothp/internal/kbsearch"
)

type server struct {
	api    *httpapi.API
	mu     sync.RWMutex
	store  *kbsearch.Store
	all    *kbsearch.Searcher // 全量（平台人员）
	tenant *kbsearch.Searcher // 仅 public/tenant（租户用户）
}

var (
	activeMu sync.RWMutex
	active   *server
)

// Register 注册知识库路由（租户端与平台端各一套，共用同一索引）。
func Register(api *httpapi.API) {
	s := &server{api: api}
	_ = s.load()
	activeMu.Lock()
	active = s
	activeMu.Unlock()
	api.Handle("POST /api/v1/kb/search", "", s.searchTenant)
	api.Handle("POST /api/v1/kb/ask", "", s.askTenant)
	api.Handle("POST /api/v1/kb/ask/stream", "", s.askStreamTenant)
	api.Handle("GET /api/v1/kb/models", "", s.modelsTenant)
	api.Handle("GET /api/v1/kb/history", "", s.historyTenantGet)
	api.Handle("PUT /api/v1/kb/history", "", s.historyTenantPut)
	api.Handle("GET /api/v1/kb/doc/{id...}", "", s.docTenant)
	api.PlatformHandle("POST /api/v1/platform/kb/search", s.searchPlatform)
	api.PlatformHandle("POST /api/v1/platform/kb/ask", s.askPlatform)
	api.PlatformHandle("POST /api/v1/platform/kb/ask/stream", s.askStreamPlatform)
	api.PlatformHandle("GET /api/v1/platform/kb/models", s.modelsPlatform)
	api.PlatformHandle("GET /api/v1/platform/kb/history", s.historyPlatformGet)
	api.PlatformHandle("PUT /api/v1/platform/kb/history", s.historyPlatformPut)
	api.PlatformHandle("GET /api/v1/platform/kb/doc/{id...}", s.docPlatform)
}

// load 读取索引文件；失败时退化为空知识库，不影响服务启动。
func (s *server) load() error {
	path := s.api.Config.KBIndexFile
	store, err := kbsearch.LoadStore(path)
	if err != nil {
		log.Printf("kb: 读取索引 %s 失败: %v（知识库接口返回空结果）", path, err)
		store = &kbsearch.Store{Version: kbsearch.IndexVersion, Docs: map[string]*kbsearch.DocState{}}
	}
	if len(store.Chunks) == 0 {
		log.Printf("kb: 索引 %s 为空或不存在，知识库接口返回空结果", path)
	} else {
		log.Printf("kb: 已加载 %d 个文档 / %d 个块（%s）", len(store.Docs), len(store.Chunks), path)
	}
	ts := tenantStore(store)
	s.mu.Lock()
	s.store = store
	s.all = kbsearch.NewSearcher(store)
	s.tenant = kbsearch.NewSearcher(ts)
	s.mu.Unlock()
	log.Printf("kb: 租户可见 %d 个块（public/tenant）", len(ts.Chunks))
	return err
}

// Reload 重新加载磁盘上的知识库索引（平台恢复备份后调用），无需重启服务。
func Reload() error {
	activeMu.RLock()
	s := active
	activeMu.RUnlock()
	if s == nil {
		return nil
	}
	return s.load()
}

// tenantStore 返回租户可见的公开知识子集（public/tenant）。
// 先按受众过滤再排序：否则内部文档会占满候选，小受众的知识永远排不进来。
func tenantStore(store *kbsearch.Store) *kbsearch.Store {
	out := &kbsearch.Store{Version: store.Version, Docs: store.Docs, Chunks: make([]kbsearch.Chunk, 0, len(store.Chunks))}
	for _, c := range store.Chunks {
		if c.Audience == "public" || c.Audience == "tenant" {
			out.Chunks = append(out.Chunks, c)
		}
	}
	return out
}

func (s *server) snapshot() (*kbsearch.Store, *kbsearch.Searcher, *kbsearch.Searcher) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.store, s.all, s.tenant
}

type searchRequest struct {
	Q     string `json:"q"`
	Kind  string `json:"kind"`
	Limit int    `json:"limit"`
}

// hitView 检索结果：content 为整块原文（块本身 ≤900 字），便于前端直接展开阅读。
type hitView struct {
	ID      string  `json:"id"`
	DocID   string  `json:"doc_id"`
	Kind    string  `json:"kind"`
	Heading string  `json:"heading"`
	Score   float64 `json:"score"`
	Snippet string  `json:"snippet"`
	Content string  `json:"content"`
}

// visible 判断一个知识块对当前身份是否可见。
type visible func(kbsearch.Chunk) bool

func (s *server) doSearch(w http.ResponseWriter, r *http.Request, searcher *kbsearch.Searcher, keep visible) error {
	var in searchRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return httpapi.Error(http.StatusBadRequest, "INVALID_ARGUMENT", "请求体不是有效的 JSON")
	}
	q := strings.TrimSpace(in.Q)
	if q == "" {
		return httpapi.Error(http.StatusBadRequest, "INVALID_ARGUMENT", "q 不能为空")
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	// 受众已在 searcher 层过滤，这里再按租户归属/权限点过滤
	hits := searcher.Search(q, in.Kind, limit*3)
	out := make([]hitView, 0, limit)
	for _, h := range hits {
		if !keep(h.Chunk) {
			continue
		}
		out = append(out, viewOf(h, q))
		if len(out) >= limit {
			break
		}
	}
	return httpapi.JSON(w, http.StatusOK, map[string]any{"count": len(out), "hits": out})
}

// viewOf 把检索命中转成接口返回结构（content 为整块原文，块本身 ≤900 字）。
func viewOf(h kbsearch.Hit, q string) hitView {
	return hitView{
		ID: h.Chunk.ID, DocID: h.Chunk.DocID, Kind: h.Chunk.Kind, Heading: h.Chunk.Heading,
		Score: h.Score, Snippet: kbsearch.Snippet(h.Chunk.Content, q, 160), Content: h.Chunk.Content,
	}
}

func (s *server) doDoc(w http.ResponseWriter, r *http.Request, keep visible) error {
	store, _, _ := s.snapshot()
	text, ok := kbsearch.DocumentTextFiltered(store, r.PathValue("id"), keep)
	if !ok {
		return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "未找到知识条目")
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	_, _ = w.Write([]byte(text))
	return nil
}

// visibleToTenant：租户用户只能看 public/tenant 级别、本厂或平台共享、且具备权限点的内容。
func visibleToTenant(p auth.Principal) visible {
	return func(c kbsearch.Chunk) bool {
		if c.Audience != "public" && c.Audience != "tenant" {
			return false
		}
		if c.TenantID != "" && c.TenantID != p.TenantID {
			return false
		}
		return c.Permission == "" || p.Permissions[c.Permission]
	}
}

// visibleToPlatform：平台人员只看平台共享内容（tenant_id 为空），租户私有知识不经此接口暴露。
func visibleToPlatform(p auth.PlatformPrincipal) visible {
	return func(c kbsearch.Chunk) bool {
		if c.TenantID != "" {
			return false
		}
		if p.Role == "super" {
			return true
		}
		return c.Permission == "" || p.Permissions[c.Permission]
	}
}

func (s *server) searchTenant(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	_, _, tenant := s.snapshot()
	return s.doSearch(w, r, tenant, visibleToTenant(p))
}

func (s *server) docTenant(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	return s.doDoc(w, r, visibleToTenant(p))
}

func (s *server) searchPlatform(w http.ResponseWriter, r *http.Request, p auth.PlatformPrincipal) error {
	_, all, _ := s.snapshot()
	return s.doSearch(w, r, all, visibleToPlatform(p))
}

func (s *server) docPlatform(w http.ResponseWriter, r *http.Request, p auth.PlatformPrincipal) error {
	return s.doDoc(w, r, visibleToPlatform(p))
}
