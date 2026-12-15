package main

import (
	"testing"

	"clothp/internal/kbsearch"
)

func TestRunEvalAndSummarize(t *testing.T) {
	store := &kbsearch.Store{
		Version: kbsearch.IndexVersion,
		Docs: map[string]*kbsearch.DocState{
			"doc/a.md": {Path: "doc/a.md", Kind: "design"},
			"doc/b.md": {Path: "doc/b.md", Kind: "design"},
		},
		Chunks: []kbsearch.Chunk{
			{ID: "doc/a.md#000", DocID: "doc/a.md", Kind: "design", Content: "物料入库需要 project:read 权限。"},
			{ID: "doc/b.md#000", DocID: "doc/b.md", Kind: "design", Content: "工资单按月生成。"},
		},
	}
	searcher := kbsearch.NewSearcher(store)
	entries := []EvalEntry{
		{Question: "物料入库权限", Expect: []string{"doc/a.md"}},  // rank 1
		{Question: "工资单", Expect: []string{"doc/b.md"}},        // rank 1
		{Question: "工资单", Expect: []string{"doc/a.md"}},        // 未命中
	}
	results := runEval(searcher, entries, 5)
	if results[0].Rank != 1 || results[1].Rank != 1 {
		t.Fatalf("期望前两条 rank 1：%+v", results)
	}
	if results[2].Rank != 0 {
		t.Fatalf("第三条应未命中：%+v", results[2])
	}
	hit1, hitK, mrr := summarize(results)
	if hit1 != 2 || hitK != 2 {
		t.Fatalf("hit1=%d hitK=%d", hit1, hitK)
	}
	if mrr < 0.66 || mrr > 0.67 {
		t.Fatalf("mrr=%v，期望 2/3", mrr)
	}
}

func TestMatchesExpect(t *testing.T) {
	if !matchesExpect("doc/a.md", []string{"doc/a.md", "doc/b.md"}) {
		t.Fatal("应匹配列表中的任一路径")
	}
	if matchesExpect("doc/c.md", []string{"doc/a.md"}) {
		t.Fatal("不在列表中的路径不应匹配")
	}
}
