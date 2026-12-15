package main

import (
	"flag"
	"fmt"
	"math"
	"os"

	"clothp/internal/kbsearch"
	"gopkg.in/yaml.v3"
)

// EvalEntry 一条评测用例：问题 + 期望命中的文档（命中任一即算正确）。
type EvalEntry struct {
	Question string   `yaml:"question"`
	Expect   []string `yaml:"expect"`
	Kind     string   `yaml:"kind"`
}

// EvalFile 评测集文件：entries 之外可写说明。
type EvalFile struct {
	Description string      `yaml:"description"`
	Entries     []EvalEntry `yaml:"entries"`
}

// EvalResult 一条用例的评测结果；Rank=0 表示前 limit 条内未命中。
type EvalResult struct {
	Entry EvalEntry
	Rank  int
	Top   []kbsearch.Hit
}

// runEval 逐条执行检索并记录期望文档的排名。
func runEval(searcher *kbsearch.Searcher, entries []EvalEntry, limit int) []EvalResult {
	results := make([]EvalResult, 0, len(entries))
	for _, e := range entries {
		hits := searcher.Search(e.Question, e.Kind, limit)
		rank := 0
		for i, h := range hits {
			if matchesExpect(h.Chunk.DocID, e.Expect) {
				rank = i + 1
				break
			}
		}
		results = append(results, EvalResult{Entry: e, Rank: rank, Top: hits})
	}
	return results
}

func matchesExpect(docID string, expect []string) bool {
	for _, p := range expect {
		if docID == p {
			return true
		}
	}
	return false
}

// summarize 返回 hit@1、hit@k、MRR（倒数排名均值）。
func summarize(results []EvalResult) (hit1, hitK int, mrr float64) {
	for _, r := range results {
		if r.Rank == 1 {
			hit1++
		}
		if r.Rank > 0 {
			hitK++
			mrr += 1 / float64(r.Rank)
		}
	}
	if len(results) > 0 {
		mrr /= float64(len(results))
	}
	return hit1, hitK, mrr
}

// cmdEval 运行评测集：kb eval -file kb/eval/core.yaml [-limit 5] [-min 0.8] [-v]
func cmdEval(args []string) error {
	fs := flag.NewFlagSet("eval", flag.ExitOnError)
	manifestPath := fs.String("manifest", "kb/manifest.yaml", "语料清单路径")
	root := fs.String("root", ".", "仓库根目录")
	evalPath := fs.String("file", "kb/eval/core.yaml", "评测集文件（YAML）")
	limit := fs.Int("limit", 5, "hit@k 的 k")
	minHit := fs.Float64("min", 0, "hit@k 低于该比例时以非零码退出（用于回归）")
	verbose := fs.Bool("v", false, "打印每条用例的命中情况")
	if err := parseArgs(fs, args); err != nil {
		return err
	}

	body, err := os.ReadFile(*evalPath)
	if err != nil {
		return err
	}
	var ef EvalFile
	if err := yaml.Unmarshal(body, &ef); err != nil {
		return fmt.Errorf("解析评测集 %s: %w", *evalPath, err)
	}
	if len(ef.Entries) == 0 {
		return fmt.Errorf("评测集 %s 没有 entries", *evalPath)
	}

	store, err := openIndex(*manifestPath, *root)
	if err != nil {
		return err
	}
	searcher := kbsearch.NewSearcher(store)
	results := runEval(searcher, ef.Entries, *limit)
	hit1, hitK, mrr := summarize(results)

	for _, r := range results {
		if !*verbose && r.Rank > 0 {
			continue
		}
		status := "未命中"
		if r.Rank > 0 {
			status = fmt.Sprintf("rank %d", r.Rank)
		}
		fmt.Printf("[%s] %s\n", status, r.Entry.Question)
		if r.Rank == 0 {
			for i, h := range r.Top {
				if i >= 3 {
					break
				}
				fmt.Printf("    %d) %s\n", i+1, h.Chunk.DocID)
			}
		}
	}

	n := float64(len(results))
	fmt.Printf("\n用例 %d：hit@1 %.0f%%，hit@%d %.0f%%，MRR %.2f\n",
		len(results), math.Round(float64(hit1)/n*100), *limit, math.Round(float64(hitK)/n*100), mrr)
	if *minHit > 0 && float64(hitK)/n < *minHit {
		return fmt.Errorf("hit@%d %.0f%% 低于阈值 %.0f%%", *limit, float64(hitK)/n*100, *minHit*100)
	}
	return nil
}
