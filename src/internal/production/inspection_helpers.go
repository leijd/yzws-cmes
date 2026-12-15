package production

import (
	"context"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/dualwrite"
	"clothp/internal/httpapi"
	"clothp/internal/platform"

	"github.com/jackc/pgx/v5"
)

/*
bundleInspectionActualQty 返回扎在指定口径下的实际件数：
  - includePending=true：线检口径，该工序待审+已审的报工件数（good+defect）
  - includePending=false：总检口径，最后一道工序已审批合格数（good）
    已冲销和冲销单本身不计入。
*/
func bundleInspectionActualQty(ctx context.Context, api *httpapi.API, tenantID, bundleID, processSnapshotID string, includePending bool) (int64, error) {
	seqExpr := "(SELECT MAX(s.sequence_no) FROM work_order_process_snapshot s WHERE s.tenant_id=wr.tenant_id AND s.work_order_id=wr.work_order_id AND s.snapshot_version=COALESCE((SELECT process_snapshot_version FROM bundle WHERE tenant_id=wr.tenant_id AND id=wr.bundle_id),1))"
	args := []any{tenantID, bundleID}
	if processSnapshotID != "" {
		seqExpr = "(SELECT s.sequence_no FROM work_order_process_snapshot s WHERE s.tenant_id=wr.tenant_id AND s.id=$3)"
		args = append(args, processSnapshotID)
	}
	qtyExpr := "SUM(wr.good_qty)"
	statusExpr := "wr.review_status='approved'"
	if includePending {
		qtyExpr = "SUM(wr.good_qty+wr.defect_qty)"
		statusExpr = "wr.review_status IN ('pending','approved')"
	}
	query := `SELECT COALESCE(` + qtyExpr + `,0)::bigint FROM work_report wr
		JOIN work_order_process_snapshot s ON s.tenant_id=wr.tenant_id AND s.id=wr.process_snapshot_id
		JOIN bundle b ON b.tenant_id=wr.tenant_id AND b.id=wr.bundle_id
		WHERE wr.tenant_id=$1 AND wr.bundle_id=$2 AND wr.report_kind<>'reversal' AND ` + statusExpr + `
		AND s.snapshot_version=COALESCE(b.process_snapshot_version,1)
		AND s.sequence_no=` + seqExpr + `
		AND NOT EXISTS (SELECT 1 FROM work_report rv WHERE rv.tenant_id=wr.tenant_id AND rv.original_report_id=wr.id AND rv.report_kind='reversal')`
	var qty int64
	if err := api.DBW.QueryRow(ctx, query, args...).Scan(&qty); err != nil {
		if err == pgx.ErrNoRows {
			return 0, nil
		}
		return 0, err
	}
	return qty, nil
}

/* remainingInspectionQty 返回该扎尚未被检验占用的审核后件数 */
func remainingInspectionQty(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, api *httpapi.API, tenantID, bundleID, processSnapshotID, sourceTable string, includePending bool) (int64, error) {
	actual, err := bundleInspectionActualQty(ctx, api, tenantID, bundleID, processSnapshotID, includePending)
	if err != nil {
		return 0, err
	}
	var used int64
	if processSnapshotID != "" {
		err = q.QueryRow(ctx, `SELECT COALESCE(SUM(inspected_qty),0) FROM process_inspection WHERE tenant_id=$1 AND bundle_id=$2 AND process_snapshot_id=$3 AND status<>'reversed'`, tenantID, bundleID, processSnapshotID).Scan(&used)
	} else {
		err = q.QueryRow(ctx, `SELECT COALESCE(SUM(inspected_qty),0) FROM final_inspection WHERE tenant_id=$1 AND bundle_id=$2 AND status NOT IN ('reversed','voided')`, tenantID, bundleID).Scan(&used)
	}
	if err != nil {
		return 0, err
	}
	remaining := actual - used
	if remaining < 0 {
		remaining = 0
	}
	return remaining, nil
}

type finalInspectionDefect struct {
	ProcessSnapshotID string
	ProcessCode       string
	ProcessName       string
	SequenceNo        int
	DefectQty         int64
	ScrappedQty       int64
}

/* inspectionPieceRow 总检问题件明细行（写库用） */
type inspectionPieceRow struct {
	PieceNo            string
	Disposal           string
	ProcessSnapshotID  string
	ProcessCode        string
	ProcessName        string
	Reason             *string
	OperatorEmployeeID string
	OperatorName       string
}

func loadBundleReportedProcesses(ctx context.Context, api *httpapi.API, tenantID, bundleID string) ([]finalInspectionDefect, error) {
	rows, err := api.DBW.Query(ctx, `SELECT s.id,s.process_code,s.process_name,s.sequence_no,COALESCE(SUM(wr.good_qty+wr.defect_qty),0)::bigint
		FROM work_report wr
		JOIN work_order_process_snapshot s ON s.tenant_id=wr.tenant_id AND s.id=wr.process_snapshot_id
		WHERE wr.tenant_id=$1 AND wr.bundle_id=$2 AND wr.report_kind<>'reversal' AND wr.review_status IN ('pending','approved')
		AND NOT EXISTS (SELECT 1 FROM work_report rv WHERE rv.tenant_id=wr.tenant_id AND rv.original_report_id=wr.id AND rv.report_kind='reversal')
		GROUP BY s.id,s.process_code,s.process_name,s.sequence_no ORDER BY s.sequence_no,s.id`, tenantID, bundleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []finalInspectionDefect{}
	for rows.Next() {
		var item finalInspectionDefect
		var reported int64
		if err := rows.Scan(&item.ProcessSnapshotID, &item.ProcessCode, &item.ProcessName, &item.SequenceNo, &reported); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func insertAutoRework(ctx context.Context, tx *dualwrite.Tx, api *httpapi.API, p auth.Principal, tenantID, inspectionID, processInspectionID, workOrderID, bundleID, processSnapshotID, processCode, processName, employeeID, reason, pieceNo string, qty int64) error {
	if qty <= 0 {
		return nil
	}
	now := platform.Now()
	no := "RW-" + platform.ShortID()
	/* 找不到责任员工也生成返工单（employee_id 为空，状态仍为已分派，后续可在返工页面分派） */
	_, err := dualwrite.ExecBothResult(ctx, tx, `INSERT INTO rework_order(tenant_id,id,rework_no,inspection_id,process_inspection_id,work_order_id,bundle_id,process_snapshot_id,process_code,process_name,employee_id,qty,due_at,status,reason,piece_no,created_at,version,updated_at,source_type,kind,origin_type,origin_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,NULL,'assigned',$13,$17,$14,1,$14,$15,'rework',$15,$16)`,
		tenantID, platform.ID(), no, inspectionText(inspectionID), inspectionText(processInspectionID), inspectionText(workOrderID), inspectionText(bundleID), inspectionText(processSnapshotID),
		inspectionText(processCode), inspectionText(processName), inspectionText(employeeID), qty, reason, now, mapSourceType(inspectionID, processInspectionID), mapOriginID(inspectionID, processInspectionID), inspectionText(pieceNo))
	return err
}

func inspectionText(v string) any {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return v
}

func mapSourceType(inspectionID, processInspectionID string) string {
	if processInspectionID != "" {
		return "process_inspection"
	}
	return "final_inspection"
}

func mapOriginID(inspectionID, processInspectionID string) string {
	if processInspectionID != "" {
		return processInspectionID
	}
	return inspectionID
}

/* 线检确认后直接把不合格品返工给该扎该工序最近一个已审批报工车工 */
func autoReworkProcessInspection(ctx context.Context, tx *dualwrite.Tx, api *httpapi.API, p auth.Principal, inspectionID, workOrderID, bundleID, processSnapshotID, processCode, processName string, qty int64) error {
	if qty <= 0 {
		return nil
	}
	var employeeID string
	err := dwQ(tx).QueryRow(ctx, `SELECT wr.employee_id FROM work_report wr
		WHERE wr.tenant_id=$1 AND wr.bundle_id=$2 AND wr.process_snapshot_id=$3 AND wr.review_status='approved' AND wr.report_kind<>'reversal'
		AND NOT EXISTS (SELECT 1 FROM work_report rv WHERE rv.tenant_id=wr.tenant_id AND rv.original_report_id=wr.id AND rv.report_kind='reversal')
		ORDER BY wr.created_at DESC LIMIT 1`, p.TenantID, bundleID, processSnapshotID).Scan(&employeeID)
	if err != nil && err != pgx.ErrNoRows {
		return err
	}
	return insertAutoRework(ctx, tx, api, p, p.TenantID, "", inspectionID, workOrderID, bundleID, processSnapshotID, processCode, processName, employeeID, "线检不合格自动返工", "", qty)
}

/* 总检确认后按逐工序不合格数返回给相关车工及相关审核报工人；
 * 若总检单按「问题件」新设计录入，则优先按问题件行生成：每行一件，
 * 返工给行内填写的原工序报工人，未填时回退该扎该工序最近已审批报工人，原因取行内返工原因。 */
func autoReworkFinalInspection(ctx context.Context, tx *dualwrite.Tx, api *httpapi.API, p auth.Principal, inspectionID, bundleID string, qty int64) error {
	if qty <= 0 {
		return nil
	}
	pieceRows, err := dwQ(tx).Query(ctx, `SELECT piece_no,COALESCE(process_snapshot_id,''),process_code,process_name,reason,COALESCE(operator_employee_id,'') FROM final_inspection_piece WHERE tenant_id=$1 AND final_inspection_id=$2 AND disposal='rework' ORDER BY created_at,id`, p.TenantID, inspectionID)
	if err != nil {
		return err
	}
	type pieceRow struct {
		pieceNo, snapshotID, code, name string
		reason                          *string
		operatorID                      string
		reasons                         []string
	}
	pieces := []pieceRow{}
	pieceIndex := map[string]int{}
	for pieceRows.Next() {
		var row pieceRow
		if err := pieceRows.Scan(&row.pieceNo, &row.snapshotID, &row.code, &row.name, &row.reason, &row.operatorID); err != nil {
			pieceRows.Close()
			return err
		}
		reasonText := ""
		if row.reason != nil {
			reasonText = strings.TrimSpace(*row.reason)
		}
		/* 同一问题件多个部位只生成一张按件返工单，复检时按件且同一件只做一次复检 */
		row.pieceNo = normalizePieceNo(row.pieceNo)
		if row.pieceNo != "" {
			if idx, ok := pieceIndex[row.pieceNo]; ok {
				if reasonText != "" {
					exists := false
					for _, existing := range pieces[idx].reasons {
						if existing == reasonText {
							exists = true
							break
						}
					}
					if !exists {
						pieces[idx].reasons = append(pieces[idx].reasons, reasonText)
					}
				}
				continue
			}
			pieceIndex[row.pieceNo] = len(pieces)
		}
		if reasonText != "" {
			row.reasons = []string{reasonText}
		}
		pieces = append(pieces, row)
	}
	pieceErr := pieceRows.Err()
	pieceRows.Close()
	if pieceErr != nil {
		return pieceErr
	}
	if len(pieces) > 0 {
		for _, piece := range pieces {
			employeeID := piece.operatorID
			if employeeID == "" && piece.snapshotID != "" {
				workerErr := dwQ(tx).QueryRow(ctx, `SELECT wr.employee_id FROM work_report wr
					WHERE wr.tenant_id=$1 AND wr.bundle_id=$2 AND wr.process_snapshot_id=$3 AND wr.review_status='approved' AND wr.report_kind<>'reversal'
					AND NOT EXISTS (SELECT 1 FROM work_report rv WHERE rv.tenant_id=wr.tenant_id AND rv.original_report_id=wr.id AND rv.report_kind='reversal')
					ORDER BY wr.created_at DESC LIMIT 1`, p.TenantID, bundleID, piece.snapshotID).Scan(&employeeID)
				if workerErr != nil && workerErr != pgx.ErrNoRows {
					return workerErr
				}
			}
			reason := "总检不合格自动返工"
			if len(piece.reasons) > 0 {
				reason = strings.Join(piece.reasons, "；")
			}
			if err := insertAutoRework(ctx, tx, api, p, p.TenantID, inspectionID, "", "", bundleID, piece.snapshotID, piece.code, piece.name, employeeID, reason, piece.pieceNo, 1); err != nil {
				return err
			}
		}
		return nil
	}
	rows, err := dwQ(tx).Query(ctx, `SELECT process_snapshot_id,process_code,process_name,defect_qty FROM final_inspection_defect WHERE tenant_id=$1 AND final_inspection_id=$2 AND defect_qty>0 ORDER BY created_at,id`, p.TenantID, inspectionID)
	if err != nil {
		return err
	}
	type defectRow struct {
		snapshotID, code, name string
		defectQty              int64
	}
	details := []defectRow{}
	for rows.Next() {
		var d defectRow
		if err := rows.Scan(&d.snapshotID, &d.code, &d.name, &d.defectQty); err != nil {
			rows.Close()
			return err
		}
		details = append(details, d)
	}
	rowErr := rows.Err()
	rows.Close()
	if rowErr != nil {
		return rowErr
	}
	if len(details) == 0 {
		details = append(details, defectRow{defectQty: qty})
	}
	for _, d := range details {
		var workerID, reviewerID string
		workerQuery := `SELECT wr.employee_id FROM work_report wr
			WHERE wr.tenant_id=$1 AND wr.bundle_id=$2 AND wr.review_status='approved' AND wr.report_kind<>'reversal'
			AND NOT EXISTS (SELECT 1 FROM work_report rv WHERE rv.tenant_id=wr.tenant_id AND rv.original_report_id=wr.id AND rv.report_kind='reversal')`
		workerArgs := []any{p.TenantID, bundleID}
		reviewerQuery := `SELECT ua.employee_id FROM report_review rr
			JOIN user_account ua ON ua.tenant_id=rr.tenant_id AND ua.id=rr.actor_id
			WHERE rr.tenant_id=$1 AND rr.action='approve' AND rr.actor_type='user' AND rr.report_id IN (
				SELECT id FROM work_report WHERE tenant_id=$1 AND bundle_id=$2 AND review_status='approved' AND report_kind<>'reversal'
			)`
		reviewerArgs := []any{p.TenantID, bundleID}
		if d.snapshotID != "" {
			workerQuery += ` AND wr.process_snapshot_id=$3`
			workerArgs = append(workerArgs, d.snapshotID)
			reviewerQuery += ` AND rr.report_id IN (SELECT id FROM work_report WHERE tenant_id=$1 AND bundle_id=$2 AND process_snapshot_id=$3 AND review_status='approved')`
			reviewerArgs = append(reviewerArgs, d.snapshotID)
		}
		workerQuery += ` ORDER BY wr.created_at DESC LIMIT 1`
		reviewerQuery += ` ORDER BY rr.created_at DESC LIMIT 1`
		if err := dwQ(tx).QueryRow(ctx, workerQuery, workerArgs...).Scan(&workerID); err != nil && err != pgx.ErrNoRows {
			return err
		}
		if err := dwQ(tx).QueryRow(ctx, reviewerQuery, reviewerArgs...).Scan(&reviewerID); err != nil && err != pgx.ErrNoRows {
			return err
		}
		if err := insertAutoRework(ctx, tx, api, p, p.TenantID, inspectionID, "", "", bundleID, d.snapshotID, d.code, d.name, workerID, "总检不合格自动返工-车工", "", d.defectQty); err != nil {
			return err
		}
		if reviewerID != "" && reviewerID != workerID {
			if err := insertAutoRework(ctx, tx, api, p, p.TenantID, inspectionID, "", "", bundleID, d.snapshotID, d.code, d.name, reviewerID, "总检不合格自动返工-审核报工人", "", d.defectQty); err != nil {
				return err
			}
		}
	}
	return nil
}

/* 报废单自动生成：报废问题件一件一单；未登记问题件时按报废汇总数生成一张 */
type autoScrapPiece struct {
	PieceNo, SnapshotID, Code, Name string
	Reason                          *string
}

func insertAutoScrap(ctx context.Context, tx *dualwrite.Tx, api *httpapi.API, p auth.Principal, tenantID, inspectionID, processInspectionID, workOrderID, bundleID, processSnapshotID, processCode, processName, pieceNo, reason string, qty int64) error {
	if qty <= 0 {
		return nil
	}
	now := platform.Now()
	no := "BF-" + platform.ShortID()
	_, err := dualwrite.ExecBothResult(ctx, tx, `INSERT INTO scrap_order(tenant_id,id,scrap_no,source_type,inspection_id,process_inspection_id,work_order_id,bundle_id,process_snapshot_id,process_code,process_name,piece_no,qty,status,reason,created_at,version,updated_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,'pending',$14,$15,1,$15)`, tenantID, platform.ID(), no,
		mapSourceType(inspectionID, processInspectionID), inspectionText(inspectionID), inspectionText(processInspectionID),
		inspectionText(workOrderID), inspectionText(bundleID), inspectionText(processSnapshotID), processCode, processName,
		inspectionText(pieceNo), qty, reason, now)
	return err
}

func createAutoScrapOrders(ctx context.Context, tx *dualwrite.Tx, api *httpapi.API, p auth.Principal, tenantID, inspectionID, processInspectionID, workOrderID, bundleID, defaultReason string, pieces []autoScrapPiece, fallbackQty int64) error {
	seen := map[string]bool{}
	for _, pc := range pieces {
		no := strings.TrimSpace(pc.PieceNo)
		if no == "" || seen[no] {
			continue
		}
		seen[no] = true
		reason := defaultReason
		if pc.Reason != nil && strings.TrimSpace(*pc.Reason) != "" {
			reason = strings.TrimSpace(*pc.Reason)
		}
		if err := insertAutoScrap(ctx, tx, api, p, tenantID, inspectionID, processInspectionID, workOrderID, bundleID, pc.SnapshotID, pc.Code, pc.Name, no, reason, 1); err != nil {
			return err
		}
	}
	if len(seen) > 0 {
		return nil
	}
	return insertAutoScrap(ctx, tx, api, p, tenantID, inspectionID, processInspectionID, workOrderID, bundleID, "", "", "", "", defaultReason, fallbackQty)
}

func autoScrapFinalInspection(ctx context.Context, tx *dualwrite.Tx, api *httpapi.API, p auth.Principal, inspectionID, workOrderID, bundleID string, qty int64) error {
	if qty <= 0 {
		return nil
	}
	rows, err := dwQ(tx).Query(ctx, `SELECT piece_no,COALESCE(process_snapshot_id,''),process_code,process_name,reason FROM final_inspection_piece WHERE tenant_id=$1 AND final_inspection_id=$2 AND disposal='scrapped' ORDER BY created_at,id`, p.TenantID, inspectionID)
	if err != nil {
		return err
	}
	pieces := []autoScrapPiece{}
	for rows.Next() {
		var pc autoScrapPiece
		if err := rows.Scan(&pc.PieceNo, &pc.SnapshotID, &pc.Code, &pc.Name, &pc.Reason); err != nil {
			rows.Close()
			return err
		}
		pieces = append(pieces, pc)
	}
	rowErr := rows.Err()
	rows.Close()
	if rowErr != nil {
		return rowErr
	}
	return createAutoScrapOrders(ctx, tx, api, p, p.TenantID, inspectionID, "", workOrderID, bundleID, "总检报废自动开单", pieces, qty)
}

func autoScrapProcessInspection(ctx context.Context, tx *dualwrite.Tx, api *httpapi.API, p auth.Principal, inspectionID, workOrderID, bundleID, processSnapshotID, processCode, processName string, qty int64) error {
	if qty <= 0 {
		return nil
	}
	rows, err := dwQ(tx).Query(ctx, `SELECT piece_no,COALESCE(process_snapshot_id,''),process_code,process_name,reason FROM process_inspection_piece WHERE tenant_id=$1 AND process_inspection_id=$2 AND disposal='scrapped' ORDER BY created_at,id`, p.TenantID, inspectionID)
	if err != nil {
		return err
	}
	pieces := []autoScrapPiece{}
	for rows.Next() {
		var pc autoScrapPiece
		if err := rows.Scan(&pc.PieceNo, &pc.SnapshotID, &pc.Code, &pc.Name, &pc.Reason); err != nil {
			rows.Close()
			return err
		}
		pieces = append(pieces, pc)
	}
	rowErr := rows.Err()
	rows.Close()
	if rowErr != nil {
		return rowErr
	}
	return createAutoScrapOrders(ctx, tx, api, p, p.TenantID, "", inspectionID, workOrderID, bundleID, "线检报废自动开单", pieces, qty)
}

/* 编辑/作废时清理尚未补做的报废单，避免重建后重复 */
func deleteAutoScrapOrders(ctx context.Context, tx *dualwrite.Tx, tenantID, inspectionID, processInspectionID string) error {
	_, err := dualwrite.ExecBothResult(ctx, tx, `DELETE FROM scrap_order WHERE tenant_id=$1
		AND ((inspection_id=$2 AND $2<>'') OR (process_inspection_id=$3 AND $3<>''))
		AND NOT EXISTS (SELECT 1 FROM rework_order rw WHERE rw.tenant_id=scrap_order.tenant_id AND rw.scrap_order_id=scrap_order.id AND rw.status<>'cancelled')`, tenantID, inspectionID, processInspectionID)
	return err
}
