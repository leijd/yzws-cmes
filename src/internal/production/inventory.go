package production

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

// registerInventory 提供库存汇总与出入库台账查询。库存流水只追加，汇总按流水实时计算。
func registerInventory(api *httpapi.API) {
	api.Handle("GET /api/v1/inventory/summary", "inventory:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		inventoryType := r.URL.Query().Get("inventory_type")
		if inventoryType == "" {
			inventoryType = "material"
		}
		if inventoryType == "finished" {
			return finishedInventorySummary(api, w, r, p)
		}
		if inventoryType != "material" {
			return httpapi.Error(http.StatusBadRequest, "UNSUPPORTED_INVENTORY_TYPE", "库存类型只支持 material / finished")
		}
		rows, err := api.DB.Query(r.Context(), `SELECT il.material_id,m.code,m.name,COALESCE(m.specification,''),m.unit,m.safety_stock::text,
			il.warehouse_id,w.code,w.name,SUM(il.qty_delta)::text
			FROM inventory_ledger il
			JOIN material m ON m.tenant_id=il.tenant_id AND m.id=il.material_id
			JOIN warehouse w ON w.tenant_id=il.tenant_id AND w.id=il.warehouse_id
			WHERE il.tenant_id=$1 AND il.inventory_type='material'
			GROUP BY il.material_id,m.code,m.name,m.specification,m.unit,m.safety_stock,il.warehouse_id,w.code,w.name
			ORDER BY m.code,w.code`, p.TenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		alertCount := 0
		for rows.Next() {
			var materialID, materialCode, materialName, specification, unit, safetyText, warehouseID, warehouseCode, warehouseName, qty string
			if err := rows.Scan(&materialID, &materialCode, &materialName, &specification, &unit, &safetyText, &warehouseID, &warehouseCode, &warehouseName, &qty); err != nil {
				return err
			}
			stock, _ := decimal.NewFromString(qty)
			safety, _ := decimal.NewFromString(safetyText)
			alertStatus := "normal"
			shortage := "0"
			if stock.LessThanOrEqual(decimal.Zero) {
				alertStatus = "out_of_stock"
				shortage = safety.Sub(stock).StringFixed(6)
				alertCount++
			} else if safety.GreaterThan(decimal.Zero) && stock.LessThanOrEqual(safety) {
				alertStatus = "low"
				shortage = safety.Sub(stock).StringFixed(6)
				alertCount++
			}
			items = append(items, map[string]any{
				"material_id": materialID, "material_code": materialCode, "material_name": materialName,
				"specification": specification, "unit": unit, "safety_stock": safetyText,
				"warehouse_id": warehouseID, "warehouse_code": warehouseCode, "warehouse_name": warehouseName,
				"qty": qty, "shortage": shortage, "alert_status": alertStatus,
			})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"items": items, "alert_count": alertCount})
	})
	/* 出入库台账：物料 / 成品库存流水查询（类型、仓库、关键字、日期范围、分页） */
	api.Handle("GET /api/v1/inventory/ledger", "inventory:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return inventoryLedger(api, w, r, p)
	})
	/* 台账流水详情：按来源回溯入库单/发货单/退货单，供台账“详细”按钮弹窗 */
	api.Handle("GET /api/v1/inventory/ledger/{id}/detail", "inventory:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return inventoryLedgerDetail(api, w, r, p)
	})
}

/* finishedInventorySummary 成品库存汇总：按 扎+仓库 实时汇总（含款号/品名/颜色/码数）。 */
func finishedInventorySummary(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	rows, err := api.DB.Query(r.Context(), `SELECT il.bundle_id,COALESCE(b.bundle_no,''),COALESCE(b.color,''),COALESCE(b.size,''),
		il.warehouse_id,COALESCE(w.code,''),COALESCE(w.name,''),SUM(il.qty_delta)::bigint,
		COALESCE(pj.style_no,''),COALESCE(NULLIF(pr.name,''),pj.product_name,'')
		FROM inventory_ledger il
		LEFT JOIN bundle b ON b.tenant_id=il.tenant_id AND b.id=il.bundle_id
		LEFT JOIN warehouse w ON w.tenant_id=il.tenant_id AND w.id=il.warehouse_id
		LEFT JOIN work_order wo ON wo.tenant_id=b.tenant_id AND wo.id=b.work_order_id
		LEFT JOIN project pj ON pj.tenant_id=wo.tenant_id AND pj.id=wo.project_id
		LEFT JOIN product pr ON pr.tenant_id=wo.tenant_id AND pr.id=wo.product_id
		WHERE il.tenant_id=$1 AND il.inventory_type='finished'
		GROUP BY il.bundle_id,b.bundle_no,b.color,b.size,il.warehouse_id,w.code,w.name,pj.style_no,pr.name,pj.product_name
		ORDER BY b.bundle_no,w.code`, p.TenantID)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var bundleID, bundleNo, color, size, warehouseID, warehouseCode, warehouseName, styleNo, productName string
		var qty int64
		if err := rows.Scan(&bundleID, &bundleNo, &color, &size, &warehouseID, &warehouseCode, &warehouseName, &qty, &styleNo, &productName); err != nil {
			return err
		}
		items = append(items, map[string]any{"bundle_id": bundleID, "bundle_no": bundleNo, "color": color, "size": size,
			"warehouse_id": warehouseID, "warehouse_code": warehouseCode, "warehouse_name": warehouseName,
			"qty": qty, "style_no": styleNo, "product_name": productName})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return httpapi.JSON(w, http.StatusOK, map[string]any{"items": items})
}

/* inventoryLedger 出入库台账：按库存类型查询流水，解析来源单号与业务类型。 */
func inventoryLedger(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	inventoryType := r.URL.Query().Get("inventory_type")
	if inventoryType == "" {
		inventoryType = "material"
	}
	if inventoryType != "material" && inventoryType != "finished" {
		return httpapi.Error(http.StatusBadRequest, "UNSUPPORTED_INVENTORY_TYPE", "库存类型只支持 material / finished")
	}
	keyword := strings.TrimSpace(r.URL.Query().Get("keyword"))
	warehouseID := strings.TrimSpace(r.URL.Query().Get("warehouse_id"))
	dateFrom, _ := strconv.ParseInt(r.URL.Query().Get("date_from"), 10, 64)
	dateTo, _ := strconv.ParseInt(r.URL.Query().Get("date_to"), 10, 64)
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	if pageSize < 1 || pageSize > 200 {
		pageSize = 50
	}
	/* 来源单号解析：入库/出库/冲销/退货分别回溯源单据 */
	docNoExpr := `CASE
		WHEN il.source_type IN ('material_receipt_line','material_receipt_line_reversal') THEN (SELECT r.receipt_no FROM material_receipt_line x JOIN material_receipt r ON r.tenant_id=x.tenant_id AND r.id=x.receipt_id WHERE x.tenant_id=il.tenant_id AND x.id=il.source_id)
		WHEN il.source_type IN ('material_issue_line','material_issue_reversal') THEN COALESCE(
			(SELECT i.issue_no FROM material_issue_line x JOIN material_issue i ON i.tenant_id=x.tenant_id AND i.id=x.issue_id WHERE x.tenant_id=il.tenant_id AND x.id=il.source_id),
			(SELECT i.issue_no FROM material_issue i WHERE i.tenant_id=il.tenant_id AND i.id=il.source_id))
		WHEN il.source_type IN ('finished_receipt_line','finished_receipt_line_reversal') THEN (SELECT r.receipt_no FROM finished_receipt_line x JOIN finished_receipt r ON r.tenant_id=x.tenant_id AND r.id=x.receipt_id WHERE x.tenant_id=il.tenant_id AND x.id=il.source_id)
		WHEN il.source_type='shipment_line' THEN (SELECT s.shipment_no FROM shipment_line x JOIN shipment s ON s.tenant_id=x.tenant_id AND s.id=x.shipment_id WHERE x.tenant_id=il.tenant_id AND x.id=il.source_id)
		WHEN il.source_type='shipment_return' THEN (SELECT sr.return_no FROM shipment_return sr WHERE sr.tenant_id=il.tenant_id AND sr.id=il.source_id)
		ELSE '' END`
	query := `SELECT * FROM (
		SELECT il.id,il.occurred_at,il.source_type,il.qty_delta::text,il.warehouse_id,COALESCE(w.name,'') AS warehouse_name,
			COALESCE(m.code,'') AS material_code,COALESCE(m.name,'') AS material_name,COALESCE(m.specification,'') AS specification,COALESCE(m.unit,'') AS unit,
			COALESCE(b.bundle_no,'') AS bundle_no,COALESCE(b.color,'') AS color,COALESCE(b.size,'') AS size,
			COALESCE(pj.style_no,'') AS style_no,COALESCE(NULLIF(pr.name,''),pj.product_name,'') AS product_name,
			` + docNoExpr + ` AS doc_no
		FROM inventory_ledger il
		LEFT JOIN warehouse w ON w.tenant_id=il.tenant_id AND w.id=il.warehouse_id
		LEFT JOIN material m ON m.tenant_id=il.tenant_id AND m.id=il.material_id
		LEFT JOIN bundle b ON b.tenant_id=il.tenant_id AND b.id=il.bundle_id
		LEFT JOIN work_order wo ON wo.tenant_id=b.tenant_id AND wo.id=b.work_order_id
		LEFT JOIN project pj ON pj.tenant_id=wo.tenant_id AND pj.id=wo.project_id
		LEFT JOIN product pr ON pr.tenant_id=wo.tenant_id AND pr.id=wo.product_id
		WHERE il.tenant_id=$1 AND il.inventory_type=$2
	) t
	WHERE ($3='' OR t.doc_no ILIKE '%'||$3||'%' OR t.material_name ILIKE '%'||$3||'%' OR t.material_code ILIKE '%'||$3||'%' OR t.bundle_no ILIKE '%'||$3||'%' OR t.style_no ILIKE '%'||$3||'%')
		AND ($4='' OR t.warehouse_id=$4)
		AND ($5=0 OR t.occurred_at>=$5)
		AND ($6=0 OR t.occurred_at<=$6)
	ORDER BY t.occurred_at DESC,t.id DESC
	LIMIT $7 OFFSET $8`
	rows, err := api.DB.Query(r.Context(), query, p.TenantID, inventoryType, keyword, warehouseID, dateFrom, dateTo, pageSize+1, (page-1)*pageSize)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id, sourceType, qty, warehouseID, warehouseName, materialCode, materialName, specification, unit, bundleNo, color, size, styleNo, productName, docNo string
		var occurredAt int64
		if err := rows.Scan(&id, &occurredAt, &sourceType, &qty, &warehouseID, &warehouseName, &materialCode, &materialName, &specification, &unit, &bundleNo, &color, &size, &styleNo, &productName, &docNo); err != nil {
			return err
		}
		items = append(items, map[string]any{"id": id, "occurred_at": occurredAt, "source_type": sourceType, "biz_type": ledgerBizType(sourceType),
			"qty": qty, "warehouse_id": warehouseID, "warehouse_name": warehouseName,
			"material_code": materialCode, "material_name": materialName, "specification": specification, "unit": unit,
			"bundle_no": bundleNo, "color": color, "size": size, "style_no": styleNo, "product_name": productName, "doc_no": docNo})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	hasMore := len(items) > pageSize
	if hasMore {
		items = items[:pageSize]
	}
	return httpapi.JSON(w, http.StatusOK, map[string]any{"items": items, "has_more": hasMore, "page": page})
}

/* ledgerBizType 库存流水业务类型（台账显示用）。 */
func ledgerBizType(sourceType string) string {
	switch sourceType {
	case "material_receipt_line":
		return "物料入库"
	case "material_receipt_line_reversal":
		return "入库冲销"
	case "material_issue_line":
		return "物料出库"
	case "material_issue_reversal":
		return "出库作废回补"
	case "finished_receipt_line":
		return "成品入库"
	case "finished_receipt_line_reversal":
		return "入库作废回补"
	case "shipment_line":
		return "发货出库"
	case "shipment_return":
		return "退货入库"
	default:
		return sourceType
	}
}

/* inventoryLedgerDetail 台账详情：以流水 source_type/source_id 回溯原始业务单据。 */
func inventoryLedgerDetail(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	type detailField struct {
		Label string `json:"label"`
		Value any    `json:"value"`
	}
	var sourceType, sourceID, qty, warehouseID, warehouseName, bundleNo, color, size, styleNo, productName string
	var occurredAt int64
	if err := api.DB.QueryRow(r.Context(), `SELECT il.source_type,il.source_id,il.qty_delta::text,il.occurred_at,
		COALESCE(il.warehouse_id,''),COALESCE(w.name,''),COALESCE(b.bundle_no,''),COALESCE(b.color,''),COALESCE(b.size,''),
		COALESCE(pj.style_no,''),COALESCE(NULLIF(pr.name,''),pj.product_name,'')
		FROM inventory_ledger il
		LEFT JOIN warehouse w ON w.tenant_id=il.tenant_id AND w.id=il.warehouse_id
		LEFT JOIN bundle b ON b.tenant_id=il.tenant_id AND b.id=il.bundle_id
		LEFT JOIN work_order wo ON wo.tenant_id=b.tenant_id AND wo.id=b.work_order_id
		LEFT JOIN project pj ON pj.tenant_id=wo.tenant_id AND pj.id=wo.project_id
		LEFT JOIN product pr ON pr.tenant_id=wo.tenant_id AND pr.id=wo.product_id
		WHERE il.tenant_id=$1 AND il.id=$2`, p.TenantID, r.PathValue("id")).Scan(
		&sourceType, &sourceID, &qty, &occurredAt, &warehouseID, &warehouseName, &bundleNo, &color, &size, &styleNo, &productName); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "台账记录不存在")
		}
		return err
	}
	ledger := map[string]any{
		"id": r.PathValue("id"), "source_type": sourceType, "source_id": sourceID,
		"biz_type": ledgerBizType(sourceType), "qty": qty, "occurred_at": occurredAt,
		"warehouse_id": warehouseID, "warehouse_name": warehouseName,
		"bundle_no": bundleNo, "color": color, "size": size, "style_no": styleNo, "product_name": productName,
	}
	docType := "库存流水"
	docNo := ""
	fields := []detailField{}
	lines := []map[string]any{}
	switch sourceType {
	case "finished_receipt_line", "finished_receipt_line_reversal":
		var receiptID, receiptNo, status, receiptWarehouseID, receiptWarehouseName, lineID, lineBundleID, lineBundleNo, inspectionID, inspectionNo, lineColor, lineSize string
		var cuttingNo, productName, styleNo, styleName string
		var receiptDate, createdAt, lineQty, available int64
		if err := api.DB.QueryRow(r.Context(), `SELECT fr.id,fr.receipt_no,fr.status,COALESCE(fr.warehouse_id,''),COALESCE(w.name,''),
			fr.receipt_date,fr.created_at,l.id,l.bundle_id,COALESCE(b.bundle_no,''),l.inspection_id,COALESCE(fi.inspection_no,''),l.color,l.size,l.qty,l.available_snapshot,
			COALESCE(co.cutting_no,''),COALESCE(NULLIF(pr.name,''),pj.product_name,''),COALESCE(pj.style_no,''),COALESCE(pj.style_name,'')
			FROM finished_receipt_line l
			JOIN finished_receipt fr ON fr.tenant_id=l.tenant_id AND fr.id=l.receipt_id
			LEFT JOIN warehouse w ON w.tenant_id=fr.tenant_id AND w.id=fr.warehouse_id
			LEFT JOIN bundle b ON b.tenant_id=l.tenant_id AND b.id=l.bundle_id
			LEFT JOIN final_inspection fi ON fi.tenant_id=l.tenant_id AND fi.id=l.inspection_id
			LEFT JOIN work_order wo ON wo.tenant_id=l.tenant_id AND wo.id=b.work_order_id
			LEFT JOIN project pj ON pj.tenant_id=wo.tenant_id AND pj.id=wo.project_id
			LEFT JOIN product pr ON pr.tenant_id=wo.tenant_id AND pr.id=wo.product_id
			LEFT JOIN cutting_detail cd ON cd.tenant_id=l.tenant_id AND cd.id=b.cutting_detail_id
			LEFT JOIN cutting_order co ON co.tenant_id=cd.tenant_id AND co.id=cd.cutting_order_id
			WHERE l.tenant_id=$1 AND l.id=$2`, p.TenantID, sourceID).Scan(
			&receiptID, &receiptNo, &status, &receiptWarehouseID, &receiptWarehouseName, &receiptDate, &createdAt,
			&lineID, &lineBundleID, &lineBundleNo, &inspectionID, &inspectionNo, &lineColor, &lineSize, &lineQty, &available,
			&cuttingNo, &productName, &styleNo, &styleName); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "关联入库单不存在")
			}
			return err
		}
		docType = "成品入库单"
		docNo = receiptNo
		fields = []detailField{
			{Label: "入库单号", Value: receiptNo}, {Label: "状态", Value: status},
			{Label: "入库日期", Value: receiptDate}, {Label: "仓库", Value: receiptWarehouseName},
			{Label: "创建时间", Value: createdAt},
		}
		lines = append(lines, map[string]any{"id": lineID, "bundle_id": lineBundleID, "bundle_no": lineBundleNo,
			"cutting_no": cuttingNo, "product_name": productName, "style_no": styleNo, "style_name": styleName,
			"inspection_id": inspectionID, "inspection_no": inspectionNo, "color": lineColor, "size": lineSize,
			"qty": lineQty, "available_snapshot": available})
	case "shipment_line":
		var shipmentID, shipmentNo, status, projectCode, customer, lineID, workOrderID, workOrderCode, lineBundleID, lineBundleNo, lineColor, lineSize string
		var cuttingNo, productName, styleNo, styleName string
		var shipmentDate, createdAt, lineQty int64
		if err := api.DB.QueryRow(r.Context(), `SELECT s.id,s.shipment_no,s.status,COALESCE(pj.project_code,''),COALESCE(c.name,''),
			s.shipment_date,s.created_at,l.id,l.work_order_id,COALESCE(wo.work_order_code,''),l.bundle_id,COALESCE(b.bundle_no,''),l.color,l.size,l.qty,
			COALESCE(co.cutting_no,''),COALESCE(NULLIF(pr.name,''),pj.product_name,''),COALESCE(pj.style_no,''),COALESCE(pj.style_name,'')
			FROM shipment_line l
			JOIN shipment s ON s.tenant_id=l.tenant_id AND s.id=l.shipment_id
			LEFT JOIN project pj ON pj.tenant_id=s.tenant_id AND pj.id=s.project_id
			LEFT JOIN customer c ON c.tenant_id=s.tenant_id AND c.id=s.customer_id
			LEFT JOIN work_order wo ON wo.tenant_id=l.tenant_id AND wo.id=l.work_order_id
			LEFT JOIN bundle b ON b.tenant_id=l.tenant_id AND b.id=l.bundle_id
			LEFT JOIN product pr ON pr.tenant_id=wo.tenant_id AND pr.id=wo.product_id
			LEFT JOIN cutting_detail cd ON cd.tenant_id=l.tenant_id AND cd.id=b.cutting_detail_id
			LEFT JOIN cutting_order co ON co.tenant_id=cd.tenant_id AND co.id=cd.cutting_order_id
			WHERE l.tenant_id=$1 AND l.id=$2`, p.TenantID, sourceID).Scan(
			&shipmentID, &shipmentNo, &status, &projectCode, &customer, &shipmentDate, &createdAt,
			&lineID, &workOrderID, &workOrderCode, &lineBundleID, &lineBundleNo, &lineColor, &lineSize, &lineQty,
			&cuttingNo, &productName, &styleNo, &styleName); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "关联发货单不存在")
			}
			return err
		}
		docType = "发货单"
		docNo = shipmentNo
		fields = []detailField{
			{Label: "发货单号", Value: shipmentNo}, {Label: "状态", Value: status},
			{Label: "发货日期", Value: shipmentDate}, {Label: "项目", Value: projectCode},
			{Label: "客户", Value: customer}, {Label: "创建时间", Value: createdAt},
		}
		lines = append(lines, map[string]any{"id": lineID, "work_order_id": workOrderID, "work_order_code": workOrderCode,
			"bundle_id": lineBundleID, "bundle_no": lineBundleNo, "color": lineColor, "size": lineSize, "qty": lineQty,
			"cutting_no": cuttingNo, "product_name": productName, "style_no": styleNo, "style_name": styleName})
	case "shipment_return":
		var returnNo, shipmentNo, status, reason, operatorName, projectCode, workOrderCode, lineBundleID, lineBundleNo, lineColor, lineSize string
		var qty, createdAt int64
		if err := api.DB.QueryRow(r.Context(), `SELECT sr.return_no,COALESCE(s.shipment_no,''),sr.status,sr.reason,COALESCE(e.name,''),
			COALESCE(pj.project_code,''),COALESCE(wo.work_order_code,''),sr.bundle_id,COALESCE(b.bundle_no,''),COALESCE(b.color,''),COALESCE(b.size,''),sr.qty,sr.created_at
			FROM shipment_return sr
			JOIN shipment s ON s.tenant_id=sr.tenant_id AND s.id=sr.shipment_id
			LEFT JOIN employee e ON e.tenant_id=sr.tenant_id AND e.id=sr.operator_employee_id
			LEFT JOIN project pj ON pj.tenant_id=sr.tenant_id AND pj.id=sr.project_id
			LEFT JOIN work_order wo ON wo.tenant_id=sr.tenant_id AND wo.id=sr.work_order_id
			LEFT JOIN bundle b ON b.tenant_id=sr.tenant_id AND b.id=sr.bundle_id
			WHERE sr.tenant_id=$1 AND sr.id=$2`, p.TenantID, sourceID).Scan(
			&returnNo, &shipmentNo, &status, &reason, &operatorName, &projectCode, &workOrderCode,
			&lineBundleID, &lineBundleNo, &lineColor, &lineSize, &qty, &createdAt); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "关联退货单不存在")
			}
			return err
		}
		docType = "出货退货单"
		docNo = returnNo
		fields = []detailField{
			{Label: "退货单号", Value: returnNo}, {Label: "原发货单", Value: shipmentNo}, {Label: "状态", Value: status},
			{Label: "项目", Value: projectCode}, {Label: "工单", Value: workOrderCode},
			{Label: "操作人", Value: operatorName}, {Label: "退货原因", Value: reason}, {Label: "创建时间", Value: createdAt},
		}
		lines = append(lines, map[string]any{"bundle_id": lineBundleID, "bundle_no": lineBundleNo,
			"color": lineColor, "size": lineSize, "qty": qty})
	}
	ledger["doc_no"] = docNo
	return httpapi.JSON(w, http.StatusOK, map[string]any{
		"ledger": ledger,
		"document": map[string]any{"type": docType, "no": docNo, "fields": fields, "lines": lines},
	})
}
