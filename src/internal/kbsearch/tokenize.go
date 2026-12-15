package kbsearch

import (
	"strings"
	"unicode"
)

// Tokenize 检索分词：拉丁字母/数字按连续词，中文按相邻二元组（bigram）。
// 单字中文仅在独立出现时保留。小写归一。
func Tokenize(s string) []string {
	s = strings.ToLower(s)
	var tokens []string
	var latin []rune
	var cjk []rune
	flushLatin := func() {
		if len(latin) > 0 {
			tokens = append(tokens, string(latin))
			latin = nil
		}
	}
	flushCJK := func() {
		if len(cjk) == 1 {
			tokens = append(tokens, string(cjk))
		}
		for i := 0; i+1 < len(cjk); i++ {
			tokens = append(tokens, string(cjk[i:i+2]))
		}
		cjk = nil
	}
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			flushLatin()
			cjk = append(cjk, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK()
			latin = append(latin, r)
		default:
			flushLatin()
			flushCJK()
		}
	}
	flushLatin()
	flushCJK()
	return tokens
}
