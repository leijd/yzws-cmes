package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"clothp/internal/kbsearch"
)

// cmdServe 以 HTTP JSON 方式暴露知识库，便于“其他方法”（脚本、其他系统、浏览器）读取。
// 默认只监听本机，不鉴权；如需对内网开放，用 -addr 0.0.0.0:8770 并自行加访问控制。
func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	manifestPath := fs.String("manifest", "kb/manifest.yaml", "语料清单路径")
	root := fs.String("root", ".", "仓库根目录")
	addr := fs.String("addr", "127.0.0.1:8770", "监听地址（默认仅本机）")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	store, err := openIndex(*manifestPath, *root)
	if err != nil {
		return err
	}
	if len(store.Chunks) == 0 {
		return errors.New("索引为空，请先执行 kb sync")
	}

	fmt.Printf("KB 服务已启动：http://%s/api/v1/kb/search?q=关键词\n", *addr)
	return http.ListenAndServe(*addr, newKBHandler(store))
}

// newKBHandler 构建 KB 的 HTTP 路由（独立出来便于单元测试与后续嵌入后端）。
func newKBHandler(store *kbsearch.Store) http.Handler {
	searcher := kbsearch.NewSearcher(store)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/kb/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"status": "ok", "docs": len(store.Docs), "chunks": len(store.Chunks)})
	})
	mux.HandleFunc("GET /api/v1/kb/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		if strings.TrimSpace(q) == "" {
			http.Error(w, "缺少 q 参数", http.StatusBadRequest)
			return
		}
		limit := 5
		if v := r.URL.Query().Get("limit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				limit = n
			}
		}
		hits := searcher.Search(q, r.URL.Query().Get("kind"), limit)
		writeJSON(w, map[string]any{"query": q, "count": len(hits), "hits": hitsPayload(hits, q)})
	})
	mux.HandleFunc("GET /api/v1/kb/doc/{id...}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		text, ok := kbsearch.DocumentText(store, id)
		if !ok {
			http.Error(w, "未找到: "+id, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		fmt.Fprint(w, text)
	})
	mux.HandleFunc("GET /api/v1/kb/stats", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"docs": len(store.Docs), "chunks": len(store.Chunks), "kinds": store.Stats()})
	})
	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}
