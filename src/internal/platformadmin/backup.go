package platformadmin

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
)

const platformBackupDirName = "platform-backups"

// 下载分卷大小：每卷最大 500MB（前端逐卷下载后合并为完整 zip）
const platformBackupPartSize int64 = 500 * 1024 * 1024

type platformBackupJob struct {
	ID              string  `json:"id"`
	Status          string  `json:"status"`
	BackupType      string  `json:"backup_type"`
	StorageKey      *string `json:"storage_key"`
	ManifestSHA256  *string `json:"manifest_sha256"`
	StartedAt       int64   `json:"started_at"`
	FinishedAt      *int64  `json:"finished_at"`
	Error           *string `json:"error"`
	CreatedBy       string  `json:"created_by"`
	SizeBytes       int64   `json:"size_bytes"`
	PlainSizeBytes  int64   `json:"plain_size_bytes"`
	SecureSizeBytes int64   `json:"secure_size_bytes"`
	KBSizeBytes     int64   `json:"kb_size_bytes"`
	IncludesKB      bool    `json:"includes_kb"`
}

func platformBackupRoot(api *httpapi.API) string {
	base := filepath.Dir(api.Config.AttachmentDir)
	return filepath.Join(base, platformBackupDirName)
}

func registerPlatformBackup(api *httpapi.API) {
	api.PlatformHandle("GET /api/v1/platform/database-backups", func(w http.ResponseWriter, r *http.Request, p auth.PlatformPrincipal) error {
		items, err := listPlatformBackups(r.Context(), api)
		if err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})

	api.PlatformHandle("POST /api/v1/platform/database-backups", func(w http.ResponseWriter, r *http.Request, p auth.PlatformPrincipal) error {
		job, err := createPlatformBackup(r.Context(), api, p)
		if err != nil {
			log.Printf("[platform-backup] create failed by %s: %v", p.AdminID, err)
			return err
		}
		_ = auditPlatform(r, api, p, "platform_backup_create", job.ID, "发起数据库备份")
		return httpapi.JSON(w, 201, map[string]any{"item": job})
	})

	api.PlatformHandle("GET /api/v1/platform/database-backups/{id}/parts", func(w http.ResponseWriter, r *http.Request, p auth.PlatformPrincipal) error {
		return platformBackupParts(w, r, api, p, r.PathValue("id"))
	})
	api.PlatformHandle("GET /api/v1/platform/database-backups/{id}/download", func(w http.ResponseWriter, r *http.Request, p auth.PlatformPrincipal) error {
		return downloadPlatformBackup(w, r, api, p, r.PathValue("id"))
	})

	api.PlatformHandle("DELETE /api/v1/platform/database-backups/{id}", func(w http.ResponseWriter, r *http.Request, p auth.PlatformPrincipal) error {
		id := r.PathValue("id")
		if err := deletePlatformBackup(r.Context(), api, p, id); err != nil {
			return err
		}
		_ = auditPlatform(r, api, p, "platform_backup_delete", id, "删除数据库备份")
		return httpapi.JSON(w, 200, map[string]any{"id": id, "status": "deleted"})
	})
}

func auditPlatform(r *http.Request, api *httpapi.API, p auth.PlatformPrincipal, action, ownerID, reason string) error {
	_, err := api.DBW.Exec(r.Context(), `INSERT INTO platform_audit_log(id,request_id,actor_id,action,owner_type,owner_id,created_at,reason) VALUES($1,$2,$3,$4,'platform_backup',$5,$6,$7)`,
		platform.ID(), httpapi.RequestID(r.Context()), p.AdminID, action, ownerID, platform.Now(), reason)
	return err
}

func scanPlatformBackup(rows interface{ Scan(...any) error }) (platformBackupJob, error) {
	var item platformBackupJob
	var storageKey, sha, errText *string
	var finished *int64
	if err := rows.Scan(&item.ID, &item.Status, &item.BackupType, &storageKey, &sha, &item.StartedAt, &finished, &errText, &item.CreatedBy); err != nil {
		return item, err
	}
	item.StorageKey = storageKey
	item.ManifestSHA256 = sha
	item.FinishedAt = finished
	item.Error = errText
	return item, nil
}

func listPlatformBackups(ctx context.Context, api *httpapi.API) ([]platformBackupJob, error) {
	rows, err := api.DB.Query(ctx, `SELECT id,status,backup_type,storage_key,manifest_sha256,started_at,finished_at,error,created_by FROM platform_backup_job ORDER BY started_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []platformBackupJob{}
	for rows.Next() {
		item, err := scanPlatformBackup(rows)
		if err != nil {
			return nil, err
		}
		if item.StorageKey != nil {
			dir := filepath.Join(platformBackupRoot(api), *item.StorageKey)
			item.SizeBytes = dirSize(dir)
			item.PlainSizeBytes = fileSize(filepath.Join(dir, "plain.dump"))
			item.SecureSizeBytes = fileSize(filepath.Join(dir, "secure.dump"))
			item.KBSizeBytes = fileSize(filepath.Join(dir, "kb-index.json"))
			item.IncludesKB = item.KBSizeBytes > 0
		}
		items = append(items, item)
	}
	return items, nil
}

func createPlatformBackup(ctx context.Context, api *httpapi.API, p auth.PlatformPrincipal) (platformBackupJob, error) {
	id := platform.ID()
	now := platform.Now()
	backupType := "full"
	if api.Config.SecureDatabase != nil {
		backupType = "full-dual"
	}
	if _, err := api.DBW.Exec(ctx, `INSERT INTO platform_backup_job(id,node_id,backup_type,status,started_at,created_by,created_node,version) VALUES($1,$2,$3,'running',$4,$5,$6,1)`,
		id, api.Config.NodeID, backupType, now, p.AdminID, api.Config.NodeID); err != nil {
		return platformBackupJob{}, err
	}
	item := platformBackupJob{ID: id, Status: "running", BackupType: backupType, StartedAt: now, CreatedBy: p.AdminID}

	go func() {
		bg, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		storageKey, sha, err := runPlatformDump(bg, api, id)
		if err != nil {
			log.Printf("[platform-backup] job=%s failed: %v", id, err)
			errMsg := err.Error()
			_, _ = api.DBW.Exec(bg, `UPDATE platform_backup_job SET status='failed',error=$2,finished_at=$3 WHERE id=$1`, id, errMsg, platform.Now())
			return
		}
		_, _ = api.DBW.Exec(bg, `UPDATE platform_backup_job SET status='success',storage_key=$2,manifest_sha256=$3,finished_at=$4 WHERE id=$1`, id, storageKey, sha, platform.Now())
		log.Printf("[platform-backup] job=%s success key=%s sha=%s", id, storageKey, sha)
	}()
	return item, nil
}

func runPlatformDump(ctx context.Context, api *httpapi.API, id string) (storageKey, sha string, err error) {
	root := platformBackupRoot(api)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", "", err
	}

	// 优先使用运维脚本 backupFull.sh（可设置 PLATFORM_BACKUP_SCRIPT 覆盖路径）：
	// 它已处理 pg_dump 客户端与服务端版本不匹配（自动用 docker 客户端），并打包 HSM 密钥。
	script := os.Getenv("PLATFORM_BACKUP_SCRIPT")
	if script == "" {
		candidates := []string{
			filepath.Join(filepath.Dir(api.Config.AttachmentDir), "..", "backup", "backupFull.sh"),
			filepath.Join(filepath.Dir(filepath.Dir(api.Config.AttachmentDir)), "backup", "backupFull.sh"),
			"backup/backupFull.sh",
		}
		for _, candidate := range candidates {
			if _, statErr := os.Stat(candidate); statErr == nil {
				script = candidate
				break
			}
		}
	}
	if script == "" {
		return "", "", fmt.Errorf("未找到备份脚本 backupFull.sh（可设置 PLATFORM_BACKUP_SCRIPT 指定路径）")
	}
	if _, statErr := os.Stat(script); statErr != nil {
		return "", "", fmt.Errorf("未找到备份脚本 %s: %w", script, statErr)
	}

	before := map[string]bool{}
	if entries, e := os.ReadDir(root); e == nil {
		for _, entry := range entries {
			before[entry.Name()] = true
		}
	}

	cmd := exec.CommandContext(ctx, "bash", script)
	cmd.Env = append(os.Environ(), "BACKUP_ROOT="+root, "PLATFORM_BACKUP_JOB_ID="+id)
	if kbPath := resolveKBIndexPath(api); kbPath != "" {
		cmd.Env = append(cmd.Env, "KB_INDEX_FILE="+kbPath)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", "", fmt.Errorf("backupFull.sh 失败: %v: %s", err, strings.TrimSpace(string(out)))
	}

	// 找出脚本本次新建的备份目录：只认包含 manifest.txt 的目录，排除 logs/ 等辅助目录
	candidates := []string{}
	if entries, e := os.ReadDir(root); e == nil {
		for _, entry := range entries {
			if !entry.IsDir() || before[entry.Name()] {
				continue
			}
			if _, e := os.Stat(filepath.Join(root, entry.Name(), "manifest.txt")); e == nil {
				candidates = append(candidates, entry.Name())
			}
		}
	}
	sort.Strings(candidates)
	if len(candidates) == 0 {
		return "", "", fmt.Errorf("备份脚本执行成功但未生成备份目录（输出：%s）", strings.TrimSpace(string(out)))
	}
	storageKey = candidates[len(candidates)-1]
	dir := filepath.Join(root, storageKey)
	manifest := filepath.Join(dir, "manifest.txt")
	if _, e := os.Stat(manifest); e != nil {
		return "", "", fmt.Errorf("备份目录缺少 manifest.txt: %w", e)
	}
	sha, err = sha256File(manifest)
	if err != nil {
		return storageKey, "", err
	}
	return storageKey, sha, nil
}

// resolveKBIndexPath 返回知识库索引文件的绝对路径；相对路径按服务进程工作目录解析。
func resolveKBIndexPath(api *httpapi.API) string {
	p := strings.TrimSpace(api.Config.KBIndexFile)
	if p == "" {
		return ""
	}
	if filepath.IsAbs(p) {
		return p
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return ""
	}
	return abs
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

func dirSize(dir string) int64 {
	var total int64
	_ = filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// backupDirOf 返回成功备份的目录路径
func backupDirOf(ctx context.Context, api *httpapi.API, id string) (string, error) {
	var storageKey *string
	if err := api.DB.QueryRow(ctx, `SELECT storage_key FROM platform_backup_job WHERE id=$1 AND status='success'`, id).Scan(&storageKey); err != nil {
		return "", httpapi.Error(404, "BACKUP_NOT_FOUND", "备份不存在或尚未完成")
	}
	if storageKey == nil || *storageKey == "" {
		return "", httpapi.Error(404, "BACKUP_FILE_MISSING", "备份文件已丢失")
	}
	dir := filepath.Join(platformBackupRoot(api), *storageKey)
	if _, err := os.Stat(dir); err != nil {
		return "", httpapi.Error(404, "BACKUP_FILE_MISSING", "备份文件已丢失")
	}
	return dir, nil
}

// ensureBackupZip 生成（或复用）备份目录对应的完整 zip 文件，返回路径与大小
func ensureBackupZip(api *httpapi.API, id, dir string) (string, int64, error) {
	zipPath := filepath.Join(filepath.Dir(dir), ".platform-backup-"+id+".zip")
	if info, err := os.Stat(zipPath); err == nil && info.Size() > 0 {
		return zipPath, info.Size(), nil
	}
	tmp := zipPath + ".tmp-" + platform.ID()
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", 0, err
	}
	zw := zip.NewWriter(f)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			continue
		}
		header.Name = e.Name()
		header.Method = zip.Deflate
		writer, err := zw.CreateHeader(header)
		if err != nil {
			f.Close()
			os.Remove(tmp)
			return "", 0, err
		}
		src, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			f.Close()
			os.Remove(tmp)
			return "", 0, err
		}
		_, copyErr := io.Copy(writer, src)
		src.Close()
		if copyErr != nil {
			f.Close()
			os.Remove(tmp)
			return "", 0, copyErr
		}
	}
	if err := zw.Close(); err != nil {
		f.Close()
		os.Remove(tmp)
		return "", 0, err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return "", 0, err
	}
	if err := os.Rename(tmp, zipPath); err != nil {
		os.Remove(tmp)
		return "", 0, err
	}
	info, err := os.Stat(zipPath)
	if err != nil {
		return "", 0, err
	}
	return zipPath, info.Size(), nil
}

func platformBackupParts(w http.ResponseWriter, r *http.Request, api *httpapi.API, p auth.PlatformPrincipal, id string) error {
	dir, err := backupDirOf(r.Context(), api, id)
	if err != nil {
		return err
	}
	_, size, err := ensureBackupZip(api, id, dir)
	if err != nil {
		return err
	}
	parts := int((size + platformBackupPartSize - 1) / platformBackupPartSize)
	if parts < 1 {
		parts = 1
	}
	list := make([]map[string]any, 0, parts)
	for i := 0; i < parts; i++ {
		from := int64(i) * platformBackupPartSize
		to := from + platformBackupPartSize
		if to > size {
			to = size
		}
		list = append(list, map[string]any{"part": i + 1, "from": from, "to": to, "size": to - from})
	}
	return httpapi.JSON(w, 200, map[string]any{
		"id": id, "total_size": size, "part_size": platformBackupPartSize, "part_count": parts, "parts": list,
	})
}

func downloadPlatformBackup(w http.ResponseWriter, r *http.Request, api *httpapi.API, p auth.PlatformPrincipal, id string) error {
	dir, err := backupDirOf(r.Context(), api, id)
	if err != nil {
		return err
	}
	zipPath, size, err := ensureBackupZip(api, id, dir)
	if err != nil {
		return err
	}
	part := 1
	if raw := r.URL.Query().Get("part"); raw != "" {
		if _, e := fmt.Sscanf(raw, "%d", &part); e != nil || part < 1 {
			return httpapi.Error(400, "INVALID_PART", "分卷序号不合法")
		}
	}
	parts := int((size + platformBackupPartSize - 1) / platformBackupPartSize)
	if parts < 1 {
		parts = 1
	}
	if part > parts {
		return httpapi.Error(400, "INVALID_PART", fmt.Sprintf("分卷序号超出范围（共 %d 卷）", parts))
	}
	from := int64(part-1) * platformBackupPartSize
	to := from + platformBackupPartSize
	if to > size {
		to = size
	}

	_ = auditPlatform(r, api, p, "platform_backup_download", id, fmt.Sprintf("下载数据库备份第 %d/%d 卷", part, parts))

	f, err := os.Open(zipPath)
	if err != nil {
		return err
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	name := fmt.Sprintf("platform-backup-%s.part%d", id, part)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", to-from))
	_, err = io.CopyN(w, io.NewSectionReader(f, from, to-from), to-from)
	return err
}

func deletePlatformBackup(ctx context.Context, api *httpapi.API, p auth.PlatformPrincipal, id string) error {
	var storageKey *string
	if err := api.DB.QueryRow(ctx, `SELECT storage_key FROM platform_backup_job WHERE id=$1`, id).Scan(&storageKey); err != nil {
		return httpapi.Error(404, "BACKUP_NOT_FOUND", "备份不存在")
	}
	if storageKey != nil && *storageKey != "" {
		_ = os.RemoveAll(filepath.Join(platformBackupRoot(api), *storageKey))
	}
	_ = os.Remove(filepath.Join(platformBackupRoot(api), ".platform-backup-"+id+".zip"))
	_, err := api.DBW.Exec(ctx, `DELETE FROM platform_backup_job WHERE id=$1`, id)
	return err
}
