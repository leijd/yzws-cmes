package production

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

var reconciliationLevelOrder = []string{"employee", "product", "order", "cutting_bundle", "process"}

var reconciliationLevelLabels = map[string]string{
	"employee":       "员工",
	"product":        "产品名称/款号",
	"order":          "产品订单号",
	"cutting_bundle": "裁床单/扎号",
	"process":        "工序+报工日期+总检日期+合格数+单价",
}

type reconciliationColumnDef struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Fixed bool   `json:"fixed"`
}

/* 计件明细列：前 5 列与数量/单价/金额为固定必显列，其余可隐藏、可调顺序 */
var reconciliationColumns = []reconciliationColumnDef{
	{Key: "employee", Label: "员工", Fixed: true},
	{Key: "process", Label: "工序", Fixed: true},
	{Key: "product_code", Label: "款号", Fixed: true},
	{Key: "product_name", Label: "产品名称", Fixed: true},
	{Key: "order_no", Label: "订单号", Fixed: true},
	{Key: "work_order_id", Label: "工单"},
	{Key: "cutting_bundle", Label: "裁床单/床次"},
	{Key: "bundle_no", Label: "扎号"},
	{Key: "occurred_at", Label: "报工时间"},
	{Key: "inspection_date", Label: "总检日期"},
	{Key: "reviewed_at", Label: "审核时间"},
	{Key: "payroll_period", Label: "账期"},
	{Key: "quantities", Label: "完成/合格/次品", Fixed: true},
	{Key: "piecework_qty", Label: "计件数", Fixed: true},
	{Key: "unit_price", Label: "单价", Fixed: true},
	{Key: "amount", Label: "金额", Fixed: true},
	{Key: "entry_kind", Label: "流水类型"},
	{Key: "settlement_status", Label: "结算状态"},
	{Key: "report_id", Label: "报工单ID"},
}

func reconciliationColumnFixed(key string) bool {
	for _, column := range reconciliationColumns {
		if column.Key == key {
			return column.Fixed
		}
	}
	return false
}

func normalizeReconciliationColumns(columns, hidden []string) ([]string, []string, error) {
	known := map[string]bool{}
	for _, column := range reconciliationColumns {
		known[column.Key] = true
	}
	seen := map[string]bool{}
	provided := []string{}
	for _, key := range columns {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if !known[key] {
			return nil, nil, httpapi.Error(400, "VALIDATION_ERROR", "不支持的明细列")
		}
		if seen[key] {
			return nil, nil, httpapi.Error(400, "VALIDATION_ERROR", "明细列重复")
		}
		seen[key] = true
		provided = append(provided, key)
	}
	/* 固定列始终排在前面且不允许隐藏 */
	ordered := []string{}
	for _, column := range reconciliationColumns {
		if column.Fixed {
			ordered = append(ordered, column.Key)
		}
	}
	for _, key := range provided {
		if !reconciliationColumnFixed(key) {
			ordered = append(ordered, key)
		}
	}
	for _, column := range reconciliationColumns {
		if !column.Fixed && !seen[column.Key] {
			ordered = append(ordered, column.Key)
		}
	}
	hiddenSet := map[string]bool{}
	hiddenKeys := []string{}
	for _, key := range hidden {
		key = strings.TrimSpace(key)
		if key == "" || !known[key] || hiddenSet[key] || reconciliationColumnFixed(key) {
			continue
		}
		hiddenSet[key] = true
		hiddenKeys = append(hiddenKeys, key)
	}
	return ordered, hiddenKeys, nil
}

type reconciliationGroupNode struct {
	Key            string                     `json:"key"`
	Label          string                     `json:"label"`
	Level          string                     `json:"level"`
	LevelLabel     string                     `json:"level_label"`
	PieceworkQty   int64                      `json:"piecework_qty"`
	GoodQty        int64                      `json:"good_qty"`
	Amount         string                     `json:"amount"`
	ReportDate     string                     `json:"report_date,omitempty"`
	InspectionDate string                     `json:"inspection_date,omitempty"`
	UnitPrice      string                     `json:"unit_price,omitempty"`
	Children       []*reconciliationGroupNode `json:"children,omitempty"`
}

func registerPayrollReconciliationGroups(api *httpapi.API) {
	api.Handle("GET /api/v1/payroll-reconciliation/group-prefs", "payroll:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var raw []byte
		err := api.DBW.QueryRow(r.Context(), "SELECT pref_value::text FROM user_ui_preference WHERE tenant_id=$1 AND user_id=$2 AND pref_key='payroll_reconciliation_groups'", p.TenantID, p.UserID).Scan(&raw)
		levels := append([]string{}, reconciliationLevelOrder...)
		sticky := true
		if err == nil {
			var pref struct {
				Levels []string `json:"levels"`
				Sticky *bool    `json:"sticky"`
			}
			if json.Unmarshal(raw, &pref) == nil {
				if parsed, parseErr := normalizeReconciliationLevels(pref.Levels); parseErr == nil {
					levels = parsed
				}
				if pref.Sticky != nil {
					sticky = *pref.Sticky
				}
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"levels": levels, "available": reconciliationLevelOrder, "labels": reconciliationLevelLabels, "sticky": sticky})
	})

	api.Handle("POST /api/v1/payroll-reconciliation/group-prefs", "payroll:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			Levels []string `json:"levels"`
			Sticky *bool    `json:"sticky"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		/* 读-改-写：levels 与 sticky 可分别更新，互不影响 */
		var raw []byte
		readErr := api.DBW.QueryRow(r.Context(), "SELECT pref_value::text FROM user_ui_preference WHERE tenant_id=$1 AND user_id=$2 AND pref_key='payroll_reconciliation_groups'", p.TenantID, p.UserID).Scan(&raw)
		levels := append([]string{}, reconciliationLevelOrder...)
		sticky := true
		if readErr == nil {
			var pref struct {
				Levels []string `json:"levels"`
				Sticky *bool    `json:"sticky"`
			}
			if json.Unmarshal(raw, &pref) == nil {
				if parsed, parseErr := normalizeReconciliationLevels(pref.Levels); parseErr == nil {
					levels = parsed
				}
				if pref.Sticky != nil {
					sticky = *pref.Sticky
				}
			}
		} else if !errors.Is(readErr, pgx.ErrNoRows) {
			return readErr
		}
		if in.Levels != nil {
			parsed, parseErr := normalizeReconciliationLevels(in.Levels)
			if parseErr != nil {
				return parseErr
			}
			levels = parsed
		}
		if in.Sticky != nil {
			sticky = *in.Sticky
		}
		value, err := json.Marshal(map[string]any{"levels": levels, "sticky": sticky})
		if err != nil {
			return err
		}
		_, err = api.DBW.Exec(r.Context(), `INSERT INTO user_ui_preference(tenant_id,user_id,pref_key,pref_value,updated_at) VALUES($1,$2,'payroll_reconciliation_groups',$3::jsonb,$4)
			ON CONFLICT (tenant_id,user_id,pref_key) DO UPDATE SET pref_value=EXCLUDED.pref_value,updated_at=EXCLUDED.updated_at`, p.TenantID, p.UserID, string(value), platform.Now())
		if err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"levels": levels, "sticky": sticky})
	})

	api.Handle("GET /api/v1/payroll-reconciliation/column-prefs", "payroll:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var raw []byte
		columns := []string{}
		for _, column := range reconciliationColumns {
			columns = append(columns, column.Key)
		}
		hidden := []string{}
		err := api.DBW.QueryRow(r.Context(), "SELECT pref_value::text FROM user_ui_preference WHERE tenant_id=$1 AND user_id=$2 AND pref_key='payroll_reconciliation_columns'", p.TenantID, p.UserID).Scan(&raw)
		if err == nil {
			var pref struct {
				Columns []string `json:"columns"`
				Hidden  []string `json:"hidden"`
			}
			if json.Unmarshal(raw, &pref) == nil {
				if ordered, hiddenKeys, parseErr := normalizeReconciliationColumns(pref.Columns, pref.Hidden); parseErr == nil {
					columns, hidden = ordered, hiddenKeys
				}
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"columns": columns, "hidden": hidden, "all": reconciliationColumns})
	})

	api.Handle("POST /api/v1/payroll-reconciliation/column-prefs", "payroll:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			Columns []string `json:"columns"`
			Hidden  []string `json:"hidden"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		columns, hidden, err := normalizeReconciliationColumns(in.Columns, in.Hidden)
		if err != nil {
			return err
		}
		value, err := json.Marshal(map[string]any{"columns": columns, "hidden": hidden})
		if err != nil {
			return err
		}
		_, err = api.DBW.Exec(r.Context(), `INSERT INTO user_ui_preference(tenant_id,user_id,pref_key,pref_value,updated_at) VALUES($1,$2,'payroll_reconciliation_columns',$3::jsonb,$4)
			ON CONFLICT (tenant_id,user_id,pref_key) DO UPDATE SET pref_value=EXCLUDED.pref_value,updated_at=EXCLUDED.updated_at`, p.TenantID, p.UserID, string(value), platform.Now())
		if err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"columns": columns, "hidden": hidden})
	})
}

func normalizeReconciliationLevels(levels []string) ([]string, error) {
	if len(levels) == 0 {
		return append([]string{}, reconciliationLevelOrder...), nil
	}
	if len(levels) > len(reconciliationLevelOrder) {
		return nil, httpapi.Error(400, "VALIDATION_ERROR", "分组层次数量超出限制")
	}
	seen := map[string]bool{}
	for _, level := range levels {
		level = strings.TrimSpace(level)
		if !reconciliationLevelVisible(level) || seen[level] {
			return nil, httpapi.Error(400, "VALIDATION_ERROR", "分组层次重复或不支持")
		}
		seen[level] = true
	}
	return append([]string{}, levels...), nil
}

func reconciliationLevelVisible(level string) bool {
	for _, item := range reconciliationLevelOrder {
		if item == level {
			return true
		}
	}
	return false
}

func parseReconciliationLevels(value string) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		return append([]string{}, reconciliationLevelOrder...), nil
	}
	return normalizeReconciliationLevels(strings.Split(value, ","))
}

func buildReconciliationTree(lines []map[string]any, levels []string) []*reconciliationGroupNode {
	return groupReconciliationLines(lines, levels, 0)
}

func groupReconciliationLines(lines []map[string]any, levels []string, depth int) []*reconciliationGroupNode {
	if depth >= len(levels) || len(lines) == 0 {
		return nil
	}
	level := levels[depth]
	type bucket struct {
		key, label string
		lines      []map[string]any
	}
	buckets := map[string]*bucket{}
	keys := []string{}
	for _, line := range lines {
		key, label := reconciliationGroupKey(level, line)
		if _, ok := buckets[key]; !ok {
			buckets[key] = &bucket{key: key, label: label}
			keys = append(keys, key)
		}
		buckets[key].lines = append(buckets[key].lines, line)
	}
	nodes := []*reconciliationGroupNode{}
	for _, key := range keys {
		b := buckets[key]
		node := &reconciliationGroupNode{Key: b.key, Label: b.label, Level: level, LevelLabel: reconciliationLevelLabels[level]}
		amount := decimal.Zero
		if level == "process" {
			for _, line := range b.lines {
				amount = amount.Add(reconciliationDecimal(line["amount"]))
				node.PieceworkQty += reconciliationInt(line["piecework_qty"])
				node.GoodQty += reconciliationInt(line["good_qty"])
			}
			first := b.lines[0]
			node.ReportDate = reconciliationDate(first["occurred_at"])
			node.InspectionDate = reconciliationDate(first["inspection_date"])
			node.UnitPrice = reconciliationString(first["unit_price"])
		} else {
			node.Children = groupReconciliationLines(b.lines, levels, depth+1)
			for _, child := range node.Children {
				amount = amount.Add(reconciliationDecimal(child.Amount))
				node.PieceworkQty += child.PieceworkQty
				node.GoodQty += child.GoodQty
			}
		}
		node.Amount = amount.StringFixed(6)
		nodes = append(nodes, node)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Key < nodes[j].Key })
	return nodes
}

func reconciliationGroupKey(level string, line map[string]any) (string, string) {
	switch level {
	case "employee":
		id, name := reconciliationString(line["employee_id"]), reconciliationString(line["employee_name"])
		if name == "" {
			name = id
		}
		return id + "|" + name, "员工：" + name
	case "product":
		code, name := reconciliationString(line["product_code"]), reconciliationString(line["product_name"])
		if name == "" {
			name = code
		}
		if name == "" {
			name = "未归属"
		}
		label := "品名：" + name
		if code != "" {
			label += " · 款号：" + code
		}
		return code + "|" + name, label
	case "order":
		no := reconciliationString(line["order_no"])
		if no == "" {
			no = "未归属"
		}
		return no, "订单号：" + no
	case "cutting_bundle":
		parts := []string{}
		for _, value := range []any{line["cutting_no"], line["bed_no"], line["bundle_no"]} {
			text := reconciliationString(value)
			if text != "" {
				parts = append(parts, text)
			}
		}
		label := strings.Join(parts, "/")
		if label == "" {
			label = "未归属"
		}
		return strings.Join(parts, "|"), "裁床单/床次/扎号：" + label
	default:
		parts := []string{
			reconciliationString(line["process_name"]), reconciliationDate(line["occurred_at"]),
			reconciliationDate(line["inspection_date"]), reconciliationString(line["good_qty"]),
			reconciliationString(line["unit_price"]),
		}
		label := parts[0]
		if label == "" {
			label = "未分工序"
		}
		return strings.Join(parts, "|"), "工序：" + label
	}
}

func reconciliationString(value any) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(reconStringValue(value), "\x00", ""), "|", "/"))
}

func reconStringValue(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case int64:
		return strconv.FormatInt(v, 10)
	case int:
		return strconv.Itoa(v)
	case float64:
		return decimal.NewFromFloat(v).String()
	default:
		return ""
	}
}

func reconciliationInt(value any) int64 {
	switch v := value.(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	case string:
		i, _ := strconv.ParseInt(v, 10, 64)
		return i
	default:
		return 0
	}
}

func reconciliationDecimal(value any) decimal.Decimal {
	switch v := value.(type) {
	case decimal.Decimal:
		return v
	case string:
		d, _ := decimal.NewFromString(v)
		return d
	case float64:
		return decimal.NewFromFloat(v)
	case int64:
		return decimal.NewFromInt(v)
	default:
		return decimal.Zero
	}
}

func reconciliationDate(value any) string {
	micros := reconciliationInt(value)
	if micros == 0 {
		return ""
	}
	return time.UnixMicro(micros).In(reconciliationShanghai).Format("2006-01-02")
}
