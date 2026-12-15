package main

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// convertFile 把语料文件转成纯文本（docx/xlsx 转 Markdown 风格）。
func convertFile(root, rel string) (string, error) {
	p := filepath.Join(root, filepath.FromSlash(rel))
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".docx":
		return docxText(p)
	case ".xlsx":
		return xlsxText(p)
	case ".md", ".txt", ".go", ".sql", ".ts", ".vue", ".yaml", ".yml", ".json", ".ps1", ".html", ".csv":
		return readTextFile(p)
	case ".doc", ".xls":
		return "", fmt.Errorf("旧版 Office 格式暂不支持，请另存为 %sx 后重试", strings.TrimPrefix(strings.ToLower(filepath.Ext(rel)), "."))
	default:
		return "", fmt.Errorf("不支持的格式 %s", filepath.Ext(rel))
	}
}

// readTextFile 读取文本；非 UTF-8（老需求文档常见 GBK）按 GB18030 解码。
func readTextFile(p string) (string, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	if utf8.Valid(b) {
		return string(b), nil
	}
	out, err := simplifiedchinese.GB18030.NewDecoder().Bytes(b)
	if err != nil {
		return string(b), nil
	}
	return string(out), nil
}

// docxText 提取 docx 正文为 Markdown：Heading 样式段落转 # 标题，表格转 Markdown 表格。
// docx 本质是 zip + word/document.xml，因此只依赖标准库。
func docxText(p string) (string, error) {
	zr, err := zip.OpenReader(p)
	if err != nil {
		return "", err
	}
	defer zr.Close()
	var body io.ReadCloser
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			if body, err = f.Open(); err != nil {
				return "", err
			}
			break
		}
	}
	if body == nil {
		return "", fmt.Errorf("%s: 不是有效的 docx（缺少 word/document.xml）", p)
	}
	defer body.Close()

	var out strings.Builder
	dec := xml.NewDecoder(body)
	var para strings.Builder
	style := ""
	inPara := false
	var rows [][]string
	var row []string
	var cell strings.Builder
	inCell := false
	tblDepth := 0

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("%s: 解析 docx 失败: %w", p, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "p":
				inPara, style = true, ""
				para.Reset()
			case "pStyle":
				style = attrVal(t, "val")
			case "tab":
				if inPara {
					para.WriteString(" ")
				}
			case "br":
				if inPara {
					para.WriteString("\n")
				}
			case "tbl":
				tblDepth++
			case "tr":
				if tblDepth == 1 {
					row = nil
				}
			case "tc":
				if tblDepth == 1 {
					inCell = true
					cell.Reset()
				}
			}
		case xml.CharData:
			if inPara {
				para.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "p":
				text := strings.TrimSpace(para.String())
				inPara = false
				if text == "" {
					break
				}
				if inCell {
					if cell.Len() > 0 {
						cell.WriteString("<br>")
					}
					cell.WriteString(text)
					break
				}
				if lv := headingLevel(style); lv > 0 {
					out.WriteString(strings.Repeat("#", lv) + " " + text + "\n\n")
				} else {
					out.WriteString(text + "\n\n")
				}
			case "tc":
				if tblDepth == 1 {
					row = append(row, strings.TrimSpace(cell.String()))
					inCell = false
				}
			case "tr":
				if tblDepth == 1 {
					rows = append(rows, row)
				}
			case "tbl":
				if tblDepth == 1 {
					out.WriteString(renderTable(rows))
					out.WriteString("\n")
					rows = nil
				}
				tblDepth--
			}
		}
	}
	return out.String(), nil
}

func attrVal(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// headingLevel 从段落样式推断标题级别：Heading1 / 标题 1 / "1" 等。
func headingLevel(style string) int {
	s := strings.ToLower(strings.TrimSpace(style))
	s = strings.TrimPrefix(s, "heading")
	s = strings.TrimPrefix(s, "标题")
	s = strings.TrimSpace(s)
	if len(s) >= 1 && s[0] >= '1' && s[0] <= '6' {
		return int(s[0] - '0')
	}
	return 0
}

// maxTableRows 单个表格最多保留的行数，防止超大表格撑爆索引。
const maxTableRows = 2000

// renderTable 把二维单元格渲染为 Markdown 表格（首行为表头）。
func renderTable(rows [][]string) string {
	for len(rows) > 0 && isEmptyRow(rows[len(rows)-1]) {
		rows = rows[:len(rows)-1]
	}
	if len(rows) == 0 {
		return ""
	}
	truncated := false
	if len(rows) > maxTableRows {
		rows = rows[:maxTableRows]
		truncated = true
	}
	maxCols := 0
	for _, r := range rows {
		if len(r) > maxCols {
			maxCols = len(r)
		}
	}
	var b strings.Builder
	for i, r := range rows {
		cells := make([]string, maxCols)
		for j := 0; j < maxCols; j++ {
			if j < len(r) {
				cells[j] = escapeCell(r[j])
			}
		}
		b.WriteString("| " + strings.Join(cells, " | ") + " |\n")
		if i == 0 {
			sep := make([]string, maxCols)
			for j := range sep {
				sep[j] = "---"
			}
			b.WriteString("| " + strings.Join(sep, " | ") + " |\n")
		}
	}
	if truncated {
		b.WriteString("\n（表格超过 " + fmt.Sprint(maxTableRows) + " 行，已截断）\n")
	}
	return b.String()
}

func isEmptyRow(r []string) bool {
	for _, c := range r {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

func escapeCell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "<br>")
	return strings.TrimSpace(s)
}

// xlsxText 读取 Excel 全部工作表并渲染为 Markdown 表格。
func xlsxText(p string) (string, error) {
	f, err := excelize.OpenFile(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var b strings.Builder
	for _, sheet := range f.GetSheetList() {
		rows, err := f.GetRows(sheet)
		if err != nil {
			return "", err
		}
		if len(rows) == 0 {
			continue
		}
		b.WriteString("## " + sheet + "\n\n")
		b.WriteString(renderTable(rows))
		b.WriteString("\n")
	}
	return b.String(), nil
}
