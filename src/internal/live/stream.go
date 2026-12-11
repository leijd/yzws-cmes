package live

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/jackc/pgx/v5"
)

/* 观看端接口：浏览器/移动端 <img>/<video>/<image> 无法携带 Authorization 头，
 * 故这些接口走短时票据（ticket 查询参数）或可选 Bearer，二者均在连接时回查
 * 数据库确认观看资格（票据签发后被移除邀请名单即失效）。 */

type viewerIdentity struct {
	TenantID   string
	UserID     string
	EmployeeID string
	LoginName  string
}

func (s *server) resolveViewer(w http.ResponseWriter, r *http.Request, sessionID string) (viewerIdentity, roomRow, sessionRow, error) {
	var v viewerIdentity
	var principal *auth.Principal
	if ticket := r.URL.Query().Get("ticket"); ticket != "" {
		c, err := s.parseTicket(ticket)
		if err != nil || c.SessionID != sessionID {
			return v, roomRow{}, sessionRow{}, httpapi.Error(http.StatusForbidden, "TICKET_INVALID", "观看票据无效或已过期")
		}
		v = viewerIdentity{TenantID: c.TenantID, UserID: c.UserID, EmployeeID: c.EmployeeID, LoginName: c.LoginName}
	} else {
		p, err := s.api.Auth.AuthenticateRequest(r)
		if err != nil {
			return v, roomRow{}, sessionRow{}, httpapi.Error(http.StatusUnauthorized, "TICKET_REQUIRED", "缺少观看票据或登录凭证")
		}
		if !p.Permissions["video:view"] {
			return v, roomRow{}, sessionRow{}, httpapi.Error(http.StatusForbidden, "FORBIDDEN", "没有观看直播的权限")
		}
		principal = &p
		v = viewerIdentity{TenantID: p.TenantID, UserID: p.UserID, EmployeeID: p.EmployeeID, LoginName: p.LoginName}
	}
	sr, err := s.querySession(r, v.TenantID, sessionID)
	if err == pgx.ErrNoRows {
		return v, roomRow{}, sr, httpapi.Error(http.StatusNotFound, "NOT_FOUND", "直播场次不存在")
	}
	if err != nil {
		return v, roomRow{}, sr, err
	}
	rm, err := s.queryRoom(w, r, v.TenantID, sr.RoomID)
	if err != nil {
		return v, rm, sr, httpapi.Error(http.StatusNotFound, "NOT_FOUND", "直播间不存在")
	}
	allowed := false
	if principal != nil {
		allowed = canWatch(*principal, rm, sr)
	} else {
		allowed = canWatchClaims(ticketClaims{TenantID: v.TenantID, UserID: v.UserID, EmployeeID: v.EmployeeID}, rm, sr)
	}
	if !allowed {
		return v, rm, sr, httpapi.Error(http.StatusForbidden, "ROOM_INVITE_ONLY", "该直播间仅限受邀人员观看")
	}
	return v, rm, sr, nil
}

func flush(w http.ResponseWriter) {
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *server) registerStream(api *httpapi.API) {
	/* 签发观看票据 + 相对流地址（供 <img>/<video> 直接加载） */
	api.Handle("GET /api/v1/live/sessions/{id}/watch-ticket", "video:view", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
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
		ticket := s.issueTicket(ticketClaims{TenantID: p.TenantID, RoomID: rm.ID, SessionID: sr.ID,
			UserID: p.UserID, EmployeeID: p.EmployeeID, LoginName: p.LoginName})
		base := "/api/v1/live/sessions/" + sr.ID
		return httpapi.JSON(w, http.StatusOK, map[string]any{
			"ticket": ticket, "expires_in": int(ticketTTL.Seconds()),
			"frame_url":  base + "/frame/latest.jpg?ticket=" + ticket,
			"stream_url": base + "/stream.mjpg?ticket=" + ticket,
			"events_url": base + "/events?ticket=" + ticket,
			// SRS 出流：网页 HTTP-FLV（同源相对路径，经 Caddy 反代）+ App RTMP 播放
			"flv_url":  "/live/" + sr.ID + ".flv?token=" + ticket,
			"rtmp_url": s.rtmpPlayURL(sr, ticket),
			"session":  s.sessionView(p.TenantID, sr),
		})
	})

	/* 最新一帧（轮询模式观看端使用，如移动端 <image> 周期刷新） */
	api.Public("GET /api/v1/live/sessions/{id}/frame/latest.jpg", func(w http.ResponseWriter, r *http.Request) error {
		v, _, _, err := s.resolveViewer(w, r, r.PathValue("id"))
		if err != nil {
			return err
		}
		frame, seq, _, _, _, _ := s.hub.Snapshot(v.TenantID, r.PathValue("id"))
		if len(frame) == 0 {
			return httpapi.Error(http.StatusNotFound, "FRAME_UNAVAILABLE", "主播尚未推送画面")
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Seq", strconv.FormatInt(seq, 10))
		_, _ = w.Write(frame)
		return nil
	})

	/* MJPEG 实时流：浏览器 <img> 可直接播放 Serversent 式多帧流 */
	api.Public("GET /api/v1/live/sessions/{id}/stream.mjpg", func(w http.ResponseWriter, r *http.Request) error {
		v, _, sr, err := s.resolveViewer(w, r, r.PathValue("id"))
		if err != nil {
			return err
		}
		sessionID := r.PathValue("id")
		connID := platform.Token(8)
		ch, _, unsub := s.hub.Subscribe(v.TenantID, sessionID, connID,
			viewerInfo{userID: v.UserID, employee: v.EmployeeID, name: v.LoginName})
		defer unsub()

		w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
		w.Header().Set("Cache-Control", "no-cache, no-store")
		w.Header().Set("X-Accel-Buffering", "no")
		flush(w)

		writeFrame := func(frame []byte) bool {
			if len(frame) == 0 {
				return true
			}
			if _, err := fmt.Fprintf(w, "--frame\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(frame)); err != nil {
				return false
			}
			if _, err := w.Write(frame); err != nil {
				return false
			}
			if _, err := io.WriteString(w, "\r\n"); err != nil {
				return false
			}
			flush(w)
			return true
		}

		// 已结束场次：发最后一帧后关闭
		if sr.Status != "live" {
			frame, _, _, _, _, _ := s.hub.Snapshot(v.TenantID, sessionID)
			writeFrame(frame)
			return nil
		}
		// 先发当前最新帧，再增量跟随
		if frame, _, _, _, _, _ := s.hub.Snapshot(v.TenantID, sessionID); len(frame) > 0 {
			if !writeFrame(frame) {
				return nil
			}
		}
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return nil
			case ev := <-ch:
				switch ev.Type {
				case "frame":
					if !writeFrame(ev.Frame) {
						return nil
					}
				case "ended":
					if frame, _, _, _, _, _ := s.hub.Snapshot(v.TenantID, sessionID); len(frame) > 0 {
						writeFrame(frame)
					}
					return nil
				}
			case <-ticker.C:
				// 空闲保活：重发最新帧（画面无变化时浏览器表现不变）
				if frame, _, _, _, _, _ := s.hub.Snapshot(v.TenantID, sessionID); len(frame) > 0 {
					if !writeFrame(frame) {
						return nil
					}
				}
			}
		}
	})

	/* SSE 事件流：帧/分片/照片就绪、观众数变化、直播结束、主播在线状态 */
	api.Public("GET /api/v1/live/sessions/{id}/events", func(w http.ResponseWriter, r *http.Request) error {
		v, _, sr, err := s.resolveViewer(w, r, r.PathValue("id"))
		if err != nil {
			return err
		}
		sessionID := r.PathValue("id")
		connID := platform.Token(8)
		ch, viewers, unsub := s.hub.Subscribe(v.TenantID, sessionID, connID,
			viewerInfo{userID: v.UserID, employee: v.EmployeeID, name: v.LoginName})
		defer unsub()

		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-store")
		w.Header().Set("X-Accel-Buffering", "no")
		flush(w)
		send := func(event string, data any) bool {
			body, _ := json.Marshal(data)
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, body); err != nil {
				return false
			}
			flush(w)
			return true
		}
		_, frameSeq, frameAt, _, hostOnline, _ := s.hub.Snapshot(v.TenantID, sessionID)
		if !send("ready", map[string]any{
			"session_id": sessionID, "status": sr.Status, "viewer_count": viewers,
			"frame_seq": frameSeq, "last_frame_at": frameAt, "publisher_online": hostOnline && sr.Status == "live",
		}) {
			return nil
		}
		if sr.Status != "live" {
			send("ended", map[string]any{"session_id": sessionID, "ended_at": sr.EndedAt})
			return nil
		}
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return nil
			case ev := <-ch:
				data := map[string]any{"seq": ev.Seq, "at": ev.At, "viewer_count": ev.Viewers}
				if ev.Kind != "" {
					data["kind"] = ev.Kind
				}
				if ev.Type == "frame" {
					// 帧事件高频，SSE 只报序号不带图像本体，前端按需拉 latest.jpg 或直接用 MJPEG 流
					data["publisher_online"] = true
				}
				if ev.Type == "publisher" {
					data["publisher_online"] = ev.HostOnline
				}
				if !send(ev.Type, data) {
					return nil
				}
				if ev.Type == "ended" {
					return nil
				}
			case <-ticker.C:
				if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
					return nil
				}
				flush(w)
			}
		}
	})

	/* 分片/照片文件下载（支持 Range，供 <video> 回放/边播边下） */
	api.Public("GET /api/v1/live/sessions/{id}/media/{kind}/{seq}/content", func(w http.ResponseWriter, r *http.Request) error {
		v, _, sr, err := s.resolveViewer(w, r, r.PathValue("id"))
		if err != nil {
			return err
		}
		kind := r.PathValue("kind")
		if kind != "video" && kind != "image" {
			return httpapi.Error(http.StatusBadRequest, "KIND_INVALID", "媒体类型无效")
		}
		seq, err := strconv.Atoi(r.PathValue("seq"))
		if err != nil || seq < 1 {
			return httpapi.Error(http.StatusBadRequest, "SEQ_INVALID", "分片序号无效")
		}
		var storageKey, mime string
		var createdAt int64
		err = api.DBW.QueryRow(r.Context(), `SELECT storage_key,mime_type,created_at FROM live_media
			WHERE tenant_id=$1 AND session_id=$2 AND kind=$3 AND seq=$4`, v.TenantID, sr.ID, kind, seq).
			Scan(&storageKey, &mime, &createdAt)
		if err == pgx.ErrNoRows {
			return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "媒体文件不存在")
		}
		if err != nil {
			return err
		}
		f, err := os.Open(filepath.Join(api.Config.AttachmentDir, filepath.FromSlash(storageKey)))
		if err != nil {
			return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "媒体文件不存在")
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		if mime != "" {
			w.Header().Set("Content-Type", mime)
		}
		var modTime time.Time
		if createdAt > 0 {
			modTime = time.UnixMicro(createdAt)
		}
		http.ServeContent(w, r, filepath.Base(storageKey), modTime, f)
		_ = info
		return nil
	})
}
