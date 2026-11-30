package production

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/dualwrite"
	"clothp/internal/httpapi"
)

func collectImportAttachments(ctx context.Context, api *httpapi.API, tenantID, jobID string) ([]string, []string, error) {
	var source, result, evidence string
	if err := api.DBW.QueryRow(ctx, "SELECT COALESCE(source_attachment_id,''),COALESCE(result_attachment_id,''),COALESCE(evidence_attachment_id,'') FROM import_job WHERE tenant_id=$1 AND id=$2", tenantID, jobID).Scan(&source, &result, &evidence); err != nil {
		return nil, nil, err
	}
	ids := []string{}
	seen := map[string]bool{}
	for _, id := range []string{source, result, evidence} {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return ids, []string{}, nil
	}
	rows, err := api.DBW.Query(ctx, `SELECT id,COALESCE(storage_key,'') FROM attachment WHERE tenant_id=$1 AND id=ANY($2::text[])`, tenantID, ids)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	storageKeys := []string{}
	for rows.Next() {
		var id, key string
		if err := rows.Scan(&id, &key); err != nil {
			return nil, nil, err
		}
		if key != "" {
			storageKeys = append(storageKeys, key)
		}
	}
	return ids, storageKeys, nil
}

func deleteImportJob(ctx context.Context, api *httpapi.API, p auth.Principal, jobID string) (map[string]any, error) {
	jobType, _, _, _, err := loadImportJob(ctx, api, p.TenantID, jobID)
	if err != nil {
		return nil, httpapi.Error(404, "NOT_FOUND", "导入任务不存在")
	}
	productIDs, reasons, err := checkImportJobRevert(ctx, api, p.TenantID, jobID)
	if err != nil {
		return nil, err
	}
	if len(reasons) > 0 {
		return nil, httpapi.Error(409, "IMPORT_IN_USE", "存在业务引用，不能删除导入："+strings.Join(reasons, "；"))
	}
	attachmentIDs, storageKeys, err := collectImportAttachments(ctx, api, p.TenantID, jobID)
	if err != nil {
		return nil, err
	}
	processIDs := []string{}
	processCount := int64(0)
	if len(productIDs) > 0 {
		if err := api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM product_process WHERE tenant_id=$1 AND product_id=ANY($2::text[])`, p.TenantID, productIDs).Scan(&processCount); err != nil {
			return nil, err
		}
		rows, err := api.DBW.Query(ctx, `SELECT DISTINCT pp.process_id FROM product_process pp WHERE pp.tenant_id=$1 AND pp.product_id=ANY($2::text[])`, p.TenantID, productIDs)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			processIDs = append(processIDs, id)
		}
		rows.Close()
	}

	tx, err := dwBegin(ctx, api, p.TenantID)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	deletedProcessDefs := int64(0)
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
	if len(processIDs) > 0 {
		remaining, err := dualwrite.ExecBothResult(ctx, tx, `DELETE FROM process_definition WHERE tenant_id=$1 AND id=ANY($2::text[]) AND source_type='xlsx_import'
			AND NOT EXISTS (SELECT 1 FROM product_process pp WHERE pp.tenant_id=process_definition.tenant_id AND pp.process_id=process_definition.id)
			AND NOT EXISTS (SELECT 1 FROM employee_skill es WHERE es.tenant_id=process_definition.tenant_id AND es.process_id=process_definition.id)
			AND NOT EXISTS (SELECT 1 FROM process_standard_line sl WHERE sl.tenant_id=process_definition.tenant_id AND sl.process_id=process_definition.id)`, p.TenantID, processIDs)
		if err != nil {
			return nil, err
		}
		deletedProcessDefs = remaining
	}
	deletedProducts, err := dualwrite.ExecBothResult(ctx, tx, "DELETE FROM product WHERE tenant_id=$1 AND source_import_job_id=$2", p.TenantID, jobID)
	if err != nil {
		return nil, err
	}
	if err := dualwrite.ExecBoth(ctx, tx, "DELETE FROM import_job_error WHERE tenant_id=$1 AND import_job_id=$2", p.TenantID, jobID); err != nil {
		return nil, err
	}
	if err := dualwrite.ExecBoth(ctx, tx, "DELETE FROM import_job_log WHERE tenant_id=$1 AND import_job_id=$2", p.TenantID, jobID); err != nil {
		return nil, err
	}
	if len(attachmentIDs) > 0 {
		if err := dualwrite.ExecBoth(ctx, tx, `DELETE FROM attachment WHERE tenant_id=$1 AND id=ANY($2::text[])
			AND NOT EXISTS (SELECT 1 FROM import_job ij WHERE ij.tenant_id=attachment.tenant_id AND (ij.source_attachment_id=attachment.id OR ij.result_attachment_id=attachment.id OR ij.evidence_attachment_id=attachment.id))
			AND NOT EXISTS (SELECT 1 FROM attachment_link al WHERE al.tenant_id=attachment.tenant_id AND al.attachment_id=attachment.id)
			AND NOT EXISTS (SELECT 1 FROM product pr WHERE pr.tenant_id=attachment.tenant_id AND (pr.image_attachment_id=attachment.id OR pr.drawing_attachment_id=attachment.id))
			AND NOT EXISTS (SELECT 1 FROM marker m WHERE m.tenant_id=attachment.tenant_id AND m.drawing_attachment_id=attachment.id)`, p.TenantID, attachmentIDs); err != nil {
			return nil, err
		}
	}
	if err := dualwrite.ExecBoth(ctx, tx, "DELETE FROM import_job WHERE tenant_id=$1 AND id=$2", p.TenantID, jobID); err != nil {
		return nil, err
	}
	if err := httpapi.Audit(ctx, dwQ(tx), p, api.Config.NodeID, "delete", "import_job", jobID, nil, map[string]any{
		"job_type": jobType, "products": deletedProducts, "product_processes": processCount, "process_definitions": deletedProcessDefs, "attachments": len(attachmentIDs),
	}, "删除导入任务及其关联数据与附件"); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	for _, key := range storageKeys {
		if key == "" || strings.Contains(key, "..") || filepath.IsAbs(key) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(api.Config.AttachmentDir, key))
	}
	return map[string]any{
		"id": jobID, "status": "deleted",
		"deleted_products": deletedProducts, "deleted_product_processes": processCount,
		"deleted_process_definitions": deletedProcessDefs, "deleted_attachments": len(attachmentIDs),
		"message": "导入批次及其关联数据、文件已删除",
	}, nil
}

// clearCommittedImportData 在重复提交同一导入任务时，先清理上一次落地的数据，
// 保留导入任务与附件/报告，随后由 commit 流程重新写入，实现幂等“更新导入数据”。
func clearCommittedImportData(ctx context.Context, api *httpapi.API, p auth.Principal, jobID string) (int64, error) {
	productIDs, reasons, err := checkImportJobRevert(ctx, api, p.TenantID, jobID)
	if err != nil {
		return 0, err
	}
	if len(reasons) > 0 {
		return 0, httpapi.Error(409, "IMPORT_IN_USE", "存在业务引用，不能更新导入数据："+strings.Join(reasons, "；"))
	}
	tx, err := dwBegin(ctx, api, p.TenantID)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	processIDs := []string{}
	if len(productIDs) > 0 {
		rows, err := api.DBW.Query(ctx, `SELECT DISTINCT pp.process_id FROM product_process pp WHERE pp.tenant_id=$1 AND pp.product_id=ANY($2::text[])`, p.TenantID, productIDs)
		if err != nil {
			return 0, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return 0, err
			}
			processIDs = append(processIDs, id)
		}
		rows.Close()
		if err := dualwrite.ExecBoth(ctx, tx, "DELETE FROM product_process_edge WHERE tenant_id=$1 AND product_id=ANY($2::text[])", p.TenantID, productIDs); err != nil {
			return 0, err
		}
		if err := dualwrite.ExecBoth(ctx, tx, "DELETE FROM product_process WHERE tenant_id=$1 AND product_id=ANY($2::text[])", p.TenantID, productIDs); err != nil {
			return 0, err
		}
		if err := dualwrite.ExecBoth(ctx, tx, "DELETE FROM product WHERE tenant_id=$1 AND id=ANY($2::text[])", p.TenantID, productIDs); err != nil {
			return 0, err
		}
	}
	if len(processIDs) > 0 {
		if _, err := dualwrite.ExecBothResult(ctx, tx, `DELETE FROM process_definition WHERE tenant_id=$1 AND id=ANY($2::text[]) AND source_type='xlsx_import'
			AND NOT EXISTS (SELECT 1 FROM product_process pp WHERE pp.tenant_id=process_definition.tenant_id AND pp.process_id=process_definition.id)
			AND NOT EXISTS (SELECT 1 FROM employee_skill es WHERE es.tenant_id=process_definition.tenant_id AND es.process_id=process_definition.id)
			AND NOT EXISTS (SELECT 1 FROM process_standard_line sl WHERE sl.tenant_id=process_definition.tenant_id AND sl.process_id=process_definition.id)`, p.TenantID, processIDs); err != nil {
			return 0, err
		}
	}
	if err := dualwrite.ExecBoth(ctx, tx, "DELETE FROM import_job_error WHERE tenant_id=$1 AND import_job_id=$2", p.TenantID, jobID); err != nil {
		return 0, err
	}
	if err := dualwrite.ExecBoth(ctx, tx, "DELETE FROM import_job_log WHERE tenant_id=$1 AND import_job_id=$2", p.TenantID, jobID); err != nil {
		return 0, err
	}
	if err := httpapi.Audit(ctx, dwQ(tx), p, api.Config.NodeID, "import_update_clear", "import_job", jobID, nil, map[string]any{"products": len(productIDs)}, "重新导入前清理旧数据"); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return int64(len(productIDs)), nil
}

func registerImportDelete(api *httpapi.API) {
	api.Handle("DELETE /api/v1/import-jobs/{id}", "settings:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		result, err := deleteImportJob(r.Context(), api, p, r.PathValue("id"))
		if err != nil {
			return err
		}
		return httpapi.JSON(w, 200, result)
	})
}
