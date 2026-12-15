package kbsearch

import (
	"math"
	"sort"
	"strings"
)

// Hit 一条检索结果。
type Hit struct {
	Chunk Chunk
	Score float64
}

// Searcher 内存倒排索引 + BM25。
type Searcher struct {
	store    *Store
	postings map[string][]int // token → 块号（按块号升序，重复次数即 tf）
	df       map[string]int
	lengths  []int
	avgLen   float64
}

// headingBoost 标题词重复计入的次数：标题（章节路径/函数名）通常比正文更能代表主题。
const headingBoost = 3

// chunkTokens 块的分词：正文 + 加权后的标题。
func chunkTokens(c Chunk) []string {
	toks := Tokenize(c.Content)
	if c.Heading != "" {
		ht := Tokenize(c.Heading)
		for i := 0; i < headingBoost; i++ {
			toks = append(toks, ht...)
		}
	}
	return toks
}

// NewSearcher 基于知识库构建倒排索引。
func NewSearcher(st *Store) *Searcher {
	s := &Searcher{
		store:    st,
		postings: make(map[string][]int),
		df:       make(map[string]int),
		lengths:  make([]int, len(st.Chunks)),
	}
	total := 0
	for i, c := range st.Chunks {
		toks := chunkTokens(c)
		s.lengths[i] = len(toks)
		total += len(toks)
		seen := make(map[string]bool, len(toks))
		for _, t := range toks {
			s.postings[t] = append(s.postings[t], i)
			if !seen[t] {
				seen[t] = true
				s.df[t]++
			}
		}
	}
	if len(st.Chunks) > 0 {
		s.avgLen = float64(total) / float64(len(st.Chunks))
	}
	return s
}

// Search BM25 检索；kind 非空时按类型过滤；limit<=0 表示不限制。
func (s *Searcher) Search(q, kind string, limit int) []Hit {
	terms := Tokenize(q)
	if len(terms) == 0 || len(s.store.Chunks) == 0 {
		return nil
	}
	const k1, b = 1.2, 0.75
	n := float64(len(s.store.Chunks))
	scores := make(map[int]float64)
	for _, t := range terms {
		post := s.postings[t]
		if len(post) == 0 {
			continue
		}
		idf := math.Log(1 + (n-float64(s.df[t])+0.5)/(float64(s.df[t])+0.5))
		for i := 0; i < len(post); {
			j := i + 1
			for j < len(post) && post[j] == post[i] {
				j++
			}
			tf := float64(j - i)
			dl := float64(s.lengths[post[i]])
			denom := tf + k1*(1-b)
			if s.avgLen > 0 {
				denom += k1 * b * dl / s.avgLen
			}
			scores[post[i]] += idf * tf * (k1 + 1) / denom
			i = j
		}
	}
	phrase := strings.ToLower(strings.TrimSpace(q))
	hits := make([]Hit, 0, len(scores))
	for idx, sc := range scores {
		c := s.store.Chunks[idx]
		if kind != "" && c.Kind != kind {
			continue
		}
		if phrase != "" && strings.Contains(strings.ToLower(c.Content), phrase) {
			sc += 5 // 精确短语命中加权
		}
		hits = append(hits, Hit{Chunk: c, Score: sc})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Chunk.ID < hits[j].Chunk.ID
	})
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// ChunksByHeading 返回标题包含 substr 的块（可按类型过滤，保持索引原始顺序，最多 limit 条）。
// 用于按当前页面路径精确定位操作手册条目，避免通用提问被其他页面手册挤掉。
func (s *Searcher) ChunksByHeading(substr, kind string, limit int) []Hit {
	substr = strings.TrimSpace(substr)
	if substr == "" || len(s.store.Chunks) == 0 {
		return nil
	}
	var out []Hit
	for _, c := range s.store.Chunks {
		if kind != "" && c.Kind != kind {
			continue
		}
		if strings.Contains(c.Heading, substr) {
			out = append(out, Hit{Chunk: c, Score: 100})
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out
}

// Snippet 取命中词附近的摘录（按字符窗口，换行折叠为空格）。
func Snippet(content, query string, width int) string {
	lower := strings.ToLower(content)
	pos := -1
	for _, t := range Tokenize(query) {
		if p := strings.Index(lower, t); p >= 0 && (pos < 0 || p < pos) {
			pos = p
		}
	}
	rs := []rune(content)
	runePos := 0
	if pos > 0 {
		runePos = len([]rune(content[:pos]))
	}
	start := runePos - width/3
	if start < 0 {
		start = 0
	}
	end := start + width
	if end > len(rs) {
		end = len(rs)
	}
	if start >= end {
		return ""
	}
	out := strings.ReplaceAll(string(rs[start:end]), "\n", " ")
	if start > 0 {
		out = "…" + out
	}
	if end < len(rs) {
		out += "…"
	}
	return out
}
