package production

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

func registerProductionMonitor(api *httpapi.API) {
	api.Handle("GET /api/v1/projects/{id}/production-monitor", "project:read,progress:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return getProjectProductionMonitor(api, w, r, p)
	})
}

func getProjectProductionMonitor(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	ctx := r.Context()
	projectID := r.PathValue("id")
	selectedWOID := r.URL.Query().Get("work_order_id")

	// 1. Project & Product base info
	var projCode, custName, prodName, styleNo, styleName, custPrice, extPrice, projStatus string
	var orderQty, projVersion int64
	var deliveryDate, prodID, imageID, prodCode, prodSpec, prodUnit *string
	var prodVersion, prodProcessCount int64
	var theoreticalPrice string

	err := api.DBW.QueryRow(ctx, `SELECT p.project_code,
		COALESCE(NULLIF(p.customer_name,''),NULLIF(c.name,''),''),
		COALESCE(NULLIF(p.product_name,''),NULLIF(pr.name,''),''),
		COALESCE(p.style_no,''),COALESCE(p.style_name,''),
		p.order_qty,p.customer_unit_price::text,p.external_unit_price::text,
		p.required_delivery_date,p.status,p.version,
		pr.id,pr.product_code,pr.spec,pr.unit,COALESCE(pr.version,1),
		COALESCE(pr.image_attachment_id,(SELECT l.attachment_id FROM attachment_link l WHERE l.tenant_id=pr.tenant_id AND l.owner_type='product' AND l.owner_id=pr.id AND l.is_deleted=FALSE ORDER BY CASE WHEN l.usage_type='standard' THEN 0 ELSE 1 END,l.sort_no,l.id LIMIT 1)),
		COALESCE((SELECT COUNT(*) FROM product_process pp WHERE pp.tenant_id=pr.tenant_id AND pp.product_id=pr.id AND pp.product_version=pr.version),0),
		COALESCE((SELECT SUM(pp.unit_price*pp.report_ratio) FROM product_process pp WHERE pp.tenant_id=pr.tenant_id AND pp.product_id=pr.id AND pp.product_version=pr.version),0)::text
		FROM project p
		LEFT JOIN customer c ON c.tenant_id=p.tenant_id AND c.id=p.customer_id
		LEFT JOIN product pr ON pr.tenant_id=p.tenant_id AND (pr.id=p.product_id OR (p.product_id IS NULL AND pr.name=p.product_name))
		WHERE p.tenant_id=$1 AND p.id=$2`, p.TenantID, projectID).Scan(
		&projCode, &custName, &prodName, &styleNo, &styleName,
		&orderQty, &custPrice, &extPrice,
		&deliveryDate, &projStatus, &projVersion,
		&prodID, &prodCode, &prodSpec, &prodUnit, &prodVersion,
		&imageID, &prodProcessCount, &theoreticalPrice,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.Error(404, "NOT_FOUND", "产品订单不存在")
	}
	if err != nil {
		return err
	}

	var remainingDays *int64
	if deliveryDate != nil && *deliveryDate != "" {
		if due, err := time.ParseInLocation("2006-01-02", *deliveryDate, businessZone); err == nil {
			nowTime := time.Now().In(businessZone)
			today := time.Date(nowTime.Year(), nowTime.Month(), nowTime.Day(), 0, 0, 0, 0, businessZone)
			d := int64(due.Sub(today).Hours() / 24)
			remainingDays = &d
		}
	}

	// 2. Work orders under this project
	woRows, err := api.DBW.Query(ctx, `SELECT w.id,w.work_order_code,w.planned_product_qty,w.status,w.priority,w.product_version,
		COALESCE(w.review_status,''),w.released_at,w.created_at,
		COALESCE((SELECT MAX(s.snapshot_version) FROM work_order_process_snapshot s WHERE s.tenant_id=w.tenant_id AND s.work_order_id=w.id),0),
		COALESCE((SELECT SUM(rl.qty) FROM finished_receipt_line rl JOIN finished_receipt fr ON fr.tenant_id=rl.tenant_id AND fr.id=rl.receipt_id WHERE fr.tenant_id=w.tenant_id AND fr.work_order_id=w.id AND fr.status='approved'),0)
		FROM work_order w WHERE w.tenant_id=$1 AND w.project_id=$2 ORDER BY w.created_at,w.work_order_code`, p.TenantID, projectID)
	if err != nil {
		return err
	}
	workOrders := []map[string]any{}
	allWOIDs := []string{}
	targetWOIDs := []string{}
	var plannedTotal int64
	for woRows.Next() {
		var id, code, st, prio, revSt string
		var planned, pVer, snapVer, recQty, createdAt int64
		var releasedAt *int64
		if err := woRows.Scan(&id, &code, &planned, &st, &prio, &pVer, &revSt, &releasedAt, &createdAt, &snapVer, &recQty); err != nil {
			woRows.Close()
			return err
		}
		allWOIDs = append(allWOIDs, id)
		if selectedWOID == "" || selectedWOID == id {
			targetWOIDs = append(targetWOIDs, id)
		}
		if st != "cancelled" {
			plannedTotal += planned
		}
		workOrders = append(workOrders, map[string]any{
			"id": id, "work_order_code": code, "planned_product_qty": planned,
			"status": st, "priority": prio, "product_version": pVer,
			"review_status": revSt, "released_at": releasedAt, "created_at": createdAt,
			"snapshot_version": snapVer, "received_qty": recQty,
		})
	}
	woRows.Close()

	// 3. Material receipts & material issues
	matReceipts := []map[string]any{}
	var matReceiptLineCount int64
	mrRows, err := api.DBW.Query(ctx, `SELECT mr.id,mr.receipt_no,mr.receipt_date,mr.status,COALESCE(w.name,''),COALESCE(s.name,''),
		COUNT(l.id),COALESCE(SUM(l.received_qty),0)::text,COALESCE(SUM(l.accepted_qty),0)::text
		FROM material_receipt mr
		LEFT JOIN warehouse w ON w.tenant_id=mr.tenant_id AND w.id=mr.warehouse_id
		LEFT JOIN supplier s ON s.tenant_id=mr.tenant_id AND s.id=mr.supplier_id
		LEFT JOIN material_receipt_line l ON l.tenant_id=mr.tenant_id AND l.receipt_id=mr.id
		WHERE mr.tenant_id=$1 AND mr.project_id=$2
		GROUP BY mr.id,mr.receipt_no,mr.receipt_date,mr.status,w.name,s.name
		ORDER BY mr.receipt_date DESC,mr.id DESC`, p.TenantID, projectID)
	if err == nil {
		for mrRows.Next() {
			var id, no, st, whName, supName, recSum, accSum string
			var rDate, lCount int64
			if err := mrRows.Scan(&id, &no, &rDate, &st, &whName, &supName, &lCount, &recSum, &accSum); err == nil {
				matReceiptLineCount += lCount
				matReceipts = append(matReceipts, map[string]any{
					"id": id, "receipt_no": no, "receipt_date": rDate, "status": st,
					"warehouse_name": whName, "supplier_name": supName, "line_count": lCount,
					"received_qty": recSum, "accepted_qty": accSum,
				})
			}
		}
		mrRows.Close()
	}

	matIssues := []map[string]any{}
	matIssueTotalQty := decimal.Zero
	miRows, err := api.DBW.Query(ctx, `SELECT mi.id,mi.issue_no,mi.issue_date,mi.work_order_id,COALESCE(wo.work_order_code,''),
		COALESCE(w.name,''),mi.status,COALESCE(e.name,''),
		COALESCE((SELECT string_agg(COALESCE(m.name,l.material_id),'、') FROM material_issue_line l LEFT JOIN material m ON m.tenant_id=l.tenant_id AND m.id=l.material_id WHERE l.tenant_id=mi.tenant_id AND l.issue_id=mi.id),''),
		COALESCE((SELECT SUM(l.qty) FROM material_issue_line l WHERE l.tenant_id=mi.tenant_id AND l.issue_id=mi.id),COALESCE(mi.qty,0))::text
		FROM material_issue mi
		LEFT JOIN work_order wo ON wo.tenant_id=mi.tenant_id AND wo.id=mi.work_order_id
		LEFT JOIN warehouse w ON w.tenant_id=mi.tenant_id AND w.id=mi.warehouse_id
		LEFT JOIN employee e ON e.tenant_id=mi.tenant_id AND e.id=COALESCE(mi.receiver_employee_id,mi.operator_employee_id)
		WHERE mi.tenant_id=$1 AND (mi.project_id=$2 OR mi.work_order_id = ANY($3))
		ORDER BY mi.created_at DESC`, p.TenantID, projectID, allWOIDs)
	if err == nil {
		for miRows.Next() {
			var id, no, dt, woID, woCode, whName, st, empName, matNames, qtyStr string
			if err := miRows.Scan(&id, &no, &dt, &woID, &woCode, &whName, &st, &empName, &matNames, &qtyStr); err == nil {
				if st != "reversed" {
					if q, e := decimal.NewFromString(qtyStr); e == nil {
						matIssueTotalQty = matIssueTotalQty.Add(q)
					}
				}
				matIssues = append(matIssues, map[string]any{
					"id": id, "issue_no": no, "issue_date": dt, "work_order_id": woID, "work_order_code": woCode,
					"warehouse_name": whName, "status": st, "receiver_name": empName,
					"material_names": matNames, "qty": qtyStr,
				})
			}
		}
		miRows.Close()
	}

	// 4. Cutting: markers, cutting_orders, cutting_sheets/beds, bundles
	markers := []map[string]any{}
	mkRows, err := api.DBW.Query(ctx, `SELECT m.id,m.marker_no,m.work_order_id,COALESCE(wo.work_order_code,''),COALESCE(m.color,''),
		m.fabric_layers,COALESCE(m.marker_length_m::text,'0'),COALESCE(m.utilization_rate::text,''),m.review_status
		FROM marker m LEFT JOIN work_order wo ON wo.tenant_id=m.tenant_id AND wo.id=m.work_order_id
		WHERE m.tenant_id=$1 AND m.work_order_id = ANY($2) ORDER BY m.created_at DESC`, p.TenantID, allWOIDs)
	if err == nil {
		for mkRows.Next() {
			var id, no, woID, woCode, color, lenM, utilRate, revSt string
			var layers int64
			if err := mkRows.Scan(&id, &no, &woID, &woCode, &color, &layers, &lenM, &utilRate, &revSt); err == nil {
				markers = append(markers, map[string]any{
					"id": id, "marker_no": no, "work_order_id": woID, "work_order_code": woCode,
					"color": color, "fabric_layers": layers, "marker_length_m": lenM,
					"utilization_rate": utilRate, "review_status": revSt,
				})
			}
		}
		mkRows.Close()
	}

	cuttingOrders := []map[string]any{}
	var confirmedCutQty, totalLayers int64
	coRows, err := api.DBW.Query(ctx, `SELECT c.id,c.cutting_no,c.work_order_id,COALESCE(wo.work_order_code,''),COALESCE(c.bed_no,''),
		COALESCE(c.marker_no,''),c.fabric_layers,c.cut_qty,c.status,c.cutting_date
		FROM cutting_order c LEFT JOIN work_order wo ON wo.tenant_id=c.tenant_id AND wo.id=c.work_order_id
		WHERE c.tenant_id=$1 AND c.work_order_id = ANY($2) ORDER BY c.cutting_date DESC`, p.TenantID, allWOIDs)
	if err == nil {
		for coRows.Next() {
			var id, no, woID, woCode, bedNo, markerNo, st string
			var layers, cutQ, cDate int64
			if err := coRows.Scan(&id, &no, &woID, &woCode, &bedNo, &markerNo, &layers, &cutQ, &st, &cDate); err == nil {
				if st == "confirmed" {
					confirmedCutQty += cutQ
					totalLayers += layers
				}
				cuttingOrders = append(cuttingOrders, map[string]any{
					"id": id, "cutting_no": no, "work_order_id": woID, "work_order_code": woCode,
					"bed_no": bedNo, "marker_no": markerNo, "fabric_layers": layers,
					"cut_qty": cutQ, "status": st, "cutting_date": cDate, "source": "cutting_order",
				})
			}
		}
		coRows.Close()
	}

	// Also include cutting_sheet beds linked by project_id or work_order_id or style_no
	cbRows, err := api.DBW.Query(ctx, `SELECT b.id,s.cutting_no,COALESCE(b.work_order_id,''),b.bed_no,COALESCE(b.marker_no,''),
		b.fabric_layers,b.cut_qty,s.status,s.cutting_date,b.color
		FROM cutting_bed b JOIN cutting_sheet s ON s.tenant_id=b.tenant_id AND s.id=b.sheet_id
		WHERE b.tenant_id=$1 AND (b.project_id=$2 OR b.work_order_id = ANY($3) OR (b.style_no<>'' AND b.style_no=$4))
		ORDER BY s.cutting_date DESC,b.sort_no`, p.TenantID, projectID, allWOIDs, styleNo)
	if err == nil {
		for cbRows.Next() {
			var id, no, woID, bedNo, markerNo, st, color string
			var layers, cutQ, cDate int64
			if err := cbRows.Scan(&id, &no, &woID, &bedNo, &markerNo, &layers, &cutQ, &st, &cDate, &color); err == nil {
				if confirmedCutQty == 0 && (st == "saved" || st == "published") {
					confirmedCutQty += cutQ
					totalLayers += layers
				}
				cuttingOrders = append(cuttingOrders, map[string]any{
					"id": id, "cutting_no": no, "work_order_id": woID, "bed_no": bedNo,
					"marker_no": markerNo, "fabric_layers": layers, "cut_qty": cutQ,
					"status": st, "cutting_date": cDate, "color": color, "source": "cutting_sheet",
				})
			}
		}
		cbRows.Close()
	}

	bundles := []map[string]any{}
	var bundleCount, bundleOrigQty, bundleCurrQty, bundleShortageQty int64
	bRows, err := api.DBW.Query(ctx, `SELECT b.id,b.work_order_id,COALESCE(wo.work_order_code,''),b.bundle_no,COALESCE(b.bed_no,''),
		b.color,b.size,b.original_qty,b.current_qty,COALESCE(b.shortage_qty,0),COALESCE(b.shortage_reason,''),b.status
		FROM bundle b LEFT JOIN work_order wo ON wo.tenant_id=b.tenant_id AND wo.id=b.work_order_id
		WHERE b.tenant_id=$1 AND b.work_order_id = ANY($2)
		ORDER BY b.work_order_id,b.created_at,b.id`, p.TenantID, allWOIDs)
	if err == nil {
		for bRows.Next() {
			var id, woID, woCode, bNo, bedNo, color, size, shReason, st string
			var origQ, currQ, shQ int64
			if err := bRows.Scan(&id, &woID, &woCode, &bNo, &bedNo, &color, &size, &origQ, &currQ, &shQ, &shReason, &st); err == nil {
				bundleCount++
				bundleOrigQty += origQ
				bundleCurrQty += currQ
				bundleShortageQty += shQ
				if len(bundles) < 120 {
					bundles = append(bundles, map[string]any{
						"id": id, "work_order_id": woID, "work_order_code": woCode,
						"bundle_no": bNo, "bed_no": bedNo, "color": color, "size": size,
						"original_qty": origQ, "current_qty": currQ, "shortage_qty": shQ,
						"shortage_reason": shReason, "status": st,
					})
				}
			}
		}
		bRows.Close()
	}
	if confirmedCutQty == 0 && bundleOrigQty > 0 {
		confirmedCutQty = bundleOrigQty
	}

	// 5. Production processes (from work_order_process_snapshot or fallback to product_process)
	type procAgg struct {
		ProductProcessID string
		ProcessCode      string
		ProcessName      string
		SequenceNo       int
		PlannedQty       int64
		ApprovedGoodQty  int64
		PendingQty       int64
		InProgressBundle int64
		PendingBundle    int64
		UnitPrice        string
		ReportRatio      string
		StandardSeconds  int64
		PrevIDs          []string
		Workers          map[string]bool
	}

	procMap := map[string]*procAgg{}
	procOrder := []string{}
	snapKey := map[string]string{}
	mode := "work_order"

	if len(targetWOIDs) > 0 {
		sRows, err := api.DBW.Query(ctx, `SELECT s.id,s.work_order_id,s.product_process_id,s.sequence_no,s.process_code,s.process_name,
			s.planned_qty,s.unit_price::text,s.report_ratio::text,s.standard_work_seconds,COALESCE(s.prev_ids::text,'[]'),
			COALESCE((SELECT SUM(t.approved_good_qty) FROM production_task t WHERE t.tenant_id=s.tenant_id AND t.work_order_id=s.work_order_id AND t.product_process_id=s.product_process_id AND t.snapshot_version=s.snapshot_version AND t.parent_task_id IS NOT NULL),0),
			COALESCE((SELECT SUM(t.pending_qty) FROM production_task t WHERE t.tenant_id=s.tenant_id AND t.work_order_id=s.work_order_id AND t.product_process_id=s.product_process_id AND t.snapshot_version=s.snapshot_version AND t.parent_task_id IS NOT NULL),0),
			COALESCE(pp.in_progress_bundle_count,0),COALESCE(pp.pending_bundle_count,0)
			FROM work_order_process_snapshot s
			LEFT JOIN process_progress_projection pp ON pp.tenant_id=s.tenant_id AND pp.work_order_id=s.work_order_id AND pp.process_snapshot_id=s.id
			WHERE s.tenant_id=$1 AND s.work_order_id = ANY($2)
			AND s.snapshot_version=(SELECT MAX(s2.snapshot_version) FROM work_order_process_snapshot s2 WHERE s2.tenant_id=s.tenant_id AND s2.work_order_id=s.work_order_id)
			ORDER BY s.sequence_no,s.id`, p.TenantID, targetWOIDs)
		if err == nil {
			for sRows.Next() {
				var snapID, woID, ppID, code, name, price, ratio, prevRaw string
				var seq int
				var planQ, goodQ, pendQ, inProgB, pendB, stdSec int64
				if err := sRows.Scan(&snapID, &woID, &ppID, &seq, &code, &name, &planQ, &price, &ratio, &stdSec, &prevRaw, &goodQ, &pendQ, &inProgB, &pendB); err == nil {
					key := code + ":" + name
					snapKey[ppID] = key
					agg := procMap[key]
					if agg == nil {
						var prevs []string
						_ = json.Unmarshal([]byte(prevRaw), &prevs)
						agg = &procAgg{
							ProductProcessID: ppID, ProcessCode: code, ProcessName: name, SequenceNo: seq,
							UnitPrice: price, ReportRatio: ratio, StandardSeconds: stdSec,
							PrevIDs: prevs, Workers: map[string]bool{},
						}
						procMap[key] = agg
						procOrder = append(procOrder, key)
					}
					agg.PlannedQty += planQ
					agg.ApprovedGoodQty += goodQ
					agg.PendingQty += pendQ
					agg.InProgressBundle += inProgB
					agg.PendingBundle += pendB
				}
			}
			sRows.Close()
		}
	}

	// If no released snapshots yet, fallback to product_process template preview
	if len(procOrder) == 0 && prodID != nil && *prodID != "" {
		mode = "product_route_preview"
		// 拓扑边：to_id -> 前驱 from_id（均为 product_process.id），用于并行布局
		edgePrev := map[string][]string{}
		eRows, eErr := api.DBW.Query(ctx, `SELECT from_id,to_id FROM product_process_edge WHERE tenant_id=$1 AND product_id=$2 AND product_version=$3`, p.TenantID, *prodID, prodVersion)
		if eErr == nil {
			for eRows.Next() {
				var fid, tid string
				if err := eRows.Scan(&fid, &tid); err == nil {
					edgePrev[tid] = append(edgePrev[tid], fid)
				}
			}
			eRows.Close()
		}
		ppRows, err := api.DBW.Query(ctx, `SELECT pp.id,pd.process_code,pd.name,pp.sequence_no,pp.unit_price::text,pp.report_ratio::text,pp.standard_work_seconds
			FROM product_process pp JOIN process_definition pd ON pd.tenant_id=pp.tenant_id AND pd.id=pp.process_id
			WHERE pp.tenant_id=$1 AND pp.product_id=$2 AND pp.product_version=$3
			ORDER BY pp.sequence_no,pp.id`, p.TenantID, *prodID, prodVersion)
		if err == nil {
			for ppRows.Next() {
				var ppID, code, name, price, ratio string
				var seq int
				var stdSec int64
				if err := ppRows.Scan(&ppID, &code, &name, &seq, &price, &ratio, &stdSec); err == nil {
					rDec, _ := decimal.NewFromString(ratio)
					planQ := rDec.Mul(decimal.NewFromInt(orderQty)).Round(0).IntPart()
					key := code + ":" + name
					snapKey[ppID] = key
					procMap[key] = &procAgg{
						ProductProcessID: ppID, ProcessCode: code, ProcessName: name, SequenceNo: seq,
						PlannedQty: planQ, UnitPrice: price, ReportRatio: ratio, StandardSeconds: stdSec,
						PrevIDs: edgePrev[ppID], Workers: map[string]bool{},
					}
					procOrder = append(procOrder, key)
				}
			}
			ppRows.Close()
		}
	}

	// Recent work reports
	workReports := []map[string]any{}
	var normalReportGood, reworkReportGood, reportDefectTotal int64
	if len(allWOIDs) > 0 {
		wrRows, err := api.DBW.Query(ctx, `SELECT wr.id,COALESCE(b.bundle_no,''),COALESCE(s.process_code,''),COALESCE(s.process_name,''),
			COALESCE(e.name,''),wr.report_kind,wr.good_qty,wr.defect_qty,wr.review_status,wr.occurred_at
			FROM work_report wr
			JOIN production_task t ON t.tenant_id=wr.tenant_id AND t.id=wr.task_id
			LEFT JOIN work_order_process_snapshot s ON s.tenant_id=wr.tenant_id AND s.id=wr.process_snapshot_id
			LEFT JOIN bundle b ON b.tenant_id=wr.tenant_id AND b.id=wr.bundle_id
			LEFT JOIN employee e ON e.tenant_id=wr.tenant_id AND e.id=wr.employee_id
			WHERE wr.tenant_id=$1 AND t.work_order_id = ANY($2) AND wr.report_kind<>'reversal'
			AND NOT EXISTS (SELECT 1 FROM work_report rv WHERE rv.tenant_id=wr.tenant_id AND rv.original_report_id=wr.id AND rv.report_kind='reversal')
			ORDER BY wr.occurred_at DESC LIMIT 80`, p.TenantID, allWOIDs)
		if err == nil {
			for wrRows.Next() {
				var id, bNo, pCode, pName, empName, kind, revSt string
				var goodQ, defQ, occAt int64
				if err := wrRows.Scan(&id, &bNo, &pCode, &pName, &empName, &kind, &goodQ, &defQ, &revSt, &occAt); err == nil {
					if revSt == "approved" {
						if kind == "rework" {
							reworkReportGood += goodQ
						} else {
							normalReportGood += goodQ
						}
					}
					reportDefectTotal += defQ
					if agg := procMap[pCode+":"+pName]; agg != nil && empName != "" {
						agg.Workers[empName] = true
					}
					workReports = append(workReports, map[string]any{
						"id": id, "bundle_no": bNo, "process_code": pCode, "process_name": pName,
						"employee_name": empName, "report_kind": kind, "good_qty": goodQ,
						"defect_qty": defQ, "review_status": revSt, "occurred_at": occAt,
					})
				}
			}
			wrRows.Close()
		}
	}

	processes := []map[string]any{}
	for _, key := range procOrder {
		agg := procMap[key]
		workers := []string{}
		for wName := range agg.Workers {
			workers = append(workers, wName)
		}
		ratio := 0.0
		if agg.PlannedQty > 0 {
			ratio = float64(agg.ApprovedGoodQty) / float64(agg.PlannedQty)
		}
		prevKeys := []string{}
		prevSeen := map[string]bool{}
		for _, pid := range agg.PrevIDs {
			if k, ok := snapKey[pid]; ok && !prevSeen[k] {
				prevSeen[k] = true
				prevKeys = append(prevKeys, k)
			}
		}
		processes = append(processes, map[string]any{
			"product_process_id": agg.ProductProcessID, "process_code": agg.ProcessCode, "process_name": agg.ProcessName,
			"sequence_no": agg.SequenceNo, "planned_qty": agg.PlannedQty, "approved_good_qty": agg.ApprovedGoodQty,
			"pending_qty": agg.PendingQty, "in_progress_bundle_count": agg.InProgressBundle,
			"pending_bundle_count": agg.PendingBundle, "progress_ratio": ratio,
			"unit_price": agg.UnitPrice, "report_ratio": agg.ReportRatio,
			"standard_work_seconds": agg.StandardSeconds, "workers": workers,
			"prev_ids": prevKeys,
		})
	}

	// 6. Quality Inspections: Process Inspections & Final Inspections
	procInspections := []map[string]any{}
	var piInspected, piPassed, piRework, piScrapped int64
	piRows, err := api.DBW.Query(ctx, `SELECT pi.id,pi.inspection_no,pi.process_code,pi.process_name,COALESCE(b.bundle_no,''),
		pi.inspected_qty,pi.passed_qty,pi.rework_qty,pi.scrapped_qty,pi.status,COALESCE(e.name,''),pi.created_at
		FROM process_inspection pi
		LEFT JOIN bundle b ON b.tenant_id=pi.tenant_id AND b.id=pi.bundle_id
		LEFT JOIN employee e ON e.tenant_id=pi.tenant_id AND e.id=pi.inspector_employee_id
		WHERE pi.tenant_id=$1 AND (pi.project_id=$2 OR pi.work_order_id = ANY($3))
		ORDER BY pi.created_at DESC`, p.TenantID, projectID, allWOIDs)
	if err == nil {
		for piRows.Next() {
			var id, no, pCode, pName, bNo, st, inspName string
			var inspQ, passQ, rwQ, scQ, cAt int64
			if err := piRows.Scan(&id, &no, &pCode, &pName, &bNo, &inspQ, &passQ, &rwQ, &scQ, &st, &inspName, &cAt); err == nil {
				if st != "reversed" {
					piInspected += inspQ
					piPassed += passQ
					piRework += rwQ
					piScrapped += scQ
				}
				procInspections = append(procInspections, map[string]any{
					"id": id, "inspection_no": no, "process_code": pCode, "process_name": pName,
					"bundle_no": bNo, "inspected_qty": inspQ, "passed_qty": passQ,
					"rework_qty": rwQ, "scrapped_qty": scQ, "status": st,
					"inspector_name": inspName, "created_at": cAt,
				})
			}
		}
		piRows.Close()
	}

	finalInspections := []map[string]any{}
	fiIDs := []string{}
	var fiInspected, fiPassed, fiRework, fiScrapped int64
	if len(allWOIDs) > 0 {
		fiRows, err := api.DBW.Query(ctx, `SELECT fi.id,fi.inspection_no,COALESCE(b.bundle_no,''),fi.inspected_qty,fi.passed_qty,
			fi.rework_qty,fi.scrapped_qty,fi.status,COALESCE(fi.handling_result,''),COALESCE(e.name,''),fi.created_at
			FROM final_inspection fi
			LEFT JOIN bundle b ON b.tenant_id=fi.tenant_id AND b.id=fi.bundle_id
			LEFT JOIN employee e ON e.tenant_id=fi.tenant_id AND e.id=fi.inspector_employee_id
			WHERE fi.tenant_id=$1 AND fi.work_order_id = ANY($2)
			ORDER BY fi.created_at DESC`, p.TenantID, allWOIDs)
		if err == nil {
			for fiRows.Next() {
				var id, no, bNo, st, hRes, inspName string
				var inspQ, passQ, rwQ, scQ, cAt int64
				if err := fiRows.Scan(&id, &no, &bNo, &inspQ, &passQ, &rwQ, &scQ, &st, &hRes, &inspName, &cAt); err == nil {
					fiIDs = append(fiIDs, id)
					if st != "reversed" && st != "voided" {
						fiInspected += inspQ
						fiPassed += passQ
						fiRework += rwQ
						fiScrapped += scQ
					}
					finalInspections = append(finalInspections, map[string]any{
						"id": id, "inspection_no": no, "bundle_no": bNo,
						"inspected_qty": inspQ, "passed_qty": passQ, "rework_qty": rwQ, "scrapped_qty": scQ,
						"status": st, "handling_result": hRes, "inspector_name": inspName, "created_at": cAt,
					})
				}
			}
			fiRows.Close()
		}
	}

	problemPieces := []map[string]any{}
	if len(fiIDs) > 0 {
		fpRows, err := api.DBW.Query(ctx, `SELECT fp.piece_no,fp.disposal,fp.process_code,fp.process_name,COALESCE(fp.reason,''),COALESCE(fp.operator_name,''),COALESCE(b.bundle_no,'')
			FROM final_inspection_piece fp LEFT JOIN bundle b ON b.tenant_id=fp.tenant_id AND b.id=fp.bundle_id
			WHERE fp.tenant_id=$1 AND fp.final_inspection_id = ANY($2) ORDER BY fp.created_at,fp.id`, p.TenantID, fiIDs)
		if err == nil {
			for fpRows.Next() {
				var pNo, disp, pCode, pName, reason, opName, bNo string
				if err := fpRows.Scan(&pNo, &disp, &pCode, &pName, &reason, &opName, &bNo); err == nil {
					problemPieces = append(problemPieces, map[string]any{
						"piece_no": pNo, "disposal": disp, "process_code": pCode, "process_name": pName,
						"reason": reason, "operator_name": opName, "bundle_no": bNo,
					})
				}
			}
			fpRows.Close()
		}
	}

	// 7. Layer 5: Rework (kind=rework), Remake (kind=remake), Reinspection, Scrapped & Bundle Quality Split
	reworkOrders := []map[string]any{}
	remakeOrders := []map[string]any{}
	reworkIDs := []string{}
	var reworkTotalQty, reworkReportedQty, remakeTotalQty, remakeReportedQty int64

	if len(allWOIDs) > 0 {
		rwRows, err := api.DBW.Query(ctx, `SELECT rw.id,rw.rework_no,rw.kind,rw.source_type,COALESCE(fi.inspection_no,pi.inspection_no,''),
			COALESCE(b.bundle_no,''),COALESCE(rw.process_code,''),COALESCE(rw.process_name,''),
			rw.qty,rw.reported_qty,COALESCE(e.name,''),rw.status,rw.reason,rw.created_at
			FROM rework_order rw
			LEFT JOIN final_inspection fi ON fi.tenant_id=rw.tenant_id AND fi.id=rw.inspection_id
			LEFT JOIN process_inspection pi ON pi.tenant_id=rw.tenant_id AND pi.id=rw.process_inspection_id
			LEFT JOIN bundle b ON b.tenant_id=rw.tenant_id AND b.id=COALESCE(rw.bundle_id,fi.bundle_id,pi.bundle_id)
			LEFT JOIN employee e ON e.tenant_id=rw.tenant_id AND e.id=rw.employee_id
			WHERE rw.tenant_id=$1 AND COALESCE(rw.work_order_id,fi.work_order_id,pi.work_order_id) = ANY($2)
			ORDER BY rw.created_at DESC`, p.TenantID, allWOIDs)
		if err == nil {
			for rwRows.Next() {
				var id, no, kind, srcType, inspNo, bNo, pCode, pName, empName, st, reason string
				var qty, repQty, cAt int64
				if err := rwRows.Scan(&id, &no, &kind, &srcType, &inspNo, &bNo, &pCode, &pName, &qty, &repQty, &empName, &st, &reason, &cAt); err == nil {
					reworkIDs = append(reworkIDs, id)
					item := map[string]any{
						"id": id, "rework_no": no, "kind": kind, "source_type": srcType,
						"inspection_no": inspNo, "bundle_no": bNo, "process_code": pCode, "process_name": pName,
						"qty": qty, "reported_qty": repQty, "employee_name": empName,
						"status": st, "reason": reason, "created_at": cAt,
					}
					if kind == "remake" {
						if st != "cancelled" {
							remakeTotalQty += qty
							remakeReportedQty += repQty
						}
						remakeOrders = append(remakeOrders, item)
					} else {
						if st != "cancelled" {
							reworkTotalQty += qty
							reworkReportedQty += repQty
						}
						reworkOrders = append(reworkOrders, item)
					}
				}
			}
			rwRows.Close()
		}
	}

	reinspections := []map[string]any{}
	var reinspectTotal, reinspectPassed, reinspectRework, reinspectScrapped int64
	if len(reworkIDs) > 0 {
		riRows, err := api.DBW.Query(ctx, `SELECT ri.id,ri.rework_order_id,COALESCE(rw.rework_no,''),COALESCE(rw.kind,'rework'),
			ri.inspected_qty,ri.passed_qty,ri.rework_qty,ri.scrapped_qty,COALESCE(e.name,''),COALESCE(ri.remark,''),ri.created_at
			FROM reinspection ri
			JOIN rework_order rw ON rw.tenant_id=ri.tenant_id AND rw.id=ri.rework_order_id
			LEFT JOIN employee e ON e.tenant_id=ri.tenant_id AND e.id=ri.inspector_employee_id
			WHERE ri.tenant_id=$1 AND ri.rework_order_id = ANY($2)
			ORDER BY ri.created_at DESC`, p.TenantID, reworkIDs)
		if err == nil {
			for riRows.Next() {
				var id, rwID, rwNo, kind, inspName, remark string
				var inspQ, passQ, rwQ, scQ, cAt int64
				if err := riRows.Scan(&id, &rwID, &rwNo, &kind, &inspQ, &passQ, &rwQ, &scQ, &inspName, &remark, &cAt); err == nil {
					reinspectTotal += inspQ
					reinspectPassed += passQ
					reinspectRework += rwQ
					reinspectScrapped += scQ
					reinspections = append(reinspections, map[string]any{
						"id": id, "rework_order_id": rwID, "rework_no": rwNo, "kind": kind,
						"inspected_qty": inspQ, "passed_qty": passQ, "rework_qty": rwQ, "scrapped_qty": scQ,
						"inspector_name": inspName, "remark": remark, "created_at": cAt,
					})
				}
			}
			riRows.Close()
		}
	}

	// Bundle quality split ledger summary
	splitSummary := map[string]map[string]int64{
		"normal":   {"in": 0, "out": 0, "balance": 0},
		"rework":   {"in": 0, "out": 0, "balance": 0},
		"remake":   {"in": 0, "out": 0, "balance": 0},
		"scrapped": {"in": 0, "out": 0, "balance": 0},
		"shortage": {"in": 0, "out": 0, "balance": 0},
	}
	if len(allWOIDs) > 0 {
		qsRows, err := api.DBW.Query(ctx, `SELECT qs.quality_state,qs.direction,COALESCE(SUM(qs.qty),0)::bigint
			FROM bundle_quality_split qs JOIN bundle b ON b.tenant_id=qs.tenant_id AND b.id=qs.bundle_id
			WHERE qs.tenant_id=$1 AND b.work_order_id = ANY($2)
			GROUP BY qs.quality_state,qs.direction`, p.TenantID, allWOIDs)
		if err == nil {
			for qsRows.Next() {
				var st, dir string
				var q int64
				if err := qsRows.Scan(&st, &dir, &q); err == nil {
					if entry := splitSummary[st]; entry != nil {
						entry[dir] += q
						entry["balance"] = entry["in"] - entry["out"]
					}
				}
			}
			qsRows.Close()
		}
	}

	scrapTotal := piScrapped + fiScrapped + reinspectScrapped
	scrapRemaining := splitSummary["scrapped"]["balance"]
	if scrapRemaining < 0 {
		scrapRemaining = 0
	}
	if scrapTotal > 0 && splitSummary["scrapped"]["in"] == 0 {
		rem := scrapTotal - remakeTotalQty - bundleShortageQty
		if rem > 0 {
			scrapRemaining = rem
		}
	}

	// 8. Layer 6: Finished Receipts & Shipments
	finishedReceipts := []map[string]any{}
	var receivedTotal int64
	if len(allWOIDs) > 0 {
		frRows, err := api.DBW.Query(ctx, `SELECT fr.id,fr.receipt_no,fr.work_order_id,COALESCE(wo.work_order_code,''),
			COALESCE(w.name,''),fr.receipt_date,fr.status,
			COALESCE((SELECT SUM(l.qty) FROM finished_receipt_line l WHERE l.tenant_id=fr.tenant_id AND l.receipt_id=fr.id),0)
			FROM finished_receipt fr
			LEFT JOIN work_order wo ON wo.tenant_id=fr.tenant_id AND wo.id=fr.work_order_id
			LEFT JOIN warehouse w ON w.tenant_id=fr.tenant_id AND w.id=fr.warehouse_id
			WHERE fr.tenant_id=$1 AND fr.work_order_id = ANY($2)
			ORDER BY fr.receipt_date DESC,fr.id DESC`, p.TenantID, allWOIDs)
		if err == nil {
			for frRows.Next() {
				var id, no, woID, woCode, whName, st string
				var rDate, qty int64
				if err := frRows.Scan(&id, &no, &woID, &woCode, &whName, &rDate, &st, &qty); err == nil {
					if st == "approved" {
						receivedTotal += qty
					}
					finishedReceipts = append(finishedReceipts, map[string]any{
						"id": id, "receipt_no": no, "work_order_id": woID, "work_order_code": woCode,
						"warehouse_name": whName, "receipt_date": rDate, "status": st, "qty": qty,
					})
				}
			}
			frRows.Close()
		}
	}

	shipments := []map[string]any{}
	var shippedTotal int64
	shRows, err := api.DBW.Query(ctx, `SELECT sh.id,sh.shipment_no,sh.shipment_date,sh.status,COALESCE(e.name,''),
		COALESCE((SELECT SUM(sl.qty) FROM shipment_line sl WHERE sl.tenant_id=sh.tenant_id AND sl.shipment_id=sh.id),0)
		FROM shipment sh
		LEFT JOIN employee e ON e.tenant_id=sh.tenant_id AND e.id=sh.operator_employee_id
		WHERE sh.tenant_id=$1 AND sh.project_id=$2
		ORDER BY sh.shipment_date DESC,sh.id DESC`, p.TenantID, projectID)
	if err == nil {
		for shRows.Next() {
			var id, no, st, opName string
			var sDate, qty int64
			if err := shRows.Scan(&id, &no, &sDate, &st, &opName, &qty); err == nil {
				if st == "confirmed" {
					shippedTotal += qty
				}
				shipments = append(shipments, map[string]any{
					"id": id, "shipment_no": no, "shipment_date": sDate,
					"status": st, "operator_name": opName, "qty": qty,
				})
			}
		}
		shRows.Close()
	}

	var returnedTotal int64
	_ = api.DBW.QueryRow(ctx, `SELECT COALESCE(SUM(qty),0) FROM shipment_return WHERE tenant_id=$1 AND project_id=$2 AND status='posted'`, p.TenantID, projectID).Scan(&returnedTotal)
	netShipped := shippedTotal - returnedTotal
	if netShipped < 0 {
		netShipped = 0
	}
	unshippedQty := orderQty - netShipped
	if unshippedQty < 0 {
		unshippedQty = 0
	}
	availableFinishedStock := receivedTotal - netShipped
	if availableFinishedStock < 0 {
		availableFinishedStock = 0
	}
	wipQty := confirmedCutQty - receivedTotal - bundleShortageQty
	if wipQty < 0 {
		wipQty = 0
	}

	progressRatio := 0.0
	if orderQty > 0 {
		progressRatio = float64(receivedTotal) / float64(orderQty)
		if progressRatio > 1 {
			progressRatio = 1
		}
	}

	// Determine current bottleneck / active node
	currentNode := "待排产"
	switch {
	case orderQty > 0 && netShipped >= orderQty:
		currentNode = "全部出货完成"
	case orderQty > 0 && receivedTotal >= orderQty:
		currentNode = "已完工待出货"
	case reworkTotalQty > reworkReportedQty || remakeTotalQty > remakeReportedQty:
		currentNode = "返工 / 补做处理中"
	case fiInspected > 0 && receivedTotal < fiPassed:
		currentNode = "总检合格待入库"
	case len(processes) > 0:
		currentNode = "工序生产中"
		for _, pr := range processes {
			pPlan, _ := pr["planned_qty"].(int64)
			pGood, _ := pr["approved_good_qty"].(int64)
			pName, _ := pr["process_name"].(string)
			if pPlan > 0 && pGood < pPlan {
				currentNode = pName
				break
			}
		}
	case confirmedCutQty > 0:
		currentNode = "裁床完成待投产"
	case len(workOrders) > 0:
		currentNode = "工单已建待裁床"
	}

	return httpapi.JSON(w, http.StatusOK, map[string]any{
		"generated_at": platform.Now(),
		"mode":         mode,
		"project": map[string]any{
			"id":                     projectID,
			"project_code":           projCode,
			"customer_name":          custName,
			"product_id":             prodID,
			"product_code":           prodCode,
			"product_name":           prodName,
			"product_spec":           prodSpec,
			"product_unit":           prodUnit,
			"product_version":        prodVersion,
			"process_count":          prodProcessCount,
			"theoretical_price":      theoreticalPrice,
			"style_no":               styleNo,
			"style_name":             styleName,
			"order_qty":              orderQty,
			"planned_qty":            plannedTotal,
			"cut_qty":                confirmedCutQty,
			"wip_qty":                wipQty,
			"received_qty":           receivedTotal,
			"shipped_qty":            netShipped,
			"returned_qty":           returnedTotal,
			"unshipped_qty":          unshippedQty,
			"shortage_qty":           bundleShortageQty,
			"progress_ratio":         progressRatio,
			"customer_unit_price":    custPrice,
			"external_unit_price":    extPrice,
			"required_delivery_date": deliveryDate,
			"remaining_days":         remainingDays,
			"status":                 projStatus,
			"version":                projVersion,
			"current_node":           currentNode,
			"image_attachment_id":    imageID,
		},
		"work_orders": workOrders,
		"materials": map[string]any{
			"receipt_count":      len(matReceipts),
			"receipt_line_count": matReceiptLineCount,
			"issue_count":        len(matIssues),
			"issue_total_qty":    matIssueTotalQty.StringFixed(2),
			"receipts":           matReceipts,
			"issues":             matIssues,
		},
		"cutting": map[string]any{
			"marker_count":        len(markers),
			"cutting_order_count": len(cuttingOrders),
			"cut_qty":             confirmedCutQty,
			"fabric_layers":       totalLayers,
			"bundle_count":        bundleCount,
			"bundle_original_qty": bundleOrigQty,
			"bundle_current_qty":  bundleCurrQty,
			"shortage_qty":        bundleShortageQty,
			"markers":             markers,
			"orders":              cuttingOrders,
			"bundles":             bundles,
		},
		"production": map[string]any{
			"process_count":      len(processes),
			"normal_report_good": normalReportGood,
			"rework_report_good": reworkReportGood,
			"report_defect_qty":  reportDefectTotal,
			"processes":          processes,
			"recent_reports":     workReports,
		},
		"quality": map[string]any{
			"line_inspection_count":  len(procInspections),
			"line_inspected_qty":     piInspected,
			"line_passed_qty":        piPassed,
			"line_rework_qty":        piRework,
			"line_scrapped_qty":      piScrapped,
			"final_inspection_count": len(finalInspections),
			"final_inspected_qty":    fiInspected,
			"final_passed_qty":       fiPassed,
			"final_rework_qty":       fiRework,
			"final_scrapped_qty":     fiScrapped,
			"line_inspections":       procInspections,
			"final_inspections":      finalInspections,
			"problem_pieces":         problemPieces,
		},
		"loop": map[string]any{
			"rework_order_count":  len(reworkOrders),
			"rework_total_qty":    reworkTotalQty,
			"rework_reported_qty": reworkReportedQty,
			"remake_order_count":  len(remakeOrders),
			"remake_total_qty":    remakeTotalQty,
			"remake_reported_qty": remakeReportedQty,
			"scrap_total_qty":     scrapTotal,
			"scrap_remaining_qty": scrapRemaining,
			"shortage_qty":        bundleShortageQty,
			"reinspect_count":     len(reinspections),
			"reinspect_total_qty": reinspectTotal,
			"reinspect_passed":    reinspectPassed,
			"reinspect_rework":    reinspectRework,
			"reinspect_scrapped":  reinspectScrapped,
			"rework_orders":       reworkOrders,
			"remake_orders":       remakeOrders,
			"reinspections":       reinspections,
			"quality_split":       splitSummary,
		},
		"receipt_shipment": map[string]any{
			"receipt_count":        len(finishedReceipts),
			"received_qty":         receivedTotal,
			"available_stock_qty":  availableFinishedStock,
			"shipment_count":       len(shipments),
			"shipped_qty":          netShipped,
			"returned_qty":         returnedTotal,
			"unshipped_qty":        unshippedQty,
			"shortage_qty":         bundleShortageQty,
			"finished_receipts":    finishedReceipts,
			"shipments":            shipments,
		},
	})
}
