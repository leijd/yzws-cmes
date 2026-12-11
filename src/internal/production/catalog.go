package production

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/codegen"
	"clothp/internal/dualwrite"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

func Register(api *httpapi.API) {
	registerCatalog(api)
	registerOrders(api)
	registerTasks(api)
	registerReports(api)
	registerQuality(api)
	registerPayroll(api)
	registerPayrollReconciliation(api)
	registerPayrollReconciliationGroups(api)
	registerIdentity(api)
	registerQueries(api)
	registerMarkers(api)
	registerWorkOrderReview(api)
	registerBundleParts(api)
	registerProcessSnapshots(api)
	registerBundleLabels(api)
	registerAssignments(api)
	registerWorkOrderGroups(api)
	registerWorkOrderResources(api)
	registerWorkflowBadges(api)
	registerPrint(api)
	registerMaterialReceipts(api)
	registerInventory(api)
	registerMaterialIssues(api)
	registerProcessInspections(api)
	registerShipmentReturns(api)
	registerRework(api)
	registerQualitySplit(api)
	registerTickets(api)
	registerReportOptions(api)
	registerNotifications(api)
	registerImportExport(api)
	registerBackupSync(api)
	registerCustomFields(api)
	registerProgress(api)
	registerPayrollWide(api)
	registerProductionMonitor(api)
}

type productInput struct {
	ProductCode          string  `json:"product_code"`
	ShortCode            *string `json:"short_code"`
	Name                 string  `json:"name"`
	Spec                 *string `json:"spec"`
	Unit                 string  `json:"unit"`
	CategoryID           *string `json:"category_id"`
	AccessoryCombination *string `json:"accessory_combination"`
	CustomerID           *string `json:"customer_id"`
	DevelopmentDate      *string `json:"development_date"`
	SalePrice            *string `json:"sale_price"`
	Remark               *string `json:"remark"`
}

func registerCatalog(api *httpapi.API) {
	api.Handle("POST /api/v1/products", "product:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in productInput
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if in.Name == "" || in.Unit == "" {
			return httpapi.Error(400, "VALIDATION_ERROR", "产品名称和单位必填")
		}
		if in.ProductCode == "" {
			/* 编码留空自动生成：{类型名拼音首字母}-{5位流水}（产品→CP-00001） */
			code, err := codegen.Generate(r.Context(), api.DBW, api.Writer, "product", "product_code", p.TenantID, "production.product")
			if err != nil {
				return err
			}
			in.ProductCode = code
		}
		if in.SalePrice != nil {
			if _, err := decimal.NewFromString(*in.SalePrice); err != nil {
				return httpapi.Error(400, "INVALID_DECIMAL", "售价格式不正确")
			}
		}
		id, now := platform.ID(), platform.Now()
		_, err := dwExecOne(r, api, p, `INSERT INTO product(tenant_id,id,product_code,short_code,name,spec,unit,category_id,accessory_combination,customer_id,development_date,sale_price,remark,created_at,created_by,created_node,updated_at,updated_by,updated_node)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$15,$16,$17)`, p.TenantID, id, in.ProductCode, in.ShortCode, in.Name, in.Spec, in.Unit, in.CategoryID, in.AccessoryCombination, in.CustomerID, in.DevelopmentDate, in.SalePrice, in.Remark, now, p.UserID, api.Config.NodeID)
		if err != nil {
			return httpapi.Error(409, "DUPLICATE_PRODUCT", "产品编号已存在")
		}
		return httpapi.JSON(w, 201, map[string]any{"id": id, "version": 1, "status": "draft", "sync_status": "pending"})
	})
	api.Handle("GET /api/v1/products", "product:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		limit, cursor := httpapi.Page(r)
		args := []any{p.TenantID}
		where := "p.tenant_id=$1"
		if cursor != "" {
			args = append(args, cursor)
			where += fmt.Sprintf(" AND p.id>$%d", len(args))
		}
		if keyword := r.URL.Query().Get("keyword"); keyword != "" {
			args = append(args, "%"+keyword+"%")
			where += fmt.Sprintf(` AND (p.name ILIKE $%d OR p.product_code ILIKE $%d
			OR EXISTS (SELECT 1 FROM project pr WHERE pr.tenant_id=p.tenant_id
				AND (pr.product_id=p.id OR (pr.product_id IS NULL AND pr.product_name=p.name))
				AND pr.style_no ILIKE $%d))`, len(args), len(args), len(args))
		}
		args = append(args, limit+1)
		rows, err := api.DB.Query(r.Context(), fmt.Sprintf(`SELECT p.id,p.product_code,p.short_code,p.name,p.spec,p.unit,p.status,p.version,
			(SELECT string_agg(DISTINCT NULLIF(pr.style_no,''), '、' ORDER BY NULLIF(pr.style_no,''))
				FROM project pr WHERE pr.tenant_id=p.tenant_id
				AND (pr.product_id=p.id OR (pr.product_id IS NULL AND pr.product_name=p.name))) AS style_no,
			COALESCE(p.image_attachment_id,(SELECT l.attachment_id FROM attachment_link l WHERE l.tenant_id=p.tenant_id AND l.owner_type='product' AND l.owner_id=p.id AND l.is_deleted=FALSE ORDER BY CASE WHEN l.usage_type='standard' THEN 0 ELSE 1 END,l.sort_no,l.id LIMIT 1)) AS image_attachment_id,
			(SELECT COUNT(*) FROM product_process pp WHERE pp.tenant_id=p.tenant_id AND pp.product_id=p.id AND pp.product_version=p.version),
			COALESCE((SELECT SUM(pp.unit_price*pp.report_ratio) FROM product_process pp WHERE pp.tenant_id=p.tenant_id AND pp.product_id=p.id AND pp.product_version=p.version),0)::text,
			(SELECT COALESCE(e.name,u.login_name) FROM product_process pp JOIN user_account u ON u.tenant_id=pp.tenant_id AND u.id=pp.created_by LEFT JOIN employee e ON e.tenant_id=u.tenant_id AND e.id=u.employee_id WHERE pp.tenant_id=p.tenant_id AND pp.product_id=p.id AND pp.product_version=p.version ORDER BY pp.sequence_no LIMIT 1),
			(SELECT pp.created_at FROM product_process pp WHERE pp.tenant_id=p.tenant_id AND pp.product_id=p.id AND pp.product_version=p.version ORDER BY pp.sequence_no LIMIT 1)
			FROM product p WHERE %s ORDER BY p.id LIMIT $%d`, where, len(args)), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, code, name, unit, status, price string
			var spec, shortCode, imageID, configurerName, styleNos *string
			var configuredAt *int64
			var version, count int64
			if err := rows.Scan(&id, &code, &shortCode, &name, &spec, &unit, &status, &version, &styleNos, &imageID, &count, &price, &configurerName, &configuredAt); err != nil {
				return err
			}
			items = append(items, map[string]any{"id": id, "product_code": code, "short_code": shortCode, "name": name, "spec": spec, "unit": unit, "status": status, "version": version, "style_no": styleNos, "image_attachment_id": imageID, "process_count": count, "theoretical_price": price, "configurer_name": configurerName, "configured_at": configuredAt})
		}
		hasMore := len(items) > limit
		if hasMore {
			items = items[:limit]
		}
		var next any
		if hasMore {
			next = items[len(items)-1]["id"]
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items, "next_cursor": next, "has_more": hasMore})
	})
	api.Handle("GET /api/v1/products/{id}", "product:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var item map[string]any
		err := api.DB.QueryRow(r.Context(), `SELECT row_to_json(t) FROM (SELECT prod.*,
			(SELECT string_agg(DISTINCT NULLIF(pr.style_no,''), '、' ORDER BY NULLIF(pr.style_no,''))
				FROM project pr WHERE pr.tenant_id=prod.tenant_id
				AND (pr.product_id=prod.id OR (pr.product_id IS NULL AND pr.product_name=prod.name))) AS style_no
			FROM product prod WHERE prod.tenant_id=$1 AND prod.id=$2) t`, p.TenantID, r.PathValue("id")).Scan(&item)
		if err == pgx.ErrNoRows {
			return httpapi.Error(404, "NOT_FOUND", "产品不存在")
		}
		if err != nil {
			return err
		}
		return httpapi.JSON(w, 200, item)
	})
	api.Handle("PATCH /api/v1/products/{id}", "product:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			Version   int64   `json:"version"`
			Name      string  `json:"name"`
			ShortCode *string `json:"short_code"`
			Spec      *string `json:"spec"`
			Unit      string  `json:"unit"`
			SalePrice *string `json:"sale_price"`
			Remark    *string `json:"remark"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		tx, err := dwBegin(r.Context(), api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		var current int64
		if err := dwQ(tx).QueryRow(r.Context(), "SELECT version FROM product WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, r.PathValue("id")).Scan(&current); err != nil {
			return httpapi.Error(404, "NOT_FOUND", "产品不存在")
		}
		if current != in.Version {
			return httpapi.Error(409, "VERSION_CONFLICT", "产品已变更")
		}
		if err := copyProductRoutes(r.Context(), dwQ(tx), p.TenantID, r.PathValue("id"), current, current+1); err != nil {
			return err
		}
		if err := dualwrite.ExecBoth(r.Context(), tx, `UPDATE product SET name=$1,short_code=$2,spec=$3,unit=$4,sale_price=$5,remark=$6,version=$7,updated_at=$8,updated_by=$9,updated_node=$10 WHERE tenant_id=$11 AND id=$12`, in.Name, in.ShortCode, in.Spec, in.Unit, in.SalePrice, in.Remark, current+1, platform.Now(), p.UserID, api.Config.NodeID, p.TenantID, r.PathValue("id")); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "version": current + 1})
	})
	api.Handle("GET /api/v1/products/{id}/images", "product:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		rows, err := api.DB.Query(r.Context(), `SELECT l.id,l.attachment_id,l.usage_type,l.sort_no,a.mime_type,a.size_bytes FROM attachment_link l JOIN attachment a ON a.tenant_id=l.tenant_id AND a.id=l.attachment_id WHERE l.tenant_id=$1 AND l.owner_type='product' AND l.owner_id=$2 AND l.is_deleted=FALSE ORDER BY CASE WHEN l.usage_type='standard' THEN 0 ELSE 1 END,l.sort_no,l.id`, p.TenantID, r.PathValue("id"))
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var linkID, attachmentID, viewType, mime string
			var sortNo int
			var size int64
			if err := rows.Scan(&linkID, &attachmentID, &viewType, &sortNo, &mime, &size); err != nil {
				return err
			}
			items = append(items, map[string]any{"link_id": linkID, "attachment_id": attachmentID, "view_type": viewType, "sort_no": sortNo, "mime_type": mime, "size_bytes": size})
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})
	api.Handle("POST /api/v1/products/{id}/images", "product:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			AttachmentID string `json:"attachment_id"`
			ViewType     string `json:"view_type"`
			SortNo       int    `json:"sort_no"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if !imageViewTypes[in.ViewType] {
			return httpapi.Error(400, "INVALID_IMAGE_VIEW", "图片视角不合法")
		}
		tx, err := dwBegin(r.Context(), api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		/* 历史附件可能只存在于单库，登记图片链接前先补齐另一侧，避免 attachment_link 外键失败。 */
		if err := ensureAttachmentBoth(r.Context(), tx, p.TenantID, in.AttachmentID); err != nil {
			return httpapi.Error(400, "ATTACHMENT_PENDING", "图片不存在或尚未上传完成")
		}
		var ready string
		if err := dwQ(tx).QueryRow(r.Context(), "SELECT process_status FROM attachment WHERE tenant_id=$1 AND id=$2", p.TenantID, in.AttachmentID).Scan(&ready); err != nil || ready != "ready" {
			return httpapi.Error(400, "ATTACHMENT_PENDING", "图片不存在或尚未上传完成")
		}
		linkID := platform.ID()
		if err := dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO attachment_link(tenant_id,id,attachment_id,owner_type,owner_id,usage_type,sort_no) VALUES($1,$2,$3,'product',$4,$5,$6) ON CONFLICT DO NOTHING`, p.TenantID, linkID, in.AttachmentID, r.PathValue("id"), in.ViewType, in.SortNo); err != nil {
			return err
		}
		if in.ViewType == "standard" {
			if err := dualwrite.ExecBoth(r.Context(), tx, "UPDATE product SET image_attachment_id=$1,updated_at=$2,updated_by=$3,updated_node=$4 WHERE tenant_id=$5 AND id=$6", in.AttachmentID, platform.Now(), p.UserID, api.Config.NodeID, p.TenantID, r.PathValue("id")); err != nil {
				return err
			}
		}
		if err := httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "upload_image", "product", r.PathValue("id"), nil, map[string]any{"attachment_id": in.AttachmentID, "view_type": in.ViewType}, ""); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 201, map[string]any{"link_id": linkID, "attachment_id": in.AttachmentID, "view_type": in.ViewType})
	})
	api.Handle("DELETE /api/v1/products/{id}/images/{link_id}", "product:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		tx, err := dwBegin(r.Context(), api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		var attachmentID, usageType string
		err = dwQ(tx).QueryRow(r.Context(), "SELECT attachment_id,usage_type FROM attachment_link WHERE tenant_id=$1 AND owner_type='product' AND owner_id=$2 AND id=$3 AND is_deleted=FALSE FOR UPDATE", p.TenantID, r.PathValue("id"), r.PathValue("link_id")).Scan(&attachmentID, &usageType)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpapi.Error(404, "NOT_FOUND", "产品图片不存在")
		}
		if err != nil {
			return err
		}
		if err := dualwrite.ExecBoth(r.Context(), tx, "UPDATE attachment_link SET is_deleted=TRUE WHERE tenant_id=$1 AND id=$2", p.TenantID, r.PathValue("link_id")); err != nil {
			return err
		}
		if usageType == "standard" {
			if err := dualwrite.ExecBoth(r.Context(), tx, "UPDATE product SET image_attachment_id=NULL,updated_at=$1,updated_by=$2,updated_node=$3 WHERE tenant_id=$4 AND id=$5 AND image_attachment_id=$6", platform.Now(), p.UserID, api.Config.NodeID, p.TenantID, r.PathValue("id"), attachmentID); err != nil {
				return err
			}
		}
		if err := httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "delete_image", "product", r.PathValue("id"), nil, map[string]any{"attachment_id": attachmentID, "link_id": r.PathValue("link_id"), "usage_type": usageType}, ""); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"deleted": true, "link_id": r.PathValue("link_id")})
	})
	api.Handle("POST /api/v1/products/{id}/visibility", "product:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			Version int64 `json:"version"`
			Visible bool  `json:"visible"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		tx, err := dwBegin(r.Context(), api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		var current int64
		if err := dwQ(tx).QueryRow(r.Context(), "SELECT version FROM product WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, r.PathValue("id")).Scan(&current); err != nil {
			return httpapi.Error(404, "NOT_FOUND", "产品不存在")
		}
		if current != in.Version {
			return httpapi.Error(409, "VERSION_CONFLICT", "产品已变更")
		}
		if err := copyProductRoutes(r.Context(), dwQ(tx), p.TenantID, r.PathValue("id"), current, current+1); err != nil {
			return err
		}
		status := "disabled"
		if in.Visible {
			status = "active"
		}
		if err := dualwrite.ExecBoth(r.Context(), tx, "UPDATE product SET status=$1,version=$2,updated_at=$3,updated_by=$4,updated_node=$5 WHERE tenant_id=$6 AND id=$7", status, current+1, platform.Now(), p.UserID, api.Config.NodeID, p.TenantID, r.PathValue("id")); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "status": status, "version": current + 1})
	})
	api.Handle("DELETE /api/v1/products/{id}", "product:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		tx, err := dwBegin(r.Context(), api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		var used int
		if err := dwQ(tx).QueryRow(r.Context(), "SELECT COUNT(*) FROM work_order WHERE tenant_id=$1 AND product_id=$2", p.TenantID, r.PathValue("id")).Scan(&used); err != nil {
			return err
		}
		if used > 0 {
			return httpapi.Error(409, "PRODUCT_IN_USE", "产品已投入生产，不能删除，可改为隐藏")
		}
		if err := dualwrite.ExecBoth(r.Context(), tx, "DELETE FROM product_process WHERE tenant_id=$1 AND product_id=$2", p.TenantID, r.PathValue("id")); err != nil {
			return err
		}
		if err := dualwrite.ExecBoth(r.Context(), tx, "UPDATE attachment_link SET is_deleted=TRUE WHERE tenant_id=$1 AND owner_type='product' AND owner_id=$2", p.TenantID, r.PathValue("id")); err != nil {
			return err
		}
		result, err := dualwrite.ExecBothResult(r.Context(), tx, "DELETE FROM product WHERE tenant_id=$1 AND id=$2", p.TenantID, r.PathValue("id"))
		if err != nil {
			return err
		}
		if result == 0 {
			return httpapi.Error(404, "NOT_FOUND", "产品不存在")
		}
		if err := httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "delete", "product", r.PathValue("id"), nil, nil, "无生产引用，删除产品"); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"deleted": true})
	})
	api.Handle("PUT /api/v1/products/{id}/processes", "product:write", saveProductProcesses)
	api.Handle("GET /api/v1/products/{id}/processes", "product:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var version int64
		if err := api.DB.QueryRow(r.Context(), `SELECT version FROM product WHERE tenant_id=$1 AND id=$2`, p.TenantID, r.PathValue("id")).Scan(&version); err != nil {
			return err
		}
		rows, err := api.DB.Query(r.Context(), `SELECT pp.id,pp.node_key,pp.process_id,pd.process_code,pd.name,pp.sequence_no,pp.unit_price::text,pp.report_ratio::text,
			pp.department_id,pp.standard_work_seconds,pp.is_parallel,pp.is_critical,pp.is_required,pp.remark,pp.node_x,pp.node_y
			FROM product p JOIN product_process pp ON pp.tenant_id=p.tenant_id AND pp.product_id=p.id AND pp.product_version=p.version
			JOIN process_definition pd ON pd.tenant_id=pp.tenant_id AND pd.id=pp.process_id WHERE p.tenant_id=$1 AND p.id=$2 ORDER BY pp.sequence_no`, p.TenantID, r.PathValue("id"))
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		total := decimal.Zero
		for rows.Next() {
			var id, nodeKey, processID, code, name, unitPrice, ratio string
			var sequence, nodeX, nodeY int
			var department, remark *string
			var seconds int64
			var parallel, critical, required bool
			if err := rows.Scan(&id, &nodeKey, &processID, &code, &name, &sequence, &unitPrice, &ratio, &department, &seconds, &parallel, &critical, &required, &remark, &nodeX, &nodeY); err != nil {
				return err
			}
			price, _ := decimal.NewFromString(unitPrice)
			rate, _ := decimal.NewFromString(ratio)
			total = total.Add(price.Mul(rate))
			items = append(items, map[string]any{"id": id, "node_key": nodeKey, "process_id": processID, "process_code": code, "name": name, "sequence_no": sequence, "unit_price": unitPrice, "report_ratio": ratio, "department_id": department, "standard_work_seconds": seconds, "is_parallel": parallel, "is_critical": critical, "is_required": required, "remark": remark, "node_x": nodeX, "node_y": nodeY})
		}
		edges := []map[string]any{}
		/* from_id/to_id 存的是 product_process.id，JOIN 回 node_key 供前端节点匹配 */
		edgeRows, err := api.DB.Query(r.Context(), `SELECT e.id,fp.node_key,tp.node_key FROM product_process_edge e
			JOIN product_process fp ON fp.tenant_id=e.tenant_id AND fp.id=e.from_id
			JOIN product_process tp ON tp.tenant_id=e.tenant_id AND tp.id=e.to_id
			WHERE e.tenant_id=$1 AND e.product_id=$2 AND e.product_version=$3 ORDER BY e.id`, p.TenantID, r.PathValue("id"), version)
		if err != nil {
			return err
		}
		for edgeRows.Next() {
			var eid, from, to string
			if err := edgeRows.Scan(&eid, &from, &to); err != nil {
				edgeRows.Close()
				return err
			}
			edges = append(edges, map[string]any{"id": eid, "from": from, "to": to})
		}
		edgeRows.Close()
		var configurerName *string
		var configuredAt *int64
		if err := api.DB.QueryRow(r.Context(), `SELECT COALESCE(e.name,u.login_name), pp.created_at FROM product_process pp JOIN user_account u ON u.tenant_id=pp.tenant_id AND u.id=pp.created_by LEFT JOIN employee e ON e.tenant_id=u.tenant_id AND e.id=u.employee_id WHERE pp.tenant_id=$1 AND pp.product_id=$2 AND pp.product_version=(SELECT version FROM product WHERE tenant_id=$1 AND id=$2) ORDER BY pp.sequence_no LIMIT 1`, p.TenantID, r.PathValue("id")).Scan(&configurerName, &configuredAt); err != nil {
			configurerName, configuredAt = nil, nil
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items, "edges": edges, "theoretical_price": total.StringFixed(6), "configurer_name": configurerName, "configured_at": configuredAt})
	})
	registerProcessDefinitions(api)
}

type routeItem struct {
	ID                  string  `json:"id"`
	NodeKey             string  `json:"node_key"`
	ProcessID           string  `json:"process_id"`
	SequenceNo          int     `json:"sequence_no"`
	UnitPrice           string  `json:"unit_price"`
	ReportRatio         string  `json:"report_ratio"`
	DepartmentID        *string `json:"department_id"`
	StandardWorkSeconds int64   `json:"standard_work_seconds"`
	IsParallel          bool    `json:"is_parallel"`
	IsCritical          bool    `json:"is_critical"`
	IsRequired          bool    `json:"is_required"`
	Remark              *string `json:"remark"`
	NodeX               int     `json:"node_x"`
	NodeY               int     `json:"node_y"`
}

type routeEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

func saveProductProcesses(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	api := currentAPI
	var in struct {
		Version int64       `json:"version"`
		Items   []routeItem `json:"items"`
		Edges   []routeEdge `json:"edges"`
	}
	if err := httpapi.Decode(r, &in); err != nil {
		return err
	}
	/* 节点以 node_key 为唯一标识；旧客户端未传时按唯一 process_id 兼容 */
	nodeKeys := map[string]bool{}
	processUsage := map[string]int{}
	for _, item := range in.Items {
		processUsage[item.ProcessID]++
	}
	for i := range in.Items {
		item := &in.Items[i]
		price, err1 := decimal.NewFromString(item.UnitPrice)
		ratio, err2 := decimal.NewFromString(item.ReportRatio)
		if item.ProcessID == "" || item.SequenceNo < 1 || err1 != nil || err2 != nil || price.IsNegative() || !ratio.IsPositive() {
			return httpapi.Error(400, "INVALID_ROUTE", "工序、序号、工价或配比不合法")
		}
		key := strings.TrimSpace(item.NodeKey)
		if key == "" {
			if processUsage[item.ProcessID] > 1 {
				return httpapi.Error(400, "INVALID_ROUTE", "重复工序必须传 node_key")
			}
			key = item.ProcessID
		}
		if nodeKeys[key] {
			return httpapi.Error(400, "INVALID_ROUTE", "节点标识重复: "+key)
		}
		item.NodeKey = key
		nodeKeys[key] = true
	}
	/* 显式校验工序定义存在，避免数据库外键错误被笼统报成"工序引用无效" */
	processIDs := make([]string, 0, len(processUsage))
	for pid := range processUsage {
		processIDs = append(processIDs, pid)
	}
	validProcesses := map[string]bool{}
	queryers := []interface {
		Query(context.Context, string, ...any) (pgx.Rows, error)
	}{api.DB}
	if api.Store != nil && api.Store.Plain != nil {
		queryers = append(queryers, api.Store.Plain)
	}
	for _, q := range queryers {
		rows, err := q.Query(r.Context(), `SELECT id FROM process_definition WHERE tenant_id=$1 AND id=ANY($2::text[])`, p.TenantID, processIDs)
		if err != nil {
			return err
		}
		for rows.Next() {
			var pid string
			if err = rows.Scan(&pid); err != nil {
				rows.Close()
				return err
			}
			validProcesses[pid] = true
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
	}
	for _, pid := range processIDs {
		if !validProcesses[pid] {
			return httpapi.Error(400, "INVALID_ROUTE", fmt.Sprintf("工序 %s 不存在或已删除，请重新选择", pid))
		}
	}
	/* edges 端点兼容 node_key 与旧 process_id；重复工序必须使用 node_key */
	edgeSeen := map[string]bool{}
	adj := map[string][]string{}
	indeg := map[string]int{}
	nodeKeyByProcess := map[string]string{}
	for _, item := range in.Items {
		if processUsage[item.ProcessID] == 1 {
			nodeKeyByProcess[item.ProcessID] = item.NodeKey
		}
	}
	for key := range nodeKeys {
		indeg[key] = 0
	}
	resolveNode := func(endpoint string) (string, bool) {
		if nodeKeys[endpoint] {
			return endpoint, true
		}
		if key, ok := nodeKeyByProcess[endpoint]; ok {
			return key, true
		}
		return "", false
	}
	type resolvedEdge struct{ From, To string }
	normalizedEdges := []resolvedEdge{}
	for _, e := range in.Edges {
		from, fromOK := resolveNode(e.From)
		to, toOK := resolveNode(e.To)
		if !fromOK || !toOK || from == to {
			return httpapi.Error(400, "INVALID_EDGE", "工序连线端点不合法")
		}
		key := from + ">" + to
		if edgeSeen[key] {
			return httpapi.Error(400, "INVALID_EDGE", "工序连线重复")
		}
		edgeSeen[key] = true
		normalizedEdges = append(normalizedEdges, resolvedEdge{From: from, To: to})
		adj[from] = append(adj[from], to)
		indeg[to]++
	}
	/* Kahn 拓扑排序检测有向环 */
	queue := []string{}
	for key := range nodeKeys {
		if indeg[key] == 0 {
			queue = append(queue, key)
		}
	}
	visited := 0
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		visited++
		for _, nxt := range adj[cur] {
			indeg[nxt]--
			if indeg[nxt] == 0 {
				queue = append(queue, nxt)
			}
		}
	}
	if visited != len(nodeKeys) {
		return httpapi.Error(400, "CYCLE_IN_ROUTE", "工序拓扑存在循环依赖，请检查连线")
	}
	tx, err := dwBegin(r.Context(), api, p.TenantID)
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	var current int64
	err = dwQ(tx).QueryRow(r.Context(), "SELECT version FROM product WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, r.PathValue("id")).Scan(&current)
	if err == pgx.ErrNoRows {
		return httpapi.Error(404, "NOT_FOUND", "产品不存在")
	}
	if err != nil {
		return err
	}
	if current != in.Version {
		return httpapi.Error(409, "VERSION_CONFLICT", "产品已变更")
	}
	newVersion := current + 1
	/* 再次配置时清理同版本残留，避免历史上一次部分保存导致唯一冲突被误判为"工序引用无效" */
	if err = dualwrite.ExecBoth(r.Context(), tx, `DELETE FROM product_process_edge WHERE tenant_id=$1 AND product_id=$2 AND product_version=$3`, p.TenantID, r.PathValue("id"), newVersion); err != nil {
		return err
	}
	if err = dualwrite.ExecBoth(r.Context(), tx, `DELETE FROM product_process WHERE tenant_id=$1 AND product_id=$2 AND product_version=$3`, p.TenantID, r.PathValue("id"), newVersion); err != nil {
		return err
	}
	/* node_key -> 新生成的 product_process.id，供 edges 与画布坐标落库 */
	ppIDByNode := map[string]string{}
	for _, item := range in.Items {
		ppID := platform.ID()
		ppIDByNode[item.NodeKey] = ppID
		if err = dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO product_process(tenant_id,id,product_id,product_version,process_id,sequence_no,unit_price,report_ratio,department_id,standard_work_seconds,is_parallel,is_critical,is_required,remark,created_by,node_x,node_y,node_key)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`, p.TenantID, ppID, r.PathValue("id"), newVersion, item.ProcessID, item.SequenceNo, item.UnitPrice, item.ReportRatio, item.DepartmentID, item.StandardWorkSeconds, item.IsParallel, item.IsCritical, item.IsRequired, item.Remark, p.UserID, item.NodeX, item.NodeY, item.NodeKey); err != nil {
			return httpapi.Error(400, "INVALID_ROUTE", "工序引用无效: "+err.Error())
		}
	}
	/* 写入 DAG 边：from/to 用 product_process.id */
	for _, e := range normalizedEdges {
		if err = dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO product_process_edge(tenant_id,id,product_id,product_version,from_id,to_id,created_at) VALUES($1,$2,$3,$4,$5,$6,$7)`,
			p.TenantID, platform.ID(), r.PathValue("id"), newVersion, ppIDByNode[e.From], ppIDByNode[e.To], platform.Now()); err != nil {
			return err
		}
	}
	status := "active"
	if len(in.Items) == 0 {
		status = "draft"
	}
	if err = dualwrite.ExecBoth(r.Context(), tx, `UPDATE product SET version=$1,status=$2,updated_at=$3,updated_by=$4,updated_node=$5 WHERE tenant_id=$6 AND id=$7`, newVersion, status, platform.Now(), p.UserID, api.Config.NodeID, p.TenantID, r.PathValue("id")); err != nil {
		return err
	}
	if err = createWorkOrderProcessSnapshotVersions(r.Context(), tx, p.TenantID, r.PathValue("id"), newVersion, p.UserID, api.Config.NodeID); err != nil {
		return err
	}
	if err = httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "save_processes", "product", r.PathValue("id"), map[string]any{"version": current}, in, ""); err != nil {
		return err
	}
	if err = tx.Commit(r.Context()); err != nil {
		return err
	}
	return httpapi.JSON(w, 200, map[string]any{"product_id": r.PathValue("id"), "product_version": newVersion, "items": in.Items, "status": status})
}

var currentAPI *httpapi.API

func registerProcessDefinitions(api *httpapi.API) {
	currentAPI = api
	api.Handle("POST /api/v1/process-definitions", "process:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			ProcessCode         string  `json:"process_code"`
			Name                string  `json:"name"`
			DefaultUnitPrice    string  `json:"default_unit_price"`
			DefaultReportRatio  string  `json:"default_report_ratio"`
			DefaultDepartmentID *string `json:"default_department_id"`
			StandardWorkSeconds int64   `json:"standard_work_seconds"`
			Remark              *string `json:"remark"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if in.DefaultUnitPrice == "" {
			in.DefaultUnitPrice = "0"
		}
		if in.DefaultReportRatio == "" {
			in.DefaultReportRatio = "1"
		}
		price, e1 := decimal.NewFromString(in.DefaultUnitPrice)
		ratio, e2 := decimal.NewFromString(in.DefaultReportRatio)
		if in.Name == "" || e1 != nil || e2 != nil || price.IsNegative() || !ratio.IsPositive() {
			return httpapi.Error(400, "VALIDATION_ERROR", "工序名称、工价或配比不合法")
		}
		if in.ProcessCode == "" {
			/* 编码留空自动生成：{类型名拼音首字母}-{5位流水}（工序→GX-00001） */
			code, err := codegen.Generate(r.Context(), api.DBW, api.Writer, "process_definition", "process_code", p.TenantID, "production.process")
			if err != nil {
				return err
			}
			in.ProcessCode = code
		}
		id, now := platform.ID(), platform.Now()
		_, err := dwExecOne(r, api, p, `INSERT INTO process_definition(tenant_id,id,process_code,name,default_unit_price,default_report_ratio,default_department_id,standard_work_seconds,remark,created_at,created_by,created_node,updated_at,updated_by,updated_node) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$10,$11,$12)`, p.TenantID, id, in.ProcessCode, in.Name, in.DefaultUnitPrice, in.DefaultReportRatio, in.DefaultDepartmentID, in.StandardWorkSeconds, in.Remark, now, p.UserID, api.Config.NodeID)
		if err != nil {
			return httpapi.Error(409, "DUPLICATE_PROCESS", "工序编码已存在")
		}
		return httpapi.JSON(w, 201, map[string]any{"id": id, "version": 1, "status": "active"})
	})
	api.Handle("GET /api/v1/process-definitions", "process:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		/* 可选筛选：product_id=按产品（类型）过滤其已配置工序；style=按款式（项目款号/款式名）过滤在用工序 */
		productID := strings.TrimSpace(r.URL.Query().Get("product_id"))
		style := strings.TrimSpace(r.URL.Query().Get("style"))
		where := "tenant_id=$1"
		args := []any{p.TenantID}
		if productID != "" {
			args = append(args, productID)
			where += fmt.Sprintf(" AND EXISTS(SELECT 1 FROM product_process pp WHERE pp.tenant_id=process_definition.tenant_id AND pp.process_id=process_definition.id AND pp.product_id=$%d)", len(args))
		}
		if style != "" {
			args = append(args, style)
			where += fmt.Sprintf(" AND EXISTS(SELECT 1 FROM product_process pp JOIN project pj ON pj.tenant_id=pp.tenant_id AND pj.product_id=pp.product_id WHERE pp.tenant_id=process_definition.tenant_id AND pp.process_id=process_definition.id AND (pj.style_no=$%d OR pj.style_name=$%d))", len(args), len(args))
		}
		rows, err := api.DB.Query(r.Context(), `SELECT id,process_code,name,default_unit_price::text,default_report_ratio::text,default_department_id,standard_work_seconds,status,version FROM process_definition WHERE `+where+` ORDER BY process_code`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, code, name, price, ratio, status string
			var department *string
			var seconds, version int64
			if err := rows.Scan(&id, &code, &name, &price, &ratio, &department, &seconds, &status, &version); err != nil {
				return err
			}
			items = append(items, map[string]any{"id": id, "process_code": code, "name": name, "default_unit_price": price, "default_report_ratio": ratio, "default_department_id": department, "standard_work_seconds": seconds, "status": status, "version": version})
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})
	api.Handle("PATCH /api/v1/process-definitions/{id}", "process:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			ID                  string  `json:"id"`
			Version             int64   `json:"version"`
			ProcessCode         string  `json:"process_code"`
			Name                string  `json:"name"`
			DefaultUnitPrice    string  `json:"default_unit_price"`
			DefaultReportRatio  string  `json:"default_report_ratio"`
			StandardWorkSeconds int64   `json:"standard_work_seconds"`
			Remark              *string `json:"remark"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if in.ID != "" && in.ID != r.PathValue("id") {
			return httpapi.Error(400, "INVALID_ID", "请求体记录ID与路径ID不一致")
		}
		result, err := dwExecOne(r, api, p, `UPDATE process_definition SET process_code=$1,name=$2,default_unit_price=$3,default_report_ratio=$4,standard_work_seconds=$5,remark=$6,version=version+1,updated_at=$7,updated_by=$8,updated_node=$9 WHERE tenant_id=$10 AND id=$11 AND version=$12`, in.ProcessCode, in.Name, in.DefaultUnitPrice, in.DefaultReportRatio, in.StandardWorkSeconds, in.Remark, platform.Now(), p.UserID, api.Config.NodeID, p.TenantID, r.PathValue("id"), in.Version)
		if isUniqueViolation(err) {
			return httpapi.Error(409, "DUPLICATE_PROCESS", "工序编码已存在")
		}
		if err != nil {
			return err
		}
		if result == 0 {
			return httpapi.Error(409, "VERSION_CONFLICT", "工序已变更")
		}
		return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "version": in.Version + 1})
	})
	api.Handle("DELETE /api/v1/process-definitions/{id}", "process:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		tx, err := dwBegin(r.Context(), api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		var used int
		if err := dwQ(tx).QueryRow(r.Context(), `SELECT (SELECT COUNT(*) FROM production_task t JOIN product_process pp ON pp.tenant_id=t.tenant_id AND pp.id=t.product_process_id WHERE t.tenant_id=$1 AND pp.process_id=$2)+(SELECT COUNT(*) FROM work_order_process_snapshot s JOIN product_process pp ON pp.tenant_id=s.tenant_id AND pp.id=s.product_process_id WHERE s.tenant_id=$1 AND pp.process_id=$2)`, p.TenantID, r.PathValue("id")).Scan(&used); err != nil {
			return err
		}
		if used > 0 {
			return httpapi.Error(409, "PROCESS_IN_USE", "该工序已用于生产记录，不能删除")
		}
		if err := dualwrite.ExecBoth(r.Context(), tx, "DELETE FROM employee_skill WHERE tenant_id=$1 AND process_id=$2", p.TenantID, r.PathValue("id")); err != nil {
			return err
		}
		if err := dualwrite.ExecBoth(r.Context(), tx, "DELETE FROM product_process WHERE tenant_id=$1 AND process_id=$2", p.TenantID, r.PathValue("id")); err != nil {
			return err
		}
		result, err := dualwrite.ExecBothResult(r.Context(), tx, "DELETE FROM process_definition WHERE tenant_id=$1 AND id=$2", p.TenantID, r.PathValue("id"))
		if err != nil {
			return err
		}
		if result == 0 {
			return httpapi.Error(404, "NOT_FOUND", "工序不存在")
		}
		if err := httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "delete", "process_definition", r.PathValue("id"), nil, nil, "无生产引用，删除工序"); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"deleted": true})
	})
}

var imageViewTypes = map[string]bool{"standard": true, "front": true, "side": true, "back": true, "top": true, "bottom": true, "interior": true, "other": true}

func copyProductRoutes(ctx context.Context, tx pgx.Tx, tenantID, productID string, oldVersion, newVersion int64) error {
	_, err := tx.Exec(ctx, `WITH source AS (
		SELECT *, md5(id||random()::text) AS new_id FROM product_process WHERE tenant_id=$1 AND product_id=$3 AND product_version=$4
	)
	INSERT INTO product_process(tenant_id,id,product_id,product_version,process_id,sequence_no,unit_price,report_ratio,department_id,standard_work_seconds,is_parallel,is_critical,is_required,defect_config,remark,node_key,work_instruction,equipment_name,process_category,node_x,node_y)
		SELECT tenant_id,new_id,product_id,$2::bigint,process_id,sequence_no,unit_price,report_ratio,department_id,standard_work_seconds,is_parallel,is_critical,is_required,defect_config,remark,new_id,work_instruction,equipment_name,process_category,node_x,node_y FROM source`, tenantID, newVersion, productID, oldVersion)
	return err
}

var _ = strings.TrimSpace
