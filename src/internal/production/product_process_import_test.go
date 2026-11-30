package production

import (
	"strings"
	"testing"
)

func TestParseProductProcessRows(t *testing.T) {
	rows := [][]string{
		{"查询码", "款号", "款号简称", "款式", "工序号", "工序名称", "单价", "工序描述"},
		{"F001-1-", "A001", "F001", "针织T恤", "1", "四线合整件", "0.8", "说明"},
		{"F001-2-", "", "F001", "", "2", "剪线", "0.1", ""},
		{"", "", "", "", "", "合计：", "=SUM(G2:G3)", ""},
		{"F001-3-", "", "F001", "", "3", "剪线", "x", ""},
		{"F001-4-", "", "F001", "", "4", "", "0.2", ""},
		{"F002-1-", "", "F002", "", "1", "独立工序", "0.3", ""},
	}
	items, err := parseProductProcessRows(rows, defaultProductProcessTemplate())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(items) != 5 {
		t.Fatalf("expected 5 data rows, got %d", len(items))
	}
	if items[1].ProductCode != "A001" {
		t.Fatalf("blank product code did not carry forward: %q", items[1].ProductCode)
	}
	if items[4].ProductCode != "SHORT-F002" {
		t.Fatalf("short code fallback failed: %q", items[4].ProductCode)
	}
	if items[2].Issue != "INVALID_UNIT_PRICE" {
		t.Fatalf("invalid price not detected: %q", items[2].Issue)
	}
	if items[3].Issue != "EMPTY_PROCESS_NAME" {
		t.Fatalf("empty process name not detected: %q", items[3].Issue)
	}
	groups := groupProductProcessRows(items)
	if len(groups) != 2 || len(groups[0].Rows) != 2 || len(groups[1].Rows) != 1 {
		t.Fatalf("unexpected groups: %+v", groups)
	}
	if groups[0].StyleName != "针织T恤" {
		t.Fatalf("style name lost: %q", groups[0].StyleName)
	}
}

func TestSameProcessKeptPerRow(t *testing.T) {
	rows := [][]string{
		{"查询码", "款号", "款号简称", "款式", "工序号", "工序名称", "单价", "工序描述"},
		{"F001-1-", "A001", "F001", "款式", "1", "分裁片", "0.06", ""},
		{"F001-2-", "", "F001", "", "2", "订码标", "0.08", ""},
		{"F001-3-", "", "F001", "", "21", "", "0.08", ""},
		{"F001-4-", "", "F001", "", "22", "分裁片", "0.06", ""},
		{"F001-5-", "", "F001", "", "2", "订主唛", "0.08", ""},
	}
	items, err := parseProductProcessRows(rows, defaultProductProcessTemplate())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(items) != 5 {
		t.Fatalf("expected 5 rows, got %d", len(items))
	}
	if items[0].Issue != "" || items[1].Issue != "" {
		t.Fatalf("first occurrences should be valid: %q %q", items[0].Issue, items[1].Issue)
	}
	if items[2].Issue != "EMPTY_PROCESS_NAME" {
		t.Fatalf("empty process name not detected: %q", items[2].Issue)
	}
	if items[3].Issue != "" || items[4].Issue != "" {
		t.Fatalf("same process/sequence on different rows should be kept: %q %q", items[3].Issue, items[4].Issue)
	}
	groups := groupProductProcessRows(items)
	if len(groups) != 1 || len(groups[0].Rows) != 4 {
		t.Fatalf("all valid rows should be kept in groups: %+v", groups)
	}
}

func TestBlankUnitPriceDefaultsZero(t *testing.T) {
	rows := [][]string{
		{"款号", "工序号", "工序名称", "单价"},
		{"A001", "1", "四线合整件", ""},
	}
	items, err := parseProductProcessRows(rows, defaultProductProcessTemplate())
	if err != nil || len(items) != 1 {
		t.Fatalf("parse: items=%d err=%v", len(items), err)
	}
	if items[0].Issue != "" || items[0].UnitPrice != "0" {
		t.Fatalf("expected blank price to default to 0, got issue=%q price=%q", items[0].Issue, items[0].UnitPrice)
	}
}

func TestRequiredDataColumnsFilter(t *testing.T) {
	rows := [][]string{
		{"款号", "工序号", "工序名称", "单价", "款式"},
		{"A001", "1", "四线合整件", "0.8", "针织T恤"},
		{"A001", "2", "剪线", "0.1", ""},
		{"A002", "3", "整烫", "", "卫衣"},
	}
	template := defaultProductProcessTemplate()
	template.RequiredDataColumns = []string{"style_name"}
	items, err := parseProductProcessRows(rows, template)
	if err != nil || len(items) != 3 {
		t.Fatalf("style filter: items=%d err=%v", len(items), err)
	}
	if items[0].ProductCode != "A001" || items[2].ProductCode != "A002" {
		t.Fatalf("style filter kept wrong rows: %+v", items)
	}
	if items[1].StyleName != "针织T恤" {
		t.Fatalf("blank style should inherit group head style, got %q", items[1].StyleName)
	}
	template.RequiredDataColumns = []string{"unit_price"}
	items, err = parseProductProcessRows(rows, template)
	if err != nil || len(items) != 2 {
		t.Fatalf("price filter: items=%d err=%v", len(items), err)
	}
	if items[1].UnitPrice != "0.1" {
		t.Fatalf("price filter kept wrong row: %q", items[1].UnitPrice)
	}
	template.RequiredDataColumns = []string{"customer_name"}
	items, err = parseProductProcessRows(rows, template)
	if err != nil || len(items) != 3 {
		t.Fatalf("unmapped column should not filter: items=%d err=%v", len(items), err)
	}
}

func TestExtractStyleFromProductCode(t *testing.T) {
	cases := map[string]string{
		"F033上衣":          "上衣",
		"K0791款上衣":        "上衣",
		"0487款连衣裙":        "连衣裙",
		"DM260823黑色上衣":    "黑色上衣",
		"TN-70961网格上衣":    "网格上衣",
		"TN-71021上衣、裤子":  "上衣、裤子",
		"TN-70920/21上衣裙子": "上衣裙子",
		"TN70945T恤":       "T恤",
		"AWY00728PA":      "",
	}
	for code, expected := range cases {
		if actual := extractStyleFromProductCode(code); actual != expected {
			t.Fatalf("extractStyleFromProductCode(%q)=%q, want %q", code, actual, expected)
		}
	}
	if a, b := unknownStyleName("TN-70780", "F780"), unknownStyleName("TN-70780", "F780"); a != b || !strings.HasPrefix(a, "未知款式-") {
		t.Fatalf("virtual style should be stable and nonempty: %q %q", a, b)
	}
}

func TestBuildSequenceLevels(t *testing.T) {
	rows := []productProcessImportRow{
		{RowNo: 2, SequenceLabel: "1.1", SortKey: 1.001},
		{RowNo: 3, SequenceLabel: "1.2", SortKey: 1.002},
		{RowNo: 4, SequenceLabel: "3", SortKey: 3},
		{RowNo: 5, SequenceLabel: "4", SortKey: 4},
	}
	levels := buildSequenceLevels(rows)
	if len(levels) != 3 || levels[0].Key != "1" || len(levels[0].Rows) != 2 {
		t.Fatalf("unexpected levels: %+v", levels)
	}
	edgeCount := 0
	for i := 0; i+1 < len(levels); i++ {
		edgeCount += len(levels[i].Rows) * len(levels[i+1].Rows)
	}
	if edgeCount != 3 {
		t.Fatalf("expected 3 cross-level edges, got %d", edgeCount)
	}
}

func TestParseHierarchySequence(t *testing.T) {
	first, sortKey, err := parseSequenceLabel("1.1")
	if err != nil || first != 1 || sortKey <= 1 || sortKey >= 1.01 {
		t.Fatalf("unexpected hierarchy sequence: first=%d sortKey=%v err=%v", first, sortKey, err)
	}
	first, sortKey, err = parseSequenceLabel("3-2")
	if err != nil || first != 3 || sortKey <= 3 || sortKey >= 3.01 {
		t.Fatalf("unexpected hierarchy sequence: first=%d sortKey=%v err=%v", first, sortKey, err)
	}
	if _, _, err := parseSequenceLabel("A"); err == nil {
		t.Fatal("expected invalid sequence error")
	}
}

func TestNextAvailableCode(t *testing.T) {
	used := map[string]bool{"a001": true, "a001-v1": true}
	code, renamed := nextAvailableCode("A001", used)
	if !renamed || code != "A001-v2" {
		t.Fatalf("expected A001-v2, got %q renamed=%v", code, renamed)
	}
	code, renamed = nextAvailableCode("B002", used)
	if renamed || code != "B002" {
		t.Fatalf("expected unchanged B002, got %q renamed=%v", code, renamed)
	}
}
