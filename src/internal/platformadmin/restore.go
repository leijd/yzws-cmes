package platformadmin

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"clothp/internal/kb"
	"clothp/internal/platform"
)

type platformRestoreJob struct {
	ID               string  `json:"id"`
	SourceBackupID   string  `json:"source_backup_id"`
	Status           string  `json:"status"`
	PreBackupID      *string `json:"pre_backup_id"`
	PreBackupSkipped bool    `json:"pre_backup_skipped"`
	StartedAt        int64   `json:"started_at"`
	FinishedAt       *int64  `json:"finished_at"`
	Error            *string `json:"error"`
	CreatedBy        string  `json:"created_by"`
}

func registerPlatformRestore(api *httpapi.API) {
	api.PlatformHandle("POST /api/v1/platform/database-backups/{id}/restore", func(w http.ResponseWriter, r *http.Request, p auth.PlatformPrincipal) error {
		return triggerRestore(w, r, api, p, r.PathValue("id"))
	})
	api.PlatformHandle("GET /api/v1/platform/database-restores", func(w http.ResponseWriter, r *http.Request, p auth.PlatformPrincipal) error {
		items, err := listRestoreJobs(r.Context(), api)
		if err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})
}

func listRestoreJobs(ctx context.Context, api *httpapi.API) ([]platformRestoreJob, error) {
	rows, err := api.DB.Query(ctx, `SELECT id,source_backup_id,status,pre_backup_id,pre_backup_skipped,started_at,finished_at,error,created_by FROM platform_restore_job ORDER BY started_at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []platformRestoreJob{}
	for rows.Next() {
		var item platformRestoreJob
		var preID, errText *string
		var finished *int64
		if err := rows.Scan(&item.ID, &item.SourceBackupID, &item.Status, &preID, &item.PreBackupSkipped, &item.StartedAt, &finished, &errText, &item.CreatedBy); err != nil {
			return nil, err
		}
		item.PreBackupID = preID
		item.FinishedAt = finished
		item.Error = errText
		items = append(items, item)
	}
	return items, nil
}

func triggerRestore(w http.ResponseWriter, r *http.Request, api *httpapi.API, p auth.PlatformPrincipal, sourceID string) error {
	// 默认先备份：只有前端显式传 pre_backup=false 才跳过，缺省/空 body 都视为 true
	raw := struct {
		HasPreBackup *bool `json:"pre_backup"`
	}{}
	_ = decodeRestoreFlag(r, &raw)
	preBackup := true
	if raw.HasPreBackup != nil {
		preBackup = *raw.HasPreBackup
	}

	// 来源备份必须存在且成功
	dir, err := backupDirOf(r.Context(), api, sourceID)
	if err != nil {
		return err
	}

	id := platform.ID()
	now := platform.Now()
	preBackupID := ""
	if preBackup {
		// 同步前置备份：创建备份并等待其完成（最长 30 分钟）
		job, err := createPlatformBackup(r.Context(), api, p)
		if err != nil {
			return httpapi.Error(500, "PRE_BACKUP_FAILED", "恢复前备份创建失败，已取消恢复: "+err.Error())
		}
		preBackupID = job.ID
		if err := waitBackupDone(r.Context(), api, job.ID, 30*time.Minute); err != nil {
			return httpapi.Error(500, "PRE_BACKUP_FAILED", "恢复前备份未完成，已取消恢复: "+err.Error())
		}
	} else {
		_ = auditPlatform(r, api, p, "platform_restore_skip_backup", sourceID, "高风险：用户明确选择跳过恢复前备份（已三次确认）")
	}

	if _, err := api.DBW.Exec(r.Context(), `INSERT INTO platform_restore_job(id,node_id,source_backup_id,status,pre_backup_id,pre_backup_skipped,started_at,created_by,created_node,version) VALUES($1,$2,$3,'running',$4,$5,$6,$7,$8,1)`,
		id, api.Config.NodeID, sourceID, nullableString(preBackupID), !preBackup, now, p.AdminID, api.Config.NodeID); err != nil {
		return err
	}
	item := platformRestoreJob{ID: id, SourceBackupID: sourceID, Status: "running", PreBackupSkipped: !preBackup, StartedAt: now, CreatedBy: p.AdminID}
	if preBackup {
		item.PreBackupID = &preBackupID
	}
	_ = auditPlatform(r, api, p, "platform_restore_create", id, "发起数据库恢复"+(map[bool]string{true: "（已前置备份）", false: "（未备份）"})[preBackup])

	go func() {
		bg, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		if err := runRestore(bg, api, dir); err != nil {
			log.Printf("[platform-restore] job=%s failed: %v", id, err)
			errMsg := err.Error()
			_, _ = api.DBW.Exec(bg, `UPDATE platform_restore_job SET status='failed',error=$2,finished_at=$3 WHERE id=$1`, id, errMsg, platform.Now())
			return
		}
		if err := kb.Reload(); err != nil {
			log.Printf("[platform-restore] job=%s kb reload failed: %v", id, err)
		} else {
			log.Printf("[platform-restore] job=%s kb reloaded", id)
		}
		_, _ = api.DBW.Exec(bg, `UPDATE platform_restore_job SET status='success',finished_at=$2 WHERE id=$1`, id, platform.Now())
		log.Printf("[platform-restore] job=%s success", id)
	}()
	return httpapi.JSON(w, 201, map[string]any{"item": item})
}

func decodeRestoreFlag(r *http.Request, out any) error {
	return httpapi.Decode(r, out)
}

func nullableString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func waitBackupDone(ctx context.Context, api *httpapi.API, id string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var status string
		var errText *string
		if err := api.DB.QueryRow(ctx, `SELECT status,error FROM platform_backup_job WHERE id=$1`, id).Scan(&status, &errText); err != nil {
			return err
		}
		switch status {
		case "success":
			return nil
		case "failed":
			if errText != nil {
				return fmt.Errorf("备份失败: %s", *errText)
			}
			return fmt.Errorf("备份失败")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return fmt.Errorf("等待备份完成超时")
}

func runRestore(ctx context.Context, api *httpapi.API, sourceDir string) error {
	script := os.Getenv("PLATFORM_RESTORE_SCRIPT")
	if script == "" {
		candidates := []string{
			filepath.Join(filepath.Dir(api.Config.AttachmentDir), "..", "backup", "restoryFull.sh"),
			filepath.Join(filepath.Dir(filepath.Dir(api.Config.AttachmentDir)), "backup", "restoryFull.sh"),
			"backup/restoryFull.sh",
		}
		for _, candidate := range candidates {
			if _, e := os.Stat(candidate); e == nil {
				script = candidate
				break
			}
		}
	}
	if script == "" {
		return fmt.Errorf("未找到恢复脚本 restoryFull.sh（可设置 PLATFORM_RESTORE_SCRIPT）")
	}
	// --yes 自动确认；--keep-existing 用 pg_restore --clean 覆盖对象，避免 DROP DATABASE 导致服务连接中断
	cmd := exec.CommandContext(ctx, "bash", script, "--yes", "--keep-existing", sourceDir)
	if kbPath := resolveKBIndexPath(api); kbPath != "" {
		cmd.Env = append(os.Environ(), "KB_INDEX_TARGET="+kbPath)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("restoryFull.sh 失败: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
