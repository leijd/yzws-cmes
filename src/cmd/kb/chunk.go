package main

import "strings"

const (
	// maxChunkRunes 单块最大字符数（中文约等于 900 token 的量级）。
	maxChunkRunes = 900
	// overlapRunes 超长段落切分时相邻块的重叠字符数，避免答案被切断。
	overlapRunes = 120
)

// RawChunk 切块结果：heading 为标题路径（如「2 数据库设计 > 2.3 平台运营表」）。
type RawChunk struct {
	Heading string
	Content string
}

// splitMarkdown 按 Markdown 标题层级切块；超长段落再按字符窗口切分并重叠。
// 对代码等无标题文本，整篇作为一个标题为空的小节处理。
func splitMarkdown(text string) []RawChunk {
	lines := strings.Split(text, "\n")
	var chunks []RawChunk
	var stack []string
	var buf []string
	heading := ""
	flush := func() {
		content := strings.TrimSpace(strings.Join(buf, "\n"))
		buf = buf[:0]
		if content == "" {
			return
		}
		for _, part := range splitLong(content, maxChunkRunes, overlapRunes) {
			chunks = append(chunks, RawChunk{Heading: heading, Content: part})
		}
	}
	for _, line := range lines {
		if level, title, ok := parseHeading(line); ok {
			flush()
			if level <= len(stack) {
				stack = stack[:level-1]
			}
			stack = append(stack, title)
			heading = strings.Join(stack, " > ")
			continue
		}
		buf = append(buf, line)
	}
	flush()
	return chunks
}

// parseHeading 识别 Markdown ATX 标题（# ~ ######）。
func parseHeading(line string) (int, string, bool) {
	t := strings.TrimRight(line, " \t")
	level := 0
	for level < len(t) && t[level] == '#' {
		level++
	}
	if level == 0 || level > 6 {
		return 0, "", false
	}
	if level >= len(t) || (t[level] != ' ' && t[level] != '\t') {
		return 0, "", false
	}
	title := strings.TrimSpace(t[level:])
	if title == "" {
		return 0, "", false
	}
	return level, title, true
}

// splitLong 按 rune 数把超长文本切成 max 大小、相邻重叠 overlap 的块。
func splitLong(s string, max, overlap int) []string {
	rs := []rune(s)
	if len(rs) <= max {
		return []string{s}
	}
	var out []string
	step := max - overlap
	if step <= 0 {
		step = max
	}
	for start := 0; start < len(rs); start += step {
		end := start + max
		if end > len(rs) {
			end = len(rs)
		}
		out = append(out, string(rs[start:end]))
		if end == len(rs) {
			break
		}
	}
	return out
}
