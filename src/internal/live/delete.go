package live

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/jackc/pgx/v5"
)

/* 场次删除：直播中场次先强制结束（踢下 SRS 推流、通知观众、状态落已结束），
 * 再在同一事务内删除分片/照片记录与场次本身；落库后清理磁盘文件与录制文件。
 * 已封存的证据片段（evidence_clip）独立保留，不随场次删除。 */

func srsAPIBase() string {
	if v := os.Getenv("CLOTHP_SRS_API_BASE"); v != "" {
		return v
	}
	return "http://127.0.0.1:1985"
}

// kickSRSStream 尽力把正在推流的客户端从 SRS 踢下线（失败只记日志，场次删除本身不依赖它）。
func kickSRSStream(sessionID string) {
	base := srsAPIBase()
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(base + "/api/v1/clients/")
	if err != nil {
		log.Printf("live delete: SRS clients query failed stream=%s: %v", sessionID, err)
		return
	}
	defer resp.Body.Close()
	var payload struct {
		Code int `json:"code"`
		Data struct {
			Clients []struct {
				ID      string `json:"id"`
				Stream  string `json:"stream"`
				Publish bool   `json:"publish"`
				Playing bool   `json:"playing"`
			} `json:"clients"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		log.Printf("live delete: SRS clients decode failed stream=%s: %v", sessionID, err)
		return
	}
	for _, c := range payload.Data.Clients {
		if c.Stream != sessionID || c.Playing {
			continue
		}
		req, _ := http.NewRequest(http.MethodDelete, base+"/api/v1/clients/"+c.ID, nil)
		r2, err := client.Do(req)
		if err != nil {
			log.Printf("live delete: SRS kick failed stream=%s client=%s: %v", sessionID, c.ID, err)
			continue
		}
		r2.Body.Close()
		log.Printf("live delete: kicked SRS publisher stream=%s client=%s status=%d", sessionID, c.ID, r2.StatusCode)
	}
}

func (s *server) removeSessionFiles(tenantID, sessionID string, storageKeys []string, evidenceClipID string) {
	for _, k := range storageKeys {
		if k != "" {
			_ = os.Remove(filepath.Join(s.api.Config.AttachmentDir, filepath.FromSlash(k)))
		}
	}
	// 场次媒体目录整体删除（含未登记的残留分片/照片）
	_ = os.RemoveAll(filepath.Join(s.api.Config.AttachmentDir, "live", tenantID, sessionID))
	// 该场封存证据文件联动删除（证据记录由调用方在同一事务内删除）
	if evidenceClipID != "" {
		_ = os.RemoveAll(filepath.Join(s.api.Config.AttachmentDir, "live-evidence", evidenceClipID))
	}
	// SRS 录制临时文件（含分段残留）
	if dir := s.api.Config.LiveRecordingDir; dir != "" {
		for _, pat := range []string{filepath.Join(dir, "live", sessionID+"*.mp4"), filepath.Join(dir, sessionID+"*.mp4")} {
			matches, _ := filepath.Glob(pat)
			for _, f := range matches {
				_ = os.Remove(f)
			}
		}
	}
}

// deleteOneSession 强制结束（若直播中）并删除单场，返回是否曾在直播中。
func (s *server) deleteOneSession(r *http.Request, p auth.Principal, sessionID string) (bool, error) {
	ctx := r.Context()
	tx, err := s.api.DBW.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	row := tx.QueryRow(ctx, `SELECT `+sessionCols+` FROM live_session WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, p.TenantID, sessionID)
	sr, err := scanSessionRow(row)
	if err == pgx.ErrNoRows {
		return false, httpapi.Error(http.StatusNotFound, "NOT_FOUND", "直播场次不存在")
	}
	if err != nil {
		return false, err
	}
	if !isHost(p, sr) {
		return sr.Status == "live", httpapi.Error(http.StatusForbidden, "FORBIDDEN", "只有主播本人或直播间管理员可以删除该场次")
	}
	wasLive := sr.Status == "live"
	now := platform.Now()
	// 本地媒体文件清单（提交后清理；证据片段 storage_key 在 live-evidence/ 下不在此列，保留）
	keys := []string{}
	rows, err := tx.Query(ctx, `SELECT storage_key FROM live_media WHERE tenant_id=$1 AND session_id=$2`, p.TenantID, sessionID)
	if err != nil {
		return wasLive, err
	}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return wasLive, err
		}
		if k != "" {
			keys = append(keys, k)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return wasLive, err
	}
	if wasLive {
		if _, err := tx.Exec(ctx, `UPDATE live_session SET status='ended',ended_at=$3,version=version+1,
			updated_at=$3,updated_by=$4,updated_node=$5 WHERE tenant_id=$1 AND id=$2`,
			p.TenantID, sessionID, now, p.UserID, s.api.Config.NodeID); err != nil {
			return wasLive, err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM live_media WHERE tenant_id=$1 AND session_id=$2`, p.TenantID, sessionID); err != nil {
		return wasLive, err
	}
	// 场次封存证据联动删除：导出票据 → 证据片段 → 场次（同一事务，避免残留孤儿记录）
	if sr.EvidenceClipID != "" {
		if _, err := tx.Exec(ctx, `DELETE FROM evidence_export_log WHERE tenant_id=$1 AND evidence_id=$2`,
			p.TenantID, sr.EvidenceClipID); err != nil {
			return wasLive, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM evidence_clip WHERE tenant_id=$1 AND id=$2 AND storage_key LIKE 'live-evidence/%'`,
			p.TenantID, sr.EvidenceClipID); err != nil {
			return wasLive, err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM live_session WHERE tenant_id=$1 AND id=$2`, p.TenantID, sessionID); err != nil {
		return wasLive, err
	}
	if err := httpapi.Audit(ctx, tx, p, s.api.Config.NodeID, "delete_live_session", "live_session", sessionID, nil,
		map[string]any{"force_ended": wasLive, "media_files": len(keys), "evidence_clip_id": sr.EvidenceClipID}, ""); err != nil {
		return wasLive, err
	}
	if err := tx.Commit(ctx); err != nil {
		return wasLive, err
	}
	// 提交后清理：SRS 推流踢下线、内存状态移除（先广播 ended）、磁盘文件删除
	if wasLive {
		kickSRSStream(sessionID)
	}
	s.hub.Forget(p.TenantID, sessionID)
	s.removeSessionFiles(p.TenantID, sessionID, keys, sr.EvidenceClipID)
	return wasLive, nil
}

func (s *server) registerDeleteSessions(api *httpapi.API) {
	/* 存储概览：已用 / 1GB 上限 / 剩余（前端展示进度条） */
	api.Handle("GET /api/v1/live/storage", "video:view", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return httpapi.JSON(w, http.StatusOK, s.storageView(r.Context(), p.TenantID))
	})

	api.Handle("DELETE /api/v1/live/sessions/{id}", "video:view", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		if _, err := s.deleteOneSession(r, p, r.PathValue("id")); err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"deleted": true, "id": r.PathValue("id")})
	})

	/* 批量删除：逐场强制结束+删除，部分成功语义（结果逐项返回，不因单项失败中断整批） */
	api.Handle("POST /api/v1/live/sessions/batch-delete", "video:view", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			IDs []string `json:"ids"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		ids := dedupStrings(in.IDs)
		if len(ids) == 0 {
			return httpapi.Error(http.StatusBadRequest, "INPUT_INVALID", "请选择要删除的场次")
		}
		if len(ids) > 100 {
			return httpapi.Error(http.StatusBadRequest, "TOO_MANY", "一次最多删除 100 个场次")
		}
		deleted := []string{}
		failed := []map[string]any{}
		for _, id := range ids {
			wasLive, err := s.deleteOneSession(r, p, id)
			if err != nil {
				failed = append(failed, map[string]any{"id": id, "message": err.Error()})
				continue
			}
			_ = wasLive
			deleted = append(deleted, id)
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{
			"deleted": deleted, "failed": failed,
			"message": fmt.Sprintf("已删除 %d 个场次，失败 %d 个", len(deleted), len(failed)),
		})
	})
}
