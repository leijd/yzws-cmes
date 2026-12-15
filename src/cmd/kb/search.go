package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"strings"

	"clothp/internal/kbsearch"
)

// openIndex 按清单定位并加载索引。
func openIndex(manifestPath, root string) (*kbsearch.Store, error) {
	m, err := loadManifest(manifestPath)
	if err != nil {
		return nil, err
	}
	return kbsearch.LoadStore(filepath.Join(root, filepath.FromSlash(m.Index)))
}

func cmdSearch(args []string) error {
	fs := flag.NewFlagSet("search", flag.ExitOnError)
	manifestPath := fs.String("manifest", "kb/manifest.yaml", "语料清单路径")
	root := fs.String("root", ".", "仓库根目录")
	kind := fs.String("kind", "", "仅检索指定类型：design/requirement/testcase/help/guide/code/schema/doc")
	limit := fs.Int("limit", 5, "返回条数")
	asJSON := fs.Bool("json", false, "以 JSON 输出")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	q := strings.Join(fs.Args(), " ")
	if strings.TrimSpace(q) == "" {
		return errors.New("用法: kb search <关键词...>")
	}
	store, err := openIndex(*manifestPath, *root)
	if err != nil {
		return err
	}
	if len(store.Chunks) == 0 {
		return errors.New("索引为空，请先执行 kb sync")
	}
	hits := kbsearch.NewSearcher(store).Search(q, *kind, *limit)

	if *asJSON {
		b, err := json.MarshalIndent(hitsPayload(hits, q), "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	}

	if len(hits) == 0 {
		fmt.Println("没有命中。换个关键词，或先执行 kb sync 更新索引。")
		return nil
	}
	for i, h := range hits {
		heading := h.Chunk.Heading
		if heading == "" {
			heading = "（无标题）"
		}
		fmt.Printf("%d) [%s] %s  › %s  score=%.2f\n", i+1, h.Chunk.Kind, h.Chunk.DocID, heading, h.Score)
		fmt.Printf("   %s\n", kbsearch.Snippet(h.Chunk.Content, q, 160))
		fmt.Printf("   chunk: %s\n\n", h.Chunk.ID)
	}
	return nil
}

func cmdGet(args []string) error {
	fs := flag.NewFlagSet("get", flag.ExitOnError)
	manifestPath := fs.String("manifest", "kb/manifest.yaml", "语料清单路径")
	root := fs.String("root", ".", "仓库根目录")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("用法: kb get <块ID|文档路径>")
	}
	id := fs.Arg(0)
	store, err := openIndex(*manifestPath, *root)
	if err != nil {
		return err
	}
	if strings.Contains(id, "#") {
		for _, c := range store.Chunks {
			if c.ID == id {
				fmt.Println(c.Content)
				return nil
			}
		}
		return fmt.Errorf("未找到块 %s", id)
	}
	found := false
	for _, c := range store.Chunks {
		if c.DocID == id {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("未找到文档 %s", id)
	}
	text, _ := kbsearch.DocumentText(store, id)
	fmt.Print(text)
	return nil
}

func cmdStats(args []string) error {
	fs := flag.NewFlagSet("stats", flag.ExitOnError)
	manifestPath := fs.String("manifest", "kb/manifest.yaml", "语料清单路径")
	root := fs.String("root", ".", "仓库根目录")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	store, err := openIndex(*manifestPath, *root)
	if err != nil {
		return err
	}
	fmt.Print(store.FormatStats())
	return nil
}

// hitPayload 检索结果的 JSON 形态（CLI --json 与 HTTP 接口共用）。
type hitPayload struct {
	ID       string  `json:"id"`
	DocID    string  `json:"doc_id"`
	Kind     string  `json:"kind"`
	Audience string  `json:"audience"`
	Heading  string  `json:"heading"`
	Score    float64 `json:"score"`
	Snippet  string  `json:"snippet"`
}

func hitsPayload(hits []kbsearch.Hit, q string) []hitPayload {
	out := make([]hitPayload, 0, len(hits))
	for _, h := range hits {
		out = append(out, hitPayload{
			ID: h.Chunk.ID, DocID: h.Chunk.DocID, Kind: h.Chunk.Kind, Audience: h.Chunk.Audience,
			Heading: h.Chunk.Heading, Score: h.Score, Snippet: kbsearch.Snippet(h.Chunk.Content, q, 160),
		})
	}
	return out
}
