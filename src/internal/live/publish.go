package live

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/jackc/pgx/v5"
)

const (
	maxFrameBytes   = 1 << 20  // 单帧画面上限 1MB
	maxSegmentBytes = 64 << 20 // 单个视频分片上限 64MB
	maxPhotoBytes   = 20 << 20 // 单张照片上限 20MB
)

// publisherSession 校验调用方为主播本人（或 video:manage）且场次正在直播。
func (s *server) publisherSession(w http.ResponseWriter, r *http.Request, p auth.Principal, sessionID string) (roomRow, sessionRow, error) {
	sr, err := s.querySession(r, p.TenantID, sessionID)
	if err == pgx.ErrNoRows {
		return roomRow{}, sr, httpapi.Error(http.StatusNotFound, "NOT_FOUND", "直播场次不存在")
	}
	if err != nil {
		return roomRow{}, sr, err
	}
	rm, err := s.queryRoom(w, r, p.TenantID, sr.RoomID)
	if err != nil {
		return roomRow{}, sr, httpapi.Error(http.StatusNotFound, "NOT_FOUND", "直播间不存在")
	}
	if !isHost(p, sr) {
		return rm, sr, httpapi.Error(http.StatusForbidden, "FORBIDDEN", "只有主播本人可以推送画面")
	}
	if sr.Status != "live" {
		return rm, sr, httpapi.Error(http.StatusConflict, "LIVE_ENDED", "直播已结束，不能继续推送")
	}
	return rm, sr, nil
}

func readLimited(r *http.Request, max int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > max {
		return nil, httpapi.Error(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", fmt.Sprintf("内容超过大小限制（最大 %dMB）", max>>20))
	}
	return body, nil
}

// readMediaPayload 同时兼容原始二进制请求体与 multipart/form-data（uni.uploadFile 原生上传），
// 使手机端无需先把文件读进 JS 内存即可直接上传本地视频/照片。
func readMediaPayload(r *http.Request, max int64, defaultMime string) ([]byte, string, error) {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(nil, r.Body, max+1<<20)
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			return nil, "", httpapi.Error(http.StatusBadRequest, "INVALID_MULTIPART", "表单解析失败："+err.Error())
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		file, hdr, err := r.FormFile("file")
		if err != nil {
			return nil, "", httpapi.Error(http.StatusBadRequest, "FILE_REQUIRED", "缺少上传文件字段 file")
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, max+1))
		if err != nil {
			return nil, "", err
		}
		if int64(len(data)) > max {
			return nil, "", httpapi.Error(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", fmt.Sprintf("内容超过大小限制（最大 %dMB）", max>>20))
		}
		mime := strings.TrimSpace(strings.Split(hdr.Header.Get("Content-Type"), ";")[0])
		if mime == "" || mime == "application/octet-stream" {
			mime = strings.TrimSpace(r.URL.Query().Get("mime"))
		}
		if mime == "" {
			mime = defaultMime
		}
		return data, mime, nil
	}
	body, err := readLimited(r, max)
	if err != nil {
		return nil, "", err
	}
	mime := strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0])
	if mime == "" {
		mime = defaultMime
	}
	return body, mime, nil
}

func (s *server) registerPublish(api *httpapi.API) {
	/* 画面帧上行：手机以约每秒 1~2 帧推送 JPEG，服务端只保留最新帧并即时分发。
	 * 帧不落库——完整留存由视频分片承担，帧仅服务于低延迟预览。 */
	api.Handle("POST /api/v1/live/sessions/{id}/frames", "video:view", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		if _, _, err := s.publisherSession(w, r, p, r.PathValue("id")); err != nil {
			return err
		}
		frame, _, err := readMediaPayload(r, maxFrameBytes, "image/jpeg")
		if err != nil {
			return err
		}
		if len(frame) == 0 {
			return httpapi.Error(http.StatusBadRequest, "FRAME_EMPTY", "画面帧为空")
		}
		// 画面帧只占内存不落盘，不计入 1GB 内容配额
		seq := s.hub.PublishFrame(p.TenantID, r.PathValue("id"), frame)
		return httpapi.JSON(w, http.StatusOK, map[string]any{"frame_seq": seq})
	})

	/* 视频分片上行：原始请求体即分片文件（webm/mp4）。seq 可由客户端指定（重试幂等），
	 * 缺省由服务端在场次行锁内分配递增序号。 */
	api.Handle("POST /api/v1/live/sessions/{id}/segments", "video:view", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return s.publishMedia(api, w, r, p, "video", maxSegmentBytes)
	})

	/* 照片上行：主播随时拍一张照片存入直播间相册（原始请求体即图片）。 */
	api.Handle("POST /api/v1/live/sessions/{id}/photos", "video:view", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return s.publishMedia(api, w, r, p, "image", maxPhotoBytes)
	})

	/* 媒体清单：分片（回放）与照片（相册）。附带票据 URL 方便 <video>/<image> 直接加载。 */
	api.Handle("GET /api/v1/live/sessions/{id}/media", "video:view", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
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
		kind := strings.TrimSpace(r.URL.Query().Get("kind"))
		args := []any{p.TenantID, sr.ID}
		where := "tenant_id=$1 AND session_id=$2"
		if kind == "video" || kind == "image" {
			args = append(args, kind)
			where += " AND kind=$3"
		}
		rows, err := api.DBW.Query(r.Context(), `SELECT seq,kind,mime_type,size_bytes,COALESCE(duration_ms,0),created_at
			FROM live_media WHERE `+where+` ORDER BY kind,seq ASC`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		ticket := s.issueTicket(ticketClaims{TenantID: p.TenantID, RoomID: rm.ID, SessionID: sr.ID,
			UserID: p.UserID, EmployeeID: p.EmployeeID, LoginName: p.LoginName})
		items := []map[string]any{}
		for rows.Next() {
			var seq int
			var k, mime string
			var size, dur, createdAt int64
			if err := rows.Scan(&seq, &k, &mime, &size, &dur, &createdAt); err != nil {
				return err
			}
			items = append(items, map[string]any{
				"seq": seq, "kind": k, "mime_type": mime, "size_bytes": size,
				"duration_ms": dur, "created_at": createdAt,
				"content_url": fmt.Sprintf("/api/v1/live/sessions/%s/media/%s/%d/content?ticket=%s", sr.ID, k, seq, ticket),
			})
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"items": items})
	})
}

func (s *server) publishMedia(api *httpapi.API, w http.ResponseWriter, r *http.Request, p auth.Principal, kind string, maxBytes int64) error {
	_, sr, err := s.publisherSession(w, r, p, r.PathValue("id"))
	if err != nil {
		return err
	}
	defaultMime := "image/jpeg"
	if kind == "video" {
		defaultMime = "video/mp4"
	}
	body, mime, err := readMediaPayload(r, maxBytes, defaultMime)
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return httpapi.Error(http.StatusBadRequest, "MEDIA_EMPTY", "内容为空")
	}
	// 1GB 内容配额预检：视频/照片落盘前先校验剩余空间
	if err := s.ensureQuota(r.Context(), p.TenantID, int64(len(body))); err != nil {
		return err
	}
	durationMS, _ := strconv.ParseInt(r.URL.Query().Get("duration_ms"), 10, 64)
	requestedSeq, _ := strconv.Atoi(r.URL.Query().Get("seq")) // 0 = 服务端分配

	ctx := r.Context()
	tx, err := api.DBW.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// 行锁场次：校验仍在直播并串行化 seq 分配
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM live_session WHERE tenant_id=$1 AND id=$2 FOR UPDATE`,
		p.TenantID, sr.ID).Scan(&status); err != nil {
		return err
	}
	if status != "live" {
		return httpapi.Error(http.StatusConflict, "LIVE_ENDED", "直播已结束，不能继续推送")
	}
	seq := requestedSeq
	if seq <= 0 {
		var maxSeq int
		if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(seq),0) FROM live_media WHERE tenant_id=$1 AND session_id=$2 AND kind=$3`,
			p.TenantID, sr.ID, kind).Scan(&maxSeq); err != nil {
			return err
		}
		seq = maxSeq + 1
	} else {
		// 客户端重试同一分片：已存在则幂等返回，不重复落盘
		var exists int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM live_media WHERE tenant_id=$1 AND session_id=$2 AND kind=$3 AND seq=$4`,
			p.TenantID, sr.ID, kind, seq).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			_ = tx.Rollback(ctx)
			return httpapi.JSON(w, http.StatusOK, map[string]any{"seq": seq, "kind": kind, "duplicate": true})
		}
	}
	ext := mediaExt(kind, mime)
	storageKey := fmt.Sprintf("live/%s/%s/%s-%d%s", p.TenantID, sr.ID, kind, seq, ext)
	filePath := filepath.Join(api.Config.AttachmentDir, filepath.FromSlash(storageKey))
	if err := os.MkdirAll(filepath.Dir(filePath), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filePath, body, 0600); err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	mediaID := platform.ID()
	now := platform.Now()
	var durArg any
	if durationMS > 0 {
		durArg = durationMS
	}
	if _, err := tx.Exec(ctx, `INSERT INTO live_media(tenant_id,id,session_id,seq,kind,mime_type,size_bytes,duration_ms,storage_key,sha256,created_by,created_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		p.TenantID, mediaID, sr.ID, seq, kind, mime, int64(len(body)), durArg, storageKey, hex.EncodeToString(sum[:]), p.UserID, now); err != nil {
		_ = os.Remove(filePath)
		if strings.Contains(err.Error(), "unique") || strings.Contains(err.Error(), "duplicate") {
			return httpapi.JSON(w, http.StatusOK, map[string]any{"seq": seq, "kind": kind, "duplicate": true})
		}
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		_ = os.Remove(filePath)
		return err
	}
	s.hub.PublishMedia(p.TenantID, sr.ID, kind, int64(seq))
	return httpapi.JSON(w, http.StatusCreated, map[string]any{
		"id": mediaID, "seq": seq, "kind": kind, "size_bytes": len(body), "sha256": hex.EncodeToString(sum[:]),
	})
}

func mediaExt(kind, mime string) string {
	switch mime {
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	case "video/quicktime":
		return ".mov"
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	}
	if kind == "video" {
		return ".webm"
	}
	return ".jpg"
}
