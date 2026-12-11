package production

import (
	"errors"
	"net/http"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/dualwrite"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/jackc/pgx/v5"
)

func registerRework(api *httpapi.API) {
	api.Handle("GET /api/v1/rework-orders", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		rows, err := api.DB.Query(r.Context(), `SELECT rw.id,rw.rework_no,COALESCE(rw.inspection_id,rw.process_inspection_id),COALESCE(fi.inspection_no,pi.inspection_no),COALESCE(rw.work_order_id,fi.work_order_id),wo.work_order_code,pj.project_code,COALESCE(pj.style_no,''),pr.product_code,pr.name,b.bundle_no,b.color,b.size,
			rw.qty,rw.reported_qty,COALESCE(rw.process_code,''),COALESCE(rw.process_name,''),COALESCE(rw.employee_id,''),COALESCE(e.name,''),rw.status,COALESCE(rw.due_at,0),rw.reason,rw.version,rw.created_at,rw.source_type,rw.kind
			FROM rework_order rw
			LEFT JOIN final_inspection fi ON fi.tenant_id=rw.tenant_id AND fi.id=rw.inspection_id
			LEFT JOIN process_inspection pi ON pi.tenant_id=rw.tenant_id AND pi.id=rw.process_inspection_id
			JOIN work_order wo ON wo.tenant_id=rw.tenant_id AND wo.id=COALESCE(rw.work_order_id,fi.work_order_id)
			JOIN project pj ON pj.tenant_id=wo.tenant_id AND pj.id=wo.project_id
			JOIN product pr ON pr.tenant_id=pj.tenant_id AND pr.id=pj.product_id
			JOIN bundle b ON b.tenant_id=rw.tenant_id AND b.id=COALESCE(rw.bundle_id,fi.bundle_id)
			LEFT JOIN employee e ON e.tenant_id=rw.tenant_id AND e.id=rw.employee_id
			WHERE rw.tenant_id=$1 ORDER BY rw.created_at DESC`, p.TenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, no, inspectionID, inspectionNo, workOrderID, workOrderCode, projectCode, styleNo, productCode, productName, bundleNo, color, size, processCode, processName, employeeID, employeeName, status, reason, sourceType, kind string
			var qty, reportedQty, dueAt, version, createdAt int64
			if err := rows.Scan(&id, &no, &inspectionID, &inspectionNo, &workOrderID, &workOrderCode, &projectCode, &styleNo, &productCode, &productName, &bundleNo, &color, &size, &qty, &reportedQty, &processCode, &processName, &employeeID, &employeeName, &status, &dueAt, &reason, &version, &createdAt, &sourceType, &kind); err != nil {
				return err
			}
			items = append(items, map[string]any{"id": id, "rework_no": no, "inspection_id": inspectionID, "inspection_no": inspectionNo, "work_order_id": workOrderID, "work_order_code": workOrderCode, "project_code": projectCode, "style_no": styleNo, "product_code": productCode, "product_name": productName, "bundle_no": bundleNo, "color": color, "size": size, "qty": qty, "reported_qty": reportedQty, "process_code": processCode, "process_name": processName, "employee_id": employeeID, "employee_name": employeeName, "status": status, "due_at": dueAt, "reason": reason, "version": version, "created_at": createdAt, "source_type": sourceType, "kind": kind})
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})

	api.Handle("POST /api/v1/rework-orders", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			ReworkNo                string  `json:"rework_no"`
			Kind                    string  `json:"kind"`
			InspectionID            string  `json:"inspection_id"`
			DefectRecordID          *string `json:"defect_record_id"`
			TaskID                  *string `json:"task_id"`
			ResponsibilityProcessID *string `json:"responsibility_process_id"`
			EmployeeID              *string `json:"employee_id"`
			Qty                     int64   `json:"qty"`
			DueAt                   *int64  `json:"due_at"`
			Reason                  string  `json:"reason"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		kind := strings.TrimSpace(in.Kind)
		if kind == "" {
			kind = "rework"
		}
		if kind != "rework" && kind != "remake" {
			return httpapi.Error(400, "VALIDATION_ERROR", "kind 只能是 rework 或 remake")
		}
		if in.InspectionID == "" || in.Qty <= 0 || strings.TrimSpace(in.Reason) == "" {
			return httpapi.Error(400, "VALIDATION_ERROR", "总检单、数量和原因必填")
		}
		tx, err := dwBegin(r.Context(), api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		var reworkQty, scrappedQty int64
		var status, fiBundleID string
		if err := dwQ(tx).QueryRow(r.Context(), "SELECT rework_qty,scrapped_qty,status,bundle_id FROM final_inspection WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, in.InspectionID).Scan(&reworkQty, &scrappedQty, &status, &fiBundleID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return httpapi.Error(404, "NOT_FOUND", "总检记录不存在")
			}
			return err
		}
		if status != "confirmed" {
			return httpapi.Error(409, "INVALID_STATE", "总检确认后才能创建返工/补做单")
		}
		if kind == "rework" {
			var already int64
			if err := dwQ(tx).QueryRow(r.Context(), "SELECT COALESCE(SUM(qty),0) FROM rework_order WHERE tenant_id=$1 AND inspection_id=$2 AND kind='rework' AND status<>'cancelled'", p.TenantID, in.InspectionID).Scan(&already); err != nil {
				return err
			}
		if already+in.Qty > reworkQty {
			remain := reworkQty - already
			if remain < 0 {
				remain = 0
			}
			return httpapi.Error(400, "QUANTITY_EXCEEDED", "返工数量超过总检返工数（可建 "+itoa(remain)+" 件）")
		}
		} else {
			balance, err := scrappedBalance(r.Context(), dwQ(tx), p.TenantID, "final_inspection", in.InspectionID, scrappedQty)
			if err != nil {
				return err
			}
			if in.Qty > balance {
				return httpapi.Error(400, "QUANTITY_EXCEEDED", "补做数量超过报废可补余额（可补 "+itoa(balance)+"）")
			}
		}
		id := platform.ID()
		reworkNo := strings.TrimSpace(in.ReworkNo)
		if reworkNo == "" {
			prefix := "RW-"
			if kind == "remake" {
				prefix = "RM-"
			}
			reworkNo = prefix + platform.ShortID()
		}
		now := platform.Now()
		if err := dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO rework_order(tenant_id,id,rework_no,inspection_id,defect_record_id,task_id,responsibility_process_id,employee_id,qty,due_at,status,reason,created_at,version,updated_at,kind,origin_type,origin_id)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'pending',$11,$12,1,$12,$13,'final_inspection',$4)`, p.TenantID, id, reworkNo, in.InspectionID, in.DefectRecordID, in.TaskID, in.ResponsibilityProcessID, in.EmployeeID, in.Qty, in.DueAt, strings.TrimSpace(in.Reason), now, kind); err != nil {
			if isUniqueViolation(err) {
				return httpapi.Error(409, "DUPLICATE_REWORK_NO", "返工/补做单号已存在")
			}
			return err
		}
		/* 补做：报废分量出、补做中分量入 */
		if kind == "remake" {
			if err := writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, fiBundleID, "scrapped", "out", in.Qty, "", "final_inspection", in.InspectionID, "转补做："+reworkNo); err != nil {
				return err
			}
			if err := writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, fiBundleID, "remake", "in", in.Qty, "", "rework_order", id, "补做："+strings.TrimSpace(in.Reason)); err != nil {
				return err
			}
		}
		if err := httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "create", "rework_order", id, nil, in, ""); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 201, map[string]any{"id": id, "rework_no": reworkNo, "status": "pending", "version": 1})
	})

	api.Handle("GET /api/v1/rework-orders/{id}", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var order map[string]any
		if err := api.DB.QueryRow(r.Context(), "SELECT row_to_json(t) FROM (SELECT * FROM rework_order WHERE tenant_id=$1 AND id=$2) t", p.TenantID, r.PathValue("id")).Scan(&order); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return httpapi.Error(404, "NOT_FOUND", "返工单不存在")
			}
			return err
		}
		rows, err := api.DB.Query(r.Context(), `SELECT id,inspected_qty,passed_qty,rework_qty,scrapped_qty,inspector_employee_id,COALESCE(remark,''),created_at FROM reinspection WHERE tenant_id=$1 AND rework_order_id=$2 ORDER BY created_at`, p.TenantID, r.PathValue("id"))
		if err != nil {
			return err
		}
		defer rows.Close()
		reinspections := []map[string]any{}
		for rows.Next() {
			var id, inspector, remark string
			var inspected, passed, rework, scrapped, createdAt int64
			if err := rows.Scan(&id, &inspected, &passed, &rework, &scrapped, &inspector, &remark, &createdAt); err != nil {
				return err
			}
			reinspections = append(reinspections, map[string]any{"id": id, "inspected_qty": inspected, "passed_qty": passed, "rework_qty": rework, "scrapped_qty": scrapped, "inspector_employee_id": inspector, "remark": remark, "created_at": createdAt})
		}
		return httpapi.JSON(w, 200, map[string]any{"order": order, "reinspections": reinspections})
	})

	api.Handle("POST /api/v1/rework-orders/{id}/assign", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			EmployeeID string  `json:"employee_id"`
			TaskID     *string `json:"task_id"`
			DueAt      *int64  `json:"due_at"`
			Reason     string  `json:"reason"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if in.EmployeeID == "" {
			return httpapi.Error(400, "VALIDATION_ERROR", "请选择返工人员")
		}
		tx, err := dwBegin(r.Context(), api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		var status string
		var version int64
		if err := dwQ(tx).QueryRow(r.Context(), "SELECT status,version FROM rework_order WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, r.PathValue("id")).Scan(&status, &version); err != nil {
			return httpapi.Error(404, "NOT_FOUND", "返工单不存在")
		}
		if status == "completed" || status == "cancelled" {
			return httpapi.Error(409, "INVALID_STATE", "已完成或已取消的返工单不能分派")
		}
		if err := dualwrite.ExecBoth(r.Context(), tx, `UPDATE rework_order SET employee_id=$1,task_id=COALESCE($2,task_id),due_at=COALESCE($3,due_at),status='assigned',version=version+1,updated_at=$4 WHERE tenant_id=$5 AND id=$6`, in.EmployeeID, in.TaskID, in.DueAt, platform.Now(), p.TenantID, r.PathValue("id")); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "status": "assigned", "version": version + 1})
	})

	api.Handle("POST /api/v1/rework-orders/{id}/report", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			Qty    int64  `json:"qty"`
			Remark string `json:"remark"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if in.Qty <= 0 {
			return httpapi.Error(400, "VALIDATION_ERROR", "返工报工数量必须大于零")
		}
		if p.EmployeeID == "" {
			return httpapi.Error(400, "NO_EMPLOYEE_PROFILE", "当前账号未关联员工档案")
		}
		tx, err := dwBegin(r.Context(), api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		var status string
		var orderQty, reportedQty, version int64
		if err := dwQ(tx).QueryRow(r.Context(), "SELECT status,qty,reported_qty,version FROM rework_order WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, r.PathValue("id")).Scan(&status, &orderQty, &reportedQty, &version); err != nil {
			return httpapi.Error(404, "NOT_FOUND", "返工单不存在")
		}
		if status == "completed" || status == "cancelled" {
			return httpapi.Error(409, "INVALID_STATE", "已完成或已取消的返工单不能报工")
		}
		if reportedQty+in.Qty > orderQty {
			return httpapi.Error(400, "QUANTITY_EXCEEDED", "返工报工数量超过返工单数量")
		}
		now := platform.Now()
		if err := dualwrite.ExecBoth(r.Context(), tx, "UPDATE rework_order SET reported_qty=reported_qty+$1,reported_at=$2,reported_by=$3,status='reported',version=version+1,updated_at=$2 WHERE tenant_id=$4 AND id=$5", in.Qty, now, p.EmployeeID, p.TenantID, r.PathValue("id")); err != nil {
			return err
		}
		if err := httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "report", "rework_order", r.PathValue("id"), map[string]any{"reported_qty": reportedQty}, map[string]any{"reported_qty": reportedQty + in.Qty}, in.Remark); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "reported_qty": reportedQty + in.Qty, "status": "reported", "version": version + 1})
	})

	api.Handle("POST /api/v1/rework-orders/{id}/reinspections", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			InspectedQty        int64  `json:"inspected_qty"`
			PassedQty           int64  `json:"passed_qty"`
			ReworkQty           int64  `json:"rework_qty"`
			ScrappedQty         int64  `json:"scrapped_qty"`
			InspectorEmployeeID string `json:"inspector_employee_id"`
			Remark              string `json:"remark"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if in.InspectedQty <= 0 || in.PassedQty < 0 || in.ReworkQty < 0 || in.ScrappedQty < 0 || in.InspectedQty != in.PassedQty+in.ReworkQty+in.ScrappedQty {
			return httpapi.Error(400, "INSPECTION_QUANTITY_MISMATCH", "复检数量必须等于合格+返工+报废")
		}
		if in.InspectorEmployeeID == "" {
			in.InspectorEmployeeID = p.EmployeeID
		}
		if in.InspectorEmployeeID == "" {
			return httpapi.Error(400, "NO_EMPLOYEE_PROFILE", "当前账号未关联员工档案")
		}
		tx, err := dwBegin(r.Context(), api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		var inspectionID, orderBundleID, processSnapshotID *string
		var status, kind string
		var orderQty, reportedQty int64
		if err := dwQ(tx).QueryRow(r.Context(), "SELECT inspection_id,status,qty,reported_qty,bundle_id,process_snapshot_id,kind FROM rework_order WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, r.PathValue("id")).Scan(&inspectionID, &status, &orderQty, &reportedQty, &orderBundleID, &processSnapshotID, &kind); err != nil {
			return httpapi.Error(404, "NOT_FOUND", "返工单不存在")
		}
		if status == "completed" || status == "cancelled" {
			return httpapi.Error(409, "INVALID_STATE", "该返工单已结束")
		}
		if reportedQty <= 0 {
			return httpapi.Error(409, "REPORT_REQUIRED", "请先完成返工报工，再进行复检")
		}
		var doneQty int64
		if err := dwQ(tx).QueryRow(r.Context(), "SELECT COALESCE(SUM(inspected_qty),0) FROM reinspection WHERE tenant_id=$1 AND rework_order_id=$2", p.TenantID, r.PathValue("id")).Scan(&doneQty); err != nil {
			return err
		}
		if doneQty+in.InspectedQty > reportedQty {
			return httpapi.Error(400, "QUANTITY_EXCEEDED", "复检数量超过已报工数量")
		}
		id := platform.ID()
		now := platform.Now()
		if err := dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO reinspection(tenant_id,id,rework_order_id,inspected_qty,passed_qty,rework_qty,scrapped_qty,inspector_employee_id,inspection_id,remark,created_at,updated_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$11)`, p.TenantID, id, r.PathValue("id"), in.InspectedQty, in.PassedQty, in.ReworkQty, in.ScrappedQty, in.InspectorEmployeeID, inspectionID, optionalText(&in.Remark), now); err != nil {
			return err
		}
		if in.PassedQty > 0 && inspectionID != nil {
			var inspectionNo, workOrderID, bundleID string
			var originalInspected int64
			if err := dwQ(tx).QueryRow(r.Context(), "SELECT inspection_no,work_order_id,bundle_id,inspected_qty FROM final_inspection WHERE tenant_id=$1 AND id=$2", p.TenantID, *inspectionID).Scan(&inspectionNo, &workOrderID, &bundleID, &originalInspected); err != nil {
				return err
			}
			if err := dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO final_inspection(tenant_id,id,inspection_no,work_order_id,bundle_id,inspected_qty,passed_qty,rework_qty,scrapped_qty,inspector_employee_id,inspection_date,handling_result,status,original_inspection_id,remark,created_at,created_by,created_node,version,updated_at)
				VALUES($1,$2,$3,$4,$5,$6,$6,0,0,$7,$8,'rework_passed','confirmed',$9,$10,$8,$11,$12,1,$8)`, p.TenantID, platform.ID(), inspectionNo+"-R"+platform.ID()[:6], workOrderID, bundleID, in.PassedQty, in.InspectorEmployeeID, now, inspectionID, optionalText(&in.Remark), p.UserID, api.Config.NodeID); err != nil {
				return err
			}
		}
		/* C.5.3 质量分流台账：复检合格回到合格在流，再报废从返工/补做中转到报废分量 */
		splitBundleID := ""
		if orderBundleID != nil {
			splitBundleID = *orderBundleID
		}
		if splitBundleID == "" && inspectionID != nil {
			if err := dwQ(tx).QueryRow(r.Context(), "SELECT bundle_id FROM final_inspection WHERE tenant_id=$1 AND id=$2", p.TenantID, *inspectionID).Scan(&splitBundleID); err != nil {
				return err
			}
		}
		if splitBundleID != "" {
			snapID := ""
			if processSnapshotID != nil {
				snapID = *processSnapshotID
			}
			if kind != "remake" {
				kind = "rework"
			}
			if in.PassedQty > 0 {
				if err := writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, splitBundleID, kind, "out", in.PassedQty, snapID, "rework_order", r.PathValue("id"), "复检合格"); err != nil {
					return err
				}
				if err := writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, splitBundleID, "normal", "in", in.PassedQty, snapID, "rework_order", r.PathValue("id"), "复检合格回流"); err != nil {
					return err
				}
			}
			if in.ScrappedQty > 0 {
				if err := writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, splitBundleID, kind, "out", in.ScrappedQty, snapID, "rework_order", r.PathValue("id"), "复检报废"); err != nil {
					return err
				}
				if err := writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, splitBundleID, "scrapped", "in", in.ScrappedQty, snapID, "rework_order", r.PathValue("id"), "复检报废"); err != nil {
					return err
				}
			}
		}
		nextStatus := status
		if doneQty+in.InspectedQty >= orderQty {
			nextStatus = "completed"
		} else {
			nextStatus = "assigned"
		}
		if err := dualwrite.ExecBoth(r.Context(), tx, "UPDATE rework_order SET status=$1,version=version+1,updated_at=$2 WHERE tenant_id=$3 AND id=$4", nextStatus, now, p.TenantID, r.PathValue("id")); err != nil {
			return err
		}
		if err := httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "reinspect", "rework_order", r.PathValue("id"), nil, in, ""); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 201, map[string]any{"id": id, "passed_qty": in.PassedQty, "status": nextStatus})
	})

	/* 检验单关联单据：返工单列表、报废单列表（报废单含已建补做单） */
	api.Handle("GET /api/v1/final-inspections/{id}/related-orders", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return listRelatedOrders(api, w, r, p, "final_inspection", r.PathValue("id"))
	})
	api.Handle("GET /api/v1/process-inspections/{id}/related-orders", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return listRelatedOrders(api, w, r, p, "process_inspection", r.PathValue("id"))
	})
	/* 报废单添加补做单 */
	api.Handle("POST /api/v1/scrap-orders/{id}/remake", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return createRemakeFromScrap(api, w, r, p)
	})
}

/* listRelatedOrders 按检验单返回关联返工单与报废单，供总检/线检操作栏弹窗展示 */
func listRelatedOrders(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal, sourceType, inspectionID string) error {
	reworkRows, err := api.DB.Query(r.Context(), `SELECT rw.id,rw.rework_no,rw.qty,rw.reported_qty,rw.status,COALESCE(e.name,''),COALESCE(rw.reason,''),rw.kind,COALESCE(rw.due_at,0),rw.created_at,COALESCE(rw.scrap_order_id,'')
		FROM rework_order rw LEFT JOIN employee e ON e.tenant_id=rw.tenant_id AND e.id=rw.employee_id
		WHERE rw.tenant_id=$1 AND rw.kind='rework' AND (rw.inspection_id=$2 OR rw.process_inspection_id=$2) ORDER BY rw.created_at DESC`, p.TenantID, inspectionID)
	if err != nil {
		return err
	}
	defer reworkRows.Close()
	reworkOrders := []map[string]any{}
	for reworkRows.Next() {
		var id, no, status, employeeName, reason, kind, scrapOrderID string
		var qty, reported, dueAt, createdAt int64
		if err := reworkRows.Scan(&id, &no, &qty, &reported, &status, &employeeName, &reason, &kind, &dueAt, &createdAt, &scrapOrderID); err != nil {
			return err
		}
		reworkOrders = append(reworkOrders, map[string]any{"id": id, "rework_no": no, "qty": qty, "reported_qty": reported, "status": status, "employee_name": employeeName, "reason": reason, "kind": kind, "due_at": dueAt, "created_at": createdAt, "scrap_order_id": scrapOrderID})
	}
	if err := reworkRows.Err(); err != nil {
		return err
	}
	scrapRows, err := api.DB.Query(r.Context(), `SELECT id,scrap_no,COALESCE(piece_no,''),qty,status,process_code,process_name,COALESCE(reason,''),created_at
		FROM scrap_order WHERE tenant_id=$1 AND source_type=$2 AND (inspection_id=$3 OR process_inspection_id=$3) ORDER BY created_at DESC`, p.TenantID, sourceType, inspectionID)
	if err != nil {
		return err
	}
	defer scrapRows.Close()
	scrapOrders := []map[string]any{}
	for scrapRows.Next() {
		var id, no, pieceNo, status, code, name, reason string
		var qty, createdAt int64
		if err := scrapRows.Scan(&id, &no, &pieceNo, &qty, &status, &code, &name, &reason, &createdAt); err != nil {
			return err
		}
		remakes := []map[string]any{}
		var remadeQty int64
		rrows, rerr := api.DB.Query(r.Context(), `SELECT id,rework_no,qty,status,COALESCE(reason,''),created_at FROM rework_order WHERE tenant_id=$1 AND scrap_order_id=$2 AND kind='remake' AND status<>'cancelled' ORDER BY created_at DESC`, p.TenantID, id)
		if rerr != nil {
			return rerr
		}
		for rrows.Next() {
			var rid, rno, rstatus, rreason string
			var rqty, rcreated int64
			if rerr = rrows.Scan(&rid, &rno, &rqty, &rstatus, &rreason, &rcreated); rerr != nil {
				break
			}
			remadeQty += rqty
			remakes = append(remakes, map[string]any{"id": rid, "rework_no": rno, "qty": rqty, "status": rstatus, "reason": rreason, "created_at": rcreated})
		}
		rerr2 := rrows.Err()
		rrows.Close()
		if rerr != nil {
			return rerr
		}
		if rerr2 != nil {
			return rerr2
		}
		scrapOrders = append(scrapOrders, map[string]any{"id": id, "scrap_no": no, "piece_no": pieceNo, "qty": qty, "status": status, "process_code": code, "process_name": name, "reason": reason, "created_at": createdAt, "remade_qty": remadeQty, "remake_orders": remakes})
	}
	if err := scrapRows.Err(); err != nil {
		return err
	}
	return httpapi.JSON(w, 200, map[string]any{"rework_orders": reworkOrders, "scrap_orders": scrapOrders})
}

/* createRemakeFromScrap 从报废单生成补做单：复用报废余额校验与质量分流 */
func createRemakeFromScrap(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Qty    int64  `json:"qty"`
		Reason string `json:"reason"`
		DueAt  *int64 `json:"due_at"`
	}
	if err := httpapi.Decode(r, &in); err != nil {
		return err
	}
	if in.Qty <= 0 || strings.TrimSpace(in.Reason) == "" {
		return httpapi.Error(400, "VALIDATION_ERROR", "补做数量和原因必填")
	}
	tx, err := dwBegin(r.Context(), api, p.TenantID)
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	var sourceType, inspectionID, processInspectionID, workOrderID, bundleID, processSnapshotID, processCode, processName, status string
	var scrapQty int64
	if err := dwQ(tx).QueryRow(r.Context(), `SELECT source_type,COALESCE(inspection_id,''),COALESCE(process_inspection_id,''),work_order_id,bundle_id,COALESCE(process_snapshot_id,''),process_code,process_name,status,qty FROM scrap_order WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, p.TenantID, r.PathValue("id")).Scan(&sourceType, &inspectionID, &processInspectionID, &workOrderID, &bundleID, &processSnapshotID, &processCode, &processName, &status, &scrapQty); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return httpapi.Error(404, "NOT_FOUND", "报废单不存在")
		}
		return err
	}
	if status == "cancelled" {
		return httpapi.Error(409, "INVALID_STATE", "已取消的报废单不能补做")
	}
	var already int64
	if err := dwQ(tx).QueryRow(r.Context(), "SELECT COALESCE(SUM(qty),0) FROM rework_order WHERE tenant_id=$1 AND scrap_order_id=$2 AND kind='remake' AND status<>'cancelled'", p.TenantID, r.PathValue("id")).Scan(&already); err != nil {
		return err
	}
	if already+in.Qty > scrapQty {
		return httpapi.Error(400, "QUANTITY_EXCEEDED", "补做数量超过该报废单可补数（可补 "+itoa(scrapQty-already)+" 件）")
	}
	/* 同时受检验单报废余额约束，避免绕过原补做入口重复开单 */
	var inspectionScrappedQty int64
	if sourceType == "final_inspection" {
		err = dwQ(tx).QueryRow(r.Context(), "SELECT COALESCE(scrapped_qty,0) FROM final_inspection WHERE tenant_id=$1 AND id=$2", p.TenantID, inspectionID).Scan(&inspectionScrappedQty)
	} else {
		err = dwQ(tx).QueryRow(r.Context(), "SELECT COALESCE(scrapped_qty,0) FROM process_inspection WHERE tenant_id=$1 AND id=$2", p.TenantID, processInspectionID).Scan(&inspectionScrappedQty)
	}
	if err != nil {
		return httpapi.Error(404, "NOT_FOUND", "关联检验单不存在")
	}
	balance, err := scrappedBalance(r.Context(), dwQ(tx), p.TenantID, sourceType, mapOriginID(inspectionID, processInspectionID), inspectionScrappedQty)
	if err != nil {
		return err
	}
	if in.Qty > balance {
		return httpapi.Error(400, "QUANTITY_EXCEEDED", "补做数量超过报废可补余额（可补 "+itoa(balance)+" 件）")
	}
	id := platform.ID()
	reworkNo := "RM-" + platform.ShortID()
	now := platform.Now()
	if err := dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO rework_order(tenant_id,id,rework_no,inspection_id,process_inspection_id,work_order_id,bundle_id,process_snapshot_id,process_code,process_name,qty,due_at,status,reason,created_at,version,updated_at,kind,origin_type,origin_id,scrap_order_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,'pending',$13,$14,1,$14,'remake',$15,$16,$17)`, p.TenantID, id, reworkNo,
		inspectionText(inspectionID), inspectionText(processInspectionID), inspectionText(workOrderID), inspectionText(bundleID), inspectionText(processSnapshotID), processCode, processName,
		in.Qty, in.DueAt, strings.TrimSpace(in.Reason), now, sourceType, mapOriginID(inspectionID, processInspectionID), r.PathValue("id")); err != nil {
		if isUniqueViolation(err) {
			return httpapi.Error(409, "DUPLICATE_REWORK_NO", "补做单号已存在")
		}
		return err
	}
	if err := writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, bundleID, "scrapped", "out", in.Qty, processSnapshotID, sourceType, mapOriginID(inspectionID, processInspectionID), "报废单补做："+reworkNo); err != nil {
		return err
	}
	if err := writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, bundleID, "remake", "in", in.Qty, processSnapshotID, "rework_order", id, "补做："+strings.TrimSpace(in.Reason)); err != nil {
		return err
	}
	if err := httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "create", "rework_order", id, nil, in, ""); err != nil {
		return err
	}
	if err := tx.Commit(r.Context()); err != nil {
		return err
	}
	return httpapi.JSON(w, 201, map[string]any{"id": id, "rework_no": reworkNo, "status": "pending", "version": 1})
}
