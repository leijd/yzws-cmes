package live

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
)

/* SRS 集成钩子：合法性完全由本服务判定（SRS 仅转发流，不做授权）。
 * - 推流地址由场次创建接口签发（含 HMAC token，2 小时）；
 * - on_publish 验票且必须是场次主播、场次仍在直播；
 * - on_play 验票且通过直播间可见性复查（邀请名单变更即时生效）；
 * - 结束场次后把 SRS DVR 录制文件导入 live_media（移动入附件目录），回放/封存复用既有链路。 */

var srsTokenPattern = regexp.MustCompile(`(?:token|ticket)=([^&\s"']+)`)

type srsHookPayload struct {
	Action string `json:"action"`
	Client string `json:"client"`
	IP     string `json:"ip"`
	Vhost  string `json:"vhost"`
	App    string `json:"app"`
	TCUrl  string `json:"tcUrl"`
	Stream string `json:"stream"`
	Param  string `json:"param"`
}

func srsAllow(w http.ResponseWriter, allow bool, msg string) error {
	code := 0
	if !allow {
		code = 1
	}
	return httpapi.JSON(w, http.StatusOK, map[string]any{"code": code, "msg": msg})
}

func (s *server) registerSRSHooks(api *httpapi.API) {
	// SRS 无登录态，钩子走 Public；授权由票据校验完成（见 handleSRSHook）。
	for kind, path := range map[string]string{
		"publish":   "POST /api/v1/live/srs/hooks/publish",
		"unpublish": "POST /api/v1/live/srs/hooks/unpublish",
		"play":      "POST /api/v1/live/srs/hooks/play",
		"stop":      "POST /api/v1/live/srs/hooks/stop",
	} {
		kind := kind
		api.Public(path, func(w http.ResponseWriter, r *http.Request) error {
			var in srsHookPayload
			// SRS 载荷含 server_id/client_id 等额外字段：钩子解码必须宽容（不用严格模式的 httpapi.Decode）
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
				return srsAllow(w, false, "bad payload")
			}
			return s.handleSRSHook(w, r, kind, in)
		})
	}
}

func (s *server) handleSRSHook(w http.ResponseWriter, r *http.Request, kind string, in srsHookPayload) error {
	tokenText := in.Param + " " + in.TCUrl
	m := srsTokenPattern.FindStringSubmatch(tokenText)
	if len(m) < 2 {
		log.Printf("live srs hook %s deny(stream=%s): missing token", kind, in.Stream)
		return srsAllow(w, false, "missing token")
	}
	claims, err := s.parseTicket(m[1])
	if err != nil || claims.SessionID != in.Stream {
		log.Printf("live srs hook %s deny(stream=%s): invalid ticket", kind, in.Stream)
		return srsAllow(w, false, "invalid ticket")
	}
	sr, err := s.querySession(r, claims.TenantID, in.Stream)
	if err != nil {
		log.Printf("live srs hook %s deny(stream=%s): session lookup %v", kind, in.Stream, err)
		return srsAllow(w, false, "session not found")
	}
	rm, err := s.queryRoom(w, r, claims.TenantID, sr.RoomID)
	if err != nil {
		log.Printf("live srs hook %s deny(stream=%s): room lookup %v", kind, in.Stream, err)
		return srsAllow(w, false, "room not found")
	}
	switch kind {
	case "publish":
		isHostClaims := claims.UserID == sr.HostUserID || (sr.HostEmployeeID != "" && claims.EmployeeID == sr.HostEmployeeID)
		if sr.Status != "live" || !isHostClaims {
			log.Printf("live srs hook publish deny(stream=%s): status=%s hostUser=%s claimUser=%s", in.Stream, sr.Status, sr.HostUserID, claims.UserID)
			return srsAllow(w, false, "not live host")
		}
		log.Printf("live srs hook publish allow(stream=%s)", in.Stream)
		s.hub.SetRTMPOnline(claims.TenantID, in.Stream, true)
		return srsAllow(w, true, "")
	case "unpublish":
		log.Printf("live srs hook unpublish(stream=%s)", in.Stream)
		s.hub.SetRTMPOnline(claims.TenantID, in.Stream, false)
		return srsAllow(w, true, "")
	case "play":
		if !canWatchClaims(claims, rm, sr) {
			log.Printf("live srs hook play deny(stream=%s): user=%s not in room audience", in.Stream, claims.UserID)
			return srsAllow(w, false, "forbidden")
		}
		log.Printf("live srs hook play allow(stream=%s user=%s)", in.Stream, claims.UserID)
		return srsAllow(w, true, "")
	default: // stop 等通知类回调不做授权决定
		return srsAllow(w, true, "")
	}
}

// rtmpPublishURL 拼推流地址（主播）与 RTMP 播放地址（观看端）；未配置推流服务器时返回空串。
// LiveRTMPServer 支持逗号分隔多个候选（如 "IP:1935,IP:18443,IP:19350"），用于运营商封锁 1935 时切换。
func (s *server) rtmpServers() []string {
	raw := strings.TrimSpace(s.api.Config.LiveRTMPServer)
	if raw == "" {
		return nil
	}
	out := []string{}
	for _, part := range strings.Split(raw, ",") {
		if v := strings.TrimSpace(part); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func (s *server) rtmpPublishURL(sr sessionRow, token string) string {
	if token == "" {
		return ""
	}
	servers := s.rtmpServers()
	if len(servers) == 0 {
		return ""
	}
	return fmt.Sprintf("rtmp://%s/live/%s?token=%s", servers[0], sr.ID, token)
}

// rtmpPublishURLs 全部候选推流地址（客户端按序尝试，首个成功即用）。
func (s *server) rtmpPublishURLs(sr sessionRow, token string) []string {
	urls := []string{}
	if token == "" {
		return urls
	}
	for _, srv := range s.rtmpServers() {
		urls = append(urls, fmt.Sprintf("rtmp://%s/live/%s?token=%s", srv, sr.ID, token))
	}
	return urls
}

func (s *server) rtmpPlayURL(sr sessionRow, token string) string {
	if token == "" {
		return ""
	}
	servers := s.rtmpServers()
	if len(servers) == 0 {
		return ""
	}
	return fmt.Sprintf("rtmp://%s/live/%s?token=%s", servers[0], sr.ID, token)
}

/* importSRSRecordings 把 SRS DVR 生成的 mp4 文件移动到附件目录并登记为 live_media 视频分片。
 * 源文件在落库成功后删除，避免录制目录与附件目录双份占用磁盘。 */
func (s *server) importSRSRecordings(r *http.Request, p auth.Principal, sr sessionRow) {
	dir := s.api.Config.LiveRecordingDir
	if dir == "" || sr.ID == "" {
		return
	}
	seen := map[string]bool{}
	files := []string{}
	for _, pat := range []string{filepath.Join(dir, "live", sr.ID+"*.mp4"), filepath.Join(dir, sr.ID+"*.mp4")} {
		matches, _ := filepath.Glob(pat)
		for _, f := range matches {
			if !seen[f] {
				seen[f] = true
				files = append(files, f)
			}
		}
	}
	if len(files) == 0 {
		return
	}
	sort.Slice(files, func(i, j int) bool {
		ai, _ := os.Stat(files[i])
		aj, _ := os.Stat(files[j])
		if ai == nil || aj == nil {
			return files[i] < files[j]
		}
		return ai.ModTime().Before(aj.ModTime())
	})
	ctx := r.Context()
	// 计算哈希并按已有记录去重（重复结束调用不重复导入）
	type pending struct {
		src  string
		hash string
		size int64
	}
	todo := []pending{}
	for _, f := range files {
		h, size, err := fileHash(f)
		if err != nil || size == 0 {
			continue
		}
		var exists int
		if err := s.api.DBW.QueryRow(ctx, `SELECT COUNT(*) FROM live_media WHERE tenant_id=$1 AND session_id=$2 AND sha256=$3`,
			p.TenantID, sr.ID, h).Scan(&exists); err != nil {
			log.Printf("live recording import dedup query failed session=%s: %v", sr.ID, err)
			continue
		}
		if exists == 0 {
			todo = append(todo, pending{src: f, hash: h, size: size})
		}
	}
	if len(todo) == 0 {
		return
	}
	var maxSeq int
	_ = s.api.DBW.QueryRow(ctx, `SELECT COALESCE(MAX(seq),0) FROM live_media WHERE tenant_id=$1 AND session_id=$2 AND kind='video'`,
		p.TenantID, sr.ID).Scan(&maxSeq)

	tx, err := s.api.DBW.Begin(ctx)
	if err != nil {
		log.Printf("live recording import begin failed session=%s: %v", sr.ID, err)
		return
	}
	defer tx.Rollback(ctx)
	moved := []struct{ src, dst string }{}
	for _, t := range todo {
		maxSeq++
		storageKey := fmt.Sprintf("live/%s/%s/video-%d.mp4", p.TenantID, sr.ID, maxSeq)
		dst := filepath.Join(s.api.Config.AttachmentDir, filepath.FromSlash(storageKey))
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			log.Printf("live recording import mkdir failed session=%s: %v", sr.ID, err)
			return
		}
		if err := moveFile(t.src, dst); err != nil {
			log.Printf("live recording import move failed session=%s file=%s: %v", sr.ID, t.src, err)
			return
		}
		moved = append(moved, struct{ src, dst string }{t.src, dst})
		if _, err := tx.Exec(ctx, `INSERT INTO live_media(tenant_id,id,session_id,seq,kind,mime_type,size_bytes,storage_key,sha256,created_by,created_at)
			VALUES($1,$2,$3,$4,'video','video/mp4',$5,$6,$7,$8,$9)`,
			p.TenantID, platform.ID(), sr.ID, maxSeq, t.size, storageKey, t.hash, p.UserID, platform.Now()); err != nil {
			log.Printf("live recording import insert failed session=%s: %v", sr.ID, err)
			for _, m := range moved {
				_ = os.Rename(m.dst, m.src)
			}
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		log.Printf("live recording import commit failed session=%s: %v", sr.ID, err)
		for _, m := range moved {
			_ = os.Rename(m.dst, m.src)
		}
		return
	}
	log.Printf("live recording import ok session=%s files=%d", sr.ID, len(todo))
}

func fileHash(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return os.Remove(src)
}
