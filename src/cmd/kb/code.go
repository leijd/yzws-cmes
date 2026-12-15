package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
)

// chunkDocument 按文件类型切块：Markdown 走标题层级；Go/SQL 按语法结构切分，
// 避免一个函数或一条迁移语句被窗口截断（评测发现窗口切块明显拉低代码检索命中率）。
func chunkDocument(rel, text string) []RawChunk {
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".go":
		if chunks := splitGo(rel, text); len(chunks) > 0 {
			return chunks
		}
	case ".sql":
		return splitSQL(rel, text)
	}
	return splitMarkdown(text)
}

// splitGo 用 go/parser 按顶层声明切块：每个函数/类型/常量组一块（含文档注释），
// 标题为「文件路径 › func 名称」。解析失败时返回 nil 由调用方回退。
func splitGo(rel, text string) []RawChunk {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, text, parser.ParseComments)
	if err != nil {
		return nil
	}
	lines := strings.Split(text, "\n")
	lineText := func(start, end int) string { // 1-based，闭区间
		if start < 1 {
			start = 1
		}
		if end > len(lines) {
			end = len(lines)
		}
		if start > end {
			return ""
		}
		return strings.Join(lines[start-1:end], "\n")
	}
	var out []RawChunk
	if len(file.Decls) > 0 {
		first := fset.Position(file.Decls[0].Pos()).Line
		if header := strings.TrimSpace(lineText(1, first-1)); header != "" {
			out = append(out, RawChunk{Heading: rel + " › 文件头", Content: header})
		}
	}
	for _, decl := range file.Decls {
		start := fset.Position(decl.Pos()).Line
		end := fset.Position(decl.End()).Line
		name := declHeading(decl)
		// 把紧邻上方的文档注释并入本块
		if doc := declDoc(decl); doc != nil {
			if ds := fset.Position(doc.Pos()).Line; ds < start {
				start = ds
			}
		}
		src := strings.TrimSpace(lineText(start, end))
		if src == "" {
			continue
		}
		for _, part := range splitLong(src, maxChunkRunes, overlapRunes) {
			out = append(out, RawChunk{Heading: rel + " › " + name, Content: part})
		}
	}
	return out
}

func declDoc(d ast.Decl) *ast.CommentGroup {
	switch t := d.(type) {
	case *ast.FuncDecl:
		return t.Doc
	case *ast.GenDecl:
		return t.Doc
	}
	return nil
}

func declHeading(d ast.Decl) string {
	switch t := d.(type) {
	case *ast.FuncDecl:
		if t.Recv != nil && len(t.Recv.List) > 0 {
			return "func (" + recvName(t.Recv.List[0].Type) + ") " + t.Name.Name
		}
		return "func " + t.Name.Name
	case *ast.GenDecl:
		kw := strings.ToLower(t.Tok.String())
		if len(t.Specs) > 0 {
			switch spec := t.Specs[0].(type) {
			case *ast.TypeSpec:
				return "type " + spec.Name.Name
			case *ast.ValueSpec:
				if len(spec.Names) > 0 {
					return kw + " " + spec.Names[0].Name
				}
			}
		}
		return kw
	}
	return "decl"
}

func recvName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return "*" + recvName(t.X)
	case *ast.Ident:
		return t.Name
	}
	return "?"
}

// splitSQL 按分号切分 SQL 语句（迁移脚本），注释归属其后的语句；
// 标题取语句前的首行注释，没有则取语句首个关键词序列。
func splitSQL(rel, text string) []RawChunk {
	var out []RawChunk
	var buf []string
	flush := func() {
		content := strings.TrimSpace(strings.Join(buf, "\n"))
		buf = buf[:0]
		if content == "" {
			return
		}
		for _, part := range splitLong(content, maxChunkRunes, overlapRunes) {
			out = append(out, RawChunk{Heading: rel + " › " + sqlHeading(content), Content: part})
		}
	}
	for _, line := range strings.Split(text, "\n") {
		buf = append(buf, line)
		if strings.HasSuffix(strings.TrimSpace(line), ";") {
			flush()
		}
	}
	flush()
	return out
}

func sqlHeading(stmt string) string {
	for _, line := range strings.Split(stmt, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "--") {
			return strings.TrimSpace(strings.TrimLeft(line, "-"))
		}
		break
	}
	fields := strings.Fields(stmt)
	if len(fields) > 6 {
		fields = fields[:6]
	}
	head := strings.Join(fields, " ")
	head = strings.TrimSuffix(head, "(")
	return head
}
