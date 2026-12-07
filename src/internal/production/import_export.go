package production

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/jackc/pgx/v5"
)

type importRow struct {
	EmployeeNo, Name, Position, Workshop, Line, Status string
}

func loadImportJob(ctx context.Context, api *httpapi.API, tenantID, id string) (string, string, json.RawMessage, string, error) {
	var jobType, source, options, status string
	err := api.DBW.QueryRow(ctx, `SELECT job_type,source_attachment_id,options::text,status FROM import_job WHERE tenant_id=$1 AND id=$2`, tenantID, id).Scan(&jobType, &source, &options, &status)
	if err != nil {
		return "", "", nil, "", err
	}
	return jobType, source, json.RawMessage(options), status, nil
}

func registerImportExport(api *httpapi.API) {
	registerImportTemplates(api)
	registerImportPatterns(api)
	registerImportRevert(api)
	registerImportDelete(api)
	api.Handle("GET /api/v1/export-jobs", "settings:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		rows, err := api.DBW.Query(r.Context(), `SELECT id,job_type,filter_snapshot::text,status,progress,COALESCE(error,''),created_at FROM export_job WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 100`, p.TenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, jobType, filter, status, errText string
			var progress int
			var createdAt int64
			if err := rows.Scan(&id, &jobType, &filter, &status, &progress, &errText, &createdAt); err != nil {
				return err
			}
			items = append(items, map[string]any{"id": id, "job_type": jobType, "filter_snapshot": filter, "status": status, "progress": progress, "error": errText, "created_at": createdAt})
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})

	api.Handle("POST /api/v1/export-jobs", "settings:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			JobType        string          `json:"job_type"`
			Format         string          `json:"format"`
			FilterSnapshot json.RawMessage `json:"filter_snapshot"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if in.JobType != "employees" && in.JobType != "wages" && in.JobType != "wage_reconciliation" {
			return httpapi.Error(400, "VALIDATION_ERROR", "不支持的导出类型")
		}
		filter := in.FilterSnapshot
		if len(filter) == 0 {
			filter = json.RawMessage(`{}`)
		}
		id, now := platform.ID(), platform.Now()
		var err error
		var content []byte
		var mime = "text/csv"
		rowsCount := 0
		if in.JobType == "wage_reconciliation" && strings.EqualFold(in.Format, "xlsx") {
			var options struct {
				Period     string `json:"period"`
				StartDate  string `json:"start_date"`
				EndDate    string `json:"end_date"`
				Dimension   string `json:"dimension"`
				EmployeeID  string `json:"employee_id"`
				GroupLevels string `json:"group_levels"`
			}
			_ = json.Unmarshal(filter, &options)
			if options.Period == "" && options.StartDate == "" && options.EndDate == "" {
				options.Period = time.Now().Format("2006-01")
			}
			reconFilter, filterErr := reconciliationFilterFromValues(options.Period, options.StartDate, options.EndDate, options.EmployeeID, options.Dimension)
			if filterErr != nil {
				return filterErr
			}
			if levels, levelsErr := parseReconciliationLevels(options.GroupLevels); levelsErr == nil {
				reconFilter.GroupLevels = levels
			}
			content, err = buildReconciliationWorkbook(r.Context(), api.DBW, p.TenantID, reconFilter)
			if err != nil {
				return err
			}
			mime = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
		} else {
			headers, records, exportErr := exportRecords(r.Context(), api, p.TenantID, in.JobType, filter)
			if exportErr != nil {
				return exportErr
			}
			var buffer bytes.Buffer
			writer := csv.NewWriter(&buffer)
			_ = writer.Write(headers)
			for _, record := range records {
				_ = writer.Write(record)
			}
			writer.Flush()
			content = buffer.Bytes()
			rowsCount = len(records)
		}
		digest := sha256.Sum256(content)
		storageKey := id
		dir := filepath.Join(api.Config.AttachmentDir, storageKey)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "content"), content, 0600); err != nil {
			return err
		}
		attachmentID := platform.ID()
		tx, err := api.DBW.Begin(r.Context())
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		if _, err := tx.Exec(r.Context(), `INSERT INTO attachment(tenant_id,id,sha256,mime_type,size_bytes,storage_key,process_status,sync_status,created_by,created_node,created_at,updated_at) VALUES($1,$2,$3,$9,$4,$5,'ready','local',$6,$7,$8,$8)`, p.TenantID, attachmentID, hex.EncodeToString(digest[:]), len(content), storageKey, p.UserID, api.Config.NodeID, now, mime); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO export_job(tenant_id,id,job_type,filter_snapshot,requested_by,status,progress,storage_key,expires_at,created_at,updated_at) VALUES($1,$2,$3,$4,$5,'succeeded',100,$6,$7,$8,$8)`, p.TenantID, id, in.JobType, filter, p.UserID, attachmentID, now+int64(7*24*time.Hour/time.Microsecond), now); err != nil {
			return err
		}
		if err := httpapi.Audit(r.Context(), tx, p, api.Config.NodeID, "export", "export_job", id, nil, map[string]any{"job_type": in.JobType, "format": in.Format, "rows": rowsCount}, ""); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 201, map[string]any{"id": id, "status": "succeeded", "format": in.Format, "rows": rowsCount, "attachment_id": attachmentID})
	})

	api.Handle("GET /api/v1/export-jobs/{id}", "settings:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var id, jobType, status, storageKey, errText string
		var progress int
		var createdAt int64
		if err := api.DBW.QueryRow(r.Context(), "SELECT id,job_type,status,progress,COALESCE(storage_key,''),COALESCE(error,''),created_at FROM export_job WHERE tenant_id=$1 AND id=$2", p.TenantID, r.PathValue("id")).Scan(&id, &jobType, &status, &progress, &storageKey, &errText, &createdAt); err != nil {
			return httpapi.Error(404, "NOT_FOUND", "导出任务不存在")
		}
		return httpapi.JSON(w, 200, map[string]any{"id": id, "job_type": jobType, "status": status, "progress": progress, "attachment_id": storageKey, "error": errText, "created_at": createdAt, "download": "/api/v1/export-jobs/" + id + "/content"})
	})

	api.Handle("GET /api/v1/export-jobs/{id}/content", "settings:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var attachmentID, jobType string
		if err := api.DBW.QueryRow(r.Context(), "SELECT COALESCE(storage_key,''),job_type FROM export_job WHERE tenant_id=$1 AND id=$2", p.TenantID, r.PathValue("id")).Scan(&attachmentID, &jobType); err != nil {
			return httpapi.Error(404, "NOT_FOUND", "导出任务不存在")
		}
		var storageKey string
		if err := api.DBW.QueryRow(r.Context(), "SELECT storage_key FROM attachment WHERE tenant_id=$1 AND id=$2", p.TenantID, attachmentID).Scan(&storageKey); err != nil {
			return httpapi.Error(404, "NOT_FOUND", "导出文件不存在")
		}
		path := filepath.Join(api.Config.AttachmentDir, storageKey, "content")
		file, err := os.Open(path)
		if err != nil {
			return httpapi.Error(404, "NOT_FOUND", "导出文件不存在")
		}
		defer file.Close()
		prefix := make([]byte, 2)
		n, _ := file.Read(prefix)
		if n == 2 && prefix[0] == 'P' && prefix[1] == 'K' {
			w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.xlsx"`, jobType, r.PathValue("id")))
		} else {
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.csv"`, jobType, r.PathValue("id")))
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		_, err = io.Copy(w, file)
		return err
	})

	api.Handle("GET /api/v1/import-jobs", "settings:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		rows, err := api.DBW.Query(r.Context(), `SELECT id,job_type,status,total_rows,success_rows,error_rows,COALESCE(result_attachment_id,''),COALESCE(evidence_attachment_id,''),COALESCE(reverted_at,0),created_at FROM import_job WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 100`, p.TenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, jobType, status, result, evidence string
			var total, success, failed int
			var revertedAt, createdAt int64
			if err := rows.Scan(&id, &jobType, &status, &total, &success, &failed, &result, &evidence, &revertedAt, &createdAt); err != nil {
				return err
			}
			items = append(items, map[string]any{"id": id, "job_type": jobType, "status": status, "total_rows": total, "success_rows": success, "error_rows": failed, "result_attachment_id": result, "evidence_attachment_id": evidence, "reverted_at": revertedAt, "created_at": createdAt})
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})

	api.Handle("POST /api/v1/import-jobs", "settings:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			JobType            string          `json:"job_type"`
			SourceAttachmentID string          `json:"source_attachment_id"`
			Options            json.RawMessage `json:"options"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if in.JobType != "employees" && in.JobType != productProcessSheetJobType {
			return httpapi.Error(400, "VALIDATION_ERROR", "导入类型只支持 employees 或 product_process_sheet")
		}
		if in.SourceAttachmentID == "" {
			return httpapi.Error(400, "VALIDATION_ERROR", "请先上传导入文件")
		}
		options, err := decodeProductImportOptions(in.Options)
		if err != nil {
			return err
		}
		optionsJSON, err := json.Marshal(options)
		if err != nil {
			return err
		}
		id, now := platform.ID(), platform.Now()
		var total, success, failed int
		var validationErr error
		if in.JobType == productProcessSheetJobType {
			total, success, failed, validationErr = validateProductProcessImport(r.Context(), api, p.TenantID, in.SourceAttachmentID, id, options)
		} else {
			total, success, failed, validationErr = validateEmployeeImport(r.Context(), api, p.TenantID, in.SourceAttachmentID, id)
		}
		status := "validated"
		if validationErr != nil {
			status = "failed"
		}
		if _, err := api.DBW.Exec(r.Context(), `INSERT INTO import_job(tenant_id,id,job_type,source_attachment_id,requested_by,status,total_rows,success_rows,error_rows,options,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$11)`, p.TenantID, id, in.JobType, in.SourceAttachmentID, p.UserID, status, total, success, failed, string(optionsJSON), now); err != nil {
			return err
		}
		evidenceID := ""
		if in.JobType == productProcessSheetJobType {
			evidenceID, err = buildImportEvidence(r.Context(), api, p, id, in.SourceAttachmentID, options.TemplateID)
			if err != nil {
				_, _ = api.DBW.Exec(r.Context(), "UPDATE import_job SET status='failed',error=$1,updated_at=$2 WHERE tenant_id=$3 AND id=$4", truncateImportValue(err.Error()), platform.Now(), p.TenantID, id)
				return err
			}
		}
		result := map[string]any{"id": id, "status": status, "total_rows": total, "success_rows": success, "error_rows": failed, "evidence_attachment_id": evidenceID}
		if validationErr != nil {
			result["error"] = validationErr.Error()
		}
		return httpapi.JSON(w, 201, result)
	})

	api.Handle("GET /api/v1/import-jobs/{id}", "settings:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var id, jobType, status, source, result, evidence string
		var total, success, failed int
		var revertedAt, createdAt int64
		if err := api.DBW.QueryRow(r.Context(), `SELECT id,job_type,status,total_rows,success_rows,error_rows,source_attachment_id,COALESCE(result_attachment_id,''),COALESCE(evidence_attachment_id,''),COALESCE(reverted_at,0),created_at FROM import_job WHERE tenant_id=$1 AND id=$2`, p.TenantID, r.PathValue("id")).Scan(&id, &jobType, &status, &total, &success, &failed, &source, &result, &evidence, &revertedAt, &createdAt); err != nil {
			return httpapi.Error(404, "NOT_FOUND", "导入任务不存在")
		}
		return httpapi.JSON(w, 200, map[string]any{"id": id, "job_type": jobType, "status": status, "total_rows": total, "success_rows": success, "error_rows": failed, "source_attachment_id": source, "result_attachment_id": result, "evidence_attachment_id": evidence, "reverted_at": revertedAt, "created_at": createdAt})
	})

	api.Handle("GET /api/v1/import-jobs/{id}/errors", "settings:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		rows, err := api.DBW.Query(r.Context(), `SELECT row_no,COALESCE(field_key,''),error_code,message,COALESCE(raw_value,'') FROM import_job_error WHERE tenant_id=$1 AND import_job_id=$2 ORDER BY row_no LIMIT 1000`, p.TenantID, r.PathValue("id"))
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var rowNo int
			var field, code, message, raw string
			if err := rows.Scan(&rowNo, &field, &code, &message, &raw); err != nil {
				return err
			}
			items = append(items, map[string]any{"row_no": rowNo, "field": field, "error_code": code, "message": message, "raw_value": raw})
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})

	api.Handle("GET /api/v1/import-jobs/{id}/details", "settings:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		jobType, source, optionsRaw, _, err := loadImportJob(r.Context(), api, p.TenantID, r.PathValue("id"))
		if err != nil {
			return httpapi.Error(404, "NOT_FOUND", "导入任务不存在")
		}
		details, err := loadImportJobDetails(r.Context(), api, p.TenantID, r.PathValue("id"), jobType, source, optionsRaw)
		if err != nil {
			return err
		}
		return httpapi.JSON(w, 200, details)
	})

	api.Handle("GET /api/v1/import-jobs/{id}/evidence", "settings:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var attachmentID string
		if err := api.DBW.QueryRow(r.Context(), "SELECT COALESCE(evidence_attachment_id,'') FROM import_job WHERE tenant_id=$1 AND id=$2", p.TenantID, r.PathValue("id")).Scan(&attachmentID); err != nil || attachmentID == "" {
			return httpapi.Error(404, "NOT_FOUND", "导入报告不存在")
		}
		var key, mime string
		if err := api.DBW.QueryRow(r.Context(), "SELECT storage_key,COALESCE(mime_type,'') FROM attachment WHERE tenant_id=$1 AND id=$2", p.TenantID, attachmentID).Scan(&key, &mime); err != nil {
			return httpapi.Error(404, "NOT_FOUND", "导入报告不存在")
		}
		if mime == "" {
			mime = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
		}
		ext := ".xlsx"
		if strings.Contains(mime, "ms-excel") {
			ext = ".xls"
		}
		w.Header().Set("Content-Type", mime)
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="import-evidence-%s%s"`, r.PathValue("id"), ext))
		http.ServeFile(w, r, filepath.Join(api.Config.AttachmentDir, key, "content"))
		return nil
	})

	api.Handle("GET /api/v1/import-jobs/{id}/result", "settings:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var jobType, status string
		var total, successRows, failed int
		var revertedAt int64
		if err := api.DBW.QueryRow(r.Context(), `SELECT job_type,status,total_rows,success_rows,error_rows,COALESCE(reverted_at,0) FROM import_job WHERE tenant_id=$1 AND id=$2`, p.TenantID, r.PathValue("id")).Scan(&jobType, &status, &total, &successRows, &failed, &revertedAt); err != nil {
			return httpapi.Error(404, "NOT_FOUND", "导入任务不存在")
		}
		rows, err := api.DBW.Query(r.Context(), `SELECT
			COUNT(*) FILTER (WHERE action IN ('product_created')),
			COUNT(*) FILTER (WHERE action = 'process_created'),
			COUNT(*) FILTER (WHERE action = 'process_reused'),
			COUNT(*) FILTER (WHERE action = 'route_created')
			FROM import_job_log WHERE tenant_id=$1 AND import_job_id=$2`, p.TenantID, r.PathValue("id"))
		if err != nil {
			return err
		}
		var products, processCreated, processReused, routes int
		if err := rows.Scan(&products, &processCreated, &processReused, &routes); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		return httpapi.JSON(w, 200, map[string]any{
			"id": r.PathValue("id"), "job_type": jobType, "status": status,
			"total_rows": total, "success_rows": successRows, "error_rows": failed,
			"reverted_at": revertedAt, "products": products, "process_created": processCreated,
			"process_reused": processReused, "routes": routes,
		})
	})

	api.Handle("GET /api/v1/import-jobs/{id}/logs", "settings:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		rows, err := api.DBW.Query(r.Context(), `SELECT row_no,entity_type,COALESCE(entity_id,''),action,COALESCE(source_value,''),COALESCE(final_value,''),COALESCE(message,''),created_at FROM import_job_log WHERE tenant_id=$1 AND import_job_id=$2 ORDER BY row_no,id LIMIT 2000`, p.TenantID, r.PathValue("id"))
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var rowNo int
			var entityType, entityID, action, sourceValue, finalValue, message string
			var createdAt int64
			if err := rows.Scan(&rowNo, &entityType, &entityID, &action, &sourceValue, &finalValue, &message, &createdAt); err != nil {
				return err
			}
			items = append(items, map[string]any{"row_no": rowNo, "entity_type": entityType, "entity_id": entityID, "action": action, "source_value": sourceValue, "final_value": finalValue, "message": message, "created_at": createdAt})
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})

	api.Handle("GET /api/v1/import-templates/product-process", "settings:read,product:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		item, err := defaultImportTemplate(r.Context(), api, p.TenantID, productProcessSheetJobType)
		if err != nil {
			return writeProductProcessTemplate(w)
		}
		return writeImportTemplateFile(w, item, r.URL.Query().Get("format"))
	})

	api.Handle("POST /api/v1/import-jobs/{id}/validate", "settings:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		jobType, source, optionsRaw, status, err := loadImportJob(r.Context(), api, p.TenantID, r.PathValue("id"))
		if err != nil {
			return httpapi.Error(404, "NOT_FOUND", "导入任务不存在")
		}
		if status == "reverted" {
			return httpapi.Error(409, "ALREADY_REVERTED", "该导入任务已撤销，无法重新校验")
		}
		var total, success, failed int
		options, err := decodeProductImportOptions(optionsRaw)
		if err != nil {
			return err
		}
		if jobType == productProcessSheetJobType {
			total, success, failed, err = validateProductProcessImport(r.Context(), api, p.TenantID, source, r.PathValue("id"), options)
		} else {
			total, success, failed, err = validateEmployeeImport(r.Context(), api, p.TenantID, source, r.PathValue("id"))
		}
		if err != nil {
			return err
		}
		evidenceID := ""
		if jobType == productProcessSheetJobType {
			evidenceID, err = buildImportEvidence(r.Context(), api, p, r.PathValue("id"), source, options.TemplateID)
			if err != nil {
				return err
			}
		}
		if _, err := api.DBW.Exec(r.Context(), "UPDATE import_job SET status='validated',total_rows=$1,success_rows=$2,error_rows=$3,evidence_attachment_id=COALESCE(NULLIF($4,''),evidence_attachment_id),updated_at=$5 WHERE tenant_id=$6 AND id=$7", total, success, failed, evidenceID, platform.Now(), p.TenantID, r.PathValue("id")); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "status": "validated", "total_rows": total, "success_rows": success, "error_rows": failed, "evidence_attachment_id": evidenceID})
	})

	api.Handle("POST /api/v1/import-jobs/{id}/commit", "settings:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		jobType, source, optionsRaw, status, err := loadImportJob(r.Context(), api, p.TenantID, r.PathValue("id"))
		if err != nil {
			return httpapi.Error(404, "NOT_FOUND", "导入任务不存在")
		}
		updated := status == "committed" || status == "reverted"
		if jobType == productProcessSheetJobType {
			options, err := decodeProductImportOptions(optionsRaw)
			if err != nil {
				return err
			}
			if updated {
				cleared, err := clearCommittedImportData(r.Context(), api, p, r.PathValue("id"))
				if err != nil {
					log.Printf("[import-commit] job=%s clear old data failed: %v", r.PathValue("id"), err)
					return err
				}
				log.Printf("[import-commit] job=%s cleared products=%d for update", r.PathValue("id"), cleared)
			}
			inserted, err := commitProductProcessImport(r.Context(), api, p, r.PathValue("id"), source, options)
			if err != nil {
				log.Printf("[import-commit] job=%s failed: %v", r.PathValue("id"), err)
				return err
			}
			log.Printf("[import-commit] job=%s success updated=%t inserted=%d", r.PathValue("id"), updated, inserted)
			return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "status": "committed", "updated": updated, "inserted": inserted})
		}
		if updated {
			return httpapi.Error(409, "ALREADY_COMMITTED", "该导入任务已提交或已撤销，无法再次提交")
		}
		rows, err := readEmployeeImport(r.Context(), api, p.TenantID, source)
		if err != nil {
			return err
		}
		tx, err := api.DBW.Begin(r.Context())
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		now := platform.Now()
		inserted := 0
		for _, row := range rows {
			if strings.TrimSpace(row.EmployeeNo) == "" || strings.TrimSpace(row.Name) == "" {
				continue
			}
			var exists bool
			if err := tx.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM employee WHERE tenant_id=$1 AND employee_no=$2)", p.TenantID, row.EmployeeNo).Scan(&exists); err != nil {
				return err
			}
			if exists {
				continue
			}
			status := row.Status
			if status != "disabled" {
				status = "active"
			}
			if _, err := tx.Exec(r.Context(), `INSERT INTO employee(tenant_id,id,employee_no,name,position,workshop,production_line,status,created_at,created_by,created_node,updated_at,updated_by,updated_node) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$9,$10,$11)`, p.TenantID, platform.ID(), row.EmployeeNo, row.Name, optionalText(&row.Position), optionalText(&row.Workshop), optionalText(&row.Line), status, now, p.UserID, api.Config.NodeID); err != nil {
				return err
			}
			inserted++
		}
		if _, err := tx.Exec(r.Context(), "UPDATE import_job SET status='committed',success_rows=$1,updated_at=$2 WHERE tenant_id=$3 AND id=$4", inserted, now, p.TenantID, r.PathValue("id")); err != nil {
			return err
		}
		if err := httpapi.Audit(r.Context(), tx, p, api.Config.NodeID, "import_commit", "import_job", r.PathValue("id"), nil, map[string]any{"inserted": inserted}, ""); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"id": r.PathValue("id"), "status": "committed", "inserted": inserted})
	})
}

func exportRecords(ctx context.Context, api *httpapi.API, tenantID, jobType string, filter json.RawMessage) ([]string, [][]string, error) {
	switch jobType {
	case "employees":
		rows, err := api.DBW.Query(ctx, `SELECT employee_no,name,COALESCE(position,''),COALESCE(workshop,''),COALESCE(production_line,''),status FROM employee WHERE tenant_id=$1 ORDER BY employee_no`, tenantID)
		if err != nil {
			return nil, nil, err
		}
		defer rows.Close()
		records := [][]string{}
		for rows.Next() {
			var no, name, position, workshop, line, status string
			if err := rows.Scan(&no, &name, &position, &workshop, &line, &status); err != nil {
				return nil, nil, err
			}
			records = append(records, []string{no, name, position, workshop, line, status})
		}
		return []string{"工号", "姓名", "岗位", "车间", "产线", "状态"}, records, nil
	case "wages":
		var options struct {
			Period string `json:"period"`
		}
		_ = json.Unmarshal(filter, &options)
		if options.Period == "" {
			options.Period = time.Now().Format("2006-01")
		}
		rows, err := api.DBW.Query(ctx, `SELECT e.employee_no,e.name,s.gross_amount::text,s.net_amount::text,s.paid_amount::text,s.outstanding_amount::text,s.status FROM payroll_sheet s JOIN employee e ON e.tenant_id=s.tenant_id AND e.id=s.employee_id WHERE s.tenant_id=$1 AND s.payroll_period=$2 ORDER BY e.employee_no`, tenantID, options.Period)
		if err != nil {
			return nil, nil, err
		}
		defer rows.Close()
		records := [][]string{}
		for rows.Next() {
			var no, name, gross, net, paid, outstanding, status string
			if err := rows.Scan(&no, &name, &gross, &net, &paid, &outstanding, &status); err != nil {
				return nil, nil, err
			}
			records = append(records, []string{no, name, gross, net, paid, outstanding, status})
		}
		return []string{"工号", "姓名", "应发", "实发", "已发", "未发", "状态"}, records, nil
	case "wage_reconciliation":
		var options struct {
			Period     string `json:"period"`
			StartDate  string `json:"start_date"`
			EndDate    string `json:"end_date"`
			EmployeeID string `json:"employee_id"`
			Dimension  string `json:"dimension"`
		}
		_ = json.Unmarshal(filter, &options)
		if options.Period == "" && options.StartDate == "" && options.EndDate == "" {
			options.Period = time.Now().Format("2006-01")
		}
		reconFilter, filterErr := reconciliationFilterFromValues(options.Period, options.StartDate, options.EndDate, options.EmployeeID, options.Dimension)
		if filterErr != nil {
			return nil, nil, filterErr
		}
		reconWhere, reconArgs := reconciliationFlowWhere(tenantID, reconFilter)
		rows, err := api.DBW.Query(ctx, `SELECT e.employee_no,e.name,pe.payroll_period,
			to_char(to_timestamp(wr.occurred_at/1000000.0) AT TIME ZONE 'Asia/Shanghai','YYYY-MM-DD HH24:MI:SS'),
			COALESCE(co.cutting_no,''),COALESCE(b.bed_no,''),COALESCE(wr.bundle_no,''),
			COALESCE(wr.product_code,''),COALESCE(wr.work_order_id,''),COALESCE(s.process_name,''),
			CASE WHEN wr.report_kind='reversal' THEN -(wr.good_qty+wr.defect_qty) ELSE wr.good_qty+wr.defect_qty END,
			CASE WHEN wr.report_kind='reversal' THEN -wr.good_qty ELSE wr.good_qty END,
			CASE WHEN wr.report_kind='reversal' THEN -wr.defect_qty ELSE wr.defect_qty END,
			pe.qty,pe.unit_price::text,pe.amount::text,pe.entry_kind,COALESCE(pe.source_entry_id,''),
			to_char(to_timestamp(`+reconciliationReviewedAt+`/1000000.0) AT TIME ZONE 'Asia/Shanghai','YYYY-MM-DD HH24:MI:SS'),
			pe.id,pe.report_id,COALESCE(ps.id,''),COALESCE(ps.status,'')`+reconciliationJoins+`
			WHERE `+reconWhere+` ORDER BY pe.created_at DESC`, reconArgs...)
		if err != nil {
			return nil, nil, err
		}
		defer rows.Close()
		records := [][]string{}
		for rows.Next() {
			var no, name, periodValue, occurred, cuttingNo, bedNo, bundleNo, productCode, workOrderID, processName string
			var completed, good, defect, qty int64
			var unitPrice, amount, entryKind, sourceEntryID, reviewed, entryID, reportID, sheetID, sheetStatus string
			if err := rows.Scan(&no, &name, &periodValue, &occurred, &cuttingNo, &bedNo, &bundleNo, &productCode, &workOrderID, &processName, &completed, &good, &defect, &qty, &unitPrice, &amount, &entryKind, &sourceEntryID, &reviewed, &entryID, &reportID, &sheetID, &sheetStatus); err != nil {
				return nil, nil, err
			}
			records = append(records, []string{no, name, periodValue, occurred, cuttingNo, bedNo, bundleNo, productCode, workOrderID, processName,
				strconv.FormatInt(completed, 10), strconv.FormatInt(good, 10), strconv.FormatInt(defect, 10),
				strconv.FormatInt(qty, 10), unitPrice, amount, entryKind, sourceEntryID, reviewed, entryID, reportID, sheetID, sheetStatus})
		}
		return []string{"工号", "姓名", "账期", "报工时间", "裁床单", "床次", "扎号", "款号", "工单号", "工序", "完成数", "合格数", "次品数", "计件数", "单价", "金额", "流水类型", "冲销原单", "审核时间", "计件流水ID", "报工单ID", "工资单ID", "工资单状态"}, records, nil
	}
	return nil, nil, httpapi.Error(400, "VALIDATION_ERROR", "不支持的导出类型")
}

func readEmployeeImport(ctx context.Context, api *httpapi.API, tenantID, attachmentID string) ([]importRow, error) {
	var storageKey string
	if err := api.DBW.QueryRow(ctx, "SELECT storage_key FROM attachment WHERE tenant_id=$1 AND id=$2", tenantID, attachmentID).Scan(&storageKey); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, httpapi.Error(404, "NOT_FOUND", "导入文件不存在")
		}
		return nil, err
	}
	file, err := os.Open(filepath.Join(api.Config.AttachmentDir, storageKey, "content"))
	if err != nil {
		return nil, httpapi.Error(404, "NOT_FOUND", "导入文件内容不存在")
	}
	defer file.Close()
	reader := csv.NewReader(file)
	reader.FieldsPerRecord = -1
	header, err := reader.Read()
	if err != nil {
		return nil, httpapi.Error(400, "INVALID_CSV", "CSV 文件为空或格式错误")
	}
	index := map[string]int{}
	for i, name := range header {
		index[strings.TrimSpace(strings.TrimPrefix(name, "\ufeff"))] = i
	}
	column := func(row []string, keys ...string) string {
		for _, key := range keys {
			if i, ok := index[key]; ok && i < len(row) {
				return strings.TrimSpace(row[i])
			}
		}
		return ""
	}
	if _, ok := index["工号"]; !ok {
		if _, ok := index["employee_no"]; !ok {
			return nil, httpapi.Error(400, "INVALID_HEADER", "缺少工号列")
		}
	}
	rows := []importRow{}
	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			continue
		}
		rows = append(rows, importRow{
			EmployeeNo: column(record, "工号", "employee_no"),
			Name:       column(record, "姓名", "name"),
			Position:   column(record, "岗位", "position"),
			Workshop:   column(record, "车间", "workshop"),
			Line:       column(record, "产线", "production_line"),
			Status:     column(record, "状态", "status"),
		})
	}
	return rows, nil
}

func validateEmployeeImport(ctx context.Context, api *httpapi.API, tenantID, attachmentID, jobID string) (int, int, int, error) {
	rows, err := readEmployeeImport(ctx, api, tenantID, attachmentID)
	if err != nil {
		return 0, 0, 0, err
	}
	if _, err := api.DBW.Exec(ctx, "DELETE FROM import_job_error WHERE tenant_id=$1 AND import_job_id=$2", tenantID, jobID); err != nil {
		return 0, 0, 0, err
	}
	seen := map[string]bool{}
	success, failed := 0, 0
	for i, row := range rows {
		rowNo := i + 2
		problems := []string{}
		if strings.TrimSpace(row.EmployeeNo) == "" {
			problems = append(problems, "工号不能为空")
		}
		if strings.TrimSpace(row.Name) == "" {
			problems = append(problems, "姓名不能为空")
		}
		if row.EmployeeNo != "" && seen[row.EmployeeNo] {
			problems = append(problems, "文件内工号重复")
		}
		if row.EmployeeNo != "" {
			seen[row.EmployeeNo] = true
			var exists bool
			if err := api.DBW.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM employee WHERE tenant_id=$1 AND employee_no=$2)", tenantID, row.EmployeeNo).Scan(&exists); err != nil {
				return 0, 0, 0, err
			}
			if exists {
				problems = append(problems, "工号已存在")
			}
		}
		if len(problems) == 0 {
			success++
			continue
		}
		failed++
		for _, problem := range problems {
			if _, err := api.DBW.Exec(ctx, `INSERT INTO import_job_error(tenant_id,id,import_job_id,row_no,field_key,error_code,message,raw_value) VALUES($1,$2,$3,$4,'employee_no','INVALID_ROW',$5,$6)`, tenantID, platform.ID(), jobID, rowNo, problem, row.EmployeeNo); err != nil {
				return 0, 0, 0, err
			}
		}
	}
	return len(rows), success, failed, nil
}
