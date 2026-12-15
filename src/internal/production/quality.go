package production

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/dualwrite"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/jackc/pgx/v5"
)

func registerQuality(api *httpapi.API) {
	api.Handle("GET /api/v1/bundles", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		rows, err := api.DB.Query(r.Context(), `SELECT b.id,b.work_order_id,COALESCE(wo.work_order_code,''),b.bundle_no,COALESCE(b.bed_no,''),COALESCE(b.color,''),COALESCE(b.size,''),b.current_qty,b.status,
			COALESCE(co.cutting_no,''),COALESCE(pj.style_no,''),COALESCE(pr.product_code,''),COALESCE(pr.name,''),COALESCE(pr.spec,''),
			(SELECT string_agg(COALESCE(bp.part_name,bp.part_code), '、' ORDER BY bp.sort_no,bp.id) FROM bundle_part bp WHERE bp.tenant_id=b.tenant_id AND bp.bundle_id=b.id AND bp.status='active'),
			(SELECT COALESCE(SUM(wr.good_qty+wr.defect_qty),0)::bigint FROM work_report wr
				WHERE wr.tenant_id=b.tenant_id AND wr.bundle_id=b.id AND wr.report_kind<>'reversal' AND wr.review_status IN ('pending','approved')
				AND NOT EXISTS (SELECT 1 FROM work_report rv WHERE rv.tenant_id=wr.tenant_id AND rv.original_report_id=wr.id AND rv.report_kind='reversal')),
			(SELECT COALESCE(SUM(wr.good_qty),0)::bigint FROM work_report wr
				JOIN work_order_process_snapshot s ON s.tenant_id=wr.tenant_id AND s.id=wr.process_snapshot_id
				WHERE wr.tenant_id=b.tenant_id AND wr.bundle_id=b.id AND wr.report_kind<>'reversal' AND wr.review_status='approved'
				AND s.snapshot_version=COALESCE(b.process_snapshot_version,1)
				AND s.sequence_no=(SELECT MAX(s2.sequence_no) FROM work_order_process_snapshot s2 WHERE s2.tenant_id=b.tenant_id AND s2.work_order_id=b.work_order_id AND s2.snapshot_version=COALESCE(b.process_snapshot_version,1))
				AND NOT EXISTS (SELECT 1 FROM work_report rv WHERE rv.tenant_id=wr.tenant_id AND rv.original_report_id=wr.id AND rv.report_kind='reversal'))
				- COALESCE((SELECT SUM(fi.inspected_qty) FROM final_inspection fi WHERE fi.tenant_id=b.tenant_id AND fi.bundle_id=b.id AND fi.status<>'reversed'),0)::bigint AS final_available_qty
			FROM bundle b
			JOIN work_order wo ON wo.tenant_id=b.tenant_id AND wo.id=b.work_order_id
			LEFT JOIN project pj ON pj.tenant_id=wo.tenant_id AND pj.id=wo.project_id
			LEFT JOIN product pr ON pr.tenant_id=wo.tenant_id AND pr.id=wo.product_id
			LEFT JOIN cutting_detail cd ON cd.tenant_id=b.tenant_id AND cd.id=b.cutting_detail_id
			LEFT JOIN cutting_order co ON co.tenant_id=cd.tenant_id AND co.id=cd.cutting_order_id
			WHERE b.tenant_id=$1 ORDER BY b.work_order_id,b.bundle_no::integer`, p.TenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, order, orderCode, no, bed, color, size, status, cuttingNo, styleNo, productCode, productName, spec, partText string
			var qty, reportedQty, finalAvailable int64
			if err := rows.Scan(&id, &order, &orderCode, &no, &bed, &color, &size, &qty, &status, &cuttingNo, &styleNo, &productCode, &productName, &spec, &partText, &reportedQty, &finalAvailable); err != nil {

				return err
			}
			items = append(items, map[string]any{"id": id, "work_order_id": order, "work_order_code": orderCode, "bundle_no": no, "bed_no": bed, "color": color, "size": size, "current_qty": qty, "reported_qty": reportedQty, "final_available_qty": finalAvailable, "status": status, "cutting_no": cuttingNo, "style_no": styleNo, "product_code": productCode, "product_name": productName, "spec": spec, "part_text": partText})
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})
	api.Handle("POST /api/v1/final-inspections", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return createInspection(api, w, r, p)
	})
	api.Handle("PATCH /api/v1/final-inspections/{id}", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return updateInspection(api, w, r, p)
	})
	api.Handle("GET /api/v1/final-inspections", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		rows, err := api.DB.Query(r.Context(), `SELECT fi.id,fi.inspection_no,fi.work_order_id,COALESCE(wo.work_order_code,''),
			COALESCE(wo.project_id,''),COALESCE(pj.project_code,''),COALESCE(pj.style_no,''),COALESCE(pj.style_name,''),COALESCE(pr.id,''),COALESCE(pr.product_code,''),
			COALESCE(pr.name,''),COALESCE(pr.spec,''),fi.bundle_id,COALESCE(b.bundle_no,''),COALESCE(b.color,''),COALESCE(b.size,''),COALESCE(co.cutting_no,''),
			fi.inspected_qty,fi.passed_qty,fi.rework_qty,fi.scrapped_qty,fi.status,fi.version,
			COALESCE(ie.name,''),fi.rework_employee_name,fi.inspection_date,COALESCE(fi.remark,''),COALESCE(fi.rework_employee_id,''),
			COALESCE(fi.void_reason,''),COALESCE(fi.void_requested_by,'')
			FROM final_inspection fi
			LEFT JOIN work_order wo ON wo.tenant_id=fi.tenant_id AND wo.id=fi.work_order_id
			LEFT JOIN project pj ON pj.tenant_id=wo.tenant_id AND pj.id=wo.project_id
			LEFT JOIN product pr ON pr.tenant_id=wo.tenant_id AND pr.id=wo.product_id
			LEFT JOIN bundle b ON b.tenant_id=fi.tenant_id AND b.id=fi.bundle_id
			LEFT JOIN cutting_detail cd ON cd.tenant_id=b.tenant_id AND cd.id=b.cutting_detail_id
			LEFT JOIN cutting_order co ON co.tenant_id=cd.tenant_id AND co.id=cd.cutting_order_id
			LEFT JOIN employee ie ON ie.tenant_id=fi.tenant_id AND ie.id=fi.inspector_employee_id
			WHERE fi.tenant_id=$1 ORDER BY fi.created_at DESC LIMIT 200`, p.TenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, no, order, orderCode, projectID, projectCode, styleNo, styleName, productID, productCode, productName, spec, bundle, bundleNo, color, size, cuttingNo, status string
			var inspected, passed, rework, scrapped, version, inspectionDate int64
			var inspectorName, reworkEmployeeName, remark, reworkEmployeeID, voidReason, voidRequestedBy string
			if err := rows.Scan(&id, &no, &order, &orderCode, &projectID, &projectCode, &styleNo, &styleName, &productID, &productCode, &productName, &spec, &bundle, &bundleNo, &color, &size, &cuttingNo, &inspected, &passed, &rework, &scrapped, &status, &version, &inspectorName, &reworkEmployeeName, &inspectionDate, &remark, &reworkEmployeeID, &voidReason, &voidRequestedBy); err != nil {
				return err
			}
			details := []map[string]any{}
			drows, derr := api.DBW.Query(r.Context(), `SELECT process_snapshot_id,process_code,process_name,defect_qty,scrapped_qty FROM final_inspection_defect WHERE tenant_id=$1 AND final_inspection_id=$2 ORDER BY created_at,id`, p.TenantID, id)
			if derr == nil {
				for drows.Next() {
					var snapshotID, code, name string
					var defect, scrap int64
					if derr = drows.Scan(&snapshotID, &code, &name, &defect, &scrap); derr != nil {
						break
					}
					details = append(details, map[string]any{"process_snapshot_id": snapshotID, "process_code": code, "process_name": name, "defect_qty": defect, "scrapped_qty": scrap})
				}
				if derr == nil {
					derr = drows.Err()
				}
				drows.Close()
			}
			if derr != nil {
				return derr
			}
			/* 问题件明细（总检表新设计）：报废行问题工序/报工人可为空 */
			pieces := []map[string]any{}
			prows, perr := api.DBW.Query(r.Context(), `SELECT piece_no,disposal,COALESCE(process_snapshot_id,''),process_code,process_name,COALESCE(reason,''),COALESCE(operator_employee_id,''),operator_name FROM final_inspection_piece WHERE tenant_id=$1 AND final_inspection_id=$2 ORDER BY created_at,id`, p.TenantID, id)
			if perr == nil {
				for prows.Next() {
					var pieceNo, disposal, snapshotID, code, name, reason, operatorID, operatorName string
					if perr = prows.Scan(&pieceNo, &disposal, &snapshotID, &code, &name, &reason, &operatorID, &operatorName); perr != nil {
						break
					}
					pieces = append(pieces, map[string]any{"piece_no": pieceNo, "disposal": disposal, "process_snapshot_id": snapshotID, "process_code": code, "process_name": name, "reason": reason, "operator_employee_id": operatorID, "operator_name": operatorName})
				}
				if perr == nil {
					perr = prows.Err()
				}
				prows.Close()
			}
			if perr != nil {
				return perr
			}
			/* 作废二次确认进度与当前用户可确认标记 */
			voidConfirms := []map[string]any{}
			canVoidConfirm := false
			if status == "void_pending" {
				vrows, verr := api.DBW.Query(r.Context(), `SELECT c.confirm_type,COALESCE(c.employee_id,''),COALESCE(e.name,''),c.status FROM final_inspection_void_confirm c LEFT JOIN employee e ON e.tenant_id=c.tenant_id AND e.id=c.employee_id WHERE c.tenant_id=$1 AND c.final_inspection_id=$2 ORDER BY c.created_at,id`, p.TenantID, id)
				if verr == nil {
					for vrows.Next() {
						var ctype, empID, empName, cstatus string
						if verr = vrows.Scan(&ctype, &empID, &empName, &cstatus); verr != nil {
							break
						}
						voidConfirms = append(voidConfirms, map[string]any{"confirm_type": ctype, "employee_id": empID, "employee_name": empName, "status": cstatus})
						if cstatus == "pending" {
							if ctype == "worker" && p.EmployeeID != "" && empID == p.EmployeeID {
								canVoidConfirm = true
							}
							if ctype == "manager" && p.Permissions["work_order:write"] && voidRequestedBy != p.UserID {
								canVoidConfirm = true
							}
						}
					}
					if verr == nil {
						verr = vrows.Err()
					}
					vrows.Close()
				}
				if verr != nil {
					return verr
				}
			}
			items = append(items, map[string]any{"id": id, "inspection_no": no, "work_order_id": order, "work_order_code": orderCode,
				"project_id": projectID, "project_code": projectCode, "style_no": styleNo, "style_name": styleName, "product_id": productID, "product_code": productCode,
				"product_name": productName, "spec": spec, "bundle_id": bundle, "bundle_no": bundleNo, "color": color, "size": size, "cutting_no": cuttingNo,
				"inspected_qty": inspected, "passed_qty": passed, "rework_qty": rework, "scrapped_qty": scrapped, "status": status, "version": version,
				"inspector_name": inspectorName, "rework_employee_name": reworkEmployeeName, "inspection_date": inspectionDate,
				"remark": remark, "rework_employee_id": reworkEmployeeID,
				"void_reason": voidReason, "void_requested_by": voidRequestedBy, "void_confirms": voidConfirms, "can_void_confirm": canVoidConfirm,
				"details": details, "pieces": pieces})
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})
	/* 总检单作废：待确认直接作废；已确认申请作废后需二次确认（涉及工人逐一确认 / 经理厂长确认） */
	api.Handle("POST /api/v1/final-inspections/{id}/void", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return requestVoidInspection(api, w, r, p)
	})
	/* 作废确认：工人确认本人记录（无需 work_order:write），经理/厂长确认需 work_order:write 且非申请人 */
	api.Handle("POST /api/v1/final-inspections/{id}/void-confirm", "", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return confirmVoidInspection(api, w, r, p)
	})
	api.Handle("POST /api/v1/final-inspections/{id}/void-cancel", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return cancelVoidInspection(api, w, r, p)
	})
	api.Handle("POST /api/v1/final-inspections/{id}/confirm", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			Version int64  `json:"version"`
			Remark  string `json:"remark"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		tx, err := dwBegin(r.Context(), api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		var status, bundleID, workOrderID string
		var version, reworkQty, scrappedQty int64
		if err := dwQ(tx).QueryRow(r.Context(), "SELECT status,version,bundle_id,work_order_id,rework_qty,scrapped_qty FROM final_inspection WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, r.PathValue("id")).Scan(&status, &version, &bundleID, &workOrderID, &reworkQty, &scrappedQty); err != nil {
			return httpapi.Error(404, "NOT_FOUND", "总检记录不存在")
		}
		if status != "pending" || (in.Version != 0 && in.Version != version) {
			return httpapi.Error(409, "INVALID_STATE", "总检已确认或版本不一致")
		}
		if err := dualwrite.ExecBoth(r.Context(), tx, "UPDATE final_inspection SET status='confirmed',version=version+1 WHERE tenant_id=$1 AND id=$2", p.TenantID, r.PathValue("id")); err != nil {
			return err
		}
		/* C.5.3 质量分流台账：确认时次品入返工中、报废入报废分量 */
		if err := writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, bundleID, "rework", "in", reworkQty, "", "final_inspection", r.PathValue("id"), "总检确认-次品返工"); err != nil {
			return err
		}
		if err := writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, bundleID, "scrapped", "in", scrappedQty, "", "final_inspection", r.PathValue("id"), "总检确认-报废"); err != nil {
			return err
		}
		if err := autoReworkFinalInspection(r.Context(), tx, api, p, r.PathValue("id"), bundleID, reworkQty); err != nil {
			return err
		}
		if err := autoScrapFinalInspection(r.Context(), tx, api, p, r.PathValue("id"), workOrderID, bundleID, scrappedQty); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "status": "confirmed", "version": version + 1})
	})
	/* 成品入库选扎后带出：该扎已确认且尚有可入余额的总检单（件数=合格数-该扎已入库数） */
	api.Handle("GET /api/v1/bundles/{id}/receivable-inspections", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var received int64
		if err := api.DB.QueryRow(r.Context(), `SELECT COALESCE(SUM(l.qty),0) FROM finished_receipt_line l JOIN finished_receipt fr ON fr.tenant_id=l.tenant_id AND fr.id=l.receipt_id WHERE l.tenant_id=$1 AND l.bundle_id=$2 AND fr.status NOT IN ('reversed','voided')`, p.TenantID, r.PathValue("id")).Scan(&received); err != nil {
			return err
		}
		rows, err := api.DB.Query(r.Context(), `SELECT fi.id,fi.inspection_no,fi.work_order_id,fi.passed_qty FROM final_inspection fi WHERE fi.tenant_id=$1 AND fi.bundle_id=$2 AND fi.status='confirmed' ORDER BY fi.created_at,fi.id`, p.TenantID, r.PathValue("id"))
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, no, workOrderID string
			var passed int64
			if err := rows.Scan(&id, &no, &workOrderID, &passed); err != nil {
				return err
			}
			available := passed - received
			if available < 0 {
				available = 0
			}
			items = append(items, map[string]any{"id": id, "inspection_no": no, "work_order_id": workOrderID, "passed_qty": passed, "received_qty": received, "available_qty": available})
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})
	/* 成品入库可入库工单：按工单分组返回总检合格且尚未入完的扎号，供新建/编辑入库单勾选 */
	api.Handle("GET /api/v1/finished-receipts/available-work-orders", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return listReceivableWorkOrders(api, w, r, p)
	})
	api.Handle("POST /api/v1/finished-receipts", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return createFinishedReceipt(api, w, r, p)
	})
	api.Handle("GET /api/v1/finished-receipts/{id}", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return getFinishedReceipt(api, w, r, p)
	})
	/* 入库单编辑：仅草稿可编辑（仓库与明细行），已入库/已作废不可改 */
	api.Handle("PATCH /api/v1/finished-receipts/{id}", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return updateFinishedReceipt(api, w, r, p)
	})
	api.Handle("GET /api/v1/finished-receipts", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		/* 历史产品入库单查询：关键字（单号/工单/款号/品名）+ 创建日期范围 */
		keyword := strings.TrimSpace(r.URL.Query().Get("keyword"))
		dateFrom, _ := strconv.ParseInt(r.URL.Query().Get("date_from"), 10, 64)
		dateTo, _ := strconv.ParseInt(r.URL.Query().Get("date_to"), 10, 64)
		rows, err := api.DB.Query(r.Context(), `SELECT fr.id,fr.receipt_no,fr.work_order_id,COALESCE(wo.work_order_code,''),fr.warehouse_id,COALESCE(w.name,''),fr.status,fr.version,fr.created_at,COALESCE(SUM(l.qty),0),
			COALESCE(pj.style_no,''),COALESCE(pj.style_name,''),COALESCE(NULLIF(pr.name,''),pj.product_name,'')
			FROM finished_receipt fr
			LEFT JOIN finished_receipt_line l ON l.tenant_id=fr.tenant_id AND l.receipt_id=fr.id
			LEFT JOIN work_order wo ON wo.tenant_id=fr.tenant_id AND wo.id=fr.work_order_id
			LEFT JOIN warehouse w ON w.tenant_id=fr.tenant_id AND w.id=fr.warehouse_id
			LEFT JOIN project pj ON pj.tenant_id=wo.tenant_id AND pj.id=wo.project_id
			LEFT JOIN product pr ON pr.tenant_id=wo.tenant_id AND pr.id=wo.product_id
			WHERE fr.tenant_id=$1
			AND ($2='' OR fr.receipt_no ILIKE '%'||$2||'%' OR wo.work_order_code ILIKE '%'||$2||'%' OR pj.style_no ILIKE '%'||$2||'%' OR pr.name ILIKE '%'||$2||'%')
			AND ($3=0 OR fr.created_at>=$3)
			AND ($4=0 OR fr.created_at<=$4)
			GROUP BY fr.tenant_id,fr.id,wo.work_order_code,w.name,pj.style_no,pj.style_name,pr.name,pj.product_name ORDER BY fr.created_at DESC LIMIT 500`, p.TenantID, keyword, dateFrom, dateTo)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, no, order, orderCode, warehouse, warehouseName, status, styleNo, styleName, productName string
			var version, qty, createdAt int64
			if err := rows.Scan(&id, &no, &order, &orderCode, &warehouse, &warehouseName, &status, &version, &createdAt, &qty, &styleNo, &styleName, &productName); err != nil {
				return err
			}
			items = append(items, map[string]any{"id": id, "receipt_no": no, "work_order_id": order, "work_order_code": orderCode, "warehouse_id": warehouse, "warehouse_name": warehouseName, "status": status, "version": version, "created_at": createdAt, "qty": qty, "style_no": styleNo, "style_name": styleName, "product_name": productName})
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})
	for action, status := range map[string]string{"submit": "pending_quality", "confirm-quality": "pending_review"} {
		action, status := action, status
		api.Handle("POST /api/v1/finished-receipts/{id}/"+action, "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
			return transitionReceipt(api, w, r, p, action, status)
		})
	}
	api.Handle("POST /api/v1/finished-receipts/{id}/approve", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return transitionReceipt(api, w, r, p, "approve", "approved")
	})
	/* 入库单可作废不可删除：作废保留单据与审计，已入库的回补库存 */
	api.Handle("POST /api/v1/finished-receipts/{id}/void", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return voidFinishedReceipt(api, w, r, p)
	})
	/* 发货单号预览：FHD-{yyyyMMdd}-{5位流水}，仅用于新建弹窗展示；最终单号在创建事务内确定 */
	api.Handle("GET /api/v1/shipments/next-no", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		day := strings.TrimSpace(r.URL.Query().Get("date"))
		if len(day) != 8 {
			return httpapi.Error(400, "VALIDATION_ERROR", "date 格式应为 yyyyMMdd")
		}
		if _, err := strconv.Atoi(day); err != nil {
			return httpapi.Error(400, "VALIDATION_ERROR", "date 格式应为 yyyyMMdd")
		}
		var maxSeq int64
		if err := api.DB.QueryRow(r.Context(), dailyDocNoQuery("FHD", "shipment", "shipment_no", day, 5), p.TenantID).Scan(&maxSeq); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"shipment_no": fmt.Sprintf("FHD-%s-%05d", day, maxSeq+1)})
	})
	/* 可出库存货：按工单分组返回仍有成品库存的扎号及款号/颜色/尺码，供发货单勾选 */
	api.Handle("GET /api/v1/shipments/available-work-orders", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return listShippableWorkOrders(api, w, r, p)
	})
	api.Handle("POST /api/v1/shipments", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return createShipment(api, w, r, p)
	})
	api.Handle("GET /api/v1/shipments", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		rows, err := api.DB.Query(r.Context(), `SELECT s.id,s.shipment_no,s.project_id,s.status,s.version,COALESCE(SUM(l.qty),0) FROM shipment s LEFT JOIN shipment_line l ON l.tenant_id=s.tenant_id AND l.shipment_id=s.id WHERE s.tenant_id=$1 GROUP BY s.tenant_id,s.id ORDER BY s.created_at DESC`, p.TenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, no, project, status string
			var version, qty int64
			if err := rows.Scan(&id, &no, &project, &status, &version, &qty); err != nil {
				return err
			}
			items = append(items, map[string]any{"id": id, "shipment_no": no, "project_id": project, "status": status, "version": version, "qty": qty})
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})
	api.Handle("POST /api/v1/shipments/{id}/confirm", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return confirmShipment(api, w, r, p)
	})
}

type inspectionInput struct {
	InspectionNo        string  `json:"inspection_no"`
	WorkOrderID         string  `json:"work_order_id"`
	BundleID            string  `json:"bundle_id"`
	InspectedQty        int64   `json:"inspected_qty"`
	PassedQty           int64   `json:"passed_qty"`
	ReworkQty           int64   `json:"rework_qty"`
	ScrappedQty         int64   `json:"scrapped_qty"`
	InspectorEmployeeID string  `json:"inspector_employee_id"`
	InspectionDate      int64   `json:"inspection_date"`
	Remark              *string `json:"remark"`
	/* 返工责任人（返修人），非必填 */
	ReworkEmployeeID *string `json:"rework_employee_id"`
	Defects          []struct {
		ProcessSnapshotID string `json:"process_snapshot_id"`
		DefectQty         int64  `json:"defect_qty"`
		ScrappedQty       int64  `json:"scrapped_qty"`
	} `json:"defects"`
	/* 问题件明细（总检表新设计）：一行一个部位问题，同一问题件号多行为同一件多部位 */
	Pieces []inspectionPieceInput `json:"pieces"`
}

/* inspectionPieceInput 问题件行：处置方式默认返工可选报废；问题工序/返工原因/原工序报工人非必填 */
type inspectionPieceInput struct {
	PieceNo            string  `json:"piece_no"`
	Disposal           string  `json:"disposal"`
	ProcessSnapshotID  string  `json:"process_snapshot_id"`
	Reason             *string `json:"reason"`
	OperatorEmployeeID *string `json:"operator_employee_id"`
	OperatorName       string  `json:"operator_name"`
}

func createInspection(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in inspectionInput
	if err := httpapi.Decode(r, &in); err != nil {
		return err
	}
	in.InspectorEmployeeID = p.EmployeeID
	if in.InspectionDate == 0 {
		in.InspectionDate = platform.Now()
	}
	if in.WorkOrderID == "" || in.BundleID == "" || in.ReworkQty < 0 || in.ScrappedQty < 0 {
		return httpapi.Error(400, "VALIDATION_ERROR", "工单、扎必填，不合格数和报废数不能为负")
	}
	if in.InspectorEmployeeID == "" {
		return httpapi.Error(400, "NO_EMPLOYEE_PROFILE", "当前账号未关联员工档案")
	}
	tx, err := dwBegin(r.Context(), api, p.TenantID)
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	var bundleWorkOrder string
	if err = dwQ(tx).QueryRow(r.Context(), "SELECT work_order_id FROM bundle WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, in.BundleID).Scan(&bundleWorkOrder); err != nil {
		return httpapi.Error(404, "NOT_FOUND", "扎不存在")
	}
	if bundleWorkOrder != in.WorkOrderID {
		return httpapi.Error(400, "BUNDLE_NOT_IN_WORK_ORDER", "扎不属于该工单")
	}
	details := []finalInspectionDefect{}
	pieceRows := []inspectionPieceRow{}
	if len(in.Pieces) > 0 {
		var resolveErr error
		pieceRows, details, in.ReworkQty, in.ScrappedQty, resolveErr = resolveInspectionPieces(r.Context(), tx, api, p, in.BundleID, in.Pieces)
		if resolveErr != nil {
			return resolveErr
		}
	} else if len(in.Defects) > 0 {
		reported, err := loadBundleReportedProcesses(r.Context(), api, p.TenantID, in.BundleID)
		if err != nil {
			return err
		}
		valid := map[string]finalInspectionDefect{}
		for _, item := range reported {
			valid[item.ProcessSnapshotID] = item
		}
		seen := map[string]bool{}
		in.ReworkQty, in.ScrappedQty = 0, 0
		for _, item := range in.Defects {
			base, ok := valid[item.ProcessSnapshotID]
			if !ok || seen[item.ProcessSnapshotID] {
				return httpapi.Error(400, "INVALID_PROCESS", "只能填写该扎已报工工序的不合格数")
			}
			if item.DefectQty < 0 || item.ScrappedQty < 0 {
				return httpapi.Error(400, "VALIDATION_ERROR", "不合格数和报废数不能为负")
			}
			seen[item.ProcessSnapshotID] = true
			base.DefectQty = item.DefectQty
			base.ScrappedQty = item.ScrappedQty
			details = append(details, base)
			in.ReworkQty += item.DefectQty
			in.ScrappedQty += item.ScrappedQty
		}
	}
	remaining, err := remainingInspectionQty(r.Context(), dwQ(tx), api, p.TenantID, in.BundleID, "", "final_inspection", false)
	if err != nil {
		return err
	}
	if remaining <= 0 {
		return httpapi.Error(400, "NO_APPROVED_QTY", "该扎没有可总检的审核后实际件数")
	}
	if in.ReworkQty+in.ScrappedQty > remaining {
		appErr := httpapi.Error(400, "QUANTITY_EXCEEDED", "不合格数+报废数不能大于该扎可检实际件数")
		appErr.Details = map[string]any{"remaining": remaining}
		return appErr
	}
	in.InspectedQty = remaining
	in.PassedQty = remaining - in.ReworkQty - in.ScrappedQty
	if in.InspectionNo == "" {
		in.InspectionNo = "FI-" + platform.ShortID()
	}
	/* 返工责任人（返修人），非必填；填写时校验员工并记录姓名 */
	reworkEmployeeID, reworkEmployeeName := "", ""
	if in.ReworkEmployeeID != nil && strings.TrimSpace(*in.ReworkEmployeeID) != "" {
		reworkEmployeeID = strings.TrimSpace(*in.ReworkEmployeeID)
		var empStatus string
		if err := dwQ(tx).QueryRow(r.Context(), "SELECT name,status FROM employee WHERE tenant_id=$1 AND id=$2", p.TenantID, reworkEmployeeID).Scan(&reworkEmployeeName, &empStatus); err != nil {
			return httpapi.Error(400, "INVALID_REWORK_EMPLOYEE", "返工责任人不存在")
		}
		if empStatus != "active" {
			return httpapi.Error(400, "INVALID_REWORK_EMPLOYEE", "返工责任人已停用")
		}
	}
	id := platform.ID()
	err = dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO final_inspection(tenant_id,id,inspection_no,work_order_id,bundle_id,inspected_qty,passed_qty,rework_qty,scrapped_qty,inspector_employee_id,inspection_date,remark,rework_employee_id,rework_employee_name,created_at,created_by,created_node) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`, p.TenantID, id, in.InspectionNo, in.WorkOrderID, in.BundleID, in.InspectedQty, in.PassedQty, in.ReworkQty, in.ScrappedQty, in.InspectorEmployeeID, in.InspectionDate, in.Remark, inspectionText(reworkEmployeeID), reworkEmployeeName, platform.Now(), p.UserID, api.Config.NodeID)
	if err != nil {
		return httpapi.Error(409, "DUPLICATE_INSPECTION", "总检单号已存在")
	}
	now := platform.Now()
	for _, d := range details {
		if err = dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO final_inspection_defect(tenant_id,id,final_inspection_id,bundle_id,process_snapshot_id,process_code,process_name,defect_qty,scrapped_qty,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			p.TenantID, platform.ID(), id, in.BundleID, d.ProcessSnapshotID, d.ProcessCode, d.ProcessName, d.DefectQty, d.ScrappedQty, now); err != nil {
			return err
		}
	}
	/* 问题件明细行：一件多部位为多行同件号；报废行问题工序/报工人可空 */
	for _, piece := range pieceRows {
		if err = dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO final_inspection_piece(tenant_id,id,final_inspection_id,bundle_id,piece_no,disposal,process_snapshot_id,process_code,process_name,reason,operator_employee_id,operator_name,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			p.TenantID, platform.ID(), id, in.BundleID, piece.PieceNo, piece.Disposal, inspectionText(piece.ProcessSnapshotID), piece.ProcessCode, piece.ProcessName, piece.Reason, inspectionText(piece.OperatorEmployeeID), piece.OperatorName, now); err != nil {
			return err
		}
	}
	if err = refreshWorkOrderProgress(r.Context(), dwQ(tx), p.TenantID, in.WorkOrderID); err != nil {
		return err
	}
	if err = httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "inspect", "final_inspection", id, nil, in, ""); err != nil {
		return err
	}
	if err = tx.Commit(r.Context()); err != nil {
		return err
	}
	return httpapi.JSON(w, 201, map[string]any{"id": id, "status": "pending", "version": 1, "available_qty": remaining - in.InspectedQty})
}

/* normalizePieceNo 问题件号归一化：去除首尾及中间空格（含全角），
 * 避免「问题件 1」与「问题件1」被误判为两件。 */
func normalizePieceNo(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "　", "")
	return s
}

/* resolveInspectionPieces 校验并解析问题件明细（总检表新设计）：
 * 返工/报废件数按问题件号去重计，不按行数相加；同一问题件号处置方式只能取其一；
 * 同时按工序汇总出 final_inspection_defect 行，保持确认返工/列表汇总口径兼容。
 * 返回：问题件行、工序汇总、返工件数、报废件数。 */
func resolveInspectionPieces(ctx context.Context, tx *dualwrite.Tx, api *httpapi.API, p auth.Principal, bundleID string, pieces []inspectionPieceInput) ([]inspectionPieceRow, []finalInspectionDefect, int64, int64, error) {
	reported, err := loadBundleReportedProcesses(ctx, api, p.TenantID, bundleID)
	if err != nil {
		return nil, nil, 0, 0, err
	}
	valid := map[string]finalInspectionDefect{}
	for _, item := range reported {
		valid[item.ProcessSnapshotID] = item
	}
	disposalByPiece := map[string]string{}
	reworkPieces := map[string]bool{}
	scrappedPieces := map[string]bool{}
	aggBySnapshot := map[string]*finalInspectionDefect{}
	aggOrder := []string{}
	pieceRows := []inspectionPieceRow{}
	for i, item := range pieces {
		pieceNo := normalizePieceNo(item.PieceNo)
		if pieceNo == "" {
			return nil, nil, 0, 0, httpapi.Error(400, "VALIDATION_ERROR", fmt.Sprintf("第 %d 行问题件号必填", i+1))
		}
		disposal := strings.TrimSpace(item.Disposal)
		if disposal == "" {
			disposal = "rework"
		}
		if disposal != "rework" && disposal != "scrapped" {
			return nil, nil, 0, 0, httpapi.Error(400, "VALIDATION_ERROR", fmt.Sprintf("第 %d 行处置方式只能是返工或报废", i+1))
		}
		if prev, ok := disposalByPiece[pieceNo]; ok && prev != disposal {
			return nil, nil, 0, 0, httpapi.Error(400, "PIECE_DISPOSAL_CONFLICT", fmt.Sprintf("问题件 %s 的处置方式只能取其一（不能既是返工件又是报废件）", pieceNo))
		}
		disposalByPiece[pieceNo] = disposal
		snapshotID := strings.TrimSpace(item.ProcessSnapshotID)
		code, name := "", ""
		if snapshotID != "" {
			base, ok := valid[snapshotID]
			if !ok {
				return nil, nil, 0, 0, httpapi.Error(400, "INVALID_PROCESS", fmt.Sprintf("第 %d 行问题工序必须是该扎已报工工序", i+1))
			}
			code, name = base.ProcessCode, base.ProcessName
		}
		operatorID := ""
		operatorName := strings.TrimSpace(item.OperatorName)
		if item.OperatorEmployeeID != nil && strings.TrimSpace(*item.OperatorEmployeeID) != "" {
			operatorID = strings.TrimSpace(*item.OperatorEmployeeID)
			var empStatus string
			if err := dwQ(tx).QueryRow(ctx, "SELECT name,status FROM employee WHERE tenant_id=$1 AND id=$2", p.TenantID, operatorID).Scan(&operatorName, &empStatus); err != nil {
				return nil, nil, 0, 0, httpapi.Error(400, "INVALID_OPERATOR", fmt.Sprintf("第 %d 行原工序报工人不存在", i+1))
			}
		}
		pieceRows = append(pieceRows, inspectionPieceRow{pieceNo, disposal, snapshotID, code, name, item.Reason, operatorID, operatorName})
		if disposal == "rework" {
			reworkPieces[pieceNo] = true
		} else {
			scrappedPieces[pieceNo] = true
		}
		if snapshotID != "" {
			agg, ok := aggBySnapshot[snapshotID]
			if !ok {
				agg = &finalInspectionDefect{ProcessSnapshotID: snapshotID, ProcessCode: code, ProcessName: name}
				aggBySnapshot[snapshotID] = agg
				aggOrder = append(aggOrder, snapshotID)
			}
			if disposal == "rework" {
				agg.DefectQty++
			} else {
				agg.ScrappedQty++
			}
		}
	}
	details := []finalInspectionDefect{}
	for _, sid := range aggOrder {
		details = append(details, *aggBySnapshot[sid])
	}
	return pieceRows, details, int64(len(reworkPieces)), int64(len(scrappedPieces)), nil
}

/* resolveReworkEmployee 校验返工责任人（返修人，非必填）并返回 ID 与姓名。 */
func resolveReworkEmployee(ctx context.Context, tx *dualwrite.Tx, p auth.Principal, raw *string) (string, string, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return "", "", nil
	}
	employeeID := strings.TrimSpace(*raw)
	var name, status string
	if err := dwQ(tx).QueryRow(ctx, "SELECT name,status FROM employee WHERE tenant_id=$1 AND id=$2", p.TenantID, employeeID).Scan(&name, &status); err != nil {
		return "", "", httpapi.Error(400, "INVALID_REWORK_EMPLOYEE", "返工责任人不存在")
	}
	if status != "active" {
		return "", "", httpapi.Error(400, "INVALID_REWORK_EMPLOYEE", "返工责任人已停用")
	}
	return employeeID, name, nil
}

/* updateInspection 编辑总检单：待确认（pending）直接编辑；已确认（confirmed）在回滚
 * 自动返工单与质量分流后编辑并重建，保持数据一致。重写问题件明细并按编辑后口径重算数量。
 * 扎可改（重新校验归属与可检件数，剩余口径排除本单原占用）。 */
func updateInspection(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in inspectionInput
	if err := httpapi.Decode(r, &in); err != nil {
		return err
	}
	if in.WorkOrderID == "" || in.BundleID == "" {
		return httpapi.Error(400, "VALIDATION_ERROR", "工单、扎必填")
	}
	tx, err := dwBegin(r.Context(), api, p.TenantID)
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	var status, oldBundleID string
	var version, oldInspected, oldReworkQty, oldScrappedQty int64
	if err = dwQ(tx).QueryRow(r.Context(), "SELECT status,version,bundle_id,inspected_qty,rework_qty,scrapped_qty FROM final_inspection WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, r.PathValue("id")).Scan(&status, &version, &oldBundleID, &oldInspected, &oldReworkQty, &oldScrappedQty); err != nil {
		return httpapi.Error(404, "NOT_FOUND", "总检记录不存在")
	}
	if status != "pending" && status != "confirmed" {
		return httpapi.Error(409, "INVALID_STATE", "该状态的总检单不能编辑")
	}
	if status == "confirmed" {
		/* 已确认单编辑前置检查：已入库 / 报废已补做或转缺件 / 返工单已开始处理 均不允许编辑 */
		var receiptCount int64
		if err = dwQ(tx).QueryRow(r.Context(), `SELECT COUNT(*) FROM finished_receipt_line l JOIN finished_receipt fr ON fr.tenant_id=l.tenant_id AND fr.id=l.receipt_id WHERE l.tenant_id=$1 AND l.inspection_id=$2 AND fr.status NOT IN ('reversed','voided')`, p.TenantID, r.PathValue("id")).Scan(&receiptCount); err != nil {
			return err
		}
		if receiptCount > 0 {
			return httpapi.Error(409, "ALREADY_RECEIVED", "该总检单合格数已入库，不能编辑")
		}
		balance, balErr := scrappedBalance(r.Context(), dwQ(tx), p.TenantID, "final_inspection", r.PathValue("id"), oldScrappedQty)
		if balErr != nil {
			return balErr
		}
		if balance < oldScrappedQty {
			return httpapi.Error(409, "SCRAP_CONSUMED", "该总检单报废已生成补做单或转缺件，不能编辑")
		}
		var processingRework int64
		if err = dwQ(tx).QueryRow(r.Context(), `SELECT COUNT(*) FROM rework_order WHERE tenant_id=$1 AND inspection_id=$2 AND kind='rework' AND status NOT IN ('assigned','cancelled')`, p.TenantID, r.PathValue("id")).Scan(&processingRework); err != nil {
			return err
		}
		if processingRework > 0 {
			return httpapi.Error(409, "REWORK_PROCESSING", "该总检单的返工单已开始处理，不能编辑")
		}
		/* 回滚：删除未开始的自动返工单、冲销质量分流（编辑后按新内容重建） */
		if err = dualwrite.ExecBoth(r.Context(), tx, `DELETE FROM rework_order WHERE tenant_id=$1 AND inspection_id=$2 AND kind='rework' AND status='assigned' AND NOT EXISTS (SELECT 1 FROM reinspection ri WHERE ri.tenant_id=rework_order.tenant_id AND ri.rework_order_id=rework_order.id)`, p.TenantID, r.PathValue("id")); err != nil {
			return err
		}
		if err = writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, oldBundleID, "rework", "out", oldReworkQty, "", "final_inspection", r.PathValue("id"), "总检编辑回滚-次品返工"); err != nil {
			return err
		}
		if err = writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, oldBundleID, "scrapped", "out", oldScrappedQty, "", "final_inspection", r.PathValue("id"), "总检编辑回滚-报废"); err != nil {
			return err
		}
	}
	var bundleWorkOrder string
	if err = dwQ(tx).QueryRow(r.Context(), "SELECT work_order_id FROM bundle WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, in.BundleID).Scan(&bundleWorkOrder); err != nil {
		return httpapi.Error(404, "NOT_FOUND", "扎不存在")
	}
	if bundleWorkOrder != in.WorkOrderID {
		return httpapi.Error(400, "BUNDLE_NOT_IN_WORK_ORDER", "扎不属于该工单")
	}
	pieceRows, details, reworkQty, scrappedQty, err := resolveInspectionPieces(r.Context(), tx, api, p, in.BundleID, in.Pieces)
	if err != nil {
		return err
	}
	remaining, err := remainingInspectionQty(r.Context(), dwQ(tx), api, p.TenantID, in.BundleID, "", "final_inspection", false)
	if err != nil {
		return err
	}
	/* 剩余口径包含本单原占用（同扎时），编辑时应加回 */
	if in.BundleID == oldBundleID {
		remaining += oldInspected
	}
	if remaining <= 0 {
		return httpapi.Error(400, "NO_APPROVED_QTY", "该扎没有可总检的审核后实际件数")
	}
	if reworkQty+scrappedQty > remaining {
		appErr := httpapi.Error(400, "QUANTITY_EXCEEDED", "返工件数+报废件数不能大于该扎可检实际件数")
		appErr.Details = map[string]any{"remaining": remaining}
		return appErr
	}
	inspectedQty := remaining
	passedQty := remaining - reworkQty - scrappedQty
	reworkEmployeeID, reworkEmployeeName, err := resolveReworkEmployee(r.Context(), tx, p, in.ReworkEmployeeID)
	if err != nil {
		return err
	}
	now := platform.Now()
	if _, err = dualwrite.ExecBothResult(r.Context(), tx, `UPDATE final_inspection SET work_order_id=$1,bundle_id=$2,inspected_qty=$3,passed_qty=$4,rework_qty=$5,scrapped_qty=$6,remark=$7,rework_employee_id=$8,rework_employee_name=$9,version=version+1 WHERE tenant_id=$10 AND id=$11`,
		in.WorkOrderID, in.BundleID, inspectedQty, passedQty, reworkQty, scrappedQty, in.Remark, inspectionText(reworkEmployeeID), reworkEmployeeName, p.TenantID, r.PathValue("id")); err != nil {
		return err
	}
	if err = dualwrite.ExecBoth(r.Context(), tx, "DELETE FROM final_inspection_piece WHERE tenant_id=$1 AND final_inspection_id=$2", p.TenantID, r.PathValue("id")); err != nil {
		return err
	}
	if err = dualwrite.ExecBoth(r.Context(), tx, "DELETE FROM final_inspection_defect WHERE tenant_id=$1 AND final_inspection_id=$2", p.TenantID, r.PathValue("id")); err != nil {
		return err
	}
	for _, d := range details {
		if err = dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO final_inspection_defect(tenant_id,id,final_inspection_id,bundle_id,process_snapshot_id,process_code,process_name,defect_qty,scrapped_qty,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			p.TenantID, platform.ID(), r.PathValue("id"), in.BundleID, d.ProcessSnapshotID, d.ProcessCode, d.ProcessName, d.DefectQty, d.ScrappedQty, now); err != nil {
			return err
		}
	}
	for _, piece := range pieceRows {
		if err = dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO final_inspection_piece(tenant_id,id,final_inspection_id,bundle_id,piece_no,disposal,process_snapshot_id,process_code,process_name,reason,operator_employee_id,operator_name,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			p.TenantID, platform.ID(), r.PathValue("id"), in.BundleID, piece.PieceNo, piece.Disposal, inspectionText(piece.ProcessSnapshotID), piece.ProcessCode, piece.ProcessName, piece.Reason, inspectionText(piece.OperatorEmployeeID), piece.OperatorName, now); err != nil {
			return err
		}
	}
	/* 已确认单编辑后保持已确认：按新内容重建质量分流与自动返工单 */
	if status == "confirmed" {
		if err = writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, in.BundleID, "rework", "in", reworkQty, "", "final_inspection", r.PathValue("id"), "总检确认-次品返工"); err != nil {
			return err
		}
		if err = writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, in.BundleID, "scrapped", "in", scrappedQty, "", "final_inspection", r.PathValue("id"), "总检确认-报废"); err != nil {
			return err
		}
		if err = autoReworkFinalInspection(r.Context(), tx, api, p, r.PathValue("id"), in.BundleID, reworkQty); err != nil {
			return err
		}
		if err = deleteAutoScrapOrders(r.Context(), tx, p.TenantID, r.PathValue("id"), ""); err != nil {
			return err
		}
		if err = autoScrapFinalInspection(r.Context(), tx, api, p, r.PathValue("id"), in.WorkOrderID, in.BundleID, scrappedQty); err != nil {
			return err
		}
	}
	if err = refreshWorkOrderProgress(r.Context(), dwQ(tx), p.TenantID, in.WorkOrderID); err != nil {
		return err
	}
	if err = httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "update", "final_inspection", r.PathValue("id"), map[string]any{"bundle_id": oldBundleID, "inspected_qty": oldInspected, "rework_qty": oldReworkQty, "scrapped_qty": oldScrappedQty, "status": status}, map[string]any{"bundle_id": in.BundleID, "inspected_qty": inspectedQty, "rework_qty": reworkQty, "scrapped_qty": scrappedQty}, ""); err != nil {
		return err
	}
	if err = tx.Commit(r.Context()); err != nil {
		return err
	}
	return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "status": status, "version": version + 1})
}

/* voidInvolvedWorkers 收集作废需确认的涉及工人：问题件行原工序报工人去重 + 返工责任人。 */
func voidInvolvedWorkers(ctx context.Context, tx *dualwrite.Tx, p auth.Principal, inspectionID, reworkEmployeeID string) ([]string, error) {
	workers := []string{}
	seen := map[string]bool{}
	rows, err := dwQ(tx).Query(ctx, `SELECT DISTINCT operator_employee_id FROM final_inspection_piece WHERE tenant_id=$1 AND final_inspection_id=$2 AND operator_employee_id IS NOT NULL AND operator_employee_id<>''`, p.TenantID, inspectionID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		if !seen[id] {
			seen[id] = true
			workers = append(workers, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if reworkEmployeeID != "" && !seen[reworkEmployeeID] {
		workers = append(workers, reworkEmployeeID)
	}
	return workers, nil
}

/* checkVoidPrecheck 已确认总检单作废/编辑的前置检查：已入库、报废已消耗、返工已处理均不允许。 */
func checkVoidPrecheck(ctx context.Context, tx *dualwrite.Tx, p auth.Principal, inspectionID string, oldScrappedQty int64) error {
	var receiptCount int64
	if err := dwQ(tx).QueryRow(ctx, `SELECT COUNT(*) FROM finished_receipt_line l JOIN finished_receipt fr ON fr.tenant_id=l.tenant_id AND fr.id=l.receipt_id WHERE l.tenant_id=$1 AND l.inspection_id=$2 AND fr.status NOT IN ('reversed','voided')`, p.TenantID, inspectionID).Scan(&receiptCount); err != nil {
		return err
	}
	if receiptCount > 0 {
		return httpapi.Error(409, "ALREADY_RECEIVED", "该总检单合格数已入库，不能作废")
	}
	balance, err := scrappedBalance(ctx, dwQ(tx), p.TenantID, "final_inspection", inspectionID, oldScrappedQty)
	if err != nil {
		return err
	}
	if balance < oldScrappedQty {
		return httpapi.Error(409, "SCRAP_CONSUMED", "该总检单报废已生成补做单或转缺件，不能作废")
	}
	var processingRework int64
	if err := dwQ(tx).QueryRow(ctx, `SELECT COUNT(*) FROM rework_order WHERE tenant_id=$1 AND inspection_id=$2 AND kind='rework' AND status NOT IN ('assigned','cancelled')`, p.TenantID, inspectionID).Scan(&processingRework); err != nil {
		return err
	}
	if processingRework > 0 {
		return httpapi.Error(409, "REWORK_PROCESSING", "该总检单的返工单已开始处理，不能作废")
	}
	return nil
}

/* executeVoidInspection 执行作废：删除未开始的自动返工单、回滚质量分流、状态置为已作废并释放占用。 */
func executeVoidInspection(ctx context.Context, tx *dualwrite.Tx, api *httpapi.API, p auth.Principal, inspectionID, bundleID, workOrderID string, reworkQty, scrappedQty int64) error {
	if err := dualwrite.ExecBoth(ctx, tx, `DELETE FROM rework_order WHERE tenant_id=$1 AND inspection_id=$2 AND kind='rework' AND status='assigned' AND NOT EXISTS (SELECT 1 FROM reinspection ri WHERE ri.tenant_id=rework_order.tenant_id AND ri.rework_order_id=rework_order.id)`, p.TenantID, inspectionID); err != nil {
		return err
	}
	if err := deleteAutoScrapOrders(ctx, tx, p.TenantID, inspectionID, ""); err != nil {
		return err
	}
	if err := writeQualitySplit(ctx, tx, p, api.Config.NodeID, bundleID, "rework", "out", reworkQty, "", "final_inspection", inspectionID, "总检作废-次品返工回滚"); err != nil {
		return err
	}
	if err := writeQualitySplit(ctx, tx, p, api.Config.NodeID, bundleID, "scrapped", "out", scrappedQty, "", "final_inspection", inspectionID, "总检作废-报废回滚"); err != nil {
		return err
	}
	if _, err := dualwrite.ExecBothResult(ctx, tx, "UPDATE final_inspection SET status='voided',version=version+1 WHERE tenant_id=$1 AND id=$2", p.TenantID, inspectionID); err != nil {
		return err
	}
	return refreshWorkOrderProgress(ctx, dwQ(tx), p.TenantID, workOrderID)
}

/* notifyVoidConfirm 给涉及工人/管理人员发作废确认通知。 */
func notifyVoidConfirm(ctx context.Context, tx *dualwrite.Tx, api *httpapi.API, tenantID string, employeeIDs []string, inspectionID, inspectionNo, body string) error {
	now := platform.Now()
	for _, empID := range employeeIDs {
		rows, err := dwQ(tx).Query(ctx, `SELECT id FROM user_account WHERE tenant_id=$1 AND employee_id=$2 AND status='active'`, tenantID, empID)
		if err != nil {
			return err
		}
		userIDs := []string{}
		for rows.Next() {
			var uid string
			if err := rows.Scan(&uid); err != nil {
				rows.Close()
				return err
			}
			userIDs = append(userIDs, uid)
		}
		rows.Close()
		for _, uid := range userIDs {
			if err := dualwrite.ExecBoth(ctx, tx, `INSERT INTO notification(tenant_id,id,user_id,notification_type,owner_type,owner_id,title,body,created_at) VALUES($1,$2,$3,'final_inspection_void_confirm','final_inspection',$4,'总检作废待确认',$5,$6)`,
				tenantID, platform.ID(), uid, inspectionID, "总检单 "+inspectionNo+" 申请作废："+body, now); err != nil {
				return err
			}
		}
	}
	return nil
}

/* requestVoidInspection 申请作废：待确认直接作废；已确认生成二次确认记录（涉及工人逐一确认，无涉及工人则经理/厂长确认）。 */
func requestVoidInspection(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Reason string `json:"reason"`
	}
	if err := httpapi.Decode(r, &in); err != nil {
		return err
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" {
		return httpapi.Error(400, "REASON_REQUIRED", "作废必须填写原因")
	}
	tx, err := dwBegin(r.Context(), api, p.TenantID)
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	var status, bundleID, workOrderID, inspectionNo, reworkEmployeeID string
	var version, reworkQty, scrappedQty int64
	if err = dwQ(tx).QueryRow(r.Context(), `SELECT status,version,bundle_id,work_order_id,inspection_no,rework_qty,scrapped_qty,COALESCE(rework_employee_id,'') FROM final_inspection WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, p.TenantID, r.PathValue("id")).Scan(&status, &version, &bundleID, &workOrderID, &inspectionNo, &reworkQty, &scrappedQty, &reworkEmployeeID); err != nil {
		return httpapi.Error(404, "NOT_FOUND", "总检记录不存在")
	}
	now := platform.Now()
	/* 待确认单：无下游数据，直接作废 */
	if status == "pending" {
		if _, err = dualwrite.ExecBothResult(r.Context(), tx, "UPDATE final_inspection SET status='voided',void_reason=$1,void_requested_by=$2,version=version+1 WHERE tenant_id=$3 AND id=$4", in.Reason, p.UserID, p.TenantID, r.PathValue("id")); err != nil {
			return err
		}
		if err = refreshWorkOrderProgress(r.Context(), dwQ(tx), p.TenantID, workOrderID); err != nil {
			return err
		}
		if err = httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "void", "final_inspection", r.PathValue("id"), map[string]any{"status": status}, map[string]any{"status": "voided"}, in.Reason); err != nil {
			return err
		}
		if err = tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "status": "voided", "version": version + 1})
	}
	if status != "confirmed" {
		return httpapi.Error(409, "INVALID_STATE", "该状态的总检单不能作废")
	}
	if err = checkVoidPrecheck(r.Context(), tx, p, r.PathValue("id"), scrappedQty); err != nil {
		return err
	}
	workers, err := voidInvolvedWorkers(r.Context(), tx, p, r.PathValue("id"), reworkEmployeeID)
	if err != nil {
		return err
	}
	if _, err = dualwrite.ExecBothResult(r.Context(), tx, "UPDATE final_inspection SET status='void_pending',void_reason=$1,void_requested_by=$2,version=version+1 WHERE tenant_id=$3 AND id=$4", in.Reason, p.UserID, p.TenantID, r.PathValue("id")); err != nil {
		return err
	}
	if len(workers) > 0 {
		/* 有返工/报废：所有涉及工人逐一确认 */
		for _, workerID := range workers {
			if err = dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO final_inspection_void_confirm(tenant_id,id,final_inspection_id,confirm_type,employee_id,status,created_at) VALUES($1,$2,$3,'worker',$4,'pending',$5)`, p.TenantID, platform.ID(), r.PathValue("id"), workerID, now); err != nil {
				return err
			}
		}
		if err = notifyVoidConfirm(r.Context(), tx, api, p.TenantID, workers, r.PathValue("id"), inspectionNo, in.Reason+"，请您确认作废。"); err != nil {
			return err
		}
	} else {
		/* 无返工报废：经理或厂长确认（非申请人） */
		if err = dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO final_inspection_void_confirm(tenant_id,id,final_inspection_id,confirm_type,employee_id,status,created_at) VALUES($1,$2,$3,'manager',NULL,'pending',$4)`, p.TenantID, platform.ID(), r.PathValue("id"), now); err != nil {
			return err
		}
	}
	if err = httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "void_request", "final_inspection", r.PathValue("id"), map[string]any{"status": status}, map[string]any{"status": "void_pending", "workers": workers}, in.Reason); err != nil {
		return err
	}
	if err = tx.Commit(r.Context()); err != nil {
		return err
	}
	need := "manager"
	if len(workers) > 0 {
		need = "workers"
	}
	return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "status": "void_pending", "need": need, "workers": workers, "version": version + 1})
}

/* confirmVoidInspection 作废二次确认：工人确认本人记录；经理/厂长（work_order:write 且非申请人）确认管理记录。
 * 全部确认后自动执行作废。 */
func confirmVoidInspection(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	tx, err := dwBegin(r.Context(), api, p.TenantID)
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	var status, bundleID, workOrderID, requestedBy string
	var version, reworkQty, scrappedQty int64
	if err = dwQ(tx).QueryRow(r.Context(), `SELECT status,version,bundle_id,work_order_id,rework_qty,scrapped_qty,COALESCE(void_requested_by,'') FROM final_inspection WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, p.TenantID, r.PathValue("id")).Scan(&status, &version, &bundleID, &workOrderID, &reworkQty, &scrappedQty, &requestedBy); err != nil {
		return httpapi.Error(404, "NOT_FOUND", "总检记录不存在")
	}
	if status != "void_pending" {
		return httpapi.Error(409, "INVALID_STATE", "该总检单不在作废待确认状态")
	}
	now := platform.Now()
	confirmed := false
	/* 工人确认：本人为员工且存在本人待确认记录 */
	if p.EmployeeID != "" {
		n, err := dualwrite.ExecBothResult(r.Context(), tx, `UPDATE final_inspection_void_confirm SET status='confirmed',confirmed_by=$1,confirmed_at=$2 WHERE tenant_id=$3 AND final_inspection_id=$4 AND confirm_type='worker' AND employee_id=$5 AND status='pending'`, p.UserID, now, p.TenantID, r.PathValue("id"), p.EmployeeID)
		if err != nil {
			return err
		}
		if n > 0 {
			confirmed = true
		}
	}
	/* 经理/厂长确认：有工单写权限且非作废申请人 */
	if !confirmed && p.Permissions["work_order:write"] {
		if requestedBy != "" && requestedBy == p.UserID {
			return httpapi.Error(403, "FORBIDDEN", "作废申请人不能作为经理/厂长确认人，请由其他管理人员确认")
		}
		n, err := dualwrite.ExecBothResult(r.Context(), tx, `UPDATE final_inspection_void_confirm SET status='confirmed',confirmed_by=$1,confirmed_at=$2 WHERE tenant_id=$3 AND final_inspection_id=$4 AND confirm_type='manager' AND status='pending'`, p.UserID, now, p.TenantID, r.PathValue("id"))
		if err != nil {
			return err
		}
		if n > 0 {
			confirmed = true
		}
	}
	if !confirmed {
		return httpapi.Error(403, "FORBIDDEN", "您不是该作废单的确认人")
	}
	var pendingCount int64
	if err = dwQ(tx).QueryRow(r.Context(), `SELECT COUNT(*) FROM final_inspection_void_confirm WHERE tenant_id=$1 AND final_inspection_id=$2 AND status='pending'`, p.TenantID, r.PathValue("id")).Scan(&pendingCount); err != nil {
		return err
	}
	newStatus := "void_pending"
	if pendingCount == 0 {
		if err = executeVoidInspection(r.Context(), tx, api, p, r.PathValue("id"), bundleID, workOrderID, reworkQty, scrappedQty); err != nil {
			return err
		}
		newStatus = "voided"
	}
	if err = httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "void_confirm", "final_inspection", r.PathValue("id"), nil, map[string]any{"status": newStatus}, ""); err != nil {
		return err
	}
	if err = tx.Commit(r.Context()); err != nil {
		return err
	}
	return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "status": newStatus, "remaining_confirms": pendingCount, "version": version + 1})
}

/* cancelVoidInspection 取消作废申请：作废申请人本人可取消，恢复为已确认。 */
func cancelVoidInspection(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	tx, err := dwBegin(r.Context(), api, p.TenantID)
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	var status, requestedBy string
	var version int64
	if err = dwQ(tx).QueryRow(r.Context(), `SELECT status,version,COALESCE(void_requested_by,'') FROM final_inspection WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, p.TenantID, r.PathValue("id")).Scan(&status, &version, &requestedBy); err != nil {
		return httpapi.Error(404, "NOT_FOUND", "总检记录不存在")
	}
	if status != "void_pending" {
		return httpapi.Error(409, "INVALID_STATE", "该总检单不在作废待确认状态")
	}
	if requestedBy != "" && requestedBy != p.UserID {
		return httpapi.Error(403, "FORBIDDEN", "仅作废申请人可取消作废申请")
	}
	if err = dualwrite.ExecBoth(r.Context(), tx, "DELETE FROM final_inspection_void_confirm WHERE tenant_id=$1 AND final_inspection_id=$2", p.TenantID, r.PathValue("id")); err != nil {
		return err
	}
	if _, err = dualwrite.ExecBothResult(r.Context(), tx, "UPDATE final_inspection SET status='confirmed',void_reason=NULL,void_requested_by=NULL,version=version+1 WHERE tenant_id=$1 AND id=$2", p.TenantID, r.PathValue("id")); err != nil {
		return err
	}
	if err = httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "void_cancel", "final_inspection", r.PathValue("id"), map[string]any{"status": status}, map[string]any{"status": "confirmed"}, ""); err != nil {
		return err
	}
	if err = tx.Commit(r.Context()); err != nil {
		return err
	}
	return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "status": "confirmed", "version": version + 1})
}

/* listReceivableWorkOrders 成品入库可入库工单：按工单分组返回总检已确认且合格数尚未入完的扎号。
 * 编辑草稿时可用 exclude_receipt_id 排除本单，避免已填明细占用可入余额。 */
func listReceivableWorkOrders(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	excludeReceiptID := strings.TrimSpace(r.URL.Query().Get("exclude_receipt_id"))
	rows, err := api.DB.Query(r.Context(), `SELECT fi.id,fi.inspection_no,fi.work_order_id,COALESCE(wo.work_order_code,''),
		COALESCE(wo.project_id,''),COALESCE(pj.project_code,''),COALESCE(NULLIF(pr.name,''),pj.product_name,''),COALESCE(pj.style_no,''),COALESCE(pj.style_name,''),
		b.id,b.bundle_no,b.color,b.size,COALESCE(co.cutting_no,''),fi.passed_qty,
		COALESCE((SELECT SUM(l.qty) FROM finished_receipt_line l
			JOIN finished_receipt fr ON fr.tenant_id=l.tenant_id AND fr.id=l.receipt_id
			WHERE l.tenant_id=fi.tenant_id AND l.bundle_id=b.id AND fr.status NOT IN ('reversed','voided')
			AND ($2='' OR fr.id<>$2)),0)::bigint
		FROM final_inspection fi
		JOIN bundle b ON b.tenant_id=fi.tenant_id AND b.id=fi.bundle_id
		JOIN work_order wo ON wo.tenant_id=fi.tenant_id AND wo.id=fi.work_order_id
		LEFT JOIN project pj ON pj.tenant_id=wo.tenant_id AND pj.id=wo.project_id
		LEFT JOIN product pr ON pr.tenant_id=wo.tenant_id AND pr.id=wo.product_id
		LEFT JOIN cutting_detail cd ON cd.tenant_id=b.tenant_id AND cd.id=b.cutting_detail_id
		LEFT JOIN cutting_order co ON co.tenant_id=cd.tenant_id AND co.id=cd.cutting_order_id
		WHERE fi.tenant_id=$1 AND fi.status='confirmed'
		ORDER BY wo.work_order_code,co.cutting_no,b.bundle_no,fi.created_at,fi.id`, p.TenantID, excludeReceiptID)
	if err != nil {
		return err
	}
	defer rows.Close()
	type workOrderGroup struct {
		data     map[string]any
		bundles  []map[string]any
		totalQty int64
	}
	groups := []*workOrderGroup{}
	index := map[string]*workOrderGroup{}
	seenBundles := map[string]bool{}
	for rows.Next() {
		var inspectionID, inspectionNo, workOrderID, workOrderCode, projectID, projectCode, productName, styleNo, styleName string
		var bundleID, bundleNo, color, size, cuttingNo string
		var passedQty, receivedQty int64
		if err := rows.Scan(&inspectionID, &inspectionNo, &workOrderID, &workOrderCode, &projectID, &projectCode, &productName, &styleNo, &styleName,
			&bundleID, &bundleNo, &color, &size, &cuttingNo, &passedQty, &receivedQty); err != nil {
			return err
		}
		availableQty := passedQty - receivedQty
		if availableQty <= 0 || seenBundles[bundleID] {
			continue
		}
		seenBundles[bundleID] = true
		group := index[workOrderID]
		if group == nil {
			group = &workOrderGroup{data: map[string]any{
				"work_order_id": workOrderID, "work_order_code": workOrderCode,
				"project_id": projectID, "project_code": projectCode,
				"product_name": productName, "style_no": styleNo, "style_name": styleName,
			}, bundles: []map[string]any{}}
			index[workOrderID] = group
			groups = append(groups, group)
		}
		group.bundles = append(group.bundles, map[string]any{
			"bundle_id": bundleID, "bundle_no": bundleNo, "color": color, "size": size, "cutting_no": cuttingNo,
			"inspection_id": inspectionID, "inspection_no": inspectionNo,
			"passed_qty": passedQty, "received_qty": receivedQty, "available_qty": availableQty,
			"work_order_id": workOrderID, "work_order_code": workOrderCode,
			"project_id": projectID, "project_code": projectCode,
			"product_name": productName, "style_no": styleNo, "style_name": styleName,
		})
		group.totalQty += availableQty
	}
	if err := rows.Err(); err != nil {
		return err
	}
	items := []map[string]any{}
	for _, group := range groups {
		group.data["bundles"] = group.bundles
		group.data["total_available_qty"] = group.totalQty
		items = append(items, group.data)
	}
	return httpapi.JSON(w, http.StatusOK, map[string]any{"items": items})
}

type receiptLineInput struct {
	BundleID     string `json:"bundle_id"`
	InspectionID string `json:"inspection_id"`
	Qty          int64  `json:"qty"`
}

func createFinishedReceipt(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		ReceiptNo   string             `json:"receipt_no"`
		WorkOrderID string             `json:"work_order_id"`
		WarehouseID string             `json:"warehouse_id"`
		ReceiptDate int64              `json:"receipt_date"`
		Lines       []receiptLineInput `json:"lines"`
		Remark      *string            `json:"remark"`
	}
	if err := httpapi.Decode(r, &in); err != nil {
		return err
	}
	if in.WorkOrderID == "" || in.WarehouseID == "" || len(in.Lines) == 0 {
		return httpapi.Error(400, "VALIDATION_ERROR", "工单、仓库和明细必填")
	}
	if in.ReceiptDate == 0 {
		in.ReceiptDate = platform.Now()
	}
	tx, err := dwBegin(r.Context(), api, p.TenantID)
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	/* 入库单号留空自动生成：RKD-{yyyyMMdd}-{当天4位流水}，事务内取号保证不重复且当天连续 */
	in.ReceiptNo = strings.TrimSpace(in.ReceiptNo)
	if in.ReceiptNo == "" {
		in.ReceiptNo, err = nextDailyDocNoDual(r.Context(), tx, p.TenantID, "RKD", "finished_receipt", "receipt_no", docDay(in.ReceiptDate))
		if err != nil {
			return err
		}
	}
	id := platform.ID()
	if err = dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO finished_receipt(tenant_id,id,receipt_no,work_order_id,warehouse_id,receipt_date,created_employee_id,remark,created_at,created_by,created_node) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, p.TenantID, id, in.ReceiptNo, in.WorkOrderID, in.WarehouseID, in.ReceiptDate, p.EmployeeID, in.Remark, platform.Now(), p.UserID, api.Config.NodeID); err != nil {
		return httpapi.Error(409, "DUPLICATE_RECEIPT", "入库单号已存在")
	}
	for _, line := range in.Lines {
		if line.Qty <= 0 {
			return httpapi.Error(400, "VALIDATION_ERROR", "入库数量必须大于零")
		}
		var color, size string
		var passed int64
		err = dwQ(tx).QueryRow(r.Context(), `SELECT b.color,b.size,fi.passed_qty FROM final_inspection fi JOIN bundle b ON b.tenant_id=fi.tenant_id AND b.id=fi.bundle_id WHERE fi.tenant_id=$1 AND fi.id=$2 AND fi.bundle_id=$3 AND fi.work_order_id=$4 AND fi.status='confirmed' FOR SHARE OF fi`, p.TenantID, line.InspectionID, line.BundleID, in.WorkOrderID).Scan(&color, &size, &passed)
		if err != nil {
			return httpapi.Error(400, "INVALID_INSPECTION", "总检不存在、未确认或与扎不匹配")
		}
		var received int64
		if err = dwQ(tx).QueryRow(r.Context(), `SELECT COALESCE(SUM(l.qty),0) FROM finished_receipt_line l JOIN finished_receipt fr ON fr.tenant_id=l.tenant_id AND fr.id=l.receipt_id WHERE l.tenant_id=$1 AND l.bundle_id=$2 AND fr.status NOT IN ('reversed','voided')`, p.TenantID, line.BundleID).Scan(&received); err != nil {
			return err
		}
		available := passed - received
		if line.Qty > available {
			appErr := httpapi.Error(400, "QUANTITY_EXCEEDED", "入库数量超过总检合格可用余额")
			appErr.Details = map[string]any{"bundle_id": line.BundleID, "available": available, "requested": line.Qty}
			return appErr
		}
		if err = dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO finished_receipt_line(tenant_id,id,receipt_id,bundle_id,inspection_id,color,size,qty,available_snapshot) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, p.TenantID, platform.ID(), id, line.BundleID, line.InspectionID, color, size, line.Qty, available); err != nil {
			return err
		}
	}
	if err = httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "create_receipt", "finished_receipt", id, nil, in, ""); err != nil {
		return err
	}
	if err = tx.Commit(r.Context()); err != nil {
		return err
	}
	return httpapi.JSON(w, 201, map[string]any{"id": id, "status": "draft", "version": 1, "receipt_no": in.ReceiptNo})
}

/* getFinishedReceipt 入库单详情：单据头 + 明细行（含扎号、总检单号、品名/款号与可入余额，供编辑回显）。 */
func getFinishedReceipt(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var header map[string]any
	if err := api.DB.QueryRow(r.Context(), `SELECT row_to_json(t) FROM (
		SELECT fr.id,fr.receipt_no,fr.work_order_id,COALESCE(wo.work_order_code,'') AS work_order_code,fr.warehouse_id,COALESCE(w.name,'') AS warehouse_name,
			fr.status,fr.version,fr.created_at,COALESCE(fr.remark,'') AS remark
		FROM finished_receipt fr
		LEFT JOIN work_order wo ON wo.tenant_id=fr.tenant_id AND wo.id=fr.work_order_id
		LEFT JOIN warehouse w ON w.tenant_id=fr.tenant_id AND w.id=fr.warehouse_id
		WHERE fr.tenant_id=$1 AND fr.id=$2) t`, p.TenantID, r.PathValue("id")).Scan(&header); err != nil {
		return httpapi.Error(404, "NOT_FOUND", "入库单不存在")
	}
	rows, err := api.DB.Query(r.Context(), `SELECT l.id,l.bundle_id,COALESCE(b.bundle_no,''),l.inspection_id,COALESCE(fi.inspection_no,''),l.color,l.size,l.qty,fi.passed_qty,
		COALESCE(NULLIF(pr.name,''),pj.product_name,''),COALESCE(pj.style_no,''),
		(SELECT COALESCE(SUM(l2.qty),0) FROM finished_receipt_line l2 JOIN finished_receipt fr2 ON fr2.tenant_id=l2.tenant_id AND fr2.id=l2.receipt_id
			WHERE l2.tenant_id=l.tenant_id AND l2.bundle_id=l.bundle_id AND fr2.status NOT IN ('reversed','voided') AND fr2.id<>$2)
		FROM finished_receipt_line l
		LEFT JOIN bundle b ON b.tenant_id=l.tenant_id AND b.id=l.bundle_id
		LEFT JOIN final_inspection fi ON fi.tenant_id=l.tenant_id AND fi.id=l.inspection_id
		LEFT JOIN work_order wo ON wo.tenant_id=b.tenant_id AND wo.id=b.work_order_id
		LEFT JOIN product pr ON pr.tenant_id=wo.tenant_id AND pr.id=wo.product_id
		LEFT JOIN project pj ON pj.tenant_id=wo.tenant_id AND pj.id=wo.project_id
		WHERE l.tenant_id=$1 AND l.receipt_id=$2 ORDER BY l.id`, p.TenantID, r.PathValue("id"))
	if err != nil {
		return err
	}
	defer rows.Close()
	lines := []map[string]any{}
	for rows.Next() {
		var id, bundleID, bundleNo, inspectionID, inspectionNo, color, size, productName, styleNo string
		var qty, passed, receivedExcl int64
		if err := rows.Scan(&id, &bundleID, &bundleNo, &inspectionID, &inspectionNo, &color, &size, &qty, &passed, &productName, &styleNo, &receivedExcl); err != nil {
			return err
		}
		available := passed - receivedExcl
		if available < 0 {
			available = 0
		}
		lines = append(lines, map[string]any{"id": id, "bundle_id": bundleID, "bundle_no": bundleNo, "inspection_id": inspectionID, "inspection_no": inspectionNo,
			"color": color, "size": size, "qty": qty, "product_name": productName, "style_no": styleNo, "available_qty": available})
	}
	return httpapi.JSON(w, 200, map[string]any{"header": header, "lines": lines})
}

/* updateFinishedReceipt 编辑入库单（仅草稿）：更新仓库并重写明细行；
 * 可入余额按排除本单后的已入库数计算。 */
func updateFinishedReceipt(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		WarehouseID string             `json:"warehouse_id"`
		Lines       []receiptLineInput `json:"lines"`
		Remark      *string            `json:"remark"`
	}
	if err := httpapi.Decode(r, &in); err != nil {
		return err
	}
	if in.WarehouseID == "" || len(in.Lines) == 0 {
		return httpapi.Error(400, "VALIDATION_ERROR", "仓库和明细必填")
	}
	tx, err := dwBegin(r.Context(), api, p.TenantID)
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	var status, workOrderID string
	var version int64
	if err = dwQ(tx).QueryRow(r.Context(), "SELECT status,version,work_order_id FROM finished_receipt WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, r.PathValue("id")).Scan(&status, &version, &workOrderID); err != nil {
		return httpapi.Error(404, "NOT_FOUND", "入库单不存在")
	}
	if status != "draft" {
		return httpapi.Error(409, "INVALID_STATE", "仅草稿状态的入库单可编辑")
	}
	type validLine struct {
		bundleID, inspectionID, color, size string
		qty, available                      int64
	}
	validLines := []validLine{}
	for _, line := range in.Lines {
		if line.Qty <= 0 {
			return httpapi.Error(400, "VALIDATION_ERROR", "入库数量必须大于零")
		}
		var color, size string
		var passed int64
		err = dwQ(tx).QueryRow(r.Context(), `SELECT b.color,b.size,fi.passed_qty FROM final_inspection fi JOIN bundle b ON b.tenant_id=fi.tenant_id AND b.id=fi.bundle_id WHERE fi.tenant_id=$1 AND fi.id=$2 AND fi.bundle_id=$3 AND fi.work_order_id=$4 AND fi.status='confirmed' FOR SHARE OF fi`, p.TenantID, line.InspectionID, line.BundleID, workOrderID).Scan(&color, &size, &passed)
		if err != nil {
			return httpapi.Error(400, "INVALID_INSPECTION", "总检不存在、未确认或与扎不匹配")
		}
		var received int64
		if err = dwQ(tx).QueryRow(r.Context(), `SELECT COALESCE(SUM(l.qty),0) FROM finished_receipt_line l JOIN finished_receipt fr ON fr.tenant_id=l.tenant_id AND fr.id=l.receipt_id WHERE l.tenant_id=$1 AND l.bundle_id=$2 AND fr.status NOT IN ('reversed','voided') AND fr.id<>$3`, p.TenantID, line.BundleID, r.PathValue("id")).Scan(&received); err != nil {
			return err
		}
		available := passed - received
		if line.Qty > available {
			appErr := httpapi.Error(400, "QUANTITY_EXCEEDED", "入库数量超过总检合格可用余额")
			appErr.Details = map[string]any{"bundle_id": line.BundleID, "available": available, "requested": line.Qty}
			return appErr
		}
		validLines = append(validLines, validLine{line.BundleID, line.InspectionID, color, size, line.Qty, available})
	}
	if _, err = dualwrite.ExecBothResult(r.Context(), tx, "UPDATE finished_receipt SET warehouse_id=$1,remark=$2,version=version+1 WHERE tenant_id=$3 AND id=$4", in.WarehouseID, in.Remark, p.TenantID, r.PathValue("id")); err != nil {
		return err
	}
	if err = dualwrite.ExecBoth(r.Context(), tx, "DELETE FROM finished_receipt_line WHERE tenant_id=$1 AND receipt_id=$2", p.TenantID, r.PathValue("id")); err != nil {
		return err
	}
	for _, line := range validLines {
		if err = dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO finished_receipt_line(tenant_id,id,receipt_id,bundle_id,inspection_id,color,size,qty,available_snapshot) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, p.TenantID, platform.ID(), r.PathValue("id"), line.bundleID, line.inspectionID, line.color, line.size, line.qty, line.available); err != nil {
			return err
		}
	}
	if err = httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "update", "finished_receipt", r.PathValue("id"), nil, map[string]any{"warehouse_id": in.WarehouseID, "line_count": len(validLines)}, ""); err != nil {
		return err
	}
	if err = tx.Commit(r.Context()); err != nil {
		return err
	}
	return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "status": "draft", "version": version + 1})
}

/* voidFinishedReceipt 作废成品入库单：单据保留不可删除；已入库（approved）的写反向库存流水回补，
 * 未入库的直接置为已作废；作废后该单数量不再占用扎可入库余额。 */
func voidFinishedReceipt(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Version int64  `json:"version"`
		Reason  string `json:"reason"`
	}
	if err := httpapi.Decode(r, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.Reason) == "" {
		return httpapi.Error(400, "REASON_REQUIRED", "作废必须填写原因")
	}
	tx, err := dwBegin(r.Context(), api, p.TenantID)
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	var status, warehouse string
	var version int64
	if err = dwQ(tx).QueryRow(r.Context(), "SELECT status,warehouse_id,version FROM finished_receipt WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, r.PathValue("id")).Scan(&status, &warehouse, &version); err != nil {
		return httpapi.Error(404, "NOT_FOUND", "入库单不存在")
	}
	if status == "voided" || status == "reversed" {
		return httpapi.Error(409, "INVALID_STATE", "入库单已作废")
	}
	if in.Version != 0 && in.Version != version {
		return httpapi.Error(409, "VERSION_CONFLICT", "入库单已变更，请刷新后重试")
	}
	now := platform.Now()
	if status == "approved" {
		rows, queryErr := dwQ(tx).Query(r.Context(), "SELECT id,bundle_id,qty FROM finished_receipt_line WHERE tenant_id=$1 AND receipt_id=$2", p.TenantID, r.PathValue("id"))
		if queryErr != nil {
			return queryErr
		}
		type line struct {
			id, bundle string
			qty        int64
		}
		lines := []line{}
		for rows.Next() {
			var v line
			if err := rows.Scan(&v.id, &v.bundle, &v.qty); err != nil {
				rows.Close()
				return err
			}
			lines = append(lines, v)
		}
		rows.Close()
		for _, v := range lines {
			if err = dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO inventory_ledger(tenant_id,id,warehouse_id,inventory_type,source_type,source_id,bundle_id,qty_delta,occurred_at,created_at) VALUES($1,$2,$3,'finished','finished_receipt_line_reversal',$4,$5,$6,$7,$7)`, p.TenantID, platform.ID(), warehouse, v.id, v.bundle, -v.qty, now); err != nil {
				return err
			}
		}
	}
	if _, err = dualwrite.ExecBothResult(r.Context(), tx, "UPDATE finished_receipt SET status='voided',version=version+1 WHERE tenant_id=$1 AND id=$2", p.TenantID, r.PathValue("id")); err != nil {
		return err
	}
	var receiptWorkOrder string
	if err = dwQ(tx).QueryRow(r.Context(), "SELECT work_order_id FROM finished_receipt WHERE tenant_id=$1 AND id=$2", p.TenantID, r.PathValue("id")).Scan(&receiptWorkOrder); err != nil {
		return err
	}
	if err = refreshWorkOrderProgress(r.Context(), dwQ(tx), p.TenantID, receiptWorkOrder); err != nil {
		return err
	}
	if err = httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "void", "finished_receipt", r.PathValue("id"), map[string]any{"status": status}, map[string]any{"status": "voided"}, in.Reason); err != nil {
		return err
	}
	if err = tx.Commit(r.Context()); err != nil {
		return err
	}
	return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "status": "voided", "version": version + 1})
}

func transitionReceipt(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal, action, newStatus string) error {
	var in struct {
		Version int64  `json:"version"`
		Remark  string `json:"remark"`
	}
	if err := httpapi.Decode(r, &in); err != nil {
		return err
	}
	tx, err := dwBegin(r.Context(), api, p.TenantID)
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	var status, warehouse string
	if err = dwQ(tx).QueryRow(r.Context(), "SELECT status,warehouse_id FROM finished_receipt WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, r.PathValue("id")).Scan(&status, &warehouse); err != nil {
		return httpapi.Error(404, "NOT_FOUND", "入库单不存在")
	}
	/* 审核入库允许从草稿/待质检/待审批直接进入已入库（网页端一步审核）；
	 * 提交、质检确认仍按 草稿→待质检→待审批 顺序流转 */
	if action == "approve" {
		if status != "draft" && status != "pending_quality" && status != "pending_review" {
			return httpapi.Error(409, "INVALID_STATE", "入库单当前状态不允许此操作")
		}
	} else {
		expected := map[string]string{"submit": "draft", "confirm-quality": "pending_quality"}[action]
		if status != expected {
			return httpapi.Error(409, "INVALID_STATE", "入库单当前状态不允许此操作")
		}
	}
	if action == "approve" {
		rows, queryErr := dwQ(tx).Query(r.Context(), "SELECT id,bundle_id,qty FROM finished_receipt_line WHERE tenant_id=$1 AND receipt_id=$2", p.TenantID, r.PathValue("id"))
		if queryErr != nil {
			return queryErr
		}
		type line struct {
			id, bundle string
			qty        int64
		}
		lines := []line{}
		for rows.Next() {
			var v line
			if err := rows.Scan(&v.id, &v.bundle, &v.qty); err != nil {
				rows.Close()
				return err
			}
			lines = append(lines, v)
		}
		rows.Close()
		for _, v := range lines {
			if err = dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO inventory_ledger(tenant_id,id,warehouse_id,inventory_type,source_type,source_id,bundle_id,qty_delta,occurred_at,created_at) VALUES($1,$2,$3,'finished','finished_receipt_line',$4,$5,$6,$7,$7)`, p.TenantID, platform.ID(), warehouse, v.id, v.bundle, v.qty, platform.Now()); err != nil {
				return err
			}
		}
	}
	confirmation := ""
	if action == "confirm-quality" {
		confirmation = ",quality_confirmed_by=$2,quality_confirmed_at=$3"
	} else if action == "approve" {
		confirmation = ",reviewed_by=$2,reviewed_at=$3"
	}
	rowsAffected := int64(0)
	if action == "submit" {
		rowsAffected, err = dualwrite.ExecBothResult(r.Context(), tx, "UPDATE finished_receipt SET status=$1,version=version+1 WHERE tenant_id=$2 AND id=$3 AND version=$4", newStatus, p.TenantID, r.PathValue("id"), in.Version)
	} else {
		query := "UPDATE finished_receipt SET status=$1,version=version+1" + confirmation + " WHERE tenant_id=$4 AND id=$5 AND version=$6"
		rowsAffected, err = dualwrite.ExecBothResult(r.Context(), tx, query, newStatus, p.UserID, platform.Now(), p.TenantID, r.PathValue("id"), in.Version)
	}
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return httpapi.Error(409, "VERSION_CONFLICT", "入库单已变更")
	}
	var receiptWorkOrder string
	if err = dwQ(tx).QueryRow(r.Context(), "SELECT work_order_id FROM finished_receipt WHERE tenant_id=$1 AND id=$2", p.TenantID, r.PathValue("id")).Scan(&receiptWorkOrder); err != nil {
		return err
	}
	if err = refreshWorkOrderProgress(r.Context(), dwQ(tx), p.TenantID, receiptWorkOrder); err != nil {
		return err
	}
	if err = httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, action, "finished_receipt", r.PathValue("id"), map[string]any{"status": status}, map[string]any{"status": newStatus}, in.Remark); err != nil {
		return err
	}
	if err = tx.Commit(r.Context()); err != nil {
		return err
	}
	return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "status": newStatus, "version": in.Version + 1})
}

/* listShippableWorkOrders 成品可出库存：按工单分组，返回库存余额大于零的扎号及关联信息。
 * 库存按 inventory_ledger 实时汇总，发货单草稿创建时即扣减库存，因此这里直接作为可出库余额。 */
func listShippableWorkOrders(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	rows, err := api.DB.Query(r.Context(), `SELECT wo.id,wo.work_order_code,wo.project_id,COALESCE(pj.project_code,''),
		COALESCE(pj.product_name,''),COALESCE(pr.name,''),COALESCE(pj.style_no,''),
		b.id,b.bundle_no,b.color,b.size,SUM(il.qty_delta)::bigint,
		COALESCE(string_agg(DISTINCT NULLIF(COALESCE(w.name,w.code),''), '、'),'')
		FROM inventory_ledger il
		JOIN bundle b ON b.tenant_id=il.tenant_id AND b.id=il.bundle_id
		JOIN work_order wo ON wo.tenant_id=b.tenant_id AND wo.id=b.work_order_id
		LEFT JOIN project pj ON pj.tenant_id=wo.tenant_id AND pj.id=wo.project_id
		LEFT JOIN product pr ON pr.tenant_id=wo.tenant_id AND pr.id=wo.product_id
		LEFT JOIN warehouse w ON w.tenant_id=il.tenant_id AND w.id=il.warehouse_id
		WHERE il.tenant_id=$1 AND il.inventory_type='finished'
		GROUP BY wo.id,wo.work_order_code,wo.project_id,pj.project_code,pj.product_name,pr.name,pj.style_no,b.id,b.bundle_no,b.color,b.size
		HAVING SUM(il.qty_delta)>0
		ORDER BY wo.work_order_code,b.bundle_no,b.id`, p.TenantID)
	if err != nil {
		return err
	}
	defer rows.Close()
	type workOrderGroup struct {
		data     map[string]any
		bundles  []map[string]any
		totalQty int64
	}
	groups := []*workOrderGroup{}
	index := map[string]*workOrderGroup{}
	for rows.Next() {
		var workOrderID, workOrderCode, projectID, projectCode, projectProductName, productName, styleNo string
		var bundleID, bundleNo, color, size, warehouses string
		var availableQty int64
		if err := rows.Scan(&workOrderID, &workOrderCode, &projectID, &projectCode, &projectProductName, &productName, &styleNo,
			&bundleID, &bundleNo, &color, &size, &availableQty, &warehouses); err != nil {
			return err
		}
		group := index[workOrderID]
		if group == nil {
			group = &workOrderGroup{data: map[string]any{
				"work_order_id": workOrderID, "work_order_code": workOrderCode,
				"project_id": projectID, "project_code": projectCode,
				"product_name": productName, "style_no": styleNo,
			}, bundles: []map[string]any{}}
			index[workOrderID] = group
			groups = append(groups, group)
		}
		if group.data["product_name"] == "" {
			group.data["product_name"] = projectProductName
		}
		group.bundles = append(group.bundles, map[string]any{
			"bundle_id": bundleID, "bundle_no": bundleNo, "color": color, "size": size,
			"available_qty": availableQty, "warehouses": warehouses,
			"work_order_id": workOrderID, "work_order_code": workOrderCode,
			"project_id": projectID, "project_code": projectCode,
			"product_name": productName, "style_no": styleNo,
		})
		group.totalQty += availableQty
	}
	if err := rows.Err(); err != nil {
		return err
	}
	items := []map[string]any{}
	for _, group := range groups {
		group.data["bundles"] = group.bundles
		group.data["total_available_qty"] = group.totalQty
		items = append(items, group.data)
	}
	return httpapi.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func createShipment(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		ShipmentNo   string `json:"shipment_no"`
		ProjectID    string `json:"project_id"`
		ShipmentDate int64  `json:"shipment_date"`
		Lines        []struct {
			WorkOrderID string `json:"work_order_id"`
			BundleID    string `json:"bundle_id"`
			Color       string `json:"color"`
			Size        string `json:"size"`
			Qty         int64  `json:"qty"`
		} `json:"lines"`
		Remark *string `json:"remark"`
	}
	if err := httpapi.Decode(r, &in); err != nil {
		return err
	}
	if in.ProjectID == "" || len(in.Lines) == 0 {
		return httpapi.Error(400, "VALIDATION_ERROR", "项目和发货明细必填")
	}
	if in.ShipmentDate == 0 {
		in.ShipmentDate = platform.Now()
	}
	tx, err := dwBegin(r.Context(), api, p.TenantID)
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	/* 发货单号留空自动生成：FHD-{yyyyMMdd}-{5位流水}，事务内取号保证不重复且当天连续 */
	in.ShipmentNo = strings.TrimSpace(in.ShipmentNo)
	if in.ShipmentNo == "" {
		in.ShipmentNo, err = nextDailyDocNoDualWidth(r.Context(), tx, p.TenantID, "FHD", "shipment", "shipment_no", docDay(in.ShipmentDate), 5)
		if err != nil {
			return err
		}
	}
	/* 项目客户可为空（迁移 082 放开非空），shipment.customer_id 非空列用空串占位 */
	var customer string
	if err = dwQ(tx).QueryRow(r.Context(), "SELECT COALESCE(customer_id,'') FROM project WHERE tenant_id=$1 AND id=$2", p.TenantID, in.ProjectID).Scan(&customer); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return httpapi.Error(400, "INVALID_PROJECT", "项目不存在")
		}
		return err
	}
	id := platform.ID()
	if err = dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO shipment(tenant_id,id,shipment_no,project_id,customer_id,shipment_date,operator_employee_id,remark,created_at,created_by,created_node) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, p.TenantID, id, in.ShipmentNo, in.ProjectID, customer, in.ShipmentDate, p.EmployeeID, in.Remark, platform.Now(), p.UserID, api.Config.NodeID); err != nil {
		return err
	}
	seenBundles := map[string]bool{}
	for _, line := range in.Lines {
		if line.Qty <= 0 || line.BundleID == "" {
			return httpapi.Error(400, "VALIDATION_ERROR", "出货扎和数量必填")
		}
		if seenBundles[line.BundleID] {
			return httpapi.Error(400, "DUPLICATE_BUNDLE", "同一扎号不能重复录入发货明细")
		}
		seenBundles[line.BundleID] = true
		var bundleWorkOrderID, bundleProjectID, bundleColor, bundleSize string
		if err = dwQ(tx).QueryRow(r.Context(), `SELECT b.work_order_id,wo.project_id,b.color,b.size FROM bundle b
			JOIN work_order wo ON wo.tenant_id=b.tenant_id AND wo.id=b.work_order_id
			WHERE b.tenant_id=$1 AND b.id=$2`, p.TenantID, line.BundleID).Scan(&bundleWorkOrderID, &bundleProjectID, &bundleColor, &bundleSize); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return httpapi.Error(400, "INVALID_BUNDLE", "扎号不存在")
			}
			return err
		}
		if strings.TrimSpace(line.WorkOrderID) == "" {
			line.WorkOrderID = bundleWorkOrderID
		}
		if line.WorkOrderID != bundleWorkOrderID || bundleProjectID != in.ProjectID {
			return httpapi.Error(400, "BUNDLE_PROJECT_MISMATCH", "发货明细的扎号必须属于所选项目及对应工单")
		}
		if strings.TrimSpace(line.Color) == "" {
			line.Color = bundleColor
		}
		if strings.TrimSpace(line.Size) == "" {
			line.Size = bundleSize
		}
		var stock int64
		if err = dwQ(tx).QueryRow(r.Context(), "SELECT COALESCE(SUM(qty_delta),0)::bigint FROM inventory_ledger WHERE tenant_id=$1 AND bundle_id=$2 AND inventory_type='finished'", p.TenantID, line.BundleID).Scan(&stock); err != nil {
			return err
		}
		if line.Qty > stock {
			return httpapi.Error(400, "QUANTITY_EXCEEDED", "出货数量超过成品库存")
		}
		if err = dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO shipment_line(tenant_id,id,shipment_id,work_order_id,bundle_id,color,size,qty) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, p.TenantID, platform.ID(), id, line.WorkOrderID, line.BundleID, line.Color, line.Size, line.Qty); err != nil {
			return err
		}
	}
	if err = tx.Commit(r.Context()); err != nil {
		return err
	}
	return httpapi.JSON(w, 201, map[string]any{"id": id, "shipment_no": in.ShipmentNo, "status": "draft", "version": 1})
}
func confirmShipment(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Version int64 `json:"version"`
	}
	if err := httpapi.Decode(r, &in); err != nil {
		return err
	}
	tx, err := dwBegin(r.Context(), api, p.TenantID)
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	var status string
	if err = dwQ(tx).QueryRow(r.Context(), "SELECT status FROM shipment WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, r.PathValue("id")).Scan(&status); err != nil {
		return err
	}
	if status != "draft" {
		return httpapi.Error(409, "INVALID_STATE", "出货单已确认")
	}
	rows, err := dwQ(tx).Query(r.Context(), "SELECT id,bundle_id,qty FROM shipment_line WHERE tenant_id=$1 AND shipment_id=$2", p.TenantID, r.PathValue("id"))
	if err != nil {
		return err
	}
	type line struct {
		id, bundle string
		qty        int64
	}
	lines := []line{}
	for rows.Next() {
		var v line
		if err := rows.Scan(&v.id, &v.bundle, &v.qty); err != nil {
			rows.Close()
			return err
		}
		lines = append(lines, v)
	}
	rows.Close()
	for _, v := range lines {
		var warehouse string
		if err = dwQ(tx).QueryRow(r.Context(), "SELECT warehouse_id FROM inventory_ledger WHERE tenant_id=$1 AND bundle_id=$2 AND qty_delta>0 ORDER BY occurred_at DESC LIMIT 1 FOR UPDATE", p.TenantID, v.bundle).Scan(&warehouse); err != nil {
			return err
		}
		if err = dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO inventory_ledger(tenant_id,id,warehouse_id,inventory_type,source_type,source_id,bundle_id,qty_delta,occurred_at,created_at) VALUES($1,$2,$3,'finished','shipment_line',$4,$5,$6,$7,$7)`, p.TenantID, platform.ID(), warehouse, v.id, v.bundle, -v.qty, platform.Now()); err != nil {
			return err
		}
	}
	rowsAffected, err := dualwrite.ExecBothResult(r.Context(), tx, "UPDATE shipment SET status='confirmed',version=version+1 WHERE tenant_id=$1 AND id=$2 AND version=$3", p.TenantID, r.PathValue("id"), in.Version)
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return httpapi.Error(409, "VERSION_CONFLICT", "出货单已变更")
	}
	var shipmentProject string
	if err = dwQ(tx).QueryRow(r.Context(), "SELECT project_id FROM shipment WHERE tenant_id=$1 AND id=$2", p.TenantID, r.PathValue("id")).Scan(&shipmentProject); err != nil {
		return err
	}
	if err = refreshStyleProgress(r.Context(), dwQ(tx), p.TenantID, shipmentProject, platform.ID(), platform.Now()); err != nil {
		return err
	}
	if err = tx.Commit(r.Context()); err != nil {
		return err
	}
	return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "status": "confirmed", "version": in.Version + 1})
}

var _ = pgx.ErrNoRows
