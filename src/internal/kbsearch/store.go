// Package kbsearch 知识库检索内核：索引结构、中文分词与 BM25 检索。
// CLI（cmd/kb）与后端服务（internal/kb）共用，保证两端检索口径一致。
package kbsearch

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

// IndexVersion 索引文件版本号，结构不兼容时递增。
const IndexVersion = 1

// Chunk 一个可检索的知识块。
type Chunk struct {
	ID         string `json:"id"`       // 文档路径#序号
	DocID      string `json:"doc_id"`   // 源文件相对路径
	Kind       string `json:"kind"`     // design/requirement/testcase/help/guide/code/schema/doc
	Audience   string `json:"audience"` // internal/tenant/public
	TenantID   string `json:"tenant_id,omitempty"`
	Permission string `json:"permission,omitempty"`
	Heading    string `json:"heading"` // 标题路径
	Ord        int    `json:"ord"`
	Content    string `json:"content"`
}

// DocState 一个源文件的索引状态（用于增量同步）。
type DocState struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	SHA256 string `json:"sha256"`
	Chunks int    `json:"chunks"`
	Bytes  int    `json:"bytes"`
}

// Store 索引文件内容：文档状态 + 全部知识块。
type Store struct {
	Version int                  `json:"version"`
	Docs    map[string]*DocState `json:"docs"`
	Chunks  []Chunk              `json:"chunks"`
}

// LoadStore 读取索引文件；文件不存在时返回空索引。
func LoadStore(p string) (*Store, error) {
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return &Store{Version: IndexVersion, Docs: map[string]*DocState{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var s Store
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	if s.Docs == nil {
		s.Docs = map[string]*DocState{}
	}
	return &s, nil
}

// Save 写入索引文件（自动创建目录）。
func (s *Store) Save(p string) error {
	if err := os.MkdirAll(dirOf(p), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o644)
}

func dirOf(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[:i]
	}
	return "."
}

// KindStat 一个类型的规模统计。
type KindStat struct {
	Kind   string `json:"kind"`
	Docs   int    `json:"docs"`
	Chunks int    `json:"chunks"`
}

// Stats 汇总各类型的文档数与块数（按类型名排序）。
func (s *Store) Stats() []KindStat {
	docs := make(map[string]int)
	chunks := make(map[string]int)
	for _, d := range s.Docs {
		docs[d.Kind]++
	}
	for _, c := range s.Chunks {
		chunks[c.Kind]++
	}
	seen := make(map[string]bool)
	for k := range docs {
		seen[k] = true
	}
	for k := range chunks {
		seen[k] = true
	}
	kinds := make([]string, 0, len(seen))
	for k := range seen {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	out := make([]KindStat, 0, len(kinds))
	for _, k := range kinds {
		out = append(out, KindStat{Kind: k, Docs: docs[k], Chunks: chunks[k]})
	}
	return out
}

// FormatStats 以文本表格输出统计，供 CLI 与 MCP 共用。
func (s *Store) FormatStats() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%-12s %8s %8s\n", "类型", "文档", "块")
	for _, k := range s.Stats() {
		fmt.Fprintf(&b, "%-12s %8d %8d\n", k.Kind, k.Docs, k.Chunks)
	}
	fmt.Fprintf(&b, "\n合计：%d 个文档，%d 个块\n", len(s.Docs), len(s.Chunks))
	return b.String()
}

// DocumentText 按文档路径或块ID取出 Markdown 原文（同一标题只输出一次）。
func DocumentText(store *Store, id string) (string, bool) {
	return DocumentTextFiltered(store, id, nil)
}

// DocumentTextFiltered 同 DocumentText，但只保留 keep 允许的块（keep 为 nil 时不过滤）。
func DocumentTextFiltered(store *Store, id string, keep func(Chunk) bool) (string, bool) {
	var b strings.Builder
	found := false
	lastHeading := ""
	for _, c := range store.Chunks {
		if c.ID != id && c.DocID != id {
			continue
		}
		if keep != nil && !keep(c) {
			continue
		}
		if !found {
			b.WriteString("# " + c.DocID + "\n\n")
		}
		found = true
		if c.Heading != "" && c.Heading != lastHeading {
			b.WriteString("## " + c.Heading + "\n\n")
			lastHeading = c.Heading
		}
		b.WriteString(c.Content + "\n\n")
	}
	if !found {
		return "", false
	}
	return b.String(), true
}
