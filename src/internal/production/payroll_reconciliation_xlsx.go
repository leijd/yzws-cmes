package production

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

var reconciliationShanghai = time.FixedZone("CST", 8*3600)

func buildReconciliationWorkbook(ctx context.Context, q dbQuerier, tenantID string, f reconciliationFilter) ([]byte, error) {
	data, err := loadReconciliation(ctx, q, tenantID, f)
	if err != nil {
		return nil, err
	}
	book := excelize.NewFile()
	defer book.Close()
	book.SetSheetName("Sheet1", "总账")
	book.NewSheet("分组明细")
	book.NewSheet("明细账")

	headerStyle, err := book.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Family: "Arial", Size: 11},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"DCE6F1"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
	})
	if err != nil {
		return nil, err
	}
	titleStyle, err := book.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Family: "Arial", Size: 15}})
	if err != nil {
		return nil, err
	}
	amountStyle, err := book.NewStyle(&excelize.Style{Font: &excelize.Font{Family: "Arial", Size: 11}, NumFmt: 4})
	if err != nil {
		return nil, err
	}
	intStyle, err := book.NewStyle(&excelize.Style{Font: &excelize.Font{Family: "Arial", Size: 11}, NumFmt: 1})
	if err != nil {
		return nil, err
	}

	dimensionLabel := map[string]string{"month": "按账期", "product": "按款号", "project": "按订单/项目", "work_order": "按工单", "cutting_bed": "按裁床单/床次"}[f.Dimension]
	scope := "全部员工"
	if f.EmployeeID != "" {
		scope = f.EmployeeID
	}
	rangeText := f.Period
	if f.RangeMode {
		rangeText = f.StartDate + " ~ " + f.EndDate
	}
	book.SetCellValue("总账", "A1", "工作与薪酬对账总账")
	book.SetCellStyle("总账", "A1", "A1", titleStyle)
	book.MergeCell("总账", "A1", "H1")
	book.SetCellValue("总账", "A2", fmt.Sprintf("区间：%s    对账维度：%s    员工：%s", rangeText, dimensionLabel, scope))

	book.SetCellValue("总账", "A4", "勾稽汇总")
	book.SetCellStyle("总账", "A4", "C4", headerStyle)
	setXlsxRow(book, "总账", 5, []any{"项目", "金额", "说明"})
	book.SetCellStyle("总账", "A5", "C5", headerStyle)
	summaryRows := []struct{ label, key, note string }{
		{"计件流水合计", "piecework_amount", "按报工日期统计"},
		{"工资单计件项", "sheet_piecework_amount", "区间内确认的工资单"},
		{"差额", "difference", "账期模式下应为 0"},
		{"应发", "gross_amount", "工资项合计 + 调整"},
		{"实发", "net_amount", "应发 - 社保 - 个税"},
	}
	if f.RangeMode {
		summaryRows = append(summaryRows,
			struct{ label, key, note string }{"区间发放", "paid_amount", "按付款日期，任意日期可发"},
			struct{ label, key, note string }{"有效付款", "effective_paid_amount", "正向付款 - 冲正付款"},
			struct{ label, key, note string }{"累计计件", "cumulative_earned_amount", "截至结束日"},
			struct{ label, key, note string }{"累计付款", "cumulative_paid_amount", "截至结束日"},
			struct{ label, key, note string }{"累计未发", "outstanding_amount", "累计计件 - 累计付款"},
			struct{ label, key, note string }{"付款冲正", "payment_reversal_amount", "区间内冲正"},
		)
	} else {
		summaryRows = append(summaryRows,
			struct{ label, key, note string }{"已发（工资单）", "paid_amount", "工资单已付金额"},
			struct{ label, key, note string }{"有效付款", "effective_paid_amount", "正向付款 - 冲正付款"},
			struct{ label, key, note string }{"未发", "outstanding_amount", "实发 - 有效付款"},
			struct{ label, key, note string }{"付款冲正", "payment_reversal_amount", "冲正付款合计"},
		)
	}
	rowOf := map[string]int{}
	for i, item := range summaryRows {
		row := 6 + i
		rowOf[item.key] = row
		book.SetCellValue("总账", fmt.Sprintf("A%d", row), item.label)
		book.SetCellValue("总账", fmt.Sprintf("B%d", row), xlsxNum(data.Summary[item.key]))
		book.SetCellStyle("总账", fmt.Sprintf("B%d", row), fmt.Sprintf("B%d", row), amountStyle)
		book.SetCellValue("总账", fmt.Sprintf("C%d", row), item.note)
	}
	book.SetCellValue("总账", fmt.Sprintf("B%d", rowOf["difference"]), fmt.Sprintf("=B%d-B%d", rowOf["piecework_amount"], rowOf["sheet_piecework_amount"]))
	if f.RangeMode {
		book.SetCellValue("总账", fmt.Sprintf("B%d", rowOf["outstanding_amount"]), fmt.Sprintf("=B%d-B%d", rowOf["cumulative_earned_amount"], rowOf["cumulative_paid_amount"]))
	} else {
		book.SetCellValue("总账", fmt.Sprintf("B%d", rowOf["outstanding_amount"]), fmt.Sprintf("=B%d-B%d", rowOf["net_amount"], rowOf["effective_paid_amount"]))
	}
	formulas := data.Summary["formula"].(map[string]string)
	noteRow := 6 + len(summaryRows) + 1
	book.SetCellValue("总账", fmt.Sprintf("A%d", noteRow), "勾稽口径："+formulas["piecework"]+"；"+formulas["outstanding"])
	groupHeaderRow := noteRow + 2
	book.SetCellValue("总账", fmt.Sprintf("A%d", groupHeaderRow), "口径分组小计 · "+dimensionLabel)
	setXlsxRow(book, "总账", groupHeaderRow+1, []any{"分组", "人数", "计件数", "完成数", "合格数", "次品数", "金额"})
	book.SetCellStyle("总账", fmt.Sprintf("A%d", groupHeaderRow+1), fmt.Sprintf("G%d", groupHeaderRow+1), headerStyle)
	for i, group := range data.Groups {
		row := groupHeaderRow + 2 + i
		setXlsxRow(book, "总账", row, []any{
			xlsxStr(group["label"]), xlsxInt(group["employee_count"]), xlsxInt(group["piecework_qty"]),
			xlsxInt(group["completed_qty"]), xlsxInt(group["good_qty"]), xlsxInt(group["defect_qty"]), xlsxNum(group["amount"]),
		})
		book.SetCellStyle("总账", fmt.Sprintf("C%d", row), fmt.Sprintf("G%d", row), intStyle)
		book.SetCellStyle("总账", fmt.Sprintf("G%d", row), fmt.Sprintf("G%d", row), amountStyle)
	}
	groupTotalRow := groupHeaderRow + 2 + len(data.Groups)
	if len(data.Groups) > 0 {
		book.SetCellValue("总账", fmt.Sprintf("A%d", groupTotalRow), "合计")
		for _, letter := range []string{"B", "C", "D", "E", "F", "G"} {
			book.SetCellValue("总账", fmt.Sprintf("%s%d", letter, groupTotalRow),
				fmt.Sprintf("=SUM(%s%d:%s%d)", letter, groupHeaderRow+2, letter, groupTotalRow-1))
		}
		book.SetCellStyle("总账", fmt.Sprintf("B%d", groupTotalRow), fmt.Sprintf("G%d", groupTotalRow), headerStyle)
	}

	employeeRows, err := loadXlsxEmployeeTotals(ctx, q, tenantID, f)
	if err != nil {
		return nil, err
	}
	employeeHeaderRow := groupTotalRow + 2
	book.SetCellValue("总账", fmt.Sprintf("A%d", employeeHeaderRow), "员工汇总")
	setXlsxRow(book, "总账", employeeHeaderRow+1, []any{"工号", "姓名", "计件数", "计件金额", "应发", "实发", "已发", "未发"})
	book.SetCellStyle("总账", fmt.Sprintf("A%d", employeeHeaderRow+1), fmt.Sprintf("H%d", employeeHeaderRow+1), headerStyle)
	for i, item := range employeeRows {
		row := employeeHeaderRow + 2 + i
		setXlsxRow(book, "总账", row, []any{
			item.no, item.name, item.qty, item.amount, item.gross, item.net, item.paid, item.outstanding,
		})
		book.SetCellStyle("总账", fmt.Sprintf("D%d", row), fmt.Sprintf("H%d", row), amountStyle)
	}
	employeeTotalRow := employeeHeaderRow + 2 + len(employeeRows)
	if len(employeeRows) > 0 {
		book.SetCellValue("总账", fmt.Sprintf("A%d", employeeTotalRow), "合计")
		for _, letter := range []string{"C", "D", "E", "F", "G", "H"} {
			book.SetCellValue("总账", fmt.Sprintf("%s%d", letter, employeeTotalRow),
				fmt.Sprintf("=SUM(%s%d:%s%d)", letter, employeeHeaderRow+2, letter, employeeTotalRow-1))
		}
		book.SetCellStyle("总账", fmt.Sprintf("A%d", employeeTotalRow), fmt.Sprintf("H%d", employeeTotalRow), headerStyle)
	}
	for col, width := range map[string]float64{"A": 22, "B": 14, "C": 14, "D": 14, "E": 14, "F": 14, "G": 16, "H": 16} {
		book.SetColWidth("总账", col, col, width)
	}

	setXlsxRow(book, "分组明细", 1, []any{"分组", "层次", "计件数", "合格数", "报工日期", "总检日期", "单价", "金额"})
	book.SetCellStyle("分组明细", "A1", "H1", headerStyle)
	groupRow := 2
	writeReconciliationTree(book, "分组明细", buildReconciliationTree(data.Lines, f.GroupLevels), &groupRow, 0, amountStyle)
	for col, width := range map[string]float64{"A": 40, "B": 30, "C": 12, "D": 12, "E": 14, "F": 14, "G": 14, "H": 16} {
		book.SetColWidth("分组明细", col, col, width)
	}

	detailHeaders := []any{"工号", "姓名", "工序", "款号", "订单/项目ID", "工单ID", "裁床单", "床次", "扎号", "账期", "报工时间", "审核时间", "流水创建时间", "完成数", "合格数", "次品数", "计件数", "单价", "系数", "金额", "流水类型", "结算状态", "报工单ID", "工资单ID", "冲销原单"}
	setXlsxRow(book, "明细账", 1, detailHeaders)
	book.SetCellStyle("明细账", "A1", "Y1", headerStyle)
	for i, line := range data.Lines {
		row := 2 + i
		setXlsxRow(book, "明细账", row, []any{
			"", xlsxStr(line["employee_name"]), xlsxStr(line["process_name"]), xlsxStr(line["product_code"]),
			xlsxStr(line["project_id"]), xlsxStr(line["work_order_id"]), xlsxStr(line["cutting_no"]), xlsxStr(line["bed_no"]), xlsxStr(line["bundle_no"]),
			xlsxStr(line["payroll_period"]), xlsxTime(line["occurred_at"]), xlsxTime(line["reviewed_at"]), xlsxTime(line["created_at"]),
			xlsxInt(line["completed_qty"]), xlsxInt(line["good_qty"]), xlsxInt(line["defect_qty"]), xlsxInt(line["piecework_qty"]),
			xlsxNum(line["unit_price"]), xlsxNum(line["coefficient"]), xlsxNum(line["amount"]),
			xlsxStr(line["entry_kind"]), xlsxStr(line["settlement_status"]), xlsxStr(line["report_id"]), xlsxStr(line["sheet_id"]), xlsxStr(line["source_entry_id"]),
		})
		book.SetCellStyle("明细账", fmt.Sprintf("T%d", row), fmt.Sprintf("T%d", row), amountStyle)
	}
	if len(data.Lines) > 0 {
		totalRow := len(data.Lines) + 2
		book.SetCellValue("明细账", fmt.Sprintf("A%d", totalRow), "合计")
		book.SetCellValue("明细账", fmt.Sprintf("T%d", totalRow), fmt.Sprintf("=SUM(T2:T%d)", totalRow-1))
		book.SetCellStyle("明细账", fmt.Sprintf("A%d", totalRow), fmt.Sprintf("Y%d", totalRow), headerStyle)
	}
	for col, width := range map[string]float64{"A": 12, "B": 12, "C": 16, "D": 14, "E": 18, "F": 18, "G": 14, "H": 10, "I": 10, "J": 12, "K": 20, "L": 20, "M": 20, "N": 10, "O": 10, "P": 10, "Q": 10, "R": 12, "S": 10, "T": 14, "U": 16, "V": 14, "W": 24, "X": 24, "Y": 24} {
		book.SetColWidth("明细账", col, col, width)
	}
	book.SetActiveSheet(0)

	var buffer bytes.Buffer
	if err := book.Write(&buffer); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

type xlsxEmployeeTotal struct {
	no, name                                 string
	qty                                      int64
	amount, gross, net, paid, outstanding    float64
}

func loadXlsxEmployeeTotals(ctx context.Context, q dbQuerier, tenantID string, f reconciliationFilter) ([]xlsxEmployeeTotal, error) {
	where, args := reconciliationFlowWhere(tenantID, f)
	offset := len(args)
	var lateral string
	if f.RangeMode {
		lateral = fmt.Sprintf("ps.tenant_id=$%d AND ps.employee_id=pe.employee_id AND ps.confirmed_at >= $%d AND ps.confirmed_at < $%d", offset+1, offset+2, offset+3)
		args = append(args, tenantID, f.StartMicro, f.EndExclusive)
	} else {
		lateral = fmt.Sprintf("ps.tenant_id=$%d AND ps.employee_id=pe.employee_id AND ps.payroll_period=$%d", offset+1, offset+2)
		args = append(args, tenantID, f.Period)
	}
	rows, err := q.Query(ctx, `SELECT e.employee_no,e.name,COALESCE(SUM(pe.qty),0),COALESCE(SUM(pe.amount),0)::text,
		COALESCE(MAX(ps.gross_amount),0)::text,COALESCE(MAX(ps.net_amount),0)::text,COALESCE(MAX(ps.paid_amount),0)::text,COALESCE(MAX(ps.outstanding_amount),0)::text
		FROM piecework_entry pe JOIN employee e ON e.tenant_id=pe.tenant_id AND e.id=pe.employee_id
		LEFT JOIN LATERAL (SELECT gross_amount,net_amount,paid_amount,outstanding_amount FROM payroll_sheet ps WHERE `+lateral+` ORDER BY ps.version DESC LIMIT 1) ps ON TRUE
		WHERE `+where+` GROUP BY e.employee_no,e.name ORDER BY e.employee_no`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []xlsxEmployeeTotal{}
	for rows.Next() {
		var no, name, amount, gross, net, paid, outstanding string
		var qty int64
		if err := rows.Scan(&no, &name, &qty, &amount, &gross, &net, &paid, &outstanding); err != nil {
			return nil, err
		}
		items = append(items, xlsxEmployeeTotal{
			no: no, name: name, qty: qty, amount: xlsxNum(amount), gross: xlsxNum(gross),
			net: xlsxNum(net), paid: xlsxNum(paid), outstanding: xlsxNum(outstanding),
		})
	}
	return items, rows.Err()
}

func writeReconciliationTree(book *excelize.File, sheet string, nodes []*reconciliationGroupNode, row *int, depth int, amountStyle int) {
	for _, node := range nodes {
		setXlsxRow(book, sheet, *row, []any{
			strings.Repeat("  ", depth) + node.Label, node.LevelLabel, node.PieceworkQty, node.GoodQty,
			node.ReportDate, node.InspectionDate, node.UnitPrice, xlsxNum(node.Amount),
		})
		book.SetCellStyle(sheet, fmt.Sprintf("H%d", *row), fmt.Sprintf("H%d", *row), amountStyle)
		*row++
		writeReconciliationTree(book, sheet, node.Children, row, depth+1, amountStyle)
	}
}

func setXlsxRow(book *excelize.File, sheet string, row int, values []any) {
	for i, value := range values {
		cell, _ := excelize.CoordinatesToCellName(i+1, row)
		_ = book.SetCellValue(sheet, cell, value)
	}
}

func xlsxNum(value any) float64 {
	switch v := value.(type) {
	case string:
		f, _ := strconv.ParseFloat(v, 64)
		return f
	case int64:
		return float64(v)
	case int:
		return float64(v)
	case float64:
		return v
	default:
		return 0
	}
}

func xlsxInt(value any) int64 {
	switch v := value.(type) {
	case string:
		i, _ := strconv.ParseInt(v, 10, 64)
		return i
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	default:
		return 0
	}
}

func xlsxStr(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

func xlsxTime(value any) string {
	micros := xlsxInt(value)
	if micros == 0 {
		return ""
	}
	return time.UnixMicro(micros).In(reconciliationShanghai).Format("2006-01-02 15:04:05")
}
