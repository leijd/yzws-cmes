package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"clothp/internal/kbsearch"
)

// cmdSync 增量同步语料：按文件 SHA-256 判断新增/变更/移除，未变更文件复用旧块。
func cmdSync(args []string) error {
	fs := flag.NewFlagSet("sync", flag.ExitOnError)
	manifestPath := fs.String("manifest", "kb/manifest.yaml", "语料清单路径")
	root := fs.String("root", ".", "仓库根目录（清单内路径相对此目录）")
	full := fs.Bool("full", false, "全量重建（忽略变更检测）")
	dryRun := fs.Bool("dry-run", false, "只报告变更，不写索引")
	if err := parseArgs(fs, args); err != nil {
		return err
	}

	m, err := loadManifest(*manifestPath)
	if err != nil {
		return err
	}
	indexPath := filepath.Join(*root, filepath.FromSlash(m.Index))
	old, err := kbsearch.LoadStore(indexPath)
	if err != nil {
		return err
	}

	// 收集文件：按清单顺序，同一文件只归入第一条命中的规则。
	type fileMeta struct {
		rel  string
		rule SourceRule
	}
	var files []fileMeta
	seen := make(map[string]bool)
	for _, rule := range m.Sources {
		matches, err := expandGlob(*root, rule.Glob)
		if err != nil {
			return err
		}
		for _, rel := range matches {
			if seen[rel] || excluded(rel, m.Exclude) {
				continue
			}
			seen[rel] = true
			files = append(files, fileMeta{rel: rel, rule: rule})
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })

	oldByDoc := make(map[string][]kbsearch.Chunk)
	for _, c := range old.Chunks {
		oldByDoc[c.DocID] = append(oldByDoc[c.DocID], c)
	}

	next := &kbsearch.Store{Version: kbsearch.IndexVersion, Docs: make(map[string]*kbsearch.DocState)}
	var added, changed, kept, removed int
	for _, f := range files {
		abs := filepath.Join(*root, filepath.FromSlash(f.rel))
		sha, err := fileSHA256(abs)
		if err != nil {
			fmt.Fprintf(os.Stderr, "跳过 %s: %v\n", f.rel, err)
			continue
		}
		if prev, ok := old.Docs[f.rel]; ok && prev.SHA256 == sha && !*full {
			next.Docs[f.rel] = prev
			next.Chunks = append(next.Chunks, oldByDoc[f.rel]...)
			kept++
			continue
		}
		text, err := convertFile(*root, f.rel)
		if err != nil {
			fmt.Fprintf(os.Stderr, "跳过 %s: %v\n", f.rel, err)
			// 转换失败时保留旧索引，避免一次失败让内容消失
			if prev, ok := old.Docs[f.rel]; ok {
				next.Docs[f.rel] = prev
				next.Chunks = append(next.Chunks, oldByDoc[f.rel]...)
			}
			continue
		}
		var chunks []kbsearch.Chunk
		for i, rc := range chunkDocument(f.rel, text) {
			heading := rc.Heading
			if heading == "" {
				heading = f.rel // 代码等无标题文本用文件路径兜底，便于按文件名检索
			}
			chunks = append(chunks, kbsearch.Chunk{
				ID:         fmt.Sprintf("%s#%03d", f.rel, i),
				DocID:      f.rel,
				Kind:       f.rule.Kind,
				Audience:   f.rule.Audience,
				TenantID:   f.rule.TenantID,
				Permission: f.rule.Permission,
				Heading:    heading,
				Ord:        i,
				Content:    rc.Content,
			})
		}
		next.Docs[f.rel] = &kbsearch.DocState{Path: f.rel, Kind: f.rule.Kind, SHA256: sha, Chunks: len(chunks), Bytes: len(text)}
		next.Chunks = append(next.Chunks, chunks...)
		if _, ok := old.Docs[f.rel]; ok {
			changed++
		} else {
			added++
		}
	}
	// 权限目录（虚拟文档）：从代码中的接口注册自动生成「页面 ↔ 接口 ↔ 权限点」关联。
	var goFiles []string
	for _, f := range files {
		if strings.HasSuffix(f.rel, ".go") {
			goFiles = append(goFiles, f.rel)
		}
	}
	if catalog := buildPermissionCatalog(*root, goFiles); catalog != "" {
		appendGeneratedDoc(next, "kb/generated/permission-catalog.md", "permission", "tenant", catalog)
	}
	// 页面操作手册：页面 ↔ 实际接口 ↔ 权限点（以代码为准）
	appendGeneratedDoc(next, "kb/generated/page-manual.md", "manual", "tenant", buildPageManual(*root, goFiles))
	// 接口目录：接口 → 所需权限 → 使用页面（供问答取数与鉴权判断）
	appendGeneratedDoc(next, "kb/generated/api-catalog.md", "api", "tenant", buildAPICatalog(*root, goFiles))

	// 统计移除的文档（必须在虚拟文档加入之后计算）
	for p := range old.Docs {
		if _, ok := next.Docs[p]; !ok {
			removed++
		}
	}

	fmt.Printf("知识库索引：%d 个文档，%d 个块（新增 %d，变更 %d，复用 %d，移除 %d）\n",
		len(next.Docs), len(next.Chunks), added, changed, kept, removed)
	if *dryRun {
		fmt.Println("dry-run：未写入索引")
		return nil
	}
	if err := next.Save(indexPath); err != nil {
		return err
	}
	fmt.Printf("已写入 %s\n", indexPath)
	return nil
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// sha256Hex 计算字节内容的 SHA-256（虚拟文档用）。
func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// appendGeneratedDoc 把自动生成的 Markdown 作为虚拟文档写入索引（空内容跳过）。
func appendGeneratedDoc(next *kbsearch.Store, docID, kind, audience, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	var chunks []kbsearch.Chunk
	for i, rc := range splitMarkdown(text) {
		chunks = append(chunks, kbsearch.Chunk{
			ID:       fmt.Sprintf("%s#%03d", docID, i),
			DocID:    docID,
			Kind:     kind,
			Audience: audience,
			Heading:  rc.Heading,
			Ord:      i,
			Content:  rc.Content,
		})
	}
	next.Docs[docID] = &kbsearch.DocState{Path: docID, Kind: kind, SHA256: sha256Hex([]byte(text)), Chunks: len(chunks), Bytes: len(text)}
	next.Chunks = append(next.Chunks, chunks...)
}
