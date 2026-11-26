package production

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/jackc/pgx/v5"
)

// taskTopologyAvailability 返回当前工序可继续报工的上游可用量与是否满足拓扑前置条件。
func taskTopologyAvailability(ctx context.Context, api *httpapi.API, tenantID, workOrderID string, snapshotVersion int64, prevRaw []byte, sequenceNo int) (int64, bool, bool, error) {
	var prevIDs []string
	_ = json.Unmarshal(prevRaw, &prevIDs)
	if len(prevIDs) > 0 {
		rows, err := api.DBW.Query(ctx, `SELECT p.ppid,COALESCE(SUM(t.reported_qty),0)
			FROM unnest($3::text[]) AS p(ppid)
			LEFT JOIN production_task t ON t.tenant_id=$1 AND t.work_order_id=$2 AND t.product_process_id=p.ppid AND t.snapshot_version=$4
			GROUP BY p.ppid`, tenantID, workOrderID, prevIDs, snapshotVersion)
		if err != nil {
			return 0, false, true, err
		}
		available := int64(-1)
		ready := true
		for rows.Next() {
			var prevID string
			var qty int64
			if err := rows.Scan(&prevID, &qty); err != nil {
				rows.Close()
				return 0, false, true, err
			}
			if available < 0 || qty < available {
				available = qty
			}
			if qty <= 0 {
				ready = false
			}
		}
		rowErr := rows.Err()
		rows.Close()
		if rowErr != nil {
			return 0, false, true, rowErr
		}
		if available < 0 {
			available = 0
		}
		return available, ready, true, nil
	}
	var available int64
	if err := api.DBW.QueryRow(ctx, `SELECT COALESCE(SUM(t.reported_qty),0) FROM production_task t JOIN work_order_process_snapshot s ON s.tenant_id=t.tenant_id AND s.work_order_id=t.work_order_id AND s.product_process_id=t.product_process_id AND s.snapshot_version=t.snapshot_version WHERE t.tenant_id=$1 AND t.work_order_id=$2 AND t.snapshot_version=$4 AND s.sequence_no<$3 AND (s.route_flags->>'parallel')::boolean=false`, tenantID, workOrderID, sequenceNo, snapshotVersion).Scan(&available); err != nil {
		return 0, false, false, err
	}
	var hasPrevious bool
	if err := api.DBW.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_order_process_snapshot WHERE tenant_id=$1 AND work_order_id=$2 AND snapshot_version=$4 AND sequence_no<$3)`, tenantID, workOrderID, sequenceNo, snapshotVersion).Scan(&hasPrevious); err != nil {
		return 0, false, false, err
	}
	return available, !hasPrevious || available > 0, hasPrevious, nil
}

func registerTickets(api *httpapi.API) {
	loadTicket := func(w http.ResponseWriter, r *http.Request, p auth.Principal, ticketID string) error {
		var ticket map[string]any
		if err := api.DBW.QueryRow(r.Context(), `SELECT row_to_json(t) FROM (SELECT tk.id,tk.bundle_id,tk.bundle_part_id,tk.public_code,tk.status,tk.print_status,tk.print_count,tk.print_revision,tk.last_print_job_id,tk.voided_at,COALESCE(tk.voided_reason,'') AS voided_reason,tk.printed_at,
			b.bundle_no,b.color,b.size,b.current_qty,b.work_order_id,COALESCE(bp.part_code,'') AS part_code,COALESCE(bp.part_name,'') AS part_name,COALESCE(bp.qty,0) AS part_qty
			FROM ticket tk JOIN bundle b ON b.tenant_id=tk.tenant_id AND b.id=tk.bundle_id LEFT JOIN bundle_part bp ON bp.tenant_id=tk.tenant_id AND bp.id=tk.bundle_part_id
			WHERE tk.tenant_id=$1 AND tk.id=$2) t`, p.TenantID, ticketID).Scan(&ticket); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return httpapi.Error(404, "TICKET_NOT_FOUND", "菲票不存在")
			}
			return err
		}
		return httpapi.JSON(w, 200, ticket)
	}

	api.Handle("GET /api/v1/tickets/{id}", "print:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return loadTicket(w, r, p, r.PathValue("id"))
	})

	api.Handle("POST /api/v1/tickets/{id}/void", "print:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			Reason  string `json:"reason"`
			Version *int64 `json:"version"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if strings.TrimSpace(in.Reason) == "" {
			return httpapi.Error(400, "REASON_REQUIRED", "作废必须填写原因")
		}
		tx, err := api.DBW.Begin(r.Context())
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		var status string
		var revision, count int64
		if err := tx.QueryRow(r.Context(), "SELECT status,print_revision,print_count FROM ticket WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, r.PathValue("id")).Scan(&status, &revision, &count); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return httpapi.Error(404, "TICKET_NOT_FOUND", "菲票不存在")
			}
			return err
		}
		if status == "voided" {
			return httpapi.Error(409, "TICKET_VOIDED", "菲票已作废")
		}
		if in.Version != nil && *in.Version != revision {
			return httpapi.Error(409, "VERSION_CONFLICT", "菲票已变更，请刷新后重试")
		}
		now := platform.Now()
		if _, err := tx.Exec(r.Context(), "UPDATE ticket SET status='voided',print_status='voided',voided_at=$1,voided_reason=$2,updated_at=$1 WHERE tenant_id=$3 AND id=$4", now, strings.TrimSpace(in.Reason), p.TenantID, r.PathValue("id")); err != nil {
			return err
		}
		if err := httpapi.Audit(r.Context(), tx, p, api.Config.NodeID, "void", "ticket", r.PathValue("id"), map[string]any{"status": status}, map[string]any{"status": "voided", "reason": in.Reason}, in.Reason); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "status": "voided", "print_revision": revision, "print_count": count})
	})

	resolve := func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		payload := strings.TrimSpace(r.URL.Query().Get("payload"))
		if payload == "" {
			var in struct {
				Payload  string `json:"payload"`
				DeviceID string `json:"device_id"`
			}
			if err := httpapi.Decode(r, &in); err != nil {
				return err
			}
			payload = strings.TrimSpace(in.Payload)
		}
		if payload == "" {
			return httpapi.Error(400, "VALIDATION_ERROR", "扫码内容不能为空")
		}
		payload = normalizeScanPayload(payload)
		var ticketID, status, printStatus, bundleID string
		var revision int64
		err := api.DBW.QueryRow(r.Context(), `SELECT tk.id,tk.status,tk.print_status,tk.bundle_id,tk.print_revision
			FROM ticket tk JOIN bundle b ON b.tenant_id=tk.tenant_id AND b.id=tk.bundle_id
			WHERE tk.tenant_id=$1 AND (
				tk.public_code=$2 OR tk.id=$2 OR (
					b.bundle_no=$2 AND (SELECT COUNT(*) FROM bundle b2 WHERE b2.tenant_id=$1 AND b2.bundle_no=$2)=1
				)
			)
			ORDER BY CASE WHEN tk.public_code=$2 OR tk.id=$2 THEN 0 ELSE 1 END,
				CASE WHEN COALESCE(tk.part_code,'')='whole' THEN 0 ELSE 1 END,
				tk.created_at,tk.id
			LIMIT 1`, p.TenantID, payload).Scan(&ticketID, &status, &printStatus, &bundleID, &revision)
		/* 兼容裁床单打印的旧二维码：裁床单号|床次|扎号|尺码|颜色[|部位]。 */
		if errors.Is(err, pgx.ErrNoRows) {
			if legacy, ok := parseLegacyTicketPayload(payload); ok {
				err = api.DBW.QueryRow(r.Context(), `SELECT tk.id,tk.status,tk.print_status,tk.bundle_id,tk.print_revision
					FROM cutting_sheet s
					JOIN cutting_bed bed ON bed.tenant_id=s.tenant_id AND bed.sheet_id=s.id
					JOIN cutting_bundle_detail d ON d.tenant_id=bed.tenant_id AND d.bed_id=bed.id
					JOIN ticket tk ON tk.tenant_id=d.tenant_id AND tk.bundle_id=d.bundle_id
					JOIN bundle b ON b.tenant_id=tk.tenant_id AND b.id=tk.bundle_id
					WHERE s.tenant_id=$1 AND s.cutting_no=$2 AND bed.bed_no=$3
					  AND d.bundle_no=$4 AND d.size=$5 AND d.color=$6
					  AND ($7='' OR tk.part_name=$7 OR d.parts @> jsonb_build_array($7))
					ORDER BY CASE WHEN $7<>'' AND tk.part_name=$7 THEN 0 ELSE 1 END,
						CASE WHEN COALESCE(tk.part_code,'')='whole' THEN 0 ELSE 1 END,
						tk.created_at,tk.id
					LIMIT 1`, p.TenantID, legacy.cuttingNo, legacy.bedNo, legacy.bundleNo,
					legacy.size, legacy.color, legacy.part).Scan(&ticketID, &status, &printStatus, &bundleID, &revision)
			}
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return httpapi.Error(404, "INVALID_TICKET", "未找到对应的菲票或扎")
		}
		if err != nil {
			return err
		}
		if status == "voided" {
			return httpapi.Error(409, "TICKET_VOIDED", "菲票已作废，不允许继续操作")
		}
		result, err := buildBundleReportContext(r.Context(), api, p, bundleID, ticketID)
		if err != nil {
			return err
		}
		return httpapi.JSON(w, 200, result)
	}
	api.Handle("GET /api/v1/scan/resolve", "task:read,work_order:read", resolve)
	api.Handle("POST /api/v1/scan/resolve", "task:read,work_order:read", resolve)
}

/*
	employeeProcessScope 返回员工被限制的工序（process_definition.id）集合；

员工没有任何技能记录时不受限制（restricted=false）。
*/
func employeeProcessScope(ctx context.Context, api *httpapi.API, tenantID, employeeID string) (map[string]bool, bool, error) {
	scope := map[string]bool{}
	if employeeID == "" {
		return scope, false, nil
	}
	rows, err := api.DBW.Query(ctx, "SELECT process_id FROM employee_skill WHERE tenant_id=$1 AND employee_id=$2", tenantID, employeeID)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var processID string
		if err := rows.Scan(&processID); err != nil {
			return nil, false, err
		}
		scope[processID] = true
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	return scope, len(scope) > 0, nil
}

/*
	buildBundleReportContext 按扎号组装报工上下文：扎/工单/订单摘要、部位/菲票列表、按工序拓扑计算的

任务列表（含上游可用量与就绪状态）、员工工序范围标记、派工员工清单。扫码解析与
选款号报工（按订单/扎号选择）共用同一份数据；ticketID 非空时优先采用扫码命中的菲票。
*/
func buildBundleReportContext(ctx context.Context, api *httpapi.API, p auth.Principal, bundleID, ticketID string) (map[string]any, error) {
	tenantID := p.TenantID
	var result map[string]any
	if err := api.DBW.QueryRow(ctx, `SELECT row_to_json(t) FROM (SELECT
			tk.id AS ticket_id,tk.status AS ticket_status,tk.print_status,tk.print_revision,tk.public_code,
			b.id AS bundle_id,b.bundle_no,b.color,b.size,b.current_qty,b.work_order_id,COALESCE(NULLIF(b.bed_no,''),co.bed_no,'') AS bed_no,
			COALESCE(bp.id,'') AS bundle_part_id,COALESCE(bp.part_code,'') AS part_code,COALESCE(bp.part_name,'') AS part_name,COALESCE(bp.qty,0) AS part_qty,
			wo.work_order_code,COALESCE(wo.report_mode,'B') AS report_mode,COALESCE(pj.project_code,'') AS project_code,COALESCE(pj.style_no,'') AS style_no,COALESCE(cu.code,'') AS customer_code,COALESCE(cu.name,'') AS customer_name,
			COALESCE(pr.product_code,'') AS product_code,COALESCE(pr.name,'') AS product_name,COALESCE(pr.spec,'') AS product_spec,
			COALESCE(co.cutting_no,'') AS cutting_no,COALESCE(co.marker_no,'') AS marker_no,COALESCE(co.fabric_layers,0) AS fabric_layers,COALESCE(co.cutting_date,0) AS cutting_date,
			COALESCE(cutter.name,'') AS cutter_name,tn.code AS tenant_code,tn.name AS tenant_name
			FROM bundle b
			LEFT JOIN LATERAL (
				SELECT tk.id,tk.status,tk.print_status,tk.print_revision,tk.public_code,tk.bundle_part_id
				FROM ticket tk WHERE tk.tenant_id=b.tenant_id AND tk.bundle_id=b.id
				  AND ($3='' OR tk.id=$3)
				ORDER BY CASE WHEN $3<>'' THEN 0 WHEN COALESCE(tk.part_code,'')='whole' THEN 0 ELSE 1 END,tk.created_at,tk.id LIMIT 1
			) tk ON TRUE
			LEFT JOIN bundle_part bp ON bp.tenant_id=b.tenant_id AND bp.id=tk.bundle_part_id
			LEFT JOIN cutting_detail cd ON cd.tenant_id=b.tenant_id AND cd.id=b.cutting_detail_id
			LEFT JOIN cutting_order co ON co.tenant_id=cd.tenant_id AND co.id=cd.cutting_order_id
			LEFT JOIN employee cutter ON cutter.tenant_id=co.tenant_id AND cutter.id=co.cutter_id
			JOIN work_order wo ON wo.tenant_id=b.tenant_id AND wo.id=b.work_order_id
			LEFT JOIN project pj ON pj.tenant_id=wo.tenant_id AND pj.id=wo.project_id
			LEFT JOIN customer cu ON cu.tenant_id=pj.tenant_id AND cu.id=pj.customer_id
			LEFT JOIN product pr ON pr.tenant_id=wo.tenant_id AND pr.id=wo.product_id
			JOIN tenant tn ON tn.id=b.tenant_id
			WHERE b.tenant_id=$1 AND b.id=$2) t`, tenantID, bundleID, ticketID).Scan(&result); err != nil {
		return nil, err
	}
	partRows, err := api.DBW.Query(ctx, `SELECT COALESCE(bp.id,''),COALESCE(bp.part_code,''),COALESCE(bp.part_name,''),COALESCE(bp.qty,0),
			COALESCE(tk.id,''),COALESCE(tk.public_code,''),COALESCE(tk.status,''),COALESCE(tk.print_status,'')
			FROM bundle_part bp
			LEFT JOIN LATERAL (
				SELECT t.id,t.public_code,t.status,t.print_status
				FROM ticket t WHERE t.tenant_id=bp.tenant_id AND t.bundle_id=bp.bundle_id AND t.bundle_part_id=bp.id
				ORDER BY CASE WHEN t.status='voided' THEN 1 ELSE 0 END,t.created_at,t.id LIMIT 1
			) tk ON TRUE
			WHERE bp.tenant_id=$1 AND bp.bundle_id=$2 AND bp.status='active'
			ORDER BY bp.sort_no,bp.id`, tenantID, bundleID)
	if err != nil {
		return nil, err
	}
	parts := []map[string]any{}
	for partRows.Next() {
		var partID, partCode, partName, ticketIDValue, publicCode, ticketStatus, printStatus string
		var qty int64
		if err := partRows.Scan(&partID, &partCode, &partName, &qty, &ticketIDValue, &publicCode, &ticketStatus, &printStatus); err != nil {
			partRows.Close()
			return nil, err
		}
		parts = append(parts, map[string]any{
			"bundle_part_id": partID, "part_code": partCode, "part_name": partName, "part_qty": qty,
			"ticket_id": ticketIDValue, "public_code": publicCode,
			"ticket_status": ticketStatus, "print_status": printStatus,
		})
	}
	if err := partRows.Err(); err != nil {
		partRows.Close()
		return nil, err
	}
	partRows.Close()
	if len(parts) == 0 {
		fallbackTicket, _ := result["ticket_id"].(string)
		if fallbackTicket != "" {
			partCode, _ := result["part_code"].(string)
			partName, _ := result["part_name"].(string)
			partQty, _ := result["part_qty"].(int64)
			if partName == "" {
				partName = "整件"
				partCode = "whole"
			}
			parts = append(parts, map[string]any{
				"bundle_part_id": "", "part_code": partCode, "part_name": partName, "part_qty": partQty,
				"ticket_id": fallbackTicket, "public_code": result["public_code"],
				"ticket_status": result["ticket_status"], "print_status": result["print_status"],
			})
		}
	}
	result["parts"] = parts
	scope, scopeRestricted, err := employeeProcessScope(ctx, api, tenantID, p.EmployeeID)
	if err != nil {
		return nil, err
	}
	rows, err := api.DBW.Query(ctx, `SELECT t.id,t.version,s.snapshot_version,s.sequence_no,s.process_code,s.process_name,s.prev_ids::text,
			t.planned_qty,t.reported_qty,t.planned_qty-t.reported_qty,
			COALESCE((SELECT SUM(a.planned_qty) FROM task_bundle_assignment a WHERE a.tenant_id=t.tenant_id AND a.bundle_id=$2 AND a.task_id=t.id AND a.status='active'),0),
			COALESCE((SELECT SUM(wr.good_qty+wr.defect_qty) FROM work_report wr WHERE wr.tenant_id=t.tenant_id AND wr.task_id=t.id AND wr.bundle_id=$2 AND wr.report_kind<>'reversal' AND wr.review_status IN ('pending','approved') AND NOT EXISTS (SELECT 1 FROM work_report rv WHERE rv.tenant_id=wr.tenant_id AND rv.original_report_id=wr.id AND rv.report_kind='reversal')),0) AS bundle_reported_qty,
			COALESCE(pp.process_id,'')
			FROM production_task t
			JOIN work_order_process_snapshot s ON s.tenant_id=t.tenant_id AND s.work_order_id=t.work_order_id AND s.product_process_id=t.product_process_id AND s.snapshot_version=t.snapshot_version
			LEFT JOIN product_process pp ON pp.tenant_id=t.tenant_id AND pp.id=t.product_process_id
			WHERE t.tenant_id=$1 AND t.work_order_id=(SELECT work_order_id FROM bundle WHERE tenant_id=$1 AND id=$2)
				AND t.parent_task_id IS NULL
				AND t.snapshot_version=COALESCE((SELECT process_snapshot_version FROM bundle WHERE tenant_id=$1 AND id=$2),1)
			ORDER BY s.sequence_no`, tenantID, bundleID)
	if err != nil {
		return nil, err
	}
	processes := []map[string]any{}
	tasks := []map[string]any{}
	workOrderID, _ := result["work_order_id"].(string)
	for rows.Next() {
		var taskID, code, name, processDefID string
		var sequence int
		var version, snapshotVersion, planned, reported, remaining, assigned, bundleReported int64
		var prevRaw []byte
		if err := rows.Scan(&taskID, &version, &snapshotVersion, &sequence, &code, &name, &prevRaw, &planned, &reported, &remaining, &assigned, &bundleReported, &processDefID); err != nil {
			rows.Close()
			return nil, err
		}
		available, previousReady, hasPrevious, err := taskTopologyAvailability(ctx, api, tenantID, workOrderID, snapshotVersion, prevRaw, sequence)
		if err != nil {
			rows.Close()
			return nil, err
		}
		inScope := !scopeRestricted || scope[processDefID]
		process := map[string]any{"task_id": taskID, "sequence_no": sequence, "process_code": code, "process_name": name}
		processes = append(processes, process)
		tasks = append(tasks, map[string]any{
			"task_id": taskID, "version": version, "snapshot_version": snapshotVersion, "sequence_no": sequence,
			"process_code": code, "process_name": name,
			"planned_qty": planned, "reported_qty": reported, "remaining_qty": remaining,
			"assigned_qty": assigned, "bundle_reported_qty": bundleReported, "available_qty": available, "previous_ready": previousReady, "has_previous": hasPrevious,
			"in_process_scope": inScope,
		})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	/* 本扎内各工序×部位的已报量（待审+已通过，剔除冲销），供前端按部位灰显"已报N" */
	partReported := map[string]map[string]int64{}
	prRows, err := api.DBW.Query(ctx, `SELECT task_id,COALESCE(bundle_part_id,''),COALESCE(SUM(good_qty+defect_qty),0)
		FROM work_report wr WHERE wr.tenant_id=$1 AND wr.bundle_id=$2 AND wr.report_kind<>'reversal'
		AND wr.review_status IN ('pending','approved')
		AND NOT EXISTS (SELECT 1 FROM work_report rv WHERE rv.tenant_id=wr.tenant_id AND rv.original_report_id=wr.id AND rv.report_kind='reversal')
		GROUP BY task_id,COALESCE(bundle_part_id,'')`, tenantID, bundleID)
	if err != nil {
		return nil, err
	}
	for prRows.Next() {
		var taskID, partID string
		var qty int64
		if err := prRows.Scan(&taskID, &partID, &qty); err != nil {
			prRows.Close()
			return nil, err
		}
		if partReported[taskID] == nil {
			partReported[taskID] = map[string]int64{}
		}
		partReported[taskID][partID] = qty
	}
	if err := prRows.Err(); err != nil {
		prRows.Close()
		return nil, err
	}
	prRows.Close()
	for _, task := range tasks {
		task["part_reported"] = partReported[task["task_id"].(string)]
	}
	result["processes"] = processes
	result["tasks"] = tasks
	result["process_scope_restricted"] = scopeRestricted
	result["can_assign"] = p.Permissions["task:assign"]
	result["can_report"] = p.Permissions["report:create"]
	result["employee_id"] = p.EmployeeID
	if p.Permissions["task:assign"] {
		employeeRows, err := api.DBW.Query(ctx, `SELECT id,employee_no,name FROM employee WHERE tenant_id=$1 AND status='active' ORDER BY employee_no,id`, tenantID)
		if err != nil {
			return nil, err
		}
		employees := []map[string]any{}
		for employeeRows.Next() {
			var employeeID, employeeNo, employeeName string
			if err := employeeRows.Scan(&employeeID, &employeeNo, &employeeName); err != nil {
				employeeRows.Close()
				return nil, err
			}
			employees = append(employees, map[string]any{"id": employeeID, "employee_no": employeeNo, "name": employeeName})
		}
		if err := employeeRows.Err(); err != nil {
			employeeRows.Close()
			return nil, err
		}
		employeeRows.Close()
		result["employees"] = employees
	}
	return result, nil
}

type legacyTicketPayload struct {
	cuttingNo string
	bedNo     string
	bundleNo  string
	size      string
	color     string
	part      string
}

/* parseLegacyTicketPayload 解析裁床单打印的旧二维码：
 * 裁床单号|床次|扎号|尺码|颜色[|部位]
 * 新的菲票公开码/落地页链接不适用此格式。 */
func parseLegacyTicketPayload(raw string) (legacyTicketPayload, bool) {
	parts := strings.Split(strings.TrimSpace(raw), "|")
	if len(parts) < 5 || len(parts) > 6 {
		return legacyTicketPayload{}, false
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	if parts[0] == "" || parts[1] == "" || parts[2] == "" || parts[3] == "" || parts[4] == "" {
		return legacyTicketPayload{}, false
	}
	item := legacyTicketPayload{
		cuttingNo: parts[0], bedNo: parts[1], bundleNo: parts[2],
		size: parts[3], color: parts[4],
	}
	if len(parts) == 6 {
		item.part = parts[5]
	}
	return item, true
}

// normalizeScanPayload 兼容四种扫码内容：菲票公开码、扎号、扫码落地页 URL
// （/s/{tenant}/{code}），以及包含 public_code/code 的 JSON 文本。扎号仅在租户内唯一时解析。
func normalizeScanPayload(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return raw
	}
	if strings.HasPrefix(raw, "{") {
		var body struct {
			PublicCode string `json:"public_code"`
			Code       string `json:"code"`
			Payload    string `json:"payload"`
		}
		if json.Unmarshal([]byte(raw), &body) == nil {
			switch {
			case strings.TrimSpace(body.PublicCode) != "":
				return strings.TrimSpace(body.PublicCode)
			case strings.TrimSpace(body.Code) != "":
				return strings.TrimSpace(body.Code)
			case strings.TrimSpace(body.Payload) != "":
				return normalizeScanPayload(body.Payload)
			}
		}
	}
	if parsed, err := url.Parse(raw); err == nil && parsed.Scheme != "" && parsed.Host != "" {
		for _, key := range []string{"code", "public_code", "payload"} {
			if value := strings.TrimSpace(parsed.Query().Get(key)); value != "" {
				return normalizeScanPayload(value)
			}
		}
		if path := strings.Trim(parsed.Path, "/"); path != "" {
			segments := strings.Split(path, "/")
			return segments[len(segments)-1]
		}
	}
	return raw
}
