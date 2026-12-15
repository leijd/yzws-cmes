// Package live 生产直播模块：直播间维护、手机推流（画面帧/视频分片/照片）
// 上传到直播服务器、多名授权用户实时观看。
//
// 介质流向：手机主播以周期 JPEG 帧（低延迟预览）+ 视频分片（完整回放）
// + 照片（留存）三路 HTTP 上行到本服务；服务端内存中转画面帧、
// 文件系统保存分片与照片；观看者经 MJPEG/SSE/分片拉取查看。
// 本地不依赖外部流媒体网关（与 camera 域的 RTSP 占位票据分离）。
package live

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
)

type server struct {
	api *httpapi.API
	hub *Hub
}

func Register(api *httpapi.API) {
	s := &server{api: api, hub: NewHub()}
	s.registerRooms(api)
	s.registerSessions(api)
	s.registerPublish(api)
	s.registerStream(api)
	s.registerSRSHooks(api)
	s.registerDeleteSessions(api)
}

/* ---------- 基础助手 ---------- */

func itoa(n int) string { return strconv.Itoa(n) }

func dedupStrings(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	if len(out) > 200 {
		out = out[:200]
	}
	return out
}

type roomRow struct {
	ID           string
	Code         string
	Name         string
	BindOrgID    string
	LocationDesc string
	Visibility   string
	Watchers     []string
	Status       string
	Remark       string
	Version      int64
	CreatedAt    int64
}

const roomCols = `r.id,r.code,r.name,COALESCE(r.bind_org_id,''),COALESCE(r.location_desc,''),
	r.visibility,COALESCE(r.watchers::text,'[]')::bytea,r.status,COALESCE(r.remark,''),r.version,r.created_at`

func (s *server) queryRoom(w http.ResponseWriter, r *http.Request, tenantID, roomID string) (roomRow, error) {
	row := s.api.DBW.QueryRow(r.Context(), `SELECT `+roomCols+` FROM live_room r
		WHERE r.tenant_id=$1 AND r.id=$2`, tenantID, roomID)
	var rm roomRow
	var watchersJSON []byte
	err := row.Scan(&rm.ID, &rm.Code, &rm.Name, &rm.BindOrgID, &rm.LocationDesc, &rm.Visibility,
		&watchersJSON, &rm.Status, &rm.Remark, &rm.Version, &rm.CreatedAt)
	if err == nil && len(watchersJSON) > 0 {
		_ = json.Unmarshal(watchersJSON, &rm.Watchers)
	}
	if rm.Watchers == nil {
		rm.Watchers = []string{}
	}
	return rm, err
}

type sessionRow struct {
	ID              string
	RoomID          string
	Title           string
	BizType         string
	BizID           string
	HostUserID      string
	HostEmployeeID  string
	HostName        string
	StartedAt       int64
	EndedAt         int64
	Status          string
	EvidenceClipID  string
	Remark          string
	Version         int64
}

const sessionCols = `id,room_id,COALESCE(title,''),COALESCE(biz_type,''),COALESCE(biz_id,''),
	host_user_id,COALESCE(host_employee_id,''),COALESCE(host_name,''),started_at,COALESCE(ended_at,0),
	status,COALESCE(evidence_clip_id,''),COALESCE(remark,''),version`

func scanSessionRow(row interface {
	Scan(...any) error
}) (sessionRow, error) {
	var sr sessionRow
	err := row.Scan(&sr.ID, &sr.RoomID, &sr.Title, &sr.BizType, &sr.BizID, &sr.HostUserID,
		&sr.HostEmployeeID, &sr.HostName, &sr.StartedAt, &sr.EndedAt, &sr.Status,
		&sr.EvidenceClipID, &sr.Remark, &sr.Version)
	return sr, err
}

func (s *server) querySession(r *http.Request, tenantID, sessionID string) (sessionRow, error) {
	row := s.api.DBW.QueryRow(r.Context(), `SELECT `+sessionCols+` FROM live_session WHERE tenant_id=$1 AND id=$2`,
		tenantID, sessionID)
	return scanSessionRow(row)
}

func isHost(p auth.Principal, sr sessionRow) bool {
	if p.UserID == sr.HostUserID {
		return true
	}
	if sr.HostEmployeeID != "" && p.EmployeeID == sr.HostEmployeeID {
		return true
	}
	return p.Permissions["video:manage"]
}

func canWatch(p auth.Principal, rm roomRow, sr sessionRow) bool {
	if isHost(p, sr) || p.Permissions["video:manage"] {
		return true
	}
	if rm.Visibility != "invite" {
		return true
	}
	for _, w := range rm.Watchers {
		if w == p.UserID || (p.EmployeeID != "" && w == p.EmployeeID) {
			return true
		}
	}
	return false
}

// canWatchClaims 凭票据复查观看资格（票据签发后观看人被移除即失效）。
func canWatchClaims(c ticketClaims, rm roomRow, sr sessionRow) bool {
	if c.UserID == sr.HostUserID || (sr.HostEmployeeID != "" && c.EmployeeID == sr.HostEmployeeID) {
		return true
	}
	if rm.Visibility != "invite" {
		return true
	}
	for _, w := range rm.Watchers {
		if w == c.UserID || (c.EmployeeID != "" && w == c.EmployeeID) {
			return true
		}
	}
	return false
}

func (s *server) sessionView(tenantID string, sr sessionRow) map[string]any {
	_, _, frameAt, viewers, hostOnline, hubEnded := s.hub.Snapshot(tenantID, sr.ID)
	_ = hubEnded
	m := map[string]any{
		"id": sr.ID, "room_id": sr.RoomID, "title": sr.Title,
		"biz_type": sr.BizType, "biz_id": sr.BizID,
		"host_user_id": sr.HostUserID, "host_employee_id": sr.HostEmployeeID, "host_name": sr.HostName,
		"started_at": sr.StartedAt, "ended_at": sr.EndedAt, "status": sr.Status,
		"evidence_clip_id": sr.EvidenceClipID, "remark": sr.Remark, "version": sr.Version,
		"viewer_count": viewers, "publisher_online": sr.Status == "live" && hostOnline,
		"last_frame_at": frameAt,
	}
	// 场次占用空间（视频+照片；含该场封存证据文件），单位 MB 便于前端直接展示
	sizeBytes := s.sessionSizeBytes(tenantID, sr)
	m["size_bytes"] = sizeBytes
	m["size_mb"] = round1(sizeBytes)
	return m
}

// sessionSizeBytes 场次内容占用：live_media 记录大小 + 该场封存证据文件实际大小。
func (s *server) sessionSizeBytes(tenantID string, sr sessionRow) int64 {
	var mediaBytes int64
	_ = s.api.DB.QueryRow(context.Background(),
		`SELECT COALESCE(SUM(size_bytes),0) FROM live_media WHERE tenant_id=$1 AND session_id=$2`,
		tenantID, sr.ID).Scan(&mediaBytes)
	var evidenceBytes int64
	if sr.EvidenceClipID != "" {
		evidenceBytes = dirSize(filepath.Join(s.api.Config.AttachmentDir, "live-evidence", sr.EvidenceClipID))
	}
	return mediaBytes + evidenceBytes
}
