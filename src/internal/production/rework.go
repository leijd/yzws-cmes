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
			rw.qty,rw.reported_qty,COALESCE(rw.process_code,''),COALESCE(rw.process_name,''),COALESCE(rw.process_snapshot_id,''),COALESCE(rw.bundle_id,fi.bundle_id,pi.bundle_id,''),COALESCE(rw.employee_id,''),COALESCE(e.name,''),rw.status,COALESCE(rw.due_at,0),rw.reason,rw.version,rw.created_at,rw.source_type,rw.kind,
			(SELECT COALESCE(SUM(ri.inspected_qty),0) FROM reinspection ri WHERE ri.tenant_id=rw.tenant_id AND ri.rework_order_id=rw.id)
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
			var id, no, inspectionID, inspectionNo, workOrderID, workOrderCode, projectCode, styleNo, productCode, productName, bundleNo, color, size, processCode, processName, processSnapshotID, bundleID, employeeID, employeeName, status, reason, sourceType, kind string
			var qty, reportedQty, reinspectedQty, dueAt, version, createdAt int64
			if err := rows.Scan(&id, &no, &inspectionID, &inspectionNo, &workOrderID, &workOrderCode, &projectCode, &styleNo, &productCode, &productName, &bundleNo, &color, &size, &qty, &reportedQty, &processCode, &processName, &processSnapshotID, &bundleID, &employeeID, &employeeName, &status, &dueAt, &reason, &version, &createdAt, &sourceType, &kind, &reinspectedQty); err != nil {
				return err
			}
			items = append(items, map[string]any{"id": id, "rework_no": no, "inspection_id": inspectionID, "inspection_no": inspectionNo, "work_order_id": workOrderID, "work_order_code": workOrderCode, "project_code": projectCode, "style_no": styleNo, "product_code": productCode, "product_name": productName, "bundle_id": bundleID, "bundle_no": bundleNo, "color": color, "size": size, "qty": qty, "reported_qty": reportedQty, "reinspected_qty": reinspectedQty, "process_snapshot_id": processSnapshotID, "process_code": processCode, "process_name": processName, "employee_id": employeeID, "employee_name": employeeName, "status": status, "due_at": dueAt, "reason": reason, "version": version, "created_at": createdAt, "source_type": sourceType, "kind": kind})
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
			/* 按件复检：总检/线检关联返工单弹窗使用，允许未报工直接复检，且同一问题件只复检一次 */
			PieceReinspect bool `json:"piece_reinspect"`
			/* 复检时登记的工序问题：同一问题件可登记多个工序，问题件号只能为该件 */
			Problems []struct {
				PieceNo            string `json:"piece_no"`
				ProcessSnapshotID  string `json:"process_snapshot_id"`
				Reason             string `json:"reason"`
				OperatorEmployeeID string `json:"operator_employee_id"`
				/* 原返工单已有工序行标记为 true；新增的其他工序问题行不传该字段 */
				Existing bool `json:"existing"`
			} `json:"problems"`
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
		var inspectionID, orderBundleID, processSnapshotID, processInspectionID *string
		var status, kind, pieceNo, orderWorkOrderID, originalProcessCode, originalProcessName, originalReason, originalEmployeeID string
		var orderQty, reportedQty int64
		if err := dwQ(tx).QueryRow(r.Context(), "SELECT inspection_id,status,qty,reported_qty,bundle_id,process_snapshot_id,kind,COALESCE(piece_no,''),COALESCE(work_order_id,''),process_inspection_id,COALESCE(process_code,''),COALESCE(process_name,''),COALESCE(reason,''),COALESCE(employee_id,'') FROM rework_order WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, r.PathValue("id")).Scan(&inspectionID, &status, &orderQty, &reportedQty, &orderBundleID, &processSnapshotID, &kind, &pieceNo, &orderWorkOrderID, &processInspectionID, &originalProcessCode, &originalProcessName, &originalReason, &originalEmployeeID); err != nil {
			return httpapi.Error(404, "NOT_FOUND", "返工单不存在")
		}
		_ = originalProcessCode
		_ = originalProcessName
		_ = originalEmployeeID
		if status == "completed" || status == "cancelled" {
			return httpapi.Error(409, "INVALID_STATE", "该返工单已结束")
		}
		if in.PieceReinspect && in.InspectedQty != orderQty {
			return httpapi.Error(400, "VALIDATION_ERROR", "按件复检需一次完成该问题件全部数量")
		}
		if !in.PieceReinspect && reportedQty <= 0 {
			return httpapi.Error(409, "REPORT_REQUIRED", "请先完成返工报工，再进行复检")
		}
		inspectionKey := ""
		if inspectionID != nil {
			inspectionKey = *inspectionID
		}
		processInspectionKey := ""
		if processInspectionID != nil {
			processInspectionKey = *processInspectionID
		}
		bundleID := ""
		if orderBundleID != nil {
			bundleID = *orderBundleID
		}
		if (bundleID == "" || orderWorkOrderID == "") && inspectionKey != "" {
			var fiBundle, fiWorkOrder string
			if err := dwQ(tx).QueryRow(r.Context(), "SELECT bundle_id,work_order_id FROM final_inspection WHERE tenant_id=$1 AND id=$2", p.TenantID, inspectionKey).Scan(&fiBundle, &fiWorkOrder); err != nil {
				return err
			}
			if bundleID == "" {
				bundleID = fiBundle
			}
			if orderWorkOrderID == "" {
				orderWorkOrderID = fiWorkOrder
			}
		}
		if (bundleID == "" || orderWorkOrderID == "") && processInspectionKey != "" {
			var piBundle, piWorkOrder string
			if err := dwQ(tx).QueryRow(r.Context(), "SELECT bundle_id,work_order_id FROM process_inspection WHERE tenant_id=$1 AND id=$2", p.TenantID, processInspectionKey).Scan(&piBundle, &piWorkOrder); err != nil {
				return err
			}
			if bundleID == "" {
				bundleID = piBundle
			}
			if orderWorkOrderID == "" {
				orderWorkOrderID = piWorkOrder
			}
		}
		var doneQty int64
		if err := dwQ(tx).QueryRow(r.Context(), "SELECT COALESCE(SUM(inspected_qty),0) FROM reinspection WHERE tenant_id=$1 AND rework_order_id=$2", p.TenantID, r.PathValue("id")).Scan(&doneQty); err != nil {
			return err
		}
		reportLimit := reportedQty
		if in.PieceReinspect {
			reportLimit = orderQty
		}
		if doneQty+in.InspectedQty > reportLimit {
			if in.PieceReinspect {
				return httpapi.Error(400, "QUANTITY_EXCEEDED", "复检数量超过返工单数量")
			}
			return httpapi.Error(400, "QUANTITY_EXCEEDED", "复检数量超过已报工数量")
		}
		if pieceNo != "" && doneQty > 0 {
			return httpapi.Error(409, "PIECE_ALREADY_REINSPECTED", "该问题件已复检，同一件只能复检一次")
		}
		/* 解析复检时登记的工序问题：问题件号必须为当前返工单对应问题件，工序必须属于该件所在扎的工单 */
		type resolvedReinspectProblem struct {
			snapshotID, code, name, reason, operatorID, operatorName string
			existing                                                 bool
		}
		resolvedProblems := make([]resolvedReinspectProblem, 0, len(in.Problems))
		expectedPieceNo := pieceNo
		for _, prob := range in.Problems {
			pn := normalizePieceNo(prob.PieceNo)
			if expectedPieceNo != "" {
				if pn != "" && pn != expectedPieceNo {
					return httpapi.Error(400, "INVALID_PIECE", "工序问题只能登记当前问题件")
				}
			} else if pn != "" {
				expectedPieceNo = pn
			}
			snapID := strings.TrimSpace(prob.ProcessSnapshotID)
			if snapID == "" {
				return httpapi.Error(400, "INVALID_PROCESS", "工序问题必须选择问题工序")
			}
			var code, name string
			var qErr error
			if bundleID != "" {
				qErr = dwQ(tx).QueryRow(r.Context(), `SELECT s.process_code,s.process_name FROM work_order_process_snapshot s
					JOIN bundle b ON b.tenant_id=s.tenant_id AND b.work_order_id=s.work_order_id
					WHERE s.tenant_id=$1 AND s.id=$2 AND b.id=$3`, p.TenantID, snapID, bundleID).Scan(&code, &name)
			} else {
				qErr = dwQ(tx).QueryRow(r.Context(), `SELECT process_code,process_name FROM work_order_process_snapshot
					WHERE tenant_id=$1 AND id=$2 AND work_order_id=$3`, p.TenantID, snapID, orderWorkOrderID).Scan(&code, &name)
			}
			if errors.Is(qErr, pgx.ErrNoRows) {
				return httpapi.Error(400, "INVALID_PROCESS", "问题工序不属于当前问题件所在生产扎")
			}
			if qErr != nil {
				return qErr
			}
			operatorID := strings.TrimSpace(prob.OperatorEmployeeID)
			operatorName := ""
			if operatorID != "" {
				var empStatus string
				if err := dwQ(tx).QueryRow(r.Context(), "SELECT name,status FROM employee WHERE tenant_id=$1 AND id=$2", p.TenantID, operatorID).Scan(&operatorName, &empStatus); err != nil {
					return httpapi.Error(400, "INVALID_OPERATOR", "工序问题报工人不存在")
				}
			} else if bundleID != "" {
				workerErr := dwQ(tx).QueryRow(r.Context(), `SELECT wr.employee_id FROM work_report wr
					WHERE wr.tenant_id=$1 AND wr.bundle_id=$2 AND wr.process_snapshot_id=$3 AND wr.review_status='approved' AND wr.report_kind<>'reversal'
					AND NOT EXISTS (SELECT 1 FROM work_report rv WHERE rv.tenant_id=wr.tenant_id AND rv.original_report_id=wr.id AND rv.report_kind='reversal')
					ORDER BY wr.created_at DESC LIMIT 1`, p.TenantID, bundleID, snapID).Scan(&operatorID)
				if workerErr != nil && !errors.Is(workerErr, pgx.ErrNoRows) {
					return workerErr
				}
				if operatorID != "" {
					_ = dwQ(tx).QueryRow(r.Context(), "SELECT name FROM employee WHERE tenant_id=$1 AND id=$2", p.TenantID, operatorID).Scan(&operatorName)
				}
			}
			resolvedProblems = append(resolvedProblems, resolvedReinspectProblem{snapshotID: snapID, code: code, name: name, reason: strings.TrimSpace(prob.Reason), operatorID: operatorID, operatorName: operatorName, existing: prob.Existing})
		}
		if pieceNo == "" && expectedPieceNo != "" {
			pieceNo = expectedPieceNo
		}
		/* 复检时出现其他工序问题：原工序复检结果照常记录，但不新建总检单；
		 * 新工序问题作为返工记录写入原总检单的返工单，供后续重新复检。 */
		originalSnapshotID := ""
		if processSnapshotID != nil {
			originalSnapshotID = *processSnapshotID
		}
		newProblems := make([]resolvedReinspectProblem, 0)
		for _, prob := range resolvedProblems {
			isNew := !prob.existing
			if !isNew && originalSnapshotID != "" && prob.snapshotID != originalSnapshotID {
				isNew = true
			}
			if !isNew && strings.TrimSpace(originalReason) != "" && strings.TrimSpace(prob.reason) != strings.TrimSpace(originalReason) {
				isNew = true
			}
			if isNew {
				newProblems = append(newProblems, prob)
			}
		}
		hasNewProblems := len(newProblems) > 0
		now := platform.Now()
		id := platform.ID()
		if err := dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO reinspection(tenant_id,id,rework_order_id,inspected_qty,passed_qty,rework_qty,scrapped_qty,inspector_employee_id,inspection_id,remark,created_at,updated_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$11)`, p.TenantID, id, r.PathValue("id"), in.InspectedQty, in.PassedQty, in.ReworkQty, in.ScrappedQty, in.InspectorEmployeeID, inspectionID, optionalText(&in.Remark), now); err != nil {
			return err
		}
		for _, prob := range resolvedProblems {
			if err := dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO reinspection_problem(tenant_id,id,reinspection_id,rework_order_id,piece_no,process_snapshot_id,process_code,process_name,reason,operator_employee_id,operator_name,created_at)
				VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, p.TenantID, platform.ID(), id, r.PathValue("id"), pieceNo, prob.snapshotID, prob.code, prob.name, prob.reason, inspectionText(prob.operatorID), prob.operatorName, now); err != nil {
				return err
			}
		}
		if in.PassedQty > 0 && inspectionID != nil && !hasNewProblems {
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
			if in.PassedQty > 0 && !hasNewProblems {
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
		/* 同一问题件可能因多部位原因存在多条返工单：复检该件后统一置为已完成，避免重复复检 */
		if pieceNo != "" && inspectionKey != "" {
			if _, err := dualwrite.ExecBothResult(r.Context(), tx, `UPDATE rework_order SET status='completed',version=version+1,updated_at=$1
				WHERE tenant_id=$2 AND kind='rework' AND inspection_id=$3 AND piece_no=$4 AND id<>$5 AND status NOT IN ('completed','cancelled')`,
				now, p.TenantID, inspectionKey, pieceNo, r.PathValue("id")); err != nil {
				return err
			}
		}
		/* 复检发现的新工序问题：作为新的返工单写入原总检单（同一问题件），状态为返工中，等待重新复检 */
		if hasNewProblems {
			for _, prob := range newProblems {
				reason := prob.reason
				if reason == "" {
					reason = "复检发现工序问题"
				}
				if err := insertAutoRework(r.Context(), tx, api, p, p.TenantID, inspectionKey, processInspectionKey, orderWorkOrderID, bundleID, prob.snapshotID, prob.code, prob.name, prob.operatorID, reason, pieceNo, 1); err != nil {
					return err
				}
			}
		}
		if err := httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "reinspect", "rework_order", r.PathValue("id"), nil, in, ""); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		resp := map[string]any{"id": id, "passed_qty": in.PassedQty, "status": nextStatus}
		if hasNewProblems {
			resp["problem_recorded"] = true
		}
		return httpapi.JSON(w, 201, resp)
	})

	/* 检验单关联单据：返工单列表、报废单列表（报废单含已建补做单） */
	api.Handle("GET /api/v1/final-inspections/{id}/related-orders", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return listRelatedOrders(api, w, r, p, "final_inspection", r.PathValue("id"))
	})
	api.Handle("GET /api/v1/process-inspections/{id}/related-orders", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return listRelatedOrders(api, w, r, p, "process_inspection", r.PathValue("id"))
	})
	/* 检验单复检历史：按问题件展示一次或多次复检记录及工序问题 */
	api.Handle("GET /api/v1/final-inspections/{id}/reinspections", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return listInspectionReinspections(api, w, r, p, r.PathValue("id"))
	})
	api.Handle("GET /api/v1/process-inspections/{id}/reinspections", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return listInspectionReinspections(api, w, r, p, r.PathValue("id"))
	})
	/* 报废单添加补做单 */
	api.Handle("POST /api/v1/scrap-orders/{id}/remake", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return createRemakeFromScrap(api, w, r, p)
	})
}

/* listInspectionReinspections 返回检验单关联返工单的复检历史（同件可多轮），含登记的工序问题 */
func listInspectionReinspections(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal, inspectionID string) error {
	rows, err := api.DB.Query(r.Context(), `SELECT ri.id,ri.rework_order_id,rw.rework_no,COALESCE(rw.piece_no,''),COALESCE(rw.kind,'rework'),
		COALESCE(rw.process_code,''),COALESCE(rw.process_name,''),COALESCE(rw.reason,''),
		ri.inspected_qty,ri.passed_qty,ri.rework_qty,ri.scrapped_qty,COALESCE(e.name,''),COALESCE(ri.remark,''),ri.created_at
		FROM reinspection ri
		JOIN rework_order rw ON rw.tenant_id=ri.tenant_id AND rw.id=ri.rework_order_id
		LEFT JOIN employee e ON e.tenant_id=ri.tenant_id AND e.id=ri.inspector_employee_id
		WHERE ri.tenant_id=$1 AND (rw.inspection_id=$2 OR rw.process_inspection_id=$2)
		ORDER BY ri.created_at,ri.id`, p.TenantID, inspectionID)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	indexByID := map[string]int{}
	for rows.Next() {
		var id, reworkOrderID, reworkNo, pieceNo, kind, processCode, processName, orderReason, inspectorName, remark string
		var inspectedQty, passedQty, reworkQty, scrappedQty, createdAt int64
		if err := rows.Scan(&id, &reworkOrderID, &reworkNo, &pieceNo, &kind, &processCode, &processName, &orderReason,
			&inspectedQty, &passedQty, &reworkQty, &scrappedQty, &inspectorName, &remark, &createdAt); err != nil {
			return err
		}
		indexByID[id] = len(items)
		items = append(items, map[string]any{
			"id": id, "rework_order_id": reworkOrderID, "rework_no": reworkNo, "piece_no": pieceNo, "kind": kind,
			"process_code": processCode, "process_name": processName, "order_reason": orderReason,
			"inspected_qty": inspectedQty, "passed_qty": passedQty, "rework_qty": reworkQty, "scrapped_qty": scrappedQty,
			"inspector_name": inspectorName, "remark": remark, "created_at": createdAt, "problems": []map[string]any{},
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	probRows, err := api.DB.Query(r.Context(), `SELECT rp.reinspection_id,rp.piece_no,rp.process_code,rp.process_name,rp.reason,rp.operator_name
		FROM reinspection_problem rp
		JOIN reinspection ri ON ri.tenant_id=rp.tenant_id AND ri.id=rp.reinspection_id
		JOIN rework_order rw ON rw.tenant_id=ri.tenant_id AND rw.id=ri.rework_order_id
		WHERE rp.tenant_id=$1 AND (rw.inspection_id=$2 OR rw.process_inspection_id=$2)
		ORDER BY rp.created_at,rp.id`, p.TenantID, inspectionID)
	if err != nil {
		return err
	}
	defer probRows.Close()
	problemKeys := map[string]bool{}
	for probRows.Next() {
		var reinspectionID, pieceNo, processCode, processName, reason, operatorName string
		if err := probRows.Scan(&reinspectionID, &pieceNo, &processCode, &processName, &reason, &operatorName); err != nil {
			return err
		}
		problemKeys[pieceNo+"|"+processCode+"|"+reason] = true
		idx, ok := indexByID[reinspectionID]
		if !ok {
			continue
		}
		problems := items[idx]["problems"].([]map[string]any)
		items[idx]["problems"] = append(problems, map[string]any{
			"piece_no": pieceNo, "process_code": processCode, "process_name": processName, "reason": reason, "operator_name": operatorName,
		})
	}
	if err := probRows.Err(); err != nil {
		return err
	}
	/* 追加当前待复检的返工单（含复检发现其他工序问题后更新的原返工单），用于重新复检展示 */
	activeRows, err := api.DB.Query(r.Context(), `SELECT rw.id,rw.rework_no,COALESCE(rw.piece_no,''),COALESCE(rw.kind,'rework'),
		COALESCE(rw.process_code,''),COALESCE(rw.process_name,''),COALESCE(rw.reason,''),COALESCE(e.name,''),rw.created_at
		FROM rework_order rw LEFT JOIN employee e ON e.tenant_id=rw.tenant_id AND e.id=rw.employee_id
		WHERE rw.tenant_id=$1 AND (rw.inspection_id=$2 OR rw.process_inspection_id=$2)
		AND rw.status NOT IN ('completed','cancelled')
		ORDER BY rw.created_at,rw.id`, p.TenantID, inspectionID)
	if err != nil {
		return err
	}
	activeKeys := map[string]bool{}
	for activeRows.Next() {
		var id, reworkNo, pieceNo, kind, processCode, processName, orderReason, workerName string
		var createdAt int64
		if err := activeRows.Scan(&id, &reworkNo, &pieceNo, &kind, &processCode, &processName, &orderReason, &workerName, &createdAt); err != nil {
			activeRows.Close()
			return err
		}
		key := pieceNo + "|" + processCode + "|" + orderReason
		/* 仅把复检发现的新工序问题对应的新返工单作为待复检记录，避免混入无关的在返工单 */
		if !problemKeys[key] {
			continue
		}
		activeKeys[key] = true
		items = append(items, map[string]any{
			"id": "pending-" + id, "rework_order_id": id, "rework_no": reworkNo, "piece_no": pieceNo, "kind": kind,
			"process_code": processCode, "process_name": processName, "order_reason": orderReason,
			"inspected_qty": 0, "passed_qty": 0, "rework_qty": 0, "scrapped_qty": 0,
			"inspector_name": "", "worker_name": workerName, "remark": "", "created_at": createdAt, "problems": []map[string]any{}, "pending": true,
		})
	}
	activeErr := activeRows.Err()
	activeRows.Close()
	if activeErr != nil {
		return activeErr
	}
	/* 兼容历史数据：已复检合格但同时登记了其他工序问题的记录，补一条待复检记录 */
	originalLen := len(items)
	synthKeys := map[string]bool{}
	for i := 0; i < originalLen; i++ {
		item := items[i]
		if pending, _ := item["pending"].(bool); pending {
			continue
		}
		probs, _ := item["problems"].([]map[string]any)
		if len(probs) == 0 {
			continue
		}
		baseCode, _ := item["process_code"].(string)
		basePiece, _ := item["piece_no"].(string)
		baseReworkOrder, _ := item["rework_order_id"].(string)
		baseReworkNo, _ := item["rework_no"].(string)
		baseKind, _ := item["kind"].(string)
		for _, prob := range probs {
			pc, _ := prob["process_code"].(string)
			pn, _ := prob["process_name"].(string)
			pr, _ := prob["reason"].(string)
			if pc == "" || pc == baseCode {
				continue
			}
			key := basePiece + "|" + pc + "|" + pr
			if activeKeys[key] || synthKeys[key] {
				continue
			}
			synthKeys[key] = true
			items = append(items, map[string]any{
				"id": "problem-" + baseReworkOrder + "-" + pc, "rework_order_id": baseReworkOrder, "rework_no": baseReworkNo, "piece_no": basePiece, "kind": baseKind,
				"process_code": pc, "process_name": pn, "order_reason": pr,
				"inspected_qty": 0, "passed_qty": 0, "rework_qty": 0, "scrapped_qty": 0,
				"inspector_name": "", "remark": "", "created_at": item["created_at"], "problems": []map[string]any{}, "pending": true,
			})
		}
	}
	return httpapi.JSON(w, 200, map[string]any{"items": items})
}

/* listRelatedOrders 按检验单返回关联返工单与报废单，供总检/线检操作栏弹窗展示 */
func listRelatedOrders(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal, sourceType, inspectionID string) error {
	reworkRows, err := api.DB.Query(r.Context(), `SELECT rw.id,rw.rework_no,rw.qty,rw.reported_qty,rw.status,COALESCE(rw.employee_id,''),COALESCE(e.name,''),COALESCE(rw.reason,''),rw.kind,COALESCE(rw.due_at,0),rw.created_at,COALESCE(rw.scrap_order_id,''),
		COALESCE(rw.piece_no,''),COALESCE(rw.process_code,''),COALESCE(rw.process_name,''),COALESCE(rw.process_snapshot_id,''),COALESCE(rw.bundle_id,''),
		COALESCE(ri.inspected_qty,0),COALESCE(ri.passed_qty,0),COALESCE(ri.rework_qty,0),COALESCE(ri.scrapped_qty,0)
		FROM rework_order rw LEFT JOIN employee e ON e.tenant_id=rw.tenant_id AND e.id=rw.employee_id
		LEFT JOIN (SELECT tenant_id,rework_order_id,SUM(inspected_qty) inspected_qty,SUM(passed_qty) passed_qty,SUM(rework_qty) rework_qty,SUM(scrapped_qty) scrapped_qty
			FROM reinspection GROUP BY tenant_id,rework_order_id) ri ON ri.tenant_id=rw.tenant_id AND ri.rework_order_id=rw.id
		WHERE rw.tenant_id=$1 AND rw.kind='rework' AND (rw.inspection_id=$2 OR rw.process_inspection_id=$2) ORDER BY rw.created_at DESC`, p.TenantID, inspectionID)
	if err != nil {
		return err
	}
	defer reworkRows.Close()
	reworkOrders := []map[string]any{}
	for reworkRows.Next() {
		var id, no, status, employeeID, employeeName, reason, kind, scrapOrderID, pieceNo, processCode, processName, processSnapshotID, bundleID string
		var qty, reported, dueAt, createdAt, reinspectedQty, passedQty, reworkQty, scrappedQty int64
		if err := reworkRows.Scan(&id, &no, &qty, &reported, &status, &employeeID, &employeeName, &reason, &kind, &dueAt, &createdAt, &scrapOrderID,
			&pieceNo, &processCode, &processName, &processSnapshotID, &bundleID, &reinspectedQty, &passedQty, &reworkQty, &scrappedQty); err != nil {
			return err
		}
		reworkOrders = append(reworkOrders, map[string]any{"id": id, "rework_no": no, "qty": qty, "reported_qty": reported, "status": status, "employee_id": employeeID, "employee_name": employeeName, "reason": reason, "kind": kind, "due_at": dueAt, "created_at": createdAt, "scrap_order_id": scrapOrderID,
			"piece_no": pieceNo, "process_snapshot_id": processSnapshotID, "bundle_id": bundleID, "process_code": processCode, "process_name": processName,
			"reinspected_qty": reinspectedQty, "reinspect_passed_qty": passedQty, "reinspect_rework_qty": reworkQty, "reinspect_scrapped_qty": scrappedQty})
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
