package production

import (
	"context"
	"net/http"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/dualwrite"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
)

func checkImportJobRevert(ctx context.Context, api *httpapi.API, tenantID, jobID string) ([]string, []string, error) {
	productRows, err := api.DBW.Query(ctx, `SELECT id FROM product WHERE tenant_id=$1 AND source_import_job_id=$2`, tenantID, jobID)
	if err != nil {
		return nil, nil, err
	}
	productIDs := []string{}
	for productRows.Next() {
		var id string
		if err := productRows.Scan(&id); err != nil {
			productRows.Close()
			return nil, nil, err
		}
		productIDs = append(productIDs, id)
	}
	productRows.Close()
	if len(productIDs) == 0 {
		return productIDs, []string{}, nil
	}
	var workOrders, projects, markers, inspections, tasks, snapshots int
	if err := api.DBW.QueryRow(ctx, `SELECT
		(SELECT COUNT(*) FROM work_order WHERE tenant_id=$1 AND product_id=ANY($2::text[])),
		(SELECT COUNT(*) FROM project WHERE tenant_id=$1 AND product_id=ANY($2::text[])),
		(SELECT COUNT(*) FROM marker WHERE tenant_id=$1 AND product_id=ANY($2::text[])),
		(SELECT COUNT(*) FROM process_inspection WHERE tenant_id=$1 AND product_id=ANY($2::text[])),
		(SELECT COUNT(*) FROM production_task t JOIN product_process pp ON pp.tenant_id=t.tenant_id AND pp.id=t.product_process_id WHERE t.tenant_id=$1 AND pp.product_id=ANY($2::text[])),
		(SELECT COUNT(*) FROM work_order_process_snapshot s JOIN product_process pp ON pp.tenant_id=s.tenant_id AND pp.id=s.product_process_id WHERE s.tenant_id=$1 AND pp.product_id=ANY($2::text[]))`,
		tenantID, productIDs).Scan(&workOrders, &projects, &markers, &inspections, &tasks, &snapshots); err != nil {
		return nil, nil, err
	}
	reasons := []string{}
	if workOrders > 0 {
		reasons = append(reasons, "产品已生成工单")
	}
	if projects > 0 {
		reasons = append(reasons, "产品已被项目引用")
	}
	if markers > 0 {
		reasons = append(reasons, "产品已用于唛架")
	}
	if inspections > 0 {
		reasons = append(reasons, "产品已有质检记录")
	}
	if tasks > 0 {
		reasons = append(reasons, "产品工序已有报工记录")
	}
	if snapshots > 0 {
		reasons = append(reasons, "产品工序已进入工单快照")
	}
	return productIDs, reasons, nil
}

func revertProductProcessImport(ctx context.Context, api *httpapi.API, p auth.Principal, jobID string) (map[string]any, error) {
	jobType, _, _, status, err := loadImportJob(ctx, api, p.TenantID, jobID)
	if err != nil {
		return nil, httpapi.Error(404, "NOT_FOUND", "导入任务不存在")
	}
	if jobType != productProcessSheetJobType {
		return nil, httpapi.Error(400, "INVALID_JOB_TYPE", "仅产品工序表导入支持撤销")
	}
	var revertedAt *int64
	if err := api.DBW.QueryRow(ctx, "SELECT reverted_at FROM import_job WHERE tenant_id=$1 AND id=$2", p.TenantID, jobID).Scan(&revertedAt); err != nil {
		return nil, err
	}
	if status == "reverted" || revertedAt != nil {
		return nil, httpapi.Error(409, "ALREADY_REVERTED", "该导入任务已撤销")
	}
	if status != "committed" {
		return nil, httpapi.Error(409, "INVALID_STATUS", "仅已提交的导入可撤销")
	}
	productIDs, reasons, err := checkImportJobRevert(ctx, api, p.TenantID, jobID)
	if err != nil {
		return nil, err
	}
	if len(reasons) > 0 {
		return nil, httpapi.Error(409, "IMPORT_IN_USE", "存在业务引用，不能撤销："+strings.Join(reasons, "；"))
	}
	processCount := 0
	if len(productIDs) > 0 {
		if err := api.DBW.QueryRow(ctx, "SELECT COUNT(*) FROM product_process WHERE tenant_id=$1 AND product_id=ANY($2::text[])", p.TenantID, productIDs).Scan(&processCount); err != nil {
			return nil, err
		}
	}
	tx, err := dwBegin(ctx, api, p.TenantID)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if len(productIDs) > 0 {
		if err := dualwrite.ExecBoth(ctx, tx, "DELETE FROM product_process_edge WHERE tenant_id=$1 AND product_id=ANY($2::text[])", p.TenantID, productIDs); err != nil {
			return nil, err
		}
		if err := dualwrite.ExecBoth(ctx, tx, "DELETE FROM product_process WHERE tenant_id=$1 AND product_id=ANY($2::text[])", p.TenantID, productIDs); err != nil {
			return nil, err
		}
		if err := dualwrite.ExecBoth(ctx, tx, "UPDATE attachment_link SET is_deleted=TRUE WHERE tenant_id=$1 AND owner_type='product' AND owner_id=ANY($2::text[])", p.TenantID, productIDs); err != nil {
			return nil, err
		}
	}
	deleted, err := dualwrite.ExecBothResult(ctx, tx, "DELETE FROM product WHERE tenant_id=$1 AND source_import_job_id=$2", p.TenantID, jobID)
	if err != nil {
		return nil, err
	}
	now := platform.Now()
	if err := dualwrite.ExecBoth(ctx, tx, "UPDATE import_job SET status='reverted',reverted_at=$1,reverted_by=$2,updated_at=$3 WHERE tenant_id=$4 AND id=$5", now, p.UserID, now, p.TenantID, jobID); err != nil {
		return nil, err
	}
	if err := httpapi.Audit(ctx, dwQ(tx), p, api.Config.NodeID, "revert", "import_job", jobID, nil, map[string]any{"products": deleted, "processes": processCount}, "导入撤销：无业务引用，删除导入产品与产品工序"); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return map[string]any{
		"id":               jobID,
		"status":           "reverted",
		"deleted_products": deleted,
		"deleted_processes": processCount,
		"message":          "导入已撤销，工序定义保留供其他产品复用",
	}, nil
}

func registerImportRevert(api *httpapi.API) {
	api.Handle("GET /api/v1/import-jobs/{id}/revert-check", "settings:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		jobType, _, _, status, err := loadImportJob(r.Context(), api, p.TenantID, r.PathValue("id"))
		if err != nil {
			return httpapi.Error(404, "NOT_FOUND", "导入任务不存在")
		}
		productIDs, reasons, err := checkImportJobRevert(r.Context(), api, p.TenantID, r.PathValue("id"))
		if err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{
			"can_revert": jobType == productProcessSheetJobType && status == "committed" && len(reasons) == 0,
			"reasons":    reasons,
			"products":   len(productIDs),
		})
	})

	api.Handle("POST /api/v1/import-jobs/{id}/revert", "settings:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		result, err := revertProductProcessImport(r.Context(), api, p, r.PathValue("id"))
		if err != nil {
			return err
		}
		return httpapi.JSON(w, 200, result)
	})
}
