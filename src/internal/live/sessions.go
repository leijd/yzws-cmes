package live

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/jackc/pgx/v5"
)

func (s *server) registerSessions(api *httpapi.API) {
	/* 发起直播：默认主播为当前登录人；指定他人主播需 video:manage */
	api.Handle("POST /api/v1/live/rooms/{id}/sessions", "video:view", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			Title          string `json:"title"`
			BizType        string `json:"biz_type"`
			BizID          string `json:"biz_id"`
			HostUserID     string `json:"host_user_id"`
			HostEmployeeID string `json:"host_employee_id"`
			Remark         string `json:"remark"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		hostUserID := p.UserID
		hostEmployeeID := p.EmployeeID
		if in.HostUserID != "" || in.HostEmployeeID != "" {
			if !p.Permissions["video:manage"] {
				return httpapi.Error(http.StatusForbidden, "FORBIDDEN", "指定他人开播需要维护直播间的权限")
			}
			if in.HostUserID != "" {
				hostUserID = in.HostUserID
			}
			if in.HostEmployeeID != "" {
				hostEmployeeID = in.HostEmployeeID
			}
		}
		ctx := r.Context()
		rm, err := s.queryRoom(w, r, p.TenantID, r.PathValue("id"))
		if err == pgx.ErrNoRows {
			return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "直播间不存在")
		}
		if err != nil {
			return err
		}
		if rm.Status == "disabled" {
			return httpapi.Error(http.StatusConflict, "ROOM_DISABLED", "直播间已停用")
		}
		// 解析主播姓名/员工号快照（按 user->employee 或直接 employee 解析）
		hostName := p.LoginName
		if hostEmployeeID != "" {
			var nm string
			if err := api.DBW.QueryRow(ctx, `SELECT COALESCE(name,'') FROM employee WHERE tenant_id=$1 AND id=$2`,
				p.TenantID, hostEmployeeID).Scan(&nm); err == nil && nm != "" {
				hostName = nm
			}
		}
		if hostEmployeeID == "" && hostUserID != "" {
			var empID, nm string
			if err := api.DBW.QueryRow(ctx, `SELECT COALESCE(u.employee_id,''),COALESCE(e.name,'')
				FROM user_account u LEFT JOIN employee e ON e.tenant_id=u.tenant_id AND e.id=u.employee_id
				WHERE u.tenant_id=$1 AND u.id=$2`, p.TenantID, hostUserID).Scan(&empID, &nm); err == nil {
				hostEmployeeID = empID
				if nm != "" {
					hostName = nm
				}
			}
		}
		id := platform.ID()
		now := platform.Now()
		tx, err := api.DBW.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		title := strings.TrimSpace(in.Title)
		if title == "" {
			title = rm.Name
		}
		if _, err := tx.Exec(ctx, `INSERT INTO live_session(tenant_id,id,room_id,title,biz_type,biz_id,
			host_user_id,host_employee_id,host_name,started_at,status,remark,
			created_at,created_by,created_node,updated_at,updated_by,updated_node,version)
			VALUES($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,''),$7,NULLIF($8,''),$9,$10,'live',NULLIF($11,''),
			$10,$12,$13,$10,$12,$13,1)`,
			p.TenantID, id, rm.ID, title, in.BizType, in.BizID, hostUserID, hostEmployeeID, hostName,
			now, in.Remark, p.UserID, api.Config.NodeID); err != nil {
			return err
		}
		if err := httpapi.Audit(ctx, tx, p, api.Config.NodeID, "start_live_session", "live_session", id, nil,
			map[string]any{"room_id": rm.ID, "title": title, "host_user_id": hostUserID}, ""); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		// RTMP 推流地址（含主播票据）：供手机 <live-pusher> 直接推送到 SRS
		publishToken := s.issueTicket(ticketClaims{TenantID: p.TenantID, RoomID: rm.ID, SessionID: id,
			UserID: hostUserID, EmployeeID: hostEmployeeID, LoginName: hostName})
		srForURL := sessionRow{ID: id, RoomID: rm.ID}
		return httpapi.JSON(w, http.StatusCreated, map[string]any{
			"id": id, "room_id": rm.ID, "status": "live", "started_at": now,
			"host_user_id": hostUserID, "host_employee_id": hostEmployeeID, "host_name": hostName,
			"publish_rtmp_url":  s.rtmpPublishURL(srForURL, publishToken),
			"publish_rtmp_urls": s.rtmpPublishURLs(srForURL, publishToken),
		})
	})

	/* 直播间场次列表 */
	api.Handle("GET /api/v1/live/rooms/{id}/sessions", "video:view", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		status := strings.TrimSpace(r.URL.Query().Get("status"))
		rows, err := api.DBW.Query(r.Context(), `SELECT `+sessionCols+` FROM live_session
			WHERE tenant_id=$1 AND room_id=$2`+map[bool]string{true: " AND status='live'", false: ""}[status == "live"]+`
			ORDER BY started_at DESC LIMIT 100`, p.TenantID, r.PathValue("id"))
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			sr, err := scanSessionRow(rows)
			if err != nil {
				return err
			}
			items = append(items, s.sessionView(p.TenantID, sr))
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"items": items})
	})

	/* 全部直播中场次（移动端/网页端“正在直播”入口） */
	api.Handle("GET /api/v1/live/sessions", "video:view", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		live, err := s.queryLiveSessions(r, p.TenantID)
		if err != nil {
			return err
		}
		// 邀请观看房间按可见性过滤
		items := []map[string]any{}
		for _, sr := range live {
			rm, err := s.queryRoom(w, r, p.TenantID, sr.RoomID)
			if err != nil {
				continue
			}
			if !canWatch(p, rm, sr) {
				continue
			}
			v := s.sessionView(p.TenantID, sr)
			v["room_code"] = rm.Code
			v["room_name"] = rm.Name
			items = append(items, v)
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"items": items})
	})

	/* 场次详情 */
	api.Handle("GET /api/v1/live/sessions/{id}", "video:view", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		sr, err := s.querySession(r, p.TenantID, r.PathValue("id"))
		if err == pgx.ErrNoRows {
			return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "直播场次不存在")
		}
		if err != nil {
			return err
		}
		rm, err := s.queryRoom(w, r, p.TenantID, sr.RoomID)
		if err != nil {
			return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "直播间不存在")
		}
		if !canWatch(p, rm, sr) {
			return httpapi.Error(http.StatusForbidden, "ROOM_INVITE_ONLY", "该直播间仅限受邀人员观看")
		}
		v := s.sessionView(p.TenantID, sr)
		v["room_code"] = rm.Code
		v["room_name"] = rm.Name
		v["visibility"] = rm.Visibility
		v["is_host"] = isHost(p, sr)
		return httpapi.JSON(w, http.StatusOK, v)
	})

	/* 结束直播（可选同步封存：把视频分片按序拼接为真实文件并登记 evidence_clip） */
	api.Handle("POST /api/v1/live/sessions/{id}/end", "video:view", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			Seal   bool   `json:"seal"`
			Remark string `json:"remark"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		ctx := r.Context()
		sr, err := s.querySession(r, p.TenantID, r.PathValue("id"))
		if err == pgx.ErrNoRows {
			return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "直播场次不存在")
		}
		if err != nil {
			return err
		}
		if !isHost(p, sr) {
			return httpapi.Error(http.StatusForbidden, "FORBIDDEN", "只有主播本人或直播间管理员可以结束直播")
		}
		if sr.Status != "live" {
			return httpapi.Error(http.StatusConflict, "LIVE_ALREADY_ENDED", "直播已结束")
		}
		now := platform.Now()
		// SRS 录制导入：把 DVR 生成的 mp4 作为视频分片登记（失败不阻断结束）
		s.importSRSRecordings(r, p, sr)
		// 封存预处理：拼接分片文件（事务外做文件 IO，失败则放弃封存但不阻断结束）
		clipID, clipStorageKey, clipSize, clipHash := "", "", int64(0), ""
		if in.Seal {
			clipID, clipStorageKey, clipSize, clipHash, err = s.buildSealedEvidence(r, p.TenantID, sr, now)
			if err != nil || clipID == "" {
				clipID, clipStorageKey, clipSize, clipHash = "", "", 0, ""
			}
		}
		tx, err := api.DBW.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		var status string
		if err := tx.QueryRow(ctx, `SELECT status FROM live_session WHERE tenant_id=$1 AND id=$2 FOR UPDATE`,
			p.TenantID, sr.ID).Scan(&status); err != nil {
			return err
		}
		if status != "live" {
			return httpapi.Error(http.StatusConflict, "LIVE_ALREADY_ENDED", "直播已结束")
		}
		finalClip := ""
		if clipID != "" {
			capturedBy := sr.HostEmployeeID
			if capturedBy == "" {
				capturedBy = sr.HostUserID
			}
			bizEnum := "general"
			switch sr.BizType {
			case "line_inspection", "final_inspection", "report_review":
				bizEnum = "quality"
			case "shipment":
				bizEnum = "shipment"
			case "outsource_return":
				bizEnum = "outsourcing"
			}
			sealNo := fmt.Sprintf("ZJ%s%s", time.UnixMicro(now).Format("200601"), platform.ShortID())
			if _, err := tx.Exec(ctx, `INSERT INTO evidence_clip(tenant_id,id,seal_no,source_type,captured_by,capture_at,
				biz_type,biz_id,start_at,end_at,capture_mode,storage_key,file_size,sha256,status,sealed_by,sealed_at,remark,
				created_at,created_by,created_node,updated_at,updated_by,updated_node,version)
				VALUES($1,$2,$3,'mobile',$4,$5,$6,NULLIF($7,''),$8,$9,'event',$10,$11,$12,'sealed',$13,$9,NULLIF($14,''),
				$9,$13,$15,$9,$13,$15,1)`,
				p.TenantID, clipID, sealNo, capturedBy, now, bizEnum, sr.BizID, sr.StartedAt, now,
				clipStorageKey, clipSize, clipHash, p.UserID, in.Remark, api.Config.NodeID); err != nil {
				return err
			}
			finalClip = clipID
		}
		if _, err := tx.Exec(ctx, `UPDATE live_session SET status='ended',ended_at=$3,
			evidence_clip_id=NULLIF($4,''),remark=COALESCE(NULLIF($5,''),remark),
			version=version+1,updated_at=$3,updated_by=$6,updated_node=$7 WHERE tenant_id=$1 AND id=$2`,
			p.TenantID, sr.ID, now, finalClip, in.Remark, p.UserID, api.Config.NodeID); err != nil {
			return err
		}
		if err := httpapi.Audit(ctx, tx, p, api.Config.NodeID, "end_live_session", "live_session", sr.ID, nil,
			map[string]any{"ended_at": now, "evidence_clip_id": finalClip}, ""); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		s.hub.MarkEnded(p.TenantID, sr.ID)
		return httpapi.JSON(w, http.StatusOK, map[string]any{
			"ended": true, "status": "ended", "ended_at": now, "evidence_clip_id": finalClip,
		})
	})
}

// buildSealedEvidence 把场次的视频分片按 seq 拼接为单个证据文件并计算真实 SHA-256。
// SRS 录制的 mp4 是完整容器不能二进制拼接：存在 mp4 时直接取最大的单文件作证据本体。
func (s *server) buildSealedEvidence(r *http.Request, tenantID string, sr sessionRow, now int64) (clipID, storageKey string, size int64, hash string, err error) {
	rows, err := s.api.DBW.Query(r.Context(), `SELECT storage_key,mime_type,size_bytes FROM live_media
		WHERE tenant_id=$1 AND session_id=$2 AND kind='video' ORDER BY seq ASC`, tenantID, sr.ID)
	if err != nil {
		return "", "", 0, "", err
	}
	defer rows.Close()
	type segRef struct {
		key  string
		mime string
		size int64
	}
	segs := []segRef{}
	largestMP4 := ""
	var largestMP4Size int64
	for rows.Next() {
		var sg segRef
		if err := rows.Scan(&sg.key, &sg.mime, &sg.size); err != nil {
			return "", "", 0, "", err
		}
		if sg.key != "" {
			segs = append(segs, sg)
			if sg.mime == "video/mp4" && sg.size > largestMP4Size {
				largestMP4Size = sg.size
				largestMP4 = sg.key
			}
		}
	}
	if len(segs) == 0 {
		return "", "", 0, "", nil
	}
	keys := []string{}
	if largestMP4 != "" {
		keys = []string{largestMP4}
	} else {
		for _, sg := range segs {
			keys = append(keys, sg.key)
		}
	}
	clipID = platform.ID()
	storageKey = "live-evidence/" + clipID
	dir := filepath.Join(s.api.Config.AttachmentDir, filepath.FromSlash(storageKey))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", "", 0, "", err
	}
	outPath := filepath.Join(dir, "content")
	out, err := os.OpenFile(outPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return "", "", 0, "", err
	}
	h := sha256.New()
	w := io.MultiWriter(out, h)
	for _, k := range keys {
		f, err := os.Open(filepath.Join(s.api.Config.AttachmentDir, filepath.FromSlash(k)))
		if err != nil {
			out.Close()
			_ = os.Remove(outPath)
			return "", "", 0, "", err
		}
		n, err := io.Copy(w, f)
		f.Close()
		if err != nil {
			out.Close()
			_ = os.Remove(outPath)
			return "", "", 0, "", err
		}
		size += n
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(outPath)
		return "", "", 0, "", err
	}
	return clipID, storageKey, size, hex.EncodeToString(h.Sum(nil)), nil
}
