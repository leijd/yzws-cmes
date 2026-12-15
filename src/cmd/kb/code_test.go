package main

import (
	"strings"
	"testing"
)

const goSample = `package demo

import "fmt"

// Add 求和。
func Add(a, b int) int {
	return a + b
}

// Server 演示类型。
type Server struct {
	Name string
}

func (s *Server) Hello() string {
	return fmt.Sprintf("hello %s", s.Name)
}
`

// Go 文件按声明切块：函数体不被窗口截断，标题带文件路径和声明名，文档注释并入。
func TestSplitGo(t *testing.T) {
	chunks := splitGo("demo.go", goSample)
	if len(chunks) < 4 { // 文件头 + Add + Server + Hello
		t.Fatalf("期望至少 4 块，实际 %d：%+v", len(chunks), chunks)
	}
	var add *RawChunk
	for i := range chunks {
		if strings.Contains(chunks[i].Heading, "func Add") {
			add = &chunks[i]
		}
	}
	if add == nil {
		t.Fatal("未找到 Add 函数块")
	}
	if !strings.Contains(add.Content, "// Add 求和。") || !strings.Contains(add.Content, "return a + b") {
		t.Fatalf("Add 块不完整：%q", add.Content)
	}
	for _, c := range chunks {
		if !strings.HasPrefix(c.Heading, "demo.go › ") {
			t.Fatalf("标题缺少文件路径：%q", c.Heading)
		}
	}
}

// SQL 迁移按分号切分，注释归属其后的语句并作为标题。
func TestSplitSQL(t *testing.T) {
	sql := `-- 建表 A
CREATE TABLE a (id TEXT);

-- 建表 B
CREATE TABLE b (id TEXT);
`
	chunks := splitSQL("001.sql", sql)
	if len(chunks) != 2 {
		t.Fatalf("期望 2 块，实际 %d：%+v", len(chunks), chunks)
	}
	if !strings.Contains(chunks[0].Heading, "建表 A") || !strings.Contains(chunks[0].Content, "CREATE TABLE a") {
		t.Fatalf("第一块错误：%+v", chunks[0])
	}
	if !strings.Contains(chunks[1].Heading, "建表 B") || !strings.Contains(chunks[1].Content, "CREATE TABLE b") {
		t.Fatalf("第二块错误：%+v", chunks[1])
	}
}

// 非代码文件仍走 Markdown 标题切块。
func TestChunkDocumentMarkdown(t *testing.T) {
	chunks := chunkDocument("doc/a.md", "# 标题\n正文\n")
	if len(chunks) != 1 || chunks[0].Heading != "标题" {
		t.Fatalf("chunks = %+v", chunks)
	}
}
