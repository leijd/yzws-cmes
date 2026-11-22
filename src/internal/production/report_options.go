package production

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
)

/* 选款号报工（设计 6.6 报工入口之二）：输入款号 → 列出 {订单号}.{产品名称} →
列出扎号 → 列出工序（受员工工序范围限制，按拓扑置灰未就绪工序）→ 提交报工。
选项数据全部来自与本厂生产中的工单关联的实际数据（同 6.4 口径）。 */

func registerReportOptions(api *httpapi.API) {
	/* 款号列表：按款号或产品名称匹配本厂全部产品；in_production 标记是否有生产中的
	工单与扎号，前端据此置灰不可报工的款号（设计 6.4：选项取数据库实际数据） */
	api.Handle("GET /api/v1/report-options/styles", "report:create", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		keyword := strings.TrimSpace(r.URL.Query().Get("keyword"))
		args := []any{p.TenantID}
		where := "pr.tenant_id=$1"
		if keyword != "" {
			args = append(args, "%"+keyword+"%")
			where += " AND (pr.product_code ILIKE $" + strconv.Itoa(len(args)) + " OR pr.name ILIKE $" + strconv.Itoa(len(args)) + ")"
		}
		rows, err := api.DB.Query(r.Context(), `SELECT pr.id,pr.product_code,pr.name,
			EXISTS(SELECT 1 FROM bundle b JOIN work_order wo ON wo.tenant_id=b.tenant_id AND wo.id=b.work_order_id
				WHERE wo.tenant_id=pr.tenant_id AND wo.product_id=pr.id AND wo.status='in_production') AS in_production
			FROM product pr
			WHERE `+where+` ORDER BY in_production DESC,pr.product_code LIMIT 50`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, code, name string
			var inProduction bool
			if err := rows.Scan(&id, &code, &name, &inProduction); err != nil {
				return err
			}
			items = append(items, map[string]any{"product_id": id, "product_code": code, "product_name": name, "in_production": inProduction})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})

	/* 订单列表：指定款号下生产中的工单（展示为 {订单号}.{产品名称}） */
	api.Handle("GET /api/v1/report-options/orders", "report:create", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		productID := strings.TrimSpace(r.URL.Query().Get("product_id"))
		if productID == "" {
			return httpapi.Error(400, "VALIDATION_ERROR", "product_id 必填")
		}
		rows, err := api.DB.Query(r.Context(), `SELECT wo.id,wo.work_order_code,wo.project_id,pj.project_code,pr.name AS product_name
			FROM work_order wo
			JOIN project pj ON pj.tenant_id=wo.tenant_id AND pj.id=wo.project_id
			JOIN product pr ON pr.tenant_id=wo.tenant_id AND pr.id=wo.product_id
			WHERE wo.tenant_id=$1 AND wo.product_id=$2 AND wo.status='in_production'
			ORDER BY pj.project_code,wo.work_order_code`, p.TenantID, productID)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var workOrderID, workOrderCode, projectID, projectCode, productName string
			if err := rows.Scan(&workOrderID, &workOrderCode, &projectID, &projectCode, &productName); err != nil {
				return err
			}
			items = append(items, map[string]any{
				"work_order_id": workOrderID, "work_order_code": workOrderCode,
				"project_id": projectID, "project_code": projectCode, "product_name": productName,
				"label": projectCode + "." + productName,
			})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})

	/* 扎号列表：指定工单下的全部扎 */
	api.Handle("GET /api/v1/report-options/bundles", "report:create", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		workOrderID := strings.TrimSpace(r.URL.Query().Get("work_order_id"))
		if workOrderID == "" {
			return httpapi.Error(400, "VALIDATION_ERROR", "work_order_id 必填")
		}
		rows, err := api.DB.Query(r.Context(), `SELECT b.id,b.bundle_no,b.color,b.size,b.current_qty,COALESCE(NULLIF(b.bed_no,''),co.bed_no,'') AS bed_no,
			(SELECT COUNT(*) FROM work_report wr WHERE wr.tenant_id=b.tenant_id AND wr.bundle_id=b.id AND wr.report_kind<>'reversal' AND wr.review_status IN ('pending','approved') AND NOT EXISTS (SELECT 1 FROM work_report rv WHERE rv.tenant_id=wr.tenant_id AND rv.original_report_id=wr.id AND rv.report_kind='reversal')),
			COALESCE((SELECT SUM(wr.good_qty+wr.defect_qty) FROM work_report wr WHERE wr.tenant_id=b.tenant_id AND wr.bundle_id=b.id AND wr.report_kind<>'reversal' AND wr.review_status IN ('pending','approved') AND NOT EXISTS (SELECT 1 FROM work_report rv WHERE rv.tenant_id=wr.tenant_id AND rv.original_report_id=wr.id AND rv.report_kind='reversal')),0),
			COALESCE((SELECT json_agg(json_build_object(
				'bundle_part_id', bp.id,
				'part_code', COALESCE(bp.part_code,''),
				'part_name', COALESCE(bp.part_name,''),
				'part_qty', COALESCE(bp.qty,0),
				'ticket_id', COALESCE(t.id,''),
				'public_code', COALESCE(t.public_code,''),
				'reported', COALESCE((SELECT SUM(wr.good_qty+wr.defect_qty) FROM work_report wr WHERE wr.tenant_id=bp.tenant_id AND wr.bundle_id=bp.bundle_id AND COALESCE(wr.bundle_part_id,'')=bp.id AND wr.report_kind<>'reversal' AND wr.review_status IN ('pending','approved') AND NOT EXISTS (SELECT 1 FROM work_report rv WHERE rv.tenant_id=wr.tenant_id AND rv.original_report_id=wr.id AND rv.report_kind='reversal')),0)
			) ORDER BY bp.sort_no) FROM bundle_part bp LEFT JOIN ticket t ON t.tenant_id=bp.tenant_id AND t.bundle_id=bp.bundle_id AND t.bundle_part_id=bp.id WHERE bp.tenant_id=b.tenant_id AND bp.bundle_id=b.id AND bp.status='active'), '[]'::json)::text
			FROM bundle b
			LEFT JOIN cutting_detail cd ON cd.tenant_id=b.tenant_id AND cd.id=b.cutting_detail_id
			LEFT JOIN cutting_order co ON co.tenant_id=cd.tenant_id AND co.id=cd.cutting_order_id
			WHERE b.tenant_id=$1 AND b.work_order_id=$2 AND b.status='active'
			ORDER BY b.bundle_no`, p.TenantID, workOrderID)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, bundleNo, color, size, bedNo, rawParts string
			var qty, reportCount, reportedQty int64
			if err := rows.Scan(&id, &bundleNo, &color, &size, &qty, &bedNo, &reportCount, &reportedQty, &rawParts); err != nil {
				return err
			}
			parts := []map[string]any{}
			if rawParts != "" {
				_ = json.Unmarshal([]byte(rawParts), &parts)
			}
			items = append(items, map[string]any{
				"bundle_id": id, "bundle_no": bundleNo, "color": color, "size": size,
				"current_qty": qty, "bed_no": bedNo, "report_count": reportCount, "reported_qty": reportedQty, "parts": parts,
			})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})

	/* 扎上下文：与扫码解析同一份报工数据；tasks 只保留员工工序范围内的工序，
	未就绪工序保留并由前端按拓扑置灰 */
	api.Handle("GET /api/v1/report-options/bundle-tasks", "report:create", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		bundleID := strings.TrimSpace(r.URL.Query().Get("bundle_id"))
		if bundleID == "" {
			return httpapi.Error(400, "VALIDATION_ERROR", "bundle_id 必填")
		}
		result, err := buildBundleReportContext(r.Context(), api, p, bundleID, "")
		if err != nil {
			return err
		}
		if tasksRaw, ok := result["tasks"].([]map[string]any); ok {
			filtered := []map[string]any{}
			for _, task := range tasksRaw {
				if inScope, _ := task["in_process_scope"].(bool); inScope {
					filtered = append(filtered, task)
				}
			}
			result["tasks"] = filtered
		}
		return httpapi.JSON(w, 200, result)
	})
}
