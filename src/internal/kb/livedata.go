package kb

import (
	"context"
	"fmt"
	"strings"
	"time"

	"clothp/internal/auth"
)

// liveData 按问题意图查询当前登录账号可见的实时数据（只读、按 tenant_id 与权限过滤）。
// 返回的文本会作为“实时数据”注入提示词，由模型整理成回答；无匹配意图时返回空串。
func (s *server) liveData(ctx context.Context, p auth.Principal, q string) string {
	has := func(code string) bool { return p.Permissions[code] }
	wantOrders := containsAny(q, "订单", "项目", "工单") && containsAny(q, "列表", "有哪些", "多少", "状态", "进度", "最近")
	wantTodo := containsAny(q, "待办", "待确认", "待下发", "待派工", "今天要做什么", "该做什么")
	wantRework := containsAny(q, "返工", "返修", "复检", "返工单")
	wantTask := containsAny(q, "任务", "派工") && containsAny(q, "列表", "有哪些", "多少", "待派", "任务")
	wantCutting := containsAny(q, "裁床", "裁床单")
	wantWorkOrder := containsAny(q, "工单", "制令") && !containsAny(q, "订单号") && containsAny(q, "列表", "有哪些", "多少", "状态", "未完成", "待下发", "进行中", "最近")
	wantFinalInsp := containsAny(q, "总检单", "总检") && containsAny(q, "列表", "有哪些", "多少", "状态", "最近", "未完成")
	wantFinished := containsAny(q, "成品入库") && containsAny(q, "列表", "有哪些", "多少", "状态", "最近", "未完成")
	wantMatReceipt := containsAny(q, "物料入库", "入库单") && containsAny(q, "列表", "有哪些", "多少", "状态", "最近", "未完成")
	wantMatIssue := containsAny(q, "物料出库", "出库单", "领料") && containsAny(q, "列表", "有哪些", "多少", "状态", "最近", "未完成")
	wantPayroll := containsAny(q, "工资单", "工资表") && containsAny(q, "列表", "有哪些", "多少", "状态", "最近", "未发")
	wantLive := containsAny(q, "直播间", "直播")
	wantAttendance := containsAny(q, "考勤", "打卡") && containsAny(q, "记录", "列表", "多少", "统计", "今天")
	wantShipment := containsAny(q, "发货", "出货") && containsAny(q, "列表", "有哪些", "多少", "状态", "最近", "未发")
	wantInventory := containsAny(q, "库存", "库存流水", "台账")
	wantMarker := containsAny(q, "唛架")
	wantProcessInsp := containsAny(q, "线检", "过程巡检", "巡检") && containsAny(q, "列表", "有哪些", "多少", "状态", "最近")
	wantOutsource := containsAny(q, "外协", "委外")
	wantProduct := containsAny(q, "产品", "款号") && containsAny(q, "列表", "有哪些", "多少", "最近") && !containsAny(q, "产品订单")
	wantCustomer := containsAny(q, "客户") && containsAny(q, "列表", "有哪些", "多少", "最近")
	wantEmployee := containsAny(q, "员工", "人员") && containsAny(q, "列表", "有哪些", "多少人", "最近")
	wantAccount := containsAny(q, "账号", "用户", "角色") && containsAny(q, "列表", "有哪些", "多少", "权限")

	switch {
	case wantCutting:
		if !has("cutting:read") {
			return denyText("查看裁床单", "cutting:read")
		}
		return s.queryCuttingSheets(ctx, p.TenantID, q)
	case wantFinalInsp:
		if !has("work_order:read") {
			return denyText("查看总检单", "work_order:read")
		}
		return s.queryFinalInspections(ctx, p.TenantID)
	case wantFinished:
		if !has("work_order:read") {
			return denyText("查看成品入库单", "work_order:read")
		}
		return s.queryFinishedReceipts(ctx, p.TenantID)
	case wantMatReceipt:
		if !has("inventory:read") {
			return denyText("查看物料入库单", "inventory:read")
		}
		return s.queryMaterialReceipts(ctx, p.TenantID)
	case wantMatIssue:
		if !has("inventory:read") {
			return denyText("查看物料出库单", "inventory:read")
		}
		return s.queryMaterialIssues(ctx, p.TenantID)
	case wantPayroll:
		if !has("payroll:read") {
			return denyText("查看工资单", "payroll:read")
		}
		return s.queryPayroll(ctx, p.TenantID)
	case wantLive:
		if !has("video:view") {
			return denyText("查看直播间", "video:view")
		}
		return s.queryLiveRooms(ctx, p.TenantID)
	case wantAttendance:
		if !has("attendance:manage") {
			return denyText("查看考勤记录", "attendance:manage")
		}
		return s.queryAttendance(ctx, p.TenantID)
	case wantShipment:
		if !has("shipment:read") && !has("work_order:read") {
			return denyText("查看发货单", "shipment:read")
		}
		return s.queryShipments(ctx, p.TenantID)
	case wantInventory:
		if !has("inventory:read") {
			return denyText("查看库存台账", "inventory:read")
		}
		return s.queryInventoryLedger(ctx, p.TenantID)
	case wantMarker:
		if !has("marker:read") {
			return denyText("查看唛架", "marker:read")
		}
		return s.queryMarkers(ctx, p.TenantID)
	case wantProcessInsp:
		if !has("work_order:read") {
			return denyText("查看线检记录", "work_order:read")
		}
		return s.queryProcessInspections(ctx, p.TenantID)
	case wantOutsource:
		if !has("outsource:read") {
			return denyText("查看外协订单", "outsource:read")
		}
		return s.queryOutsource(ctx, p.TenantID)
	case wantProduct:
		if !has("product:read") {
			return denyText("查看产品资料", "product:read")
		}
		return s.queryProducts(ctx, p.TenantID)
	case wantCustomer:
		if !has("masterdata:read") {
			return denyText("查看客户资料", "masterdata:read")
		}
		return s.queryCustomers(ctx, p.TenantID)
	case wantEmployee:
		if !has("masterdata:read") && !has("identity:read") {
			return denyText("查看员工资料", "masterdata:read")
		}
		return s.queryEmployees(ctx, p.TenantID)
	case wantAccount:
		if !has("identity:read") {
			return denyText("查看账号与角色", "identity:read")
		}
		return s.queryAccounts(ctx, p.TenantID)
	case wantRework:
		if !has("work_order:read") {
			return denyText("查看返工单与复检记录", "work_order:read")
		}
		return s.queryRework(ctx, p.TenantID)
	case wantTask:
		if !has("task:read") {
			return denyText("查看生产任务", "task:read")
		}
		return s.queryTasks(ctx, p.TenantID)
	case wantWorkOrder:
		if !has("work_order:read") {
			return denyText("查看生产工单", "work_order:read")
		}
		return s.queryWorkOrders(ctx, p.TenantID, q)
	case wantOrders:
		if !has("project:read") && !has("work_order:read") {
			return denyText("查看订单/工单", "project:read 或 work_order:read")
		}
		return s.queryProjects(ctx, p.TenantID)
	case wantTodo:
		if !has("workbench:read") && !has("work_order:read") && !has("task:read") {
			return denyText("查看待办统计", "workbench:read")
		}
		return s.queryTodo(ctx, p.TenantID)
	}
	return ""
}

// queryFinalInspections 总检单：总数 + 最近 20 条。
func (s *server) queryFinalInspections(ctx context.Context, tenantID string) string {
	var total int64
	_ = s.api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM final_inspection WHERE tenant_id=$1`, tenantID).Scan(&total)
	var b strings.Builder
	fmt.Fprintf(&b, "实时数据：总检单（共 %d 条，最近 20 条，本厂范围）\n", total)
	b.WriteString("| 总检单号 | 受检数 | 合格 | 返工 | 报废 | 状态 | 总检时间 |\n|---|---|---|---|---|---|---|\n")
	rows, err := s.api.DBW.Query(ctx, `SELECT inspection_no, inspected_qty, passed_qty, rework_qty, scrapped_qty, status, inspection_date
		FROM final_inspection WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 20`, tenantID)
	if err != nil {
		return b.String()
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var no, status string
		var inspected, passed, rework, scrapped, date int64
		if err := rows.Scan(&no, &inspected, &passed, &rework, &scrapped, &status, &date); err != nil {
			break
		}
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %s | %s |\n", no, inspected, passed, rework, scrapped, status, fmtMicros(date))
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无总检单） | | | | | | |\n")
	}
	return b.String()
}

// queryFinishedReceipts 成品入库单。
func (s *server) queryFinishedReceipts(ctx context.Context, tenantID string) string {
	var total int64
	_ = s.api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM finished_receipt WHERE tenant_id=$1`, tenantID).Scan(&total)
	var b strings.Builder
	fmt.Fprintf(&b, "实时数据：成品入库单（共 %d 条，最近 20 条，本厂范围）\n", total)
	b.WriteString("| 入库单号 | 状态 | 入库日期 |\n|---|---|---|\n")
	rows, err := s.api.DBW.Query(ctx, `SELECT receipt_no, status, receipt_date FROM finished_receipt WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 20`, tenantID)
	if err != nil {
		return b.String()
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var no, status string
		var date int64
		if err := rows.Scan(&no, &status, &date); err != nil {
			break
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n", no, status, fmtMicros(date))
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无成品入库单） | | |\n")
	}
	return b.String()
}

// queryMaterialReceipts 物料入库单。
func (s *server) queryMaterialReceipts(ctx context.Context, tenantID string) string {
	var total int64
	_ = s.api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM material_receipt WHERE tenant_id=$1`, tenantID).Scan(&total)
	var b strings.Builder
	fmt.Fprintf(&b, "实时数据：物料入库单（共 %d 条，最近 20 条，本厂范围）\n", total)
	b.WriteString("| 入库单号 | 状态 | 入库日期 |\n|---|---|---|\n")
	rows, err := s.api.DBW.Query(ctx, `SELECT receipt_no, status, receipt_date FROM material_receipt WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 20`, tenantID)
	if err != nil {
		return b.String()
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var no, status string
		var date int64
		if err := rows.Scan(&no, &status, &date); err != nil {
			break
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n", no, status, fmtMicros(date))
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无物料入库单） | | |\n")
	}
	return b.String()
}

// queryMaterialIssues 物料出库单。
func (s *server) queryMaterialIssues(ctx context.Context, tenantID string) string {
	var total int64
	_ = s.api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM material_issue WHERE tenant_id=$1`, tenantID).Scan(&total)
	var b strings.Builder
	fmt.Fprintf(&b, "实时数据：物料出库单（共 %d 条，最近 20 条，本厂范围）\n", total)
	b.WriteString("| 出库单号 | 出库日期 | 数量 |\n|---|---|---|\n")
	rows, err := s.api.DBW.Query(ctx, `SELECT issue_no, issue_date, qty FROM material_issue WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 20`, tenantID)
	if err != nil {
		return b.String()
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var no, date string
		var qty float64
		if err := rows.Scan(&no, &date, &qty); err != nil {
			break
		}
		fmt.Fprintf(&b, "| %s | %s | %g |\n", no, date, qty)
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无物料出库单） | | |\n")
	}
	return b.String()
}

// queryPayroll 工资单。
func (s *server) queryPayroll(ctx context.Context, tenantID string) string {
	var total int64
	_ = s.api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM payroll_sheet WHERE tenant_id=$1`, tenantID).Scan(&total)
	var b strings.Builder
	fmt.Fprintf(&b, "实时数据：工资单（共 %d 条，最近 20 条，本厂范围）\n", total)
	b.WriteString("| 工资月份 | 状态 | 应发 | 实发 | 未发 |\n|---|---|---|---|---|\n")
	rows, err := s.api.DBW.Query(ctx, `SELECT payroll_period, status, gross_amount, net_amount, outstanding_amount
		FROM payroll_sheet WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 20`, tenantID)
	if err != nil {
		return b.String()
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var period, status string
		var gross, net, outstanding float64
		if err := rows.Scan(&period, &status, &gross, &net, &outstanding); err != nil {
			break
		}
		fmt.Fprintf(&b, "| %s | %s | %.2f | %.2f | %.2f |\n", period, status, gross, net, outstanding)
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无工资单） | | | | |\n")
	}
	return b.String()
}

// queryLiveRooms 直播房间。
func (s *server) queryLiveRooms(ctx context.Context, tenantID string) string {
	rows, err := s.api.DBW.Query(ctx, `SELECT code, name, status FROM live_room WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 20`, tenantID)
	if err != nil {
		return ""
	}
	defer rows.Close()
	var b strings.Builder
	b.WriteString("实时数据：生产直播房间（最近 20 个，本厂范围）\n| 编号 | 名称 | 状态 |\n|---|---|---|\n")
	n := 0
	for rows.Next() {
		var code, name, status string
		if err := rows.Scan(&code, &name, &status); err != nil {
			break
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n", code, name, status)
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无直播间） | | |\n")
	}
	return b.String()
}

// queryAttendance 今日考勤打卡统计。
func (s *server) queryAttendance(ctx context.Context, tenantID string) string {
	var inN, outN int64
	_ = s.api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM attendance_record WHERE tenant_id=$1 AND att_type='in' AND status='normal'`, tenantID).Scan(&inN)
	_ = s.api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM attendance_record WHERE tenant_id=$1 AND att_type='out' AND status='normal'`, tenantID).Scan(&outN)
	return fmt.Sprintf("实时数据：考勤打卡记录（本厂范围，累计正常记录）\n- 上班打卡：%d 条\n- 下班打卡：%d 条\n", inN, outN)
}

// queryShipments 发货单。
func (s *server) queryShipments(ctx context.Context, tenantID string) string {
	var total int64
	_ = s.api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM shipment WHERE tenant_id=$1`, tenantID).Scan(&total)
	var b strings.Builder
	fmt.Fprintf(&b, "实时数据：发货单（共 %d 条，最近 20 条，本厂范围）\n", total)
	b.WriteString("| 发货单号 | 状态 | 发货日期 |\n|---|---|---|\n")
	rows, err := s.api.DBW.Query(ctx, `SELECT shipment_no, status, shipment_date FROM shipment WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 20`, tenantID)
	if err != nil {
		return b.String()
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var no, status string
		var date int64
		if err := rows.Scan(&no, &status, &date); err != nil {
			break
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n", no, status, fmtMicros(date))
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无发货单） | | |\n")
	}
	return b.String()
}

// queryInventoryLedger 库存流水（最近 20 条）。
func (s *server) queryInventoryLedger(ctx context.Context, tenantID string) string {
	var total int64
	_ = s.api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM inventory_ledger WHERE tenant_id=$1`, tenantID).Scan(&total)
	var b strings.Builder
	fmt.Fprintf(&b, "实时数据：库存台账流水（共 %d 条，最近 20 条，本厂范围）\n", total)
	b.WriteString("| 类型 | 来源 | 数量变动 | 发生时间 |\n|---|---|---|---|\n")
	rows, err := s.api.DBW.Query(ctx, `SELECT inventory_type, source_type, qty_delta, occurred_at FROM inventory_ledger WHERE tenant_id=$1 ORDER BY occurred_at DESC LIMIT 20`, tenantID)
	if err != nil {
		return b.String()
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var itype, source string
		var delta float64
		var at int64
		if err := rows.Scan(&itype, &source, &delta, &at); err != nil {
			break
		}
		fmt.Fprintf(&b, "| %s | %s | %g | %s |\n", itype, source, delta, fmtMicros(at))
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无库存流水） | | | |\n")
	}
	return b.String()
}

// queryMarkers 唛架。
func (s *server) queryMarkers(ctx context.Context, tenantID string) string {
	var total int64
	_ = s.api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM marker WHERE tenant_id=$1`, tenantID).Scan(&total)
	var b strings.Builder
	fmt.Fprintf(&b, "实时数据：唛架（共 %d 条，最近 20 条，本厂范围）\n", total)
	b.WriteString("| 唛架号 | 产品 | 颜色 | 裁剪数量 | 唛架日期 |\n|---|---|---|---|---|\n")
	rows, err := s.api.DBW.Query(ctx, `SELECT marker_no, product_name, color, cut_qty, marker_date FROM marker WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 20`, tenantID)
	if err != nil {
		return b.String()
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var no, product, color, date string
		var cutQty int64
		if err := rows.Scan(&no, &product, &color, &cutQty, &date); err != nil {
			break
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %d | %s |\n", no, product, color, cutQty, date)
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无唛架） | | | | |\n")
	}
	return b.String()
}

// queryProcessInspections 线检（过程巡检）。
func (s *server) queryProcessInspections(ctx context.Context, tenantID string) string {
	var total int64
	_ = s.api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM process_inspection WHERE tenant_id=$1`, tenantID).Scan(&total)
	var b strings.Builder
	fmt.Fprintf(&b, "实时数据：线检记录（共 %d 条，最近 20 条，本厂范围）\n", total)
	b.WriteString("| 巡检单号 | 工序 | 受检数 | 合格 | 返工 | 报废 | 状态 |\n|---|---|---|---|---|---|---|\n")
	rows, err := s.api.DBW.Query(ctx, `SELECT inspection_no, process_name, inspected_qty, passed_qty, rework_qty, scrapped_qty, status
		FROM process_inspection WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 20`, tenantID)
	if err != nil {
		return b.String()
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var no, proc, status string
		var inspected, passed, rework, scrapped int64
		if err := rows.Scan(&no, &proc, &inspected, &passed, &rework, &scrapped, &status); err != nil {
			break
		}
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %d | %d | %s |\n", no, proc, inspected, passed, rework, scrapped, status)
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无线检记录） | | | | | | |\n")
	}
	return b.String()
}

// queryOutsource 外协订单。
func (s *server) queryOutsource(ctx context.Context, tenantID string) string {
	var total int64
	_ = s.api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM outsourcing_order WHERE tenant_id=$1`, tenantID).Scan(&total)
	var b strings.Builder
	fmt.Fprintf(&b, "实时数据：外协订单（共 %d 条，最近 20 条，本厂范围）\n", total)
	b.WriteString("| 外协单号 | 范围 | 计价 | 数量 | 状态 | 约定交期 |\n|---|---|---|---|---|---|\n")
	rows, err := s.api.DBW.Query(ctx, `SELECT order_no, scope_type, pricing_type, total_qty, status, COALESCE(agreed_due_date,'')
		FROM outsourcing_order WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 20`, tenantID)
	if err != nil {
		return b.String()
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var no, scope, pricing, status, due string
		var qty float64
		if err := rows.Scan(&no, &scope, &pricing, &qty, &status, &due); err != nil {
			break
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %g | %s | %s |\n", no, scope, pricing, qty, status, orDash(due))
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无外协订单） | | | | | |\n")
	}
	return b.String()
}

// queryProducts 产品资料。
func (s *server) queryProducts(ctx context.Context, tenantID string) string {
	var total int64
	_ = s.api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM product WHERE tenant_id=$1`, tenantID).Scan(&total)
	var b strings.Builder
	fmt.Fprintf(&b, "实时数据：产品资料（共 %d 条，最近 20 条，本厂范围）\n| 产品编码 | 名称 | 规格 | 状态 |\n|---|---|---|---|\n", total)
	rows, err := s.api.DBW.Query(ctx, `SELECT product_code, name, COALESCE(spec,''), status FROM product WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 20`, tenantID)
	if err != nil {
		return b.String()
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var code, name, spec, status string
		if err := rows.Scan(&code, &name, &spec, &status); err != nil {
			break
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", code, name, orDash(spec), status)
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无产品） | | | |\n")
	}
	return b.String()
}

// queryCustomers 客户资料。
func (s *server) queryCustomers(ctx context.Context, tenantID string) string {
	var total int64
	_ = s.api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM customer WHERE tenant_id=$1`, tenantID).Scan(&total)
	var b strings.Builder
	fmt.Fprintf(&b, "实时数据：客户资料（共 %d 条，最近 20 条，本厂范围）\n| 客户编码 | 客户名称 | 联系人 | 状态 |\n|---|---|---|---|\n", total)
	rows, err := s.api.DBW.Query(ctx, `SELECT code, name, COALESCE(contact_name,''), status FROM customer WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 20`, tenantID)
	if err != nil {
		return b.String()
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var code, name, contact, status string
		if err := rows.Scan(&code, &name, &contact, &status); err != nil {
			break
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", code, name, orDash(contact), status)
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无客户） | | | |\n")
	}
	return b.String()
}

// queryEmployees 员工资料（不返回手机号、身份证等敏感字段）。
func (s *server) queryEmployees(ctx context.Context, tenantID string) string {
	var total int64
	_ = s.api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM employee WHERE tenant_id=$1`, tenantID).Scan(&total)
	var b strings.Builder
	fmt.Fprintf(&b, "实时数据：员工资料（共 %d 人，最近 20 人，本厂范围）\n| 工号 | 姓名 | 岗位 | 状态 |\n|---|---|---|---|\n", total)
	rows, err := s.api.DBW.Query(ctx, `SELECT employee_no, name, COALESCE(position,''), status FROM employee WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 20`, tenantID)
	if err != nil {
		return b.String()
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var no, name, position, status string
		if err := rows.Scan(&no, &name, &position, &status); err != nil {
			break
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", no, name, orDash(position), status)
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无员工） | | | |\n")
	}
	return b.String()
}

// queryAccounts 登录账号与角色（不返回口令哈希等敏感信息）。
func (s *server) queryAccounts(ctx context.Context, tenantID string) string {
	var roles []string
	if rows, err := s.api.DBW.Query(ctx, `SELECT name FROM role WHERE tenant_id=$1 ORDER BY name LIMIT 20`, tenantID); err == nil {
		for rows.Next() {
			var name string
			if rows.Scan(&name) == nil {
				roles = append(roles, name)
			}
		}
		rows.Close()
	}
	var users int64
	_ = s.api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM user_account WHERE tenant_id=$1`, tenantID).Scan(&users)
	var b strings.Builder
	fmt.Fprintf(&b, "实时数据：本厂登录账号 %d 个；角色 %d 个：%s\n", users, len(roles), orDash(strings.Join(roles, "、")))
	rows, err := s.api.DBW.Query(ctx, `SELECT login_name, status, COALESCE(last_login_at,0) FROM user_account WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 20`, tenantID)
	if err != nil {
		return b.String()
	}
	defer rows.Close()
	b.WriteString("\n| 登录名 | 状态 | 最近登录 |\n|---|---|---|\n")
	n := 0
	for rows.Next() {
		var login, status string
		var last int64
		if err := rows.Scan(&login, &status, &last); err != nil {
			break
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n", login, status, fmtMicros(last))
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无账号） | | |\n")
	}
	return b.String()
}

// queryCuttingSheets 裁床单按状态统计 + 未完成（草稿/已保存）明细。
func (s *server) queryCuttingSheets(ctx context.Context, tenantID, q string) string {
	var b strings.Builder
	counts := map[string]int64{}
	rows, err := s.api.DBW.Query(ctx, `SELECT status, COUNT(*) FROM cutting_sheet WHERE tenant_id=$1 GROUP BY status`, tenantID)
	if err == nil {
		for rows.Next() {
			var st string
			var n int64
			if err := rows.Scan(&st, &n); err == nil {
				counts[st] = n
			}
		}
		rows.Close()
	}
	total := counts["draft"] + counts["saved"] + counts["published"] + counts["cancelled"]
	unfinished := counts["draft"] + counts["saved"]
	b.WriteString("实时数据：裁床单状态统计（本厂范围）\n")
	fmt.Fprintf(&b, "- 未完成（草稿 + 已保存）：%d 张（草稿 %d、已保存 %d）\n", unfinished, counts["draft"], counts["saved"])
	fmt.Fprintf(&b, "- 已发布：%d 张；已作废：%d 张；合计：%d 张\n", counts["published"], counts["cancelled"], total)

	listSQL := `SELECT s.cutting_no, s.status, s.scene_type, s.cutting_date, COALESCE(s.total_qty,0)
		FROM cutting_sheet s WHERE s.tenant_id=$1`
	if containsAny(q, "未完成", "没完成", "没有完成", "待处理", "未发布") {
		listSQL += ` AND s.status IN ('draft','saved')`
	}
	listSQL += ` ORDER BY s.cutting_date DESC LIMIT 20`
	lrows, err := s.api.DBW.Query(ctx, listSQL, tenantID)
	if err != nil {
		return b.String()
	}
	defer lrows.Close()
	b.WriteString("\n实时数据：裁床单明细（最近 20 条）\n")
	b.WriteString("| 裁床单号 | 状态 | 场景 | 裁床日期 | 数量 |\n|---|---|---|---|---|\n")
	n := 0
	for lrows.Next() {
		var no, st, scene string
		var date, qty int64
		if err := lrows.Scan(&no, &st, &scene, &date, &qty); err != nil {
			break
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %d |\n", no, cuttingStatusLabel(st), scene, fmtMicros(date), qty)
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无裁床单） | | | | |\n")
	}
	return b.String()
}

func cuttingStatusLabel(s string) string {
	switch s {
	case "draft":
		return "草稿"
	case "saved":
		return "已保存"
	case "published":
		return "已发布"
	case "cancelled":
		return "已作废"
	}
	return s
}

// queryWorkOrders 生产工单状态统计与列表（可按未完成筛选）。
func (s *server) queryWorkOrders(ctx context.Context, tenantID, q string) string {
	var b strings.Builder
	counts := map[string]int64{}
	rows, err := s.api.DBW.Query(ctx, `SELECT status, COUNT(*) FROM work_order WHERE tenant_id=$1 GROUP BY status`, tenantID)
	if err == nil {
		for rows.Next() {
			var st string
			var n int64
			if err := rows.Scan(&st, &n); err == nil {
				counts[st] = n
			}
		}
		rows.Close()
	}
	type stLabel struct{ key, label string }
	order := []stLabel{{"draft", "草稿"}, {"pending_release", "待下发"}, {"in_production", "生产中"}, {"paused", "已暂停"}, {"completed", "已完成"}, {"cancelled", "已取消"}}
	b.WriteString("实时数据：生产工单状态统计（本厂范围）\n")
	for _, o := range order {
		fmt.Fprintf(&b, "- %s：%d\n", o.label, counts[o.key])
	}
	sqlText := `SELECT wo.work_order_code, wo.status, wo.planned_product_qty, COALESCE(p.project_code,'')
		FROM work_order wo LEFT JOIN project p ON p.tenant_id=wo.tenant_id AND p.id=wo.project_id
		WHERE wo.tenant_id=$1`
	if containsAny(q, "未完成", "没完成", "没有完成", "待下发", "进行中", "未发") {
		sqlText += ` AND wo.status IN ('draft','pending_release','in_production','paused')`
	}
	sqlText += ` ORDER BY wo.created_at DESC LIMIT 20`
	lrows, err := s.api.DBW.Query(ctx, sqlText, tenantID)
	if err != nil {
		return b.String()
	}
	defer lrows.Close()
	b.WriteString("\n实时数据：生产工单明细（最近 20 条）\n")
	b.WriteString("| 工单号 | 订单号 | 计划数量 | 状态 |\n|---|---|---|---|\n")
	n := 0
	for lrows.Next() {
		var code, st, projectCode string
		var qty int64
		if err := lrows.Scan(&code, &st, &qty, &projectCode); err != nil {
			break
		}
		fmt.Fprintf(&b, "| %s | %s | %d | %s |\n", code, orDash(projectCode), qty, woStatusLabel(st))
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无工单） | | | |\n")
	}
	return b.String()
}

func woStatusLabel(s string) string {
	switch s {
	case "draft":
		return "草稿"
	case "pending_release":
		return "待下发"
	case "in_production":
		return "生产中"
	case "paused":
		return "已暂停"
	case "completed":
		return "已完成"
	case "cancelled":
		return "已取消"
	}
	return s
}

// denyText 意图命中但当前账号缺少权限时的明确提示（不泄露任何数据）。
func denyText(what, perm string) string {
	return "权限不足：当前登录账号没有权限" + what + "（需要 `" + perm + "`）。请管理员在「用户角色权限」中勾选后重试。"
}

// queryTasks 待派工/进行中的生产任务（最近 20 条）。
func (s *server) queryTasks(ctx context.Context, tenantID string) string {
	rows, err := s.api.DBW.Query(ctx, `
		SELECT t.id, COALESCE(wo.work_order_code,''), COALESCE(t.process_code,''), COALESCE(t.process_name,''),
		       t.planned_qty, t.reported_qty, t.status, COALESCE(e.name,'')
		FROM production_task t
		LEFT JOIN work_order wo ON wo.tenant_id=t.tenant_id AND wo.id=t.work_order_id
		LEFT JOIN employee e ON e.tenant_id=t.tenant_id AND e.id=t.employee_id
		WHERE t.tenant_id=$1
		ORDER BY t.updated_at DESC
		LIMIT 20`, tenantID)
	if err != nil {
		return ""
	}
	defer rows.Close()
	var b strings.Builder
	b.WriteString("实时数据：当前账号可见的生产任务（最近 20 条，本厂范围）\n")
	b.WriteString("| 工单 | 工序 | 计划数 | 已报工 | 状态 | 负责人 |\n|---|---|---|---|---|---|\n")
	n := 0
	for rows.Next() {
		var id, woCode, procCode, procName, status, emp string
		var planned, reported int64
		if err := rows.Scan(&id, &woCode, &procCode, &procName, &planned, &reported, &status, &emp); err != nil {
			break
		}
		proc := procName
		if proc == "" {
			proc = procCode
		}
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %s | %s |\n", orDash(woCode), orDash(proc), planned, reported, taskStatusLabel(status), orDash(emp))
		n++
	}
	if n == 0 {
		b.WriteString("| （暂无任务） | | | | | |\n")
	}
	return b.String()
}

func taskStatusLabel(s string) string {
	switch s {
	case "unassigned":
		return "待派工"
	case "assigned":
		return "已派工"
	case "in_progress":
		return "进行中"
	case "paused":
		return "已暂停"
	case "completed":
		return "已完成"
	case "cancelled":
		return "已取消"
	}
	return s
}

// queryRework 最近的返工单与复检历史（当前账号可见，本厂范围）。
func (s *server) queryRework(ctx context.Context, tenantID string) string {
	var b strings.Builder
	rows, err := s.api.DBW.Query(ctx, `
		SELECT rw.rework_no, COALESCE(rw.kind,'rework'), COALESCE(rw.process_name,''), COALESCE(rw.reason,''),
		       rw.qty, rw.status, COALESCE(e.name,''), rw.created_at
		FROM rework_order rw
		LEFT JOIN employee e ON e.tenant_id=rw.tenant_id AND e.id=rw.employee_id
		WHERE rw.tenant_id=$1
		ORDER BY rw.created_at DESC
		LIMIT 20`, tenantID)
	if err == nil {
		defer rows.Close()
		b.WriteString("实时数据：当前账号可见的返工单（最近 20 条，本厂范围）\n")
		b.WriteString("| 返工单号 | 类型 | 工序 | 原因 | 数量 | 状态 | 返工人 | 创建时间 |\n|---|---|---|---|---|---|---|---|\n")
		n := 0
		for rows.Next() {
			var no, kind, proc, reason, status, emp string
			var qty int64
			var created int64
			if err := rows.Scan(&no, &kind, &proc, &reason, &qty, &status, &emp, &created); err != nil {
				break
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %d | %s | %s | %s |\n",
				no, kindLabel(kind), orDash(proc), orDash(reason), qty, reworkStatusLabel(status), orDash(emp), fmtMicros(created))
			n++
		}
		if n == 0 {
			b.WriteString("| （暂无返工单） | | | | | | | |\n")
		}
	}
	// 复检历史
	hrows, err := s.api.DBW.Query(ctx, `
		SELECT COALESCE(rw.rework_no,''), ri.inspected_qty, ri.passed_qty, ri.rework_qty, ri.scrapped_qty, ri.created_at
		FROM reinspection ri
		LEFT JOIN rework_order rw ON rw.tenant_id=ri.tenant_id AND rw.id=ri.rework_order_id
		WHERE ri.tenant_id=$1
		ORDER BY ri.created_at DESC
		LIMIT 20`, tenantID)
	if err == nil {
		defer hrows.Close()
		b.WriteString("\n实时数据：复检历史（最近 20 条）\n")
		b.WriteString("| 返工单号 | 复检数 | 合格 | 再返工 | 报废 | 复检时间 |\n|---|---|---|---|---|---|\n")
		n := 0
		for hrows.Next() {
			var no string
			var inspected, passed, rework, scrapped, created int64
			if err := hrows.Scan(&no, &inspected, &passed, &rework, &scrapped, &created); err != nil {
				break
			}
			fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %s |\n", orDash(no), inspected, passed, rework, scrapped, fmtMicros(created))
			n++
		}
		if n == 0 {
			b.WriteString("| （暂无复检记录） | | | | | |\n")
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return b.String()
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func kindLabel(k string) string {
	if k == "remake" {
		return "补做"
	}
	return "返工"
}

func reworkStatusLabel(s string) string {
	switch s {
	case "pending":
		return "待派工"
	case "assigned":
		return "已派工"
	case "reported":
		return "已报工"
	case "completed":
		return "已完成"
	case "cancelled":
		return "已取消"
	}
	return s
}

// fmtMicros 把微秒时间戳格式化为 yyyy-MM-dd HH:mm（本地时区）。
func fmtMicros(us int64) string {
	if us <= 0 {
		return "—"
	}
	return time.UnixMicro(us).Format("2006-01-02 15:04")
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// queryProjects 最近 20 个项目（订单）的关键字段。
func (s *server) queryProjects(ctx context.Context, tenantID string) string {
	rows, err := s.api.DBW.Query(ctx, `
		SELECT p.project_code, COALESCE(pr.product_name,''), COALESCE(c.customer_name,''),
		       p.order_qty, p.status, COALESCE(p.required_delivery_date,'')
		FROM project p
		LEFT JOIN product pr ON pr.tenant_id=p.tenant_id AND pr.id=p.product_id
		LEFT JOIN customer c ON c.tenant_id=p.tenant_id AND c.id=p.customer_id
		WHERE p.tenant_id=$1
		ORDER BY p.created_at DESC
		LIMIT 20`, tenantID)
	if err != nil {
		return ""
	}
	defer rows.Close()
	var b strings.Builder
	b.WriteString("实时数据：当前账号可见的最近订单（已按本厂范围过滤，最多 20 条）\n")
	b.WriteString("| 订单号 | 产品 | 客户 | 数量 | 状态 | 货期 |\n|---|---|---|---|---|---|\n")
	n := 0
	for rows.Next() {
		var code, product, customer, status, delivery string
		var qty int64
		if err := rows.Scan(&code, &product, &customer, &qty, &status, &delivery); err != nil {
			return ""
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %d | %s | %s |\n", code, product, customer, qty, statusLabel(status), delivery)
		n++
	}
	if n == 0 {
		return "实时数据：当前账号在本厂范围内没有订单记录。"
	}
	return b.String()
}

// queryTodo 待办统计（待下发工单、生产中工单等）。
func (s *server) queryTodo(ctx context.Context, tenantID string) string {
	counts := map[string]int64{}
	queries := map[string]string{
		"待下发工单":  "SELECT COUNT(*) FROM work_order WHERE tenant_id=$1 AND status='pending_release'",
		"生产中工单":  "SELECT COUNT(*) FROM work_order WHERE tenant_id=$1 AND status='in_production'",
		"待派工任务":  "SELECT COUNT(*) FROM production_task WHERE tenant_id=$1 AND status='unassigned'",
	}
	for label, sqlText := range queries {
		var n int64
		if err := s.api.DBW.QueryRow(ctx, sqlText, tenantID).Scan(&n); err == nil {
			counts[label] = n
		}
	}
	if len(counts) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("实时数据：当前账号的待办统计（本厂范围）\n")
	for _, label := range []string{"待下发工单", "生产中工单", "待派工任务"} {
		if n, ok := counts[label]; ok {
			fmt.Fprintf(&b, "- %s：%d\n", label, n)
		}
	}
	return b.String()
}

// statusLabel 订单状态中文化（仅常用取值）。
func statusLabel(s string) string {
	switch s {
	case "draft":
		return "草稿"
	case "confirmed":
		return "已确认"
	case "in_production":
		return "生产中"
	case "completed":
		return "已完成"
	case "cancelled":
		return "已取消"
	}
	return s
}
