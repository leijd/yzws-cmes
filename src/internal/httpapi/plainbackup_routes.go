package httpapi

import (
	"archive/zip"
	"context"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"clothp/internal/auth"
	"clothp/internal/platform"
	"clothp/internal/plainbackup"
	"github.com/jackc/pgx/v5/pgxpool"
)

/* RegisterPlainBackupRoutes 密文库解密明文离线备份（设计 3.9 受控例外）。
 * 全部端点要求 backup:export；下载凭证一次性且短期有效，取包即作废；
 * zip 在响应流内打包，不在公开目录落临时文件。 */
func (a *API) RegisterPlainBackupRoutes() {
	backupDir := filepath.Join(filepath.Dir(a.Config.AttachmentDir), "backups")

	/* 发起明文导出（同步执行；本厂单租户范围；可选包含原始附件） */
	a.Handle("POST /api/v1/tenant/plain-backups", "backup:export", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			Reason             string `json:"reason"`
			IncludeAttachments *bool  `json:"include_attachments"`
		}
		_ = Decode(r, &in)
		includeAttachments := true
		if in.IncludeAttachments != nil {
			includeAttachments = *in.IncludeAttachments
		}
		result, err := plainbackup.ExportWithOptions(r.Context(), a.Store, a.Crypto, backupDir,
			p.TenantID, p.UserID, strings.TrimSpace(in.Reason), includeAttachments, a.Config.AttachmentDir)
		if err != nil {
			return Error(http.StatusInternalServerError, "EXPORT_FAILED", "明文导出失败："+err.Error())
		}
		return JSON(w, http.StatusOK, result)
	})

	/* 本厂导出任务列表（不含敏感内容） */
	a.Handle("GET /api/v1/tenant/plain-backups", "backup:export", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		rows, err := a.DBW.Query(r.Context(), `SELECT id,status,manifest_sha256,total_rows,table_count,snapshot_at,started_at,finished_at,error,
			(downloaded_at IS NOT NULL) AS downloaded,includes_attachments,attachment_count
			FROM backup_job WHERE tenant_id=$1 AND backup_type='plaintext_export' ORDER BY started_at DESC LIMIT 50`, p.TenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, status string
			var sha *string
			var finished, snapshot, started *int64
			var totalRows int64
			var tableCount, attachmentCount int
			var errText *string
			var downloaded, includesAttachments bool
			if err := rows.Scan(&id, &status, &sha, &totalRows, &tableCount, &snapshot, &started, &finished, &errText, &downloaded, &includesAttachments, &attachmentCount); err != nil {
				return err
			}
			items = append(items, map[string]any{
				"id": id, "status": status, "manifest_sha256": sha, "total_rows": totalRows, "table_count": tableCount,
				"snapshot_at": snapshot, "started_at": started, "finished_at": finished,
				"error": errText, "downloaded": downloaded,
				"includes_attachments": includesAttachments, "attachment_count": attachmentCount,
			})
		}
		return JSON(w, http.StatusOK, map[string]any{"items": items})
	})

	/* 校验备份包：结构/行数/SHA-256，不导入 */
	a.Handle("POST /api/v1/tenant/plain-backups/{id}/verify", "backup:export", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		result, err := plainbackup.Verify(r.Context(), a.Store, p.TenantID, r.PathValue("id"))
		if err != nil {
			return Error(http.StatusBadRequest, "VERIFY_FAILED", err.Error())
		}
		return JSON(w, http.StatusOK, result)
	})

	/* 签发一次性下载凭证（10 分钟有效） */
	a.Handle("POST /api/v1/tenant/plain-backups/{id}/download-ticket", "backup:export", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		token, err := plainbackup.IssueDownloadToken(r.Context(), a.Store, p.TenantID, r.PathValue("id"))
		if err != nil {
			return Error(http.StatusConflict, "TICKET_DENIED", err.Error())
		}
		return JSON(w, http.StatusOK, map[string]any{"token": token, "expires_in_seconds": 600})
	})

	/* 一次性下载：zip 流式打包；凭证消费后不可重复取包 */
	a.Handle("GET /api/v1/tenant/plain-backups/{id}/download", "backup:export", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		token := r.URL.Query().Get("token")
		dir, err := plainbackup.ConsumeDownloadToken(r.Context(), a.Store, p.TenantID, r.PathValue("id"), token)
		if err != nil {
			return Error(http.StatusForbidden, "DOWNLOAD_DENIED", err.Error())
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="plaintext-backup-`+r.PathValue("id")+`.zip"`)
		zw := zip.NewWriter(w)
		defer zw.Close()
		return zipBackupDir(zw, dir)
	})

	/* 本厂恢复任务列表（不含任何业务数据） */
	a.Handle("GET /api/v1/tenant/plain-restores", "backup:restore", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		rows, err := a.DBW.Query(r.Context(), `SELECT id,source_backup_id,status,pre_backup_id,restored_tables,restored_rows,
			restored_attachments,started_at,finished_at,error FROM tenant_restore_job WHERE tenant_id=$1 ORDER BY started_at DESC LIMIT 50`, p.TenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, sourceID, status string
			var preID, errText *string
			var started, finished *int64
			var tables, attachments int
			var restoredRows int64
			if err := rows.Scan(&id, &sourceID, &status, &preID, &tables, &restoredRows, &attachments, &started, &finished, &errText); err != nil {
				return err
			}
			items = append(items, map[string]any{
				"id": id, "source_backup_id": sourceID, "status": status, "pre_backup_id": preID,
				"restored_tables": tables, "restored_rows": restoredRows, "restored_attachments": attachments,
				"started_at": started, "finished_at": finished, "error": errText,
			})
		}
		return JSON(w, http.StatusOK, map[string]any{"items": items})
	})

	/* 从本租户备份恢复：恢复前强制自动备份（无跳过选项），异步执行后轮询任务状态 */
	a.Handle("POST /api/v1/tenant/plain-backups/{id}/restore", "backup:restore", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		sourceID := r.PathValue("id")
		dir, err := plainbackup.SourceJobDir(r.Context(), a.Store, p.TenantID, sourceID)
		if err != nil {
			return Error(http.StatusBadRequest, "INVALID_BACKUP", err.Error())
		}
		/* 强制前置备份：失败即取消恢复，绝不静默跳过 */
		pre, err := plainbackup.ExportWithOptions(r.Context(), a.Store, a.Crypto, backupDir,
			p.TenantID, p.UserID, "恢复前自动备份", true, a.Config.AttachmentDir)
		if err != nil {
			return Error(http.StatusInternalServerError, "PRE_BACKUP_FAILED", "恢复前自动备份失败，已取消恢复："+err.Error())
		}
		preID, _ := pre["job_id"].(string)
		jobID := platform.ID()
		now := platform.Now()
		for _, pool := range tenantWritePools(a.Store) {
			if _, err := pool.Exec(r.Context(), `INSERT INTO tenant_restore_job(tenant_id,id,source_backup_id,status,pre_backup_id,started_at,created_by)
				VALUES($1,$2,$3,'running',$4,$5,$6)`, p.TenantID, jobID, sourceID, preID, now, p.UserID); err != nil {
				return err
			}
		}
		_ = auditTenantBackup(r, a, p, "tenant_restore_create", sourceID, "发起租户数据库恢复（已强制前置备份 "+preID+"）")
		go func() {
			bg, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			defer cancel()
			_, err := plainbackup.RestoreTenant(bg, a.Store, a.Crypto, a.Writer, a.Config.AttachmentDir, dir, p.TenantID, p.UserID, jobID)
			if err != nil {
				log.Printf("[tenant-restore] tenant=%s job=%s failed: %v", p.TenantID, jobID, err)
			} else {
				log.Printf("[tenant-restore] tenant=%s job=%s success", p.TenantID, jobID)
			}
		}()
		return JSON(w, http.StatusAccepted, map[string]any{
			"id": jobID, "source_backup_id": sourceID, "pre_backup_id": preID, "status": "running",
		})
	})
}

/* zipBackupDir 递归打包备份目录：JSONL/manifest 为明文，attachments/ 为原始明文字节。 */
func zipBackupDir(zw *zip.Writer, dir string) error {
	return filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		src, err := os.Open(path)
		if err != nil {
			return Error(http.StatusInternalServerError, "EXPORT_FAILED", "备份包不可读")
		}
		defer src.Close()
		dst, err := zw.Create(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		_, err = io.Copy(dst, src)
		return err
	})
}

func tenantWritePools(store interface{ WritePools() map[string]*pgxpool.Pool }) []*pgxpool.Pool {
	pools := store.WritePools()
	out := make([]*pgxpool.Pool, 0, len(pools))
	for _, name := range []string{"secure", "plain"} {
		if p := pools[name]; p != nil {
			out = append(out, p)
		}
	}
	return out
}

func auditTenantBackup(r *http.Request, a *API, p auth.Principal, action, ownerID, reason string) error {
	for _, pool := range tenantWritePools(a.Store) {
		if _, err := pool.Exec(r.Context(), `INSERT INTO audit_log(id,tenant_id,request_id,actor_type,actor_id,action,owner_type,owner_id,created_node,created_at,reason)
			VALUES($1,$2,$3,'user',$4,$5,'tenant_backup',$6,$7,$8,$9)`,
			platform.ID(), p.TenantID, RequestID(r.Context()), p.UserID, action, ownerID, a.Config.NodeID, platform.Now(), reason); err == nil {
			return nil
		}
	}
	return nil
}
