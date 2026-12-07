package production

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"github.com/shopspring/decimal"
)

const reconciliationJoins = ` FROM piecework_entry pe
 JOIN work_report wr ON wr.tenant_id=pe.tenant_id AND wr.id=pe.report_id
 JOIN employee e ON e.tenant_id=pe.tenant_id AND e.id=pe.employee_id
 LEFT JOIN production_task t ON t.tenant_id=wr.tenant_id AND t.id=wr.task_id
 LEFT JOIN work_order_process_snapshot s ON s.tenant_id=t.tenant_id AND s.work_order_id=t.work_order_id AND s.product_process_id=t.product_process_id AND s.snapshot_version=t.snapshot_version
 LEFT JOIN bundle b ON b.tenant_id=wr.tenant_id AND b.id=wr.bundle_id
 LEFT JOIN cutting_detail cd ON cd.tenant_id=b.tenant_id AND cd.id=b.cutting_detail_id
 LEFT JOIN cutting_order co ON co.tenant_id=cd.tenant_id AND co.id=cd.cutting_order_id
 LEFT JOIN project pj ON pj.tenant_id=wr.tenant_id AND pj.id=wr.project_id
 LEFT JOIN product pr ON pr.tenant_id=wr.tenant_id AND (pr.id=pj.product_id OR (pj.product_id IS NULL AND pr.product_code=wr.product_code))
 LEFT JOIN LATERAL (SELECT MIN(fi.inspection_date) AS inspection_date FROM final_inspection fi WHERE fi.tenant_id=wr.tenant_id AND fi.bundle_id=wr.bundle_id AND fi.status NOT IN ('reversed','voided','void_pending')) fi ON TRUE
 LEFT JOIN LATERAL (SELECT ps.id,ps.status FROM payroll_sheet ps WHERE ps.tenant_id=pe.tenant_id AND ps.employee_id=pe.employee_id AND ps.payroll_period=pe.payroll_period ORDER BY ps.version DESC LIMIT 1) ps ON TRUE `

const reconciliationReviewedAt = `COALESCE((SELECT MIN(rr.created_at) FROM report_review rr WHERE rr.tenant_id=wr.tenant_id AND rr.report_id=wr.id AND rr.action IN ('approve','correct_approve','reverse')),0)`

type reconciliationFilter struct {
	Period       string
	StartDate    string
	EndDate      string
	EmployeeID   string
	Dimension    string
	RangeMode    bool
	StartMicro   int64
	EndExclusive int64
	GroupLevels  []string
	Page         int
	PageSize     int
}

type reconciliationData struct {
	Filter  reconciliationFilter
	Summary map[string]any
	Groups  []map[string]any
	Lines   []map[string]any
}

func parseReconciliationFilter(r *http.Request) (reconciliationFilter, error) {
	q := r.URL.Query()
	f, err := reconciliationFilterFromValues(q.Get("period"), q.Get("start_date"), q.Get("end_date"), q.Get("employee_id"), q.Get("dimension"))
	if err != nil {
		return f, err
	}
	levels, err := parseReconciliationLevels(q.Get("group_levels"))
	if err != nil {
		return f, err
	}
	f.GroupLevels = levels
	/* 明细分页：总数不受 500 条限制，仅当前页切片返回 */
	f.Page, f.PageSize = 1, 50
	if raw := strings.TrimSpace(q.Get("page")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 {
			return f, httpapi.Error(400, "VALIDATION_ERROR", "页码必须为正整数")
		}
		f.Page = value
	}
	if raw := strings.TrimSpace(q.Get("page_size")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 10 || value > 1000 {
			return f, httpapi.Error(400, "VALIDATION_ERROR", "每页条数应在 10 至 1000 之间")
		}
		f.PageSize = value
	}
	return f, nil
}

func reconciliationFilterFromValues(period, startDate, endDate, employeeID, dimension string) (reconciliationFilter, error) {
	f := reconciliationFilter{
		Period:     strings.TrimSpace(period),
		StartDate:  strings.TrimSpace(startDate),
		EndDate:    strings.TrimSpace(endDate),
		EmployeeID: strings.TrimSpace(employeeID),
		Dimension:  strings.TrimSpace(dimension),
	}
	if f.Dimension == "" {
		f.Dimension = "month"
	}
	if _, ok := reconciliationDimension(f.Dimension); !ok {
		return f, httpapi.Error(400, "VALIDATION_ERROR", "不支持的对账维度")
	}
	if f.StartDate != "" || f.EndDate != "" {
		if f.StartDate == "" || f.EndDate == "" {
			return f, httpapi.Error(400, "VALIDATION_ERROR", "起止日期必须同时提供")
		}
		start, err := time.ParseInLocation("2006-01-02", f.StartDate, reconciliationShanghai)
		if err != nil {
			return f, httpapi.Error(400, "VALIDATION_ERROR", "起始日期格式应为 YYYY-MM-DD")
		}
		end, err := time.ParseInLocation("2006-01-02", f.EndDate, reconciliationShanghai)
		if err != nil {
			return f, httpapi.Error(400, "VALIDATION_ERROR", "结束日期格式应为 YYYY-MM-DD")
		}
		if end.Before(start) {
			return f, httpapi.Error(400, "VALIDATION_ERROR", "结束日期不能早于起始日期")
		}
		f.RangeMode = true
		f.StartMicro = start.UnixMicro()
		f.EndExclusive = end.AddDate(0, 0, 1).UnixMicro()
		f.GroupLevels = append([]string{}, reconciliationLevelOrder...)
		return f, nil
	}
	if len(f.Period) != 7 {
		return f, httpapi.Error(400, "VALIDATION_ERROR", "请提供账期 YYYY-MM 或起止日期")
	}
	f.GroupLevels = append([]string{}, reconciliationLevelOrder...)
	return f, nil
}

func reconciliationFlowWhere(tenantID string, f reconciliationFilter) (string, []any) {
	where := "pe.tenant_id=$1"
	args := []any{tenantID}
	if f.RangeMode {
		where += " AND wr.occurred_at >= $2 AND wr.occurred_at < $3"
		args = append(args, f.StartMicro, f.EndExclusive)
	} else {
		where += " AND pe.payroll_period=$2"
		args = append(args, f.Period)
	}
	if f.EmployeeID != "" {
		where += fmt.Sprintf(" AND pe.employee_id=$%d", len(args)+1)
		args = append(args, f.EmployeeID)
	}
	return where, args
}

func reconciliationSheetWhere(tenantID string, f reconciliationFilter) (string, []any) {
	if f.RangeMode {
		where := "tenant_id=$1 AND confirmed_at >= $2 AND confirmed_at < $3 AND status IN ('confirmed','partially_paid','paid')"
		args := []any{tenantID, f.StartMicro, f.EndExclusive}
		if f.EmployeeID != "" {
			where += fmt.Sprintf(" AND employee_id=$%d", len(args)+1)
			args = append(args, f.EmployeeID)
		}
		return where, args
	}
	return reconciliationSheetCondition(tenantID, f.Period, f.EmployeeID)
}

func registerPayrollReconciliation(api *httpapi.API) {
	api.Handle("GET /api/v1/payroll-reconciliation", "payroll:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		filter, err := parseReconciliationFilter(r)
		if err != nil {
			return err
		}
		data, err := loadReconciliation(r.Context(), api.DBW, p.TenantID, filter)
		if err != nil {
			return err
		}
		total := len(data.Lines)
		start := (filter.Page - 1) * filter.PageSize
		if start > total {
			start = total
		}
		end := start + filter.PageSize
		if end > total {
			end = total
		}
		return httpapi.JSON(w, 200, map[string]any{
			"mode": map[string]any{"range": filter.RangeMode, "period": filter.Period, "start_date": filter.StartDate, "end_date": filter.EndDate},
			"dimension": filter.Dimension, "employee_id": filter.EmployeeID,
			"levels": filter.GroupLevels, "tree": buildReconciliationTree(data.Lines, filter.GroupLevels),
			"summary": data.Summary, "groups": data.Groups,
			"lines_total": total, "page": filter.Page, "page_size": filter.PageSize, "lines": data.Lines[start:end],
		})
	})
}

func loadReconciliation(ctx context.Context, q dbQuerier, tenantID string, f reconciliationFilter) (*reconciliationData, error) {
	dimExpr, ok := reconciliationDimension(f.Dimension)
	if !ok {
		return nil, httpapi.Error(400, "VALIDATION_ERROR", "不支持的对账维度")
	}
	where, args := reconciliationFlowWhere(tenantID, f)
	dec := func(value string) decimal.Decimal {
		d, _ := decimal.NewFromString(value)
		return d
	}

	var pieceworkAmount string
	if err := q.QueryRow(ctx, "SELECT COALESCE(SUM(pe.amount),0)::text"+reconciliationJoins+" WHERE "+where, args...).Scan(&pieceworkAmount); err != nil {
		return nil, err
	}

	groups := []map[string]any{}
	groupRows, err := q.Query(ctx, `SELECT `+dimExpr+` AS dimension_key,
		COUNT(DISTINCT pe.employee_id),
		COALESCE(SUM(pe.qty),0),
		COALESCE(SUM(CASE WHEN wr.report_kind='reversal' THEN -(wr.good_qty+wr.defect_qty) ELSE wr.good_qty+wr.defect_qty END),0),
		COALESCE(SUM(CASE WHEN wr.report_kind='reversal' THEN -wr.good_qty ELSE wr.good_qty END),0),
		COALESCE(SUM(CASE WHEN wr.report_kind='reversal' THEN -wr.defect_qty ELSE wr.defect_qty END),0),
		COALESCE(SUM(pe.amount),0)::text`+reconciliationJoins+" WHERE "+where+" GROUP BY 1 ORDER BY 1", args...)
	if err != nil {
		return nil, err
	}
	for groupRows.Next() {
		var key string
		var employees, qty, completed, good, defect int64
		var amount string
		if err := groupRows.Scan(&key, &employees, &qty, &completed, &good, &defect, &amount); err != nil {
			groupRows.Close()
			return nil, err
		}
		groups = append(groups, map[string]any{
			"key": key, "label": key, "employee_count": employees,
			"piecework_qty": qty, "completed_qty": completed, "good_qty": good, "defect_qty": defect,
			"amount": amount,
		})
	}
	groupRows.Close()

	lines := []map[string]any{}
	lineRows, err := q.Query(ctx, `SELECT pe.id,pe.report_id,COALESCE(pe.source_entry_id,''),pe.entry_kind,
		pe.employee_id,e.name,pe.qty,pe.unit_price::text,pe.coefficient::text,pe.amount::text,pe.payroll_period,pe.created_at,
		wr.report_kind,wr.good_qty,wr.defect_qty,wr.occurred_at,
		COALESCE(s.process_name,''),COALESCE(wr.product_code,''),COALESCE(wr.project_id,''),COALESCE(wr.work_order_id,''),COALESCE(wr.bundle_no,''),
		COALESCE(b.bed_no,''),COALESCE(co.cutting_no,''),COALESCE(ps.id,''),COALESCE(ps.status,''),
		COALESCE(NULLIF(pj.product_name,''),pr.name,'') AS product_name,
		COALESCE(NULLIF(pj.project_code,''),'') AS order_no,
		COALESCE(fi.inspection_date,0) AS inspection_date,`+reconciliationReviewedAt+reconciliationJoins+" WHERE "+where+" ORDER BY pe.created_at DESC", args...)
	if err != nil {
		return nil, err
	}
	for lineRows.Next() {
		var entryID, reportID, sourceEntryID, entryKind, empID, empName string
		var qty, createdAt, goodQty, defectQty, occurredAt, reviewedAt int64
		var unitPrice, coefficient, amount, periodValue, reportKind string
		var processName, productCode, projectID, workOrderID, bundleNo, bedNo, cuttingNo, sheetID, sheetStatus, productName, orderNo string
		var inspectionDate int64
		if err := lineRows.Scan(&entryID, &reportID, &sourceEntryID, &entryKind, &empID, &empName, &qty, &unitPrice, &coefficient, &amount, &periodValue, &createdAt, &reportKind, &goodQty, &defectQty, &occurredAt, &processName, &productCode, &projectID, &workOrderID, &bundleNo, &bedNo, &cuttingNo, &sheetID, &sheetStatus, &productName, &orderNo, &inspectionDate, &reviewedAt); err != nil {
			lineRows.Close()
			return nil, err
		}
		sign := int64(1)
		if reportKind == "reversal" {
			sign = -1
		}
		settlementStatus := "待结算"
		switch {
		case entryKind == "reversal":
			settlementStatus = "冲红"
		case sheetStatus == "paid":
			settlementStatus = "已付"
		case sheetStatus == "partially_paid":
			settlementStatus = "部分支付"
		case sheetStatus != "":
			settlementStatus = "已入单"
		}
		lines = append(lines, map[string]any{
			"entry_id": entryID, "report_id": reportID, "source_entry_id": sourceEntryID,
			"entry_kind": entryKind, "settlement_status": settlementStatus,
			"employee_id": empID, "employee_name": empName, "process_name": processName,
			"completed_qty": sign * (goodQty + defectQty), "good_qty": sign * goodQty, "defect_qty": sign * defectQty,
			"piecework_qty": qty, "unit_price": unitPrice, "coefficient": coefficient, "amount": amount,
			"occurred_at": occurredAt, "reviewed_at": reviewedAt, "payroll_period": periodValue, "created_at": createdAt,
			"product_code": productCode, "product_name": productName, "order_no": orderNo,
			"project_id": projectID, "work_order_id": workOrderID,
			"bundle_no": bundleNo, "bed_no": bedNo, "cutting_no": cuttingNo, "inspection_date": inspectionDate,
			"sheet_id": sheetID, "sheet_status": sheetStatus,
		})
	}
	lineRows.Close()

	sheetCond, sheetArgs := reconciliationSheetWhere(tenantID, f)
	sheetPieceworkQuery := `SELECT COALESCE(SUM(pi.amount),0)::text FROM payroll_item pi
	 JOIN payroll_sheet ps ON ps.tenant_id=pi.tenant_id AND ps.id=pi.payroll_sheet_id
	 WHERE pi.tenant_id=$1 AND pi.item_code='piecework' AND ` + sheetConditionOnSheet(sheetCond) + `
	 AND ps.version=(SELECT MAX(v.version) FROM payroll_sheet v WHERE v.tenant_id=ps.tenant_id AND v.employee_id=ps.employee_id AND v.payroll_period=ps.payroll_period)`
	var sheetPiecework string
	if err := q.QueryRow(ctx, sheetPieceworkQuery, sheetArgs...).Scan(&sheetPiecework); err != nil {
		return nil, err
	}
	sheetCTE := "WITH latest AS (SELECT DISTINCT ON (employee_id) id,gross_amount,net_amount,paid_amount,outstanding_amount FROM payroll_sheet WHERE " + sheetCond + " ORDER BY employee_id,version DESC) "
	var gross, net, sheetPaid, sheetOutstanding string
	if err := q.QueryRow(ctx, sheetCTE+"SELECT COALESCE(SUM(gross_amount),0)::text,COALESCE(SUM(net_amount),0)::text,COALESCE(SUM(paid_amount),0)::text,COALESCE(SUM(outstanding_amount),0)::text FROM latest", sheetArgs...).Scan(&gross, &net, &sheetPaid, &sheetOutstanding); err != nil {
		return nil, err
	}

	paidWhere, paidArgs := reconciliationPaymentWhere(tenantID, f)
	var effectivePaid, reversalTotal string
	if err := q.QueryRow(ctx, `SELECT COALESCE(SUM(CASE WHEN pay.reversal_of_id IS NULL THEN pay.amount ELSE -pay.amount END),0)::text,
		COALESCE(SUM(CASE WHEN pay.reversal_of_id IS NOT NULL THEN pay.amount ELSE 0 END),0)::text
		FROM payment pay JOIN payroll_sheet ps ON ps.tenant_id=pay.tenant_id AND ps.id=pay.payroll_sheet_id WHERE `+paidWhere, paidArgs...).Scan(&effectivePaid, &reversalTotal); err != nil {
		return nil, err
	}

	summary := map[string]any{
		"piecework_amount":        pieceworkAmount,
		"sheet_piecework_amount":  sheetPiecework,
		"difference":              dec(pieceworkAmount).Sub(dec(sheetPiecework)).StringFixed(6),
		"gross_amount":            gross,
		"net_amount":              net,
		"sheet_paid_amount":       sheetPaid,
		"paid_amount":             sheetPaid,
		"effective_paid_amount":   effectivePaid,
		"outstanding_amount":      sheetOutstanding,
		"payment_reversal_amount": reversalTotal,
		"formula": map[string]string{
			"piecework":    "计件流水合计 = 同期工资单计件工资项合计（差额应为 0）",
			"gross_amount": "应发 = 计件 + 底薪 + 补贴 + 扣款项（负数）+ 确认后调整",
			"net_amount":   "实发 = 应发 - 社保 - 个税",
			"outstanding":  "未发 = 实发 - 有效付款（正向付款 - 冲正付款）",
		},
	}
	if f.RangeMode {
		cumEarned, cumPaid, err := reconciliationCumulative(ctx, q, tenantID, f)
		if err != nil {
			return nil, err
		}
		summary["paid_amount"] = effectivePaid
		summary["cumulative_earned_amount"] = cumEarned
		summary["cumulative_paid_amount"] = cumPaid
		summary["outstanding_amount"] = dec(cumEarned).Sub(dec(cumPaid)).StringFixed(6)
		formula := summary["formula"].(map[string]string)
		formula["outstanding"] = "累计未发 = 截至结束日的全部计件流水 - 截至结束日的全部有效付款（付款可按任意日期发生）"
		formula["piecework"] = "区间计件按报工日期筛选；区间发放按付款日期筛选；两者不必同月"
	}
	return &reconciliationData{Filter: f, Summary: summary, Groups: groups, Lines: lines}, nil
}

func reconciliationPaymentWhere(tenantID string, f reconciliationFilter) (string, []any) {
	if f.RangeMode {
		where := "pay.tenant_id=$1 AND pay.paid_at >= $2 AND pay.paid_at < $3"
		args := []any{tenantID, f.StartMicro, f.EndExclusive}
		if f.EmployeeID != "" {
			where += fmt.Sprintf(" AND ps.employee_id=$%d", len(args)+1)
			args = append(args, f.EmployeeID)
		}
		return where, args
	}
	where := "pay.tenant_id=$1 AND ps.payroll_period=$2"
	args := []any{tenantID, f.Period}
	if f.EmployeeID != "" {
		where += fmt.Sprintf(" AND ps.employee_id=$%d", len(args)+1)
		args = append(args, f.EmployeeID)
	}
	return where, args
}

func reconciliationCumulative(ctx context.Context, q dbQuerier, tenantID string, f reconciliationFilter) (string, string, error) {
	earnedWhere := "pe.tenant_id=$1 AND wr.occurred_at < $2"
	earnedArgs := []any{tenantID, f.EndExclusive}
	if f.EmployeeID != "" {
		earnedWhere += fmt.Sprintf(" AND pe.employee_id=$%d", len(earnedArgs)+1)
		earnedArgs = append(earnedArgs, f.EmployeeID)
	}
	var earned string
	if err := q.QueryRow(ctx, "SELECT COALESCE(SUM(pe.amount),0)::text FROM piecework_entry pe JOIN work_report wr ON wr.tenant_id=pe.tenant_id AND wr.id=pe.report_id WHERE "+earnedWhere, earnedArgs...).Scan(&earned); err != nil {
		return "", "", err
	}
	paidWhere := "pay.tenant_id=$1 AND pay.paid_at < $2"
	paidArgs := []any{tenantID, f.EndExclusive}
	if f.EmployeeID != "" {
		paidWhere += fmt.Sprintf(" AND ps.employee_id=$%d", len(paidArgs)+1)
		paidArgs = append(paidArgs, f.EmployeeID)
	}
	var paid string
	if err := q.QueryRow(ctx, `SELECT COALESCE(SUM(CASE WHEN pay.reversal_of_id IS NULL THEN pay.amount ELSE -pay.amount END),0)::text
		FROM payment pay JOIN payroll_sheet ps ON ps.tenant_id=pay.tenant_id AND ps.id=pay.payroll_sheet_id WHERE `+paidWhere, paidArgs...).Scan(&paid); err != nil {
		return "", "", err
	}
	return earned, paid, nil
}

func reconciliationDimension(dimension string) (string, bool) {
	switch dimension {
	case "month":
		return "pe.payroll_period", true
	case "product":
		return "COALESCE(NULLIF(wr.product_code,''),'未归属')", true
	case "project":
		return "COALESCE(NULLIF(wr.project_id,''),'未归属')", true
	case "work_order":
		return "COALESCE(NULLIF(wr.work_order_id,''),'未归属')", true
	case "cutting_bed":
		return `CASE WHEN COALESCE(co.cutting_no,'')='' AND COALESCE(b.bed_no,'')='' THEN '未归属' ELSE COALESCE(co.cutting_no,'') || '/' || COALESCE(b.bed_no,'') END`, true
	default:
		return "", false
	}
}

func reconciliationSheetCondition(tenantID, period, employeeID string) (string, []any) {
	condition := "tenant_id=$1 AND payroll_period=$2"
	args := []any{tenantID, period}
	if employeeID != "" {
		condition += " AND employee_id=$3"
		args = append(args, employeeID)
	}
	return condition, args
}

func sheetConditionOnSheet(condition string) string {
	condition = strings.ReplaceAll(condition, "tenant_id=", "ps.tenant_id=")
	condition = strings.ReplaceAll(condition, "payroll_period=", "ps.payroll_period=")
	condition = strings.ReplaceAll(condition, "employee_id=", "ps.employee_id=")
	condition = strings.ReplaceAll(condition, "confirmed_at=", "ps.confirmed_at=")
	condition = strings.ReplaceAll(condition, "status=", "ps.status=")
	return condition
}
