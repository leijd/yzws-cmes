package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
)

// cmdExport 把索引导出为通用格式，供其他 AI/RAG 工具直接消费：
//   - jsonl：每行一个知识块（含 id/doc_id/kind/audience/heading/content）
//   - md：按文档合并的 Markdown 全文
func cmdExport(args []string) error {
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	manifestPath := fs.String("manifest", "kb/manifest.yaml", "语料清单路径")
	root := fs.String("root", ".", "仓库根目录")
	format := fs.String("format", "jsonl", "导出格式：jsonl|md")
	outPath := fs.String("out", "", "输出文件（默认 stdout）")
	kind := fs.String("kind", "", "仅导出指定类型")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	store, err := openIndex(*manifestPath, *root)
	if err != nil {
		return err
	}
	var out io.Writer = os.Stdout
	if *outPath != "" {
		f, err := os.Create(*outPath)
		if err != nil {
			return err
		}
		defer f.Close()
		out = f
	}
	switch *format {
	case "jsonl":
		enc := json.NewEncoder(out)
		for _, c := range store.Chunks {
			if *kind != "" && c.Kind != *kind {
				continue
			}
			if err := enc.Encode(c); err != nil {
				return err
			}
		}
	case "md":
		lastDoc, lastHeading := "", ""
		for _, c := range store.Chunks {
			if *kind != "" && c.Kind != *kind {
				continue
			}
			if c.DocID != lastDoc {
				fmt.Fprintf(out, "\n\n# %s\n", c.DocID)
				lastDoc, lastHeading = c.DocID, ""
			}
			if c.Heading != "" && c.Heading != lastHeading {
				fmt.Fprintf(out, "\n## %s\n\n", c.Heading)
				lastHeading = c.Heading
			}
			fmt.Fprintln(out, c.Content)
		}
	default:
		return fmt.Errorf("未知格式 %q（支持 jsonl|md）", *format)
	}
	if *outPath != "" {
		fmt.Printf("已导出到 %s\n", *outPath)
	}
	return nil
}
