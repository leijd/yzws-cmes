package production

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/dualwrite"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/jackc/pgx/v5"
)

/* 线检问题件：与总检表单一致的问题件登记行 */
type processInspectionPieceInput struct {
	PieceNo            string  `json:"piece_no"`
	Disposal           string  `json:"disposal"`
	ProcessSnapshotID  string  `json:"process_snapshot_id"`
	Reason             *string `json:"reason"`
	OperatorEmployeeID *string `json:"operator_employee_id"`
}

func registerProcessInspections(api *httpapi.API) {
	api.Handle("GET /api/v1/process-inspections", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return listProcessInspections(api, w, r, p)
	})
	api.Handle("POST /api/v1/process-inspections", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return createProcessInspection(api, w, r, p)
	})
	api.Handle("POST /api/v1/process-inspections/{id}/confirm", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return confirmProcessInspection(api, w, r, p)
	})
	api.Handle("POST /api/v1/process-inspections/{id}/rework", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return createProcessRework(api, w, r, p)
	})
	api.Handle("GET /api/v1/bundles/{id}/inspection-actual-qty", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		includePending := r.URL.Query().Get("include_pending") == "1" || strings.EqualFold(r.URL.Query().Get("include_pending"), "true")
		qty, err := bundleInspectionActualQty(r.Context(), api, p.TenantID, r.PathValue("id"), strings.TrimSpace(r.URL.Query().Get("process_snapshot_id")), includePending)
		if err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"actual_qty": qty})
	})
	/* 总检问题件「原工序报工人」自动带出：按扎号+工序反查该扎该工序最近一个已审批报工人；
	 * 查不到返回空，前端允许手填。 */
	api.Handle("GET /api/v1/bundles/{id}/process-operator", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		processSnapshotID := strings.TrimSpace(r.URL.Query().Get("process_snapshot_id"))
		if processSnapshotID == "" {
			return httpapi.Error(400, "VALIDATION_ERROR", "process_snapshot_id 必填")
		}
		var employeeID, employeeName string
		err := api.DB.QueryRow(r.Context(), `SELECT wr.employee_id,COALESCE(e.name,'') FROM work_report wr
			LEFT JOIN employee e ON e.tenant_id=wr.tenant_id AND e.id=wr.employee_id
			WHERE wr.tenant_id=$1 AND wr.bundle_id=$2 AND wr.process_snapshot_id=$3 AND wr.review_status='approved' AND wr.report_kind<>'reversal'
			AND NOT EXISTS (SELECT 1 FROM work_report rv WHERE rv.tenant_id=wr.tenant_id AND rv.original_report_id=wr.id AND rv.report_kind='reversal')
			ORDER BY wr.created_at DESC LIMIT 1`, p.TenantID, r.PathValue("id"), processSnapshotID).Scan(&employeeID, &employeeName)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return httpapi.JSON(w, http.StatusOK, map[string]any{"employee_id": "", "employee_name": ""})
			}
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"employee_id": employeeID, "employee_name": employeeName})
	})
	/* 指定扎已报工的工序及报工总数：巡检单的工序选项与巡检数上限都以此为口径 */
	api.Handle("GET /api/v1/process-inspections/reported-processes", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		bundleID := strings.TrimSpace(r.URL.Query().Get("bundle_id"))
		if bundleID == "" {
			return httpapi.Error(400, "VALIDATION_ERROR", "bundle_id 必填")
		}
		rows, err := api.DB.Query(r.Context(), `SELECT s.id,s.process_code,s.process_name,COALESCE(SUM(wr.good_qty+wr.defect_qty),0)::bigint
			FROM work_order_process_snapshot s
			JOIN bundle b ON b.tenant_id=s.tenant_id AND b.id=$2 AND b.work_order_id=s.work_order_id
			JOIN work_report wr ON wr.tenant_id=s.tenant_id AND wr.process_snapshot_id=s.id AND wr.bundle_id=b.id
				AND wr.report_kind<>'reversal' AND wr.review_status IN ('pending','approved')
				AND NOT EXISTS (SELECT 1 FROM work_report rv WHERE rv.tenant_id=wr.tenant_id AND rv.original_report_id=wr.id AND rv.report_kind='reversal')
			WHERE s.tenant_id=$1
			GROUP BY s.id,s.process_code,s.process_name,s.sequence_no
			ORDER BY s.sequence_no`, p.TenantID, bundleID)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, code, name string
			var qty int64
			if err := rows.Scan(&id, &code, &name, &qty); err != nil {
				return err
			}
			items = append(items, map[string]any{"process_snapshot_id": id, "process_code": code, "process_name": name, "reported_qty": qty})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"items": items})
	})
}

func listProcessInspections(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	rows, err := api.DB.Query(r.Context(), `SELECT pi.id,pi.inspection_no,pi.work_order_id,wo.work_order_code,pi.project_id,pj.project_code,COALESCE(pj.style_no,''),COALESCE(pj.style_name,''),pi.product_id,pr.product_code,pr.name,COALESCE(pr.spec,''),
		COALESCE(co.cutting_no,''),
		(SELECT string_agg(COALESCE(bp.part_name,bp.part_code), '、' ORDER BY bp.sort_no,bp.id) FROM bundle_part bp WHERE bp.tenant_id=pi.tenant_id AND bp.bundle_id=pi.bundle_id AND bp.status='active'),
		pi.process_snapshot_id,pi.process_code,pi.process_name,pi.bundle_id,b.bundle_no,b.color,b.size,COALESCE(pi.part_text,''),
		pi.inspected_qty,pi.passed_qty,pi.rework_qty,pi.scrapped_qty,pi.inspector_employee_id,COALESCE(e.name,''),pi.status,COALESCE(pi.remark,''),pi.version,pi.created_at
		FROM process_inspection pi
		JOIN work_order wo ON wo.tenant_id=pi.tenant_id AND wo.id=pi.work_order_id
		JOIN project pj ON pj.tenant_id=pi.tenant_id AND pj.id=pi.project_id
		JOIN product pr ON pr.tenant_id=pi.tenant_id AND pr.id=pi.product_id
		JOIN bundle b ON b.tenant_id=pi.tenant_id AND b.id=pi.bundle_id
		LEFT JOIN cutting_detail cd ON cd.tenant_id=b.tenant_id AND cd.id=b.cutting_detail_id
		LEFT JOIN cutting_order co ON co.tenant_id=cd.tenant_id AND co.id=cd.cutting_order_id
		LEFT JOIN employee e ON e.tenant_id=pi.tenant_id AND e.id=pi.inspector_employee_id
		WHERE pi.tenant_id=$1 ORDER BY pi.created_at DESC LIMIT 200`, p.TenantID)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id, no, workOrderID, workOrderCode, projectID, projectCode, styleNo, styleName, productID, productCode, productName, spec, cuttingNo, partText, inspectionPart string
		var processSnapshotID, processCode, processName, bundleID, bundleNo, color, size, inspectorID, inspectorName, status, remark string
		var inspected, passed, rework, scrapped, version, createdAt int64
		if err := rows.Scan(&id, &no, &workOrderID, &workOrderCode, &projectID, &projectCode, &styleNo, &styleName, &productID, &productCode, &productName, &spec, &cuttingNo, &partText,
			&processSnapshotID, &processCode, &processName, &bundleID, &bundleNo, &color, &size, &inspectionPart,
			&inspected, &passed, &rework, &scrapped, &inspectorID, &inspectorName, &status, &remark, &version, &createdAt); err != nil {
			return err
		}
		pieces := []map[string]any{}
		prows, perr := api.DB.Query(r.Context(), `SELECT piece_no,disposal,COALESCE(process_snapshot_id,''),process_code,process_name,COALESCE(reason,''),COALESCE(operator_employee_id,''),operator_name FROM process_inspection_piece WHERE tenant_id=$1 AND process_inspection_id=$2 ORDER BY created_at,id`, p.TenantID, id)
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
		items = append(items, map[string]any{
			"id": id, "inspection_no": no, "work_order_id": workOrderID, "work_order_code": workOrderCode,
			"project_id": projectID, "project_code": projectCode, "style_no": styleNo, "style_name": styleName, "product_id": productID, "product_code": productCode, "product_name": productName,
			"spec": spec, "cutting_no": cuttingNo, "part_text": partText, "inspection_part": inspectionPart,
			"process_snapshot_id": processSnapshotID, "process_code": processCode, "process_name": processName,
			"bundle_id": bundleID, "bundle_no": bundleNo, "color": color, "size": size,
			"inspected_qty": inspected, "passed_qty": passed, "rework_qty": rework, "scrapped_qty": scrapped,
			"inspector_employee_id": inspectorID, "inspector_name": inspectorName,
			"status": status, "remark": remark, "version": version, "created_at": createdAt, "pieces": pieces,
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return httpapi.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func createProcessInspection(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		InspectionNo        string `json:"inspection_no"`
		WorkOrderID         string `json:"work_order_id"`
		ProcessSnapshotID   string `json:"process_snapshot_id"`
		BundleID            string `json:"bundle_id"`
		PartText            string `json:"part_text"`
		InspectedQty        int64  `json:"inspected_qty"`
		PassedQty           int64  `json:"passed_qty"`
		ReworkQty           int64  `json:"rework_qty"`
		ScrappedQty         int64  `json:"scrapped_qty"`
		InspectorEmployeeID string                        `json:"inspector_employee_id"`
		Remark              string                        `json:"remark"`
		Pieces              []processInspectionPieceInput `json:"pieces"`
	}
	if err := httpapi.Decode(r, &in); err != nil {
		return err
	}
	if in.WorkOrderID == "" || in.ProcessSnapshotID == "" || in.BundleID == "" || in.ReworkQty < 0 || in.ScrappedQty < 0 {
		return httpapi.Error(400, "VALIDATION_ERROR", "工单、工序、扎必填，不合格数和报废数不能为负")
	}
	in.InspectorEmployeeID = p.EmployeeID
	if in.InspectorEmployeeID == "" {
		return httpapi.Error(400, "NO_EMPLOYEE_PROFILE", "当前账号未关联员工档案")
	}
	tx, err := dwBegin(r.Context(), api, p.TenantID)
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	var projectID, productID, processCode, processName string
	if err := dwQ(tx).QueryRow(r.Context(), `SELECT w.project_id,w.product_id,s.process_code,s.process_name FROM work_order w JOIN work_order_process_snapshot s ON s.tenant_id=w.tenant_id AND s.work_order_id=w.id AND s.id=$3 WHERE w.tenant_id=$1 AND w.id=$2`, p.TenantID, in.WorkOrderID, in.ProcessSnapshotID).Scan(&projectID, &productID, &processCode, &processName); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return httpapi.Error(404, "NOT_FOUND", "工单或工序不存在")
		}
		return err
	}
	var bundleWorkOrder string
	if err := dwQ(tx).QueryRow(r.Context(), "SELECT work_order_id FROM bundle WHERE tenant_id=$1 AND id=$2", p.TenantID, in.BundleID).Scan(&bundleWorkOrder); err != nil {
		return httpapi.Error(404, "NOT_FOUND", "扎不存在")
	}
	if bundleWorkOrder != in.WorkOrderID {
		return httpapi.Error(400, "BUNDLE_NOT_IN_WORK_ORDER", "扎不属于该工单")
	}
	/* 巡检数以该扎该工序“审核后合格件数”为准，合格数=实际件数-不合格数-报废数 */
	remaining, err := remainingInspectionQty(r.Context(), dwQ(tx), api, p.TenantID, in.BundleID, in.ProcessSnapshotID, "process_inspection", true)
	if err != nil {
		return err
	}
	if remaining <= 0 {
		return httpapi.Error(400, "NO_APPROVED_QTY", "该扎该工序没有可巡检的审核后实际件数")
	}
	/* 与总检一致：登记了问题件时，返工/报废件数按问题件号去重统计，忽略前端传来的汇总数 */
	if len(in.Pieces) > 0 {
		disposals := map[string]string{}
		reworkNos, scrapNos := map[string]bool{}, map[string]bool{}
		for _, pc := range in.Pieces {
			no := strings.Join(strings.Fields(pc.PieceNo), "")
			if no == "" {
				return httpapi.Error(400, "VALIDATION_ERROR", "问题件号必填")
			}
			disposal := strings.TrimSpace(pc.Disposal)
			if disposal == "" {
				disposal = "rework"
			}
			if disposal != "rework" && disposal != "scrapped" {
				return httpapi.Error(400, "VALIDATION_ERROR", "问题件处置只能是返工或报废")
			}
			if prev, ok := disposals[no]; ok && prev != disposal {
				return httpapi.Error(400, "VALIDATION_ERROR", "问题件 "+no+" 的处置方式只能取其一（不能既是返工件又是报废件）")
			}
			disposals[no] = disposal
			if disposal == "scrapped" {
				scrapNos[no] = true
			} else {
				reworkNos[no] = true
			}
		}
		in.ReworkQty = int64(len(reworkNos))
		in.ScrappedQty = int64(len(scrapNos))
	}
	if in.ReworkQty+in.ScrappedQty > remaining {
		return httpapi.Error(400, "QUANTITY_EXCEEDED", "不合格数+报废数不能大于该扎可检实际件数 "+strconv.FormatInt(remaining, 10))
	}
	in.InspectedQty = remaining
	in.PassedQty = remaining - in.ReworkQty - in.ScrappedQty
	id, now := platform.ID(), platform.Now()
	inspectionNo := strings.TrimSpace(in.InspectionNo)
	if inspectionNo == "" {
		inspectionNo = "PI-" + platform.ShortID()
	}
	if err := dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO process_inspection(tenant_id,id,inspection_no,work_order_id,project_id,product_id,process_snapshot_id,process_code,process_name,bundle_id,part_text,inspected_qty,passed_qty,rework_qty,scrapped_qty,inspector_employee_id,inspection_date,status,remark,created_at,created_by,created_node,updated_at,updated_by,updated_node,version)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,'pending',$18,$17,$19,$20,$17,$19,$20,1)`, p.TenantID, id, inspectionNo, in.WorkOrderID, projectID, productID, in.ProcessSnapshotID, processCode, processName, in.BundleID, optionalText(&in.PartText), in.InspectedQty, in.PassedQty, in.ReworkQty, in.ScrappedQty, in.InspectorEmployeeID, now, optionalText(&in.Remark), p.UserID, api.Config.NodeID); err != nil {
		if isUniqueViolation(err) {
			return httpapi.Error(409, "DUPLICATE_INSPECTION", "巡检单号已存在")
		}
		return err
	}
	/* 问题件明细登记（与总检表单一致） */
	for _, pc := range in.Pieces {
		no := strings.Join(strings.Fields(pc.PieceNo), "")
		if no == "" {
			continue
		}
		disposal := strings.TrimSpace(pc.Disposal)
		if disposal == "" {
			disposal = "rework"
		}
		var code, name string
		if pc.ProcessSnapshotID != "" {
			_ = dwQ(tx).QueryRow(r.Context(), `SELECT process_code,process_name FROM work_order_process_snapshot WHERE tenant_id=$1 AND id=$2`, p.TenantID, pc.ProcessSnapshotID).Scan(&code, &name)
		}
		var operatorName string
		if pc.OperatorEmployeeID != nil && strings.TrimSpace(*pc.OperatorEmployeeID) != "" {
			_ = dwQ(tx).QueryRow(r.Context(), `SELECT COALESCE(name,'') FROM employee WHERE tenant_id=$1 AND id=$2`, p.TenantID, *pc.OperatorEmployeeID).Scan(&operatorName)
		}
		reason := optionalText(pc.Reason)
		if err := dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO process_inspection_piece(tenant_id,id,process_inspection_id,bundle_id,piece_no,disposal,process_snapshot_id,process_code,process_name,reason,operator_employee_id,operator_name,created_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, p.TenantID, platform.ID(), id, in.BundleID, no, disposal,
			inspectionText(pc.ProcessSnapshotID), code, name, reason, pc.OperatorEmployeeID, operatorName, now); err != nil {
			return err
		}
	}
	if err := httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "create", "process_inspection", id, nil, in, ""); err != nil {
		return err
	}
	if err := tx.Commit(r.Context()); err != nil {
		return err
	}
	return httpapi.JSON(w, http.StatusCreated, map[string]any{"id": id, "inspection_no": inspectionNo, "status": "pending", "version": 1})
}

func confirmProcessInspection(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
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
	var status, bundleID, processSnapshotID, workOrderID, processCode, processName string
	var version, reworkQty, scrappedQty int64
	if err := dwQ(tx).QueryRow(r.Context(), "SELECT status,version,bundle_id,process_snapshot_id,work_order_id,process_code,process_name,rework_qty,scrapped_qty FROM process_inspection WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, r.PathValue("id")).Scan(&status, &version, &bundleID, &processSnapshotID, &workOrderID, &processCode, &processName, &reworkQty, &scrappedQty); err != nil {
		return httpapi.Error(404, "NOT_FOUND", "巡检单不存在")
	}
	if status != "pending" || (in.Version != 0 && in.Version != version) {
		return httpapi.Error(409, "INVALID_STATE", "巡检单已确认或版本不一致")
	}
	now := platform.Now()
	if err := dualwrite.ExecBoth(r.Context(), tx, "UPDATE process_inspection SET status='confirmed',version=version+1,updated_at=$1,updated_by=$2,updated_node=$3 WHERE tenant_id=$4 AND id=$5", now, p.UserID, api.Config.NodeID, p.TenantID, r.PathValue("id")); err != nil {
		return err
	}
	/* C.5.3 质量分流台账：确认时次品入返工中、报废入报废分量 */
	if err := writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, bundleID, "rework", "in", reworkQty, processSnapshotID, "process_inspection", r.PathValue("id"), "巡检确认-次品返工"); err != nil {
		return err
	}
	if err := writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, bundleID, "scrapped", "in", scrappedQty, processSnapshotID, "process_inspection", r.PathValue("id"), "巡检确认-报废"); err != nil {
		return err
	}
	if err := autoReworkProcessInspection(r.Context(), tx, api, p, r.PathValue("id"), workOrderID, bundleID, processSnapshotID, processCode, processName, reworkQty); err != nil {
		return err
	}
	if err := autoScrapProcessInspection(r.Context(), tx, api, p, r.PathValue("id"), workOrderID, bundleID, processSnapshotID, processCode, processName, scrappedQty); err != nil {
		return err
	}
	if err := httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "confirm", "process_inspection", r.PathValue("id"), map[string]any{"status": status}, map[string]any{"status": "confirmed"}, ""); err != nil {
		return err
	}
	if err := tx.Commit(r.Context()); err != nil {
		return err
	}
	return httpapi.JSON(w, http.StatusOK, map[string]any{"id": r.PathValue("id"), "status": "confirmed", "version": version + 1})
}

func createProcessRework(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		ReworkNo   string  `json:"rework_no"`
		Kind       string  `json:"kind"`
		EmployeeID *string `json:"employee_id"`
		Qty        int64   `json:"qty"`
		DueAt      *int64  `json:"due_at"`
		Reason     string  `json:"reason"`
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
	if in.Qty <= 0 || strings.TrimSpace(in.Reason) == "" {
		return httpapi.Error(400, "VALIDATION_ERROR", "数量和原因必填")
	}
	tx, err := dwBegin(r.Context(), api, p.TenantID)
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	var inspectionNo, workOrderID, bundleID, processSnapshotID, processCode, processName, status string
	var reworkQty, scrappedQty int64
	if err := dwQ(tx).QueryRow(r.Context(), `SELECT inspection_no,work_order_id,bundle_id,process_snapshot_id,process_code,process_name,rework_qty,scrapped_qty,status FROM process_inspection WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, p.TenantID, r.PathValue("id")).Scan(&inspectionNo, &workOrderID, &bundleID, &processSnapshotID, &processCode, &processName, &reworkQty, &scrappedQty, &status); err != nil {
		return httpapi.Error(404, "NOT_FOUND", "巡检单不存在")
	}
	if status != "confirmed" {
		return httpapi.Error(409, "INVALID_STATE", "巡检确认后才能创建返工/补做单")
	}
	if kind == "rework" {
		var already int64
		if err := dwQ(tx).QueryRow(r.Context(), "SELECT COALESCE(SUM(qty),0) FROM rework_order WHERE tenant_id=$1 AND process_inspection_id=$2 AND kind='rework' AND status<>'cancelled'", p.TenantID, r.PathValue("id")).Scan(&already); err != nil {
			return err
		}
		if already+in.Qty > reworkQty {
			remain := reworkQty - already
			if remain < 0 {
				remain = 0
			}
			return httpapi.Error(400, "QUANTITY_EXCEEDED", "返工数量超过巡检返工数（可建 "+itoa(remain)+" 件）")
		}
	} else {
		balance, err := scrappedBalance(r.Context(), dwQ(tx), p.TenantID, "process_inspection", r.PathValue("id"), scrappedQty)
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
	if err := dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO rework_order(tenant_id,id,rework_no,inspection_id,process_inspection_id,work_order_id,bundle_id,process_snapshot_id,process_code,process_name,employee_id,qty,due_at,status,reason,created_at,version,updated_at,source_type,kind,origin_type,origin_id)
		VALUES($1,$2,$3,NULL,$4,$5,$6,$7,$8,$9,$10,$11,$12,'pending',$13,$14,1,$14,'process_inspection',$15,'process_inspection',$4)`, p.TenantID, id, reworkNo, r.PathValue("id"), workOrderID, bundleID, processSnapshotID, processCode, processName, in.EmployeeID, in.Qty, in.DueAt, strings.TrimSpace(in.Reason), now, kind); err != nil {
		if isUniqueViolation(err) {
			return httpapi.Error(409, "DUPLICATE_REWORK_NO", "返工/补做单号已存在")
		}
		return err
	}
	/* 补做：报废分量出、补做中分量入（返工分量在巡检确认时已入返工中） */
	if kind == "remake" {
		if err := writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, bundleID, "scrapped", "out", in.Qty, processSnapshotID, "process_inspection", r.PathValue("id"), "转补做："+reworkNo); err != nil {
			return err
		}
		if err := writeQualitySplit(r.Context(), tx, p, api.Config.NodeID, bundleID, "remake", "in", in.Qty, processSnapshotID, "rework_order", id, "补做："+strings.TrimSpace(in.Reason)); err != nil {
			return err
		}
	}
	if err := httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "create", "rework_order", id, nil, in, ""); err != nil {
		return err
	}
	if err := tx.Commit(r.Context()); err != nil {
		return err
	}
	return httpapi.JSON(w, http.StatusCreated, map[string]any{"id": id, "rework_no": reworkNo, "inspection_no": inspectionNo, "process_code": processCode, "process_name": processName, "status": "pending", "version": 1})
}
