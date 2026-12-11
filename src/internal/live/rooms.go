package live

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/jackc/pgx/v5"
)

func watchersJSON(list []string) string {
	if list == nil {
		list = []string{}
	}
	b, _ := json.Marshal(dedupStrings(list))
	return string(b)
}

func (s *server) roomView(tenantID string, rm roomRow, liveSessions []sessionRow) map[string]any {
	live := []map[string]any{}
	viewers := 0
	for _, sr := range liveSessions {
		if sr.RoomID != rm.ID || sr.Status != "live" {
			continue
		}
		v := s.sessionView(tenantID, sr)
		if n, ok := v["viewer_count"].(int); ok {
			viewers += n
		}
		live = append(live, v)
	}
	return map[string]any{
		"id": rm.ID, "code": rm.Code, "name": rm.Name, "bind_org_id": rm.BindOrgID,
		"location_desc": rm.LocationDesc, "visibility": rm.Visibility, "watchers": rm.Watchers,
		"status": rm.Status, "remark": rm.Remark, "version": rm.Version, "created_at": rm.CreatedAt,
		"live_now": len(live) > 0, "live_sessions": live, "viewer_count": viewers,
	}
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

/* nextRoomCode 生成直播间编码：LIVE-{yyyyMMdd}-{房间号}-{5位流水号}。
 * 房间号 = 全厂累计建房序号（至少 3 位）；流水号 = 当日建房序号（5 位）。
 * 仅作序号统计的近似预览不会被持久化，最终编码以创建事务内生成为准（事务内持 advisory 锁串行化）。 */
func nextRoomCode(ctx context.Context, q rowQuerier, tenantID string) (string, error) {
	var total int
	if err := q.QueryRow(ctx, `SELECT COUNT(*) FROM live_room WHERE tenant_id=$1`, tenantID).Scan(&total); err != nil {
		return "", err
	}
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).UnixMicro()
	var today int
	if err := q.QueryRow(ctx, `SELECT COUNT(*) FROM live_room WHERE tenant_id=$1 AND created_at>=$2`, tenantID, dayStart).Scan(&today); err != nil {
		return "", err
	}
	return fmt.Sprintf("LIVE-%s-%03d-%05d", now.Format("20060102"), total+1, today+1), nil
}

func (s *server) registerRooms(api *httpapi.API) {
	/* 下一个直播间编码预览（仅预览：实际编码在创建时由服务端生成并防重） */
	api.Handle("GET /api/v1/live/rooms/next-code", "video:manage", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		code, err := nextRoomCode(r.Context(), s.api.DBW, p.TenantID)
		if err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"code": code})
	})
	/* 直播间列表（含各房间当前直播场次，合并内存中的观众数/主播在线状态） */
	api.Handle("GET /api/v1/live/rooms", "video:view", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		ctx := r.Context()
		rows, err := api.DBW.Query(ctx, `SELECT `+roomCols+` FROM live_room r
			WHERE r.tenant_id=$1 ORDER BY r.created_at DESC LIMIT 200`, p.TenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		rooms := []roomRow{}
		for rows.Next() {
			var rm roomRow
			var watchersJSONB []byte
			if err := rows.Scan(&rm.ID, &rm.Code, &rm.Name, &rm.BindOrgID, &rm.LocationDesc, &rm.Visibility,
				&watchersJSONB, &rm.Status, &rm.Remark, &rm.Version, &rm.CreatedAt); err != nil {
				return err
			}
			if len(watchersJSONB) > 0 {
				_ = json.Unmarshal(watchersJSONB, &rm.Watchers)
			}
			if rm.Watchers == nil {
				rm.Watchers = []string{}
			}
			rooms = append(rooms, rm)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		liveSessions, err := s.queryLiveSessions(r, p.TenantID)
		if err != nil {
			return err
		}
		items := []map[string]any{}
		for _, rm := range rooms {
			items = append(items, s.roomView(p.TenantID, rm, liveSessions))
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"items": items})
	})

	api.Handle("POST /api/v1/live/rooms", "video:manage", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		// id/code/version 仅为兼容前端整表提交而接收，编码一律由服务端自动生成（忽略客户端传入值）
		var in struct {
			ID           string   `json:"id"`
			Code         string   `json:"code"`
			Version      int64    `json:"version"`
			Name         string   `json:"name"`
			BindOrgID    string   `json:"bind_org_id"`
			LocationDesc string   `json:"location_desc"`
			Visibility   string   `json:"visibility"`
			Watchers     []string `json:"watchers"`
			Remark       string   `json:"remark"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if strings.TrimSpace(in.Name) == "" {
			return httpapi.Error(http.StatusBadRequest, "INPUT_INVALID", "直播间名称为必填项")
		}
		if in.Visibility == "" {
			in.Visibility = "public"
		}
		if in.Visibility != "public" && in.Visibility != "invite" {
			return httpapi.Error(http.StatusBadRequest, "VISIBILITY_INVALID", "可见范围仅支持公开/邀请观看")
		}
		ctx := r.Context()
		tx, err := api.DBW.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		if in.BindOrgID != "" {
			var exists int
			if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM org_unit WHERE tenant_id=$1 AND id=$2 AND status='active'`,
				p.TenantID, in.BindOrgID).Scan(&exists); err != nil || exists == 0 {
				return httpapi.Error(http.StatusBadRequest, "ORG_NOT_FOUND", "绑定车间/产线不存在")
			}
		}
		// 串行化编码生成：同一租户并发建房时按序取号，避免编码重复
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, p.TenantID+":live_room_code"); err != nil {
			return err
		}
		code, err := nextRoomCode(ctx, tx, p.TenantID)
		if err != nil {
			return err
		}
		id := platform.ID()
		now := platform.Now()
		if _, err := tx.Exec(ctx, `INSERT INTO live_room(tenant_id,id,code,name,bind_org_id,location_desc,visibility,watchers,status,remark,
			created_at,created_by,created_node,updated_at,updated_by,updated_node,version)
			VALUES($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,''),$7,$8::jsonb,'active',NULLIF($9,''),$10,$11,$12,$10,$11,$12,1)`,
			p.TenantID, id, code, strings.TrimSpace(in.Name), in.BindOrgID, in.LocationDesc,
			in.Visibility, watchersJSON(in.Watchers), in.Remark, now, p.UserID, api.Config.NodeID); err != nil {
			if strings.Contains(err.Error(), "unique") || strings.Contains(err.Error(), "duplicate") {
				return httpapi.Error(http.StatusConflict, "DUPLICATE_ROOM_CODE", "直播间编码生成冲突，请重试")
			}
			return err
		}
		if err := httpapi.Audit(ctx, tx, p, api.Config.NodeID, "create_live_room", "live_room", id, nil,
			map[string]any{"code": code, "name": in.Name, "visibility": in.Visibility}, ""); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusCreated, map[string]any{"id": id, "code": code})
	})

	api.Handle("PATCH /api/v1/live/rooms/{id}", "video:manage", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		// id/code 兼容接收但忽略：编码建房后不可改
		var in struct {
			ID           string   `json:"id"`
			Code         string   `json:"code"`
			Name         string   `json:"name"`
			BindOrgID    string   `json:"bind_org_id"`
			LocationDesc string   `json:"location_desc"`
			Visibility   string   `json:"visibility"`
			Watchers     []string `json:"watchers"`
			Remark       string   `json:"remark"`
			Version      int64    `json:"version"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if in.Version == 0 {
			return httpapi.Error(http.StatusBadRequest, "VERSION_REQUIRED", "缺少版本号")
		}
		if in.Visibility != "" && in.Visibility != "public" && in.Visibility != "invite" {
			return httpapi.Error(http.StatusBadRequest, "VISIBILITY_INVALID", "可见范围仅支持公开/邀请观看")
		}
		ctx := r.Context()
		tx, err := api.DBW.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		now := platform.Now()
		// watchers 仅在请求显式携带时覆盖（nil=保持不变，空数组=清空邀请名单）
		args := []any{p.TenantID, r.PathValue("id"), in.Name, in.BindOrgID, in.LocationDesc, in.Remark, now, p.UserID, api.Config.NodeID}
		q := `UPDATE live_room SET name=COALESCE(NULLIF($3,''),name), bind_org_id=NULLIF($4,''),
			location_desc=NULLIF($5,''), remark=NULLIF($6,''), version=version+1,
			updated_at=$7, updated_by=$8, updated_node=$9`
		if in.Visibility != "" {
			args = append(args, in.Visibility)
			q += ", visibility=$" + itoa(len(args))
		}
		if in.Watchers != nil {
			args = append(args, watchersJSON(in.Watchers))
			q += ", watchers=$" + itoa(len(args)) + "::jsonb"
		}
		args = append(args, in.Version)
		q += " WHERE tenant_id=$1 AND id=$2 AND version=$" + itoa(len(args))
		result, err := tx.Exec(ctx, q, args...)
		if err != nil {
			return err
		}
		if result.RowsAffected() == 0 {
			return httpapi.Error(http.StatusConflict, "VERSION_CONFLICT", "记录不存在或已变更，请刷新后重试")
		}
		if err := httpapi.Audit(ctx, tx, p, api.Config.NodeID, "update_live_room", "live_room", r.PathValue("id"), nil, nil, ""); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	api.Handle("POST /api/v1/live/rooms/{id}/disable", "video:manage", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		ctx := r.Context()
		tx, err := api.DBW.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		var liveCount int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM live_session WHERE tenant_id=$1 AND room_id=$2 AND status='live'`,
			p.TenantID, r.PathValue("id")).Scan(&liveCount); err != nil {
			return err
		}
		if liveCount > 0 {
			return httpapi.Error(http.StatusConflict, "ROOM_LIVE", "直播间正在直播中，请先结束直播再停用")
		}
		now := platform.Now()
		result, err := tx.Exec(ctx, `UPDATE live_room SET status='disabled',version=version+1,updated_at=$3,updated_by=$4,updated_node=$5
			WHERE tenant_id=$1 AND id=$2 AND status<>'disabled'`, p.TenantID, r.PathValue("id"), now, p.UserID, api.Config.NodeID)
		if err != nil {
			return err
		}
		if result.RowsAffected() == 0 {
			return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "记录不存在或已停用")
		}
		if err := httpapi.Audit(ctx, tx, p, api.Config.NodeID, "disable_live_room", "live_room", r.PathValue("id"), nil, nil, ""); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"ok": true})
	})
}

func (s *server) queryLiveSessions(r *http.Request, tenantID string) ([]sessionRow, error) {
	rows, err := s.api.DBW.Query(r.Context(), `SELECT `+sessionCols+` FROM live_session
		WHERE tenant_id=$1 AND status='live' ORDER BY started_at DESC LIMIT 100`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []sessionRow{}
	for rows.Next() {
		sr, err := scanSessionRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sr)
	}
	return out, rows.Err()
}
