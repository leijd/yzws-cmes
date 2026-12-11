package database

import (
	"strings"
	"testing"
)

// 建表列定义带行内注释时，对账切分不得把注释当成列名。
func TestStripLineCommentsKeepsColumns(t *testing.T) {
	body := "id TEXT NOT NULL, -- 主键\nname TEXT, -- 名称，含逗号\nnote TEXT DEFAULT 'a--b'"
	defs := splitTopLevel(stripLineComments(body))
	got := []string{}
	for _, d := range defs {
		fields := strings.Fields(strings.TrimSpace(d))
		if len(fields) > 0 {
			got = append(got, fields[0])
		}
	}
	want := []string{"id", "name", "note"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("columns = %v, want %v", got, want)
	}
	if !strings.Contains(stripLineComments(body), "'a--b'") {
		t.Fatal("string literal containing -- was altered")
	}
}
