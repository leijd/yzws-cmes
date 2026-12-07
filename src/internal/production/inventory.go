package production

import (
	"net/http"
	"strconv"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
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
