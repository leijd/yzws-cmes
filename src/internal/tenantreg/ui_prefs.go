package tenantreg

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"clothp/internal/auth"
	"clothp/internal/dualwrite"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/jackc/pgx/v5"
)

/* 系统设置（本厂界面外观）：弹出窗口边框透明度与边框模糊因子。
 * - 读取：本厂任意登录用户可读，保证全厂弹出的对话框外框一致；
 * - 写入：仅租户管理员（tenant_admin）或具备 settings:write 的账号可改；
 * - 存储：tenant_portal.ui_prefs JSONB：
 *     modal_border_transparency  边框透明度 0-100（0 完全不透明、100 完全透明），默认 38；
 *     modal_border_blur_factor   边框模糊因子（%）：100 = 平台默认的磨砂/光晕模糊，0 = 完全清晰，
 *                                可放大到 300；同时作用于弹窗玻璃边框的磨砂模糊与白色光晕。 */

const (
	modalBorderTransparencyDefault = 38
	modalBorderBlurFactorDefault   = 100
)

/* 边框透明度（%）与模糊因子（%）合法区间；越界一律拒绝，避免写入脏值影响全厂界面 */
func validModalBorderTransparency(v int) bool { return v >= 0 && v <= 100 }
func validModalBorderBlurFactor(v int) bool   { return v >= 0 && v <= 300 }

/* parsePrefInt 从 JSONB 文本取值；空值或非法值回退默认 */
func parsePrefInt(raw string, def int, valid func(int) bool) int {
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || !valid(n) {
		return def
	}
	return n
}

func registerTenantUIPrefs(api *httpapi.API) {
	/* 读取本厂界面偏好：所有登录用户可用（非 settings:read 权限，普通员工也要能拿到） */
	api.Handle("GET /api/v1/tenant-ui/prefs", "", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		isAdmin, err := isTenantAdmin(r, api, p)
		if err != nil {
			return err
		}
		var rawTransparency, rawBlurFactor string
		err = api.DBW.QueryRow(r.Context(), `SELECT COALESCE(ui_prefs->>'modal_border_transparency',''), COALESCE(ui_prefs->>'modal_border_blur_factor','') FROM tenant_portal WHERE tenant_id=$1`, p.TenantID).
			Scan(&rawTransparency, &rawBlurFactor)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		transparency := parsePrefInt(rawTransparency, modalBorderTransparencyDefault, validModalBorderTransparency)
		blurFactor := parsePrefInt(rawBlurFactor, modalBorderBlurFactorDefault, validModalBorderBlurFactor)
		return httpapi.JSON(w, http.StatusOK, map[string]any{
			"modal_border_transparency": transparency,
			"modal_border_blur_factor":  blurFactor,
			"can_edit":                  isAdmin || p.Permissions["settings:write"],
		})
	})

	/* 修改本厂界面偏好：租户管理员专属（settings:write 作为兼容放行）；
	 * 透明度与模糊因子可分别提交，只更新提交了的项。 */
	api.Handle("PUT /api/v1/tenant-ui/prefs", "", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		isAdmin, err := isTenantAdmin(r, api, p)
		if err != nil {
			return err
		}
		if !isAdmin && !p.Permissions["settings:write"] {
			return httpapi.Error(http.StatusForbidden, "FORBIDDEN", "仅租户管理员可修改本厂系统设置")
		}
		var in struct {
			ModalBorderTransparency *int   `json:"modal_border_transparency"`
			ModalBorderBlurFactor   *int   `json:"modal_border_blur_factor"`
			Reason                  string `json:"reason"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if in.ModalBorderTransparency == nil && in.ModalBorderBlurFactor == nil {
			return httpapi.Error(http.StatusBadRequest, "VALIDATION_ERROR", "缺少弹出窗口边框设置")
		}
		prefs := map[string]any{}
		result := map[string]any{}
		if in.ModalBorderTransparency != nil {
			if !validModalBorderTransparency(*in.ModalBorderTransparency) {
				return httpapi.Error(http.StatusBadRequest, "VALIDATION_ERROR", "弹出窗口边框透明度必须在 0~100 之间")
			}
			prefs["modal_border_transparency"] = *in.ModalBorderTransparency
			result["modal_border_transparency"] = *in.ModalBorderTransparency
		}
		if in.ModalBorderBlurFactor != nil {
			if !validModalBorderBlurFactor(*in.ModalBorderBlurFactor) {
				return httpapi.Error(http.StatusBadRequest, "VALIDATION_ERROR", "弹出窗口边框模糊因子必须在 0~300 之间")
			}
			prefs["modal_border_blur_factor"] = *in.ModalBorderBlurFactor
			result["modal_border_blur_factor"] = *in.ModalBorderBlurFactor
		}
		body, _ := json.Marshal(prefs)
		/* tenant_portal 行可能尚不存在（未维护门户内容的厂）：插入只带本次偏好，其它列走默认值；
		 * 已存在时用 JSONB 合并，避免覆盖门户内容或其它界面偏好。 */
		sql := `INSERT INTO tenant_portal(tenant_id,ui_prefs,updated_at,updated_by,version)
			VALUES($1,$2::JSONB,$3,$4,1)
			ON CONFLICT(tenant_id) DO UPDATE SET
			ui_prefs=COALESCE(tenant_portal.ui_prefs,'{}'::JSONB) || $2::JSONB,
			updated_at=$3,updated_by=$4,version=tenant_portal.version+1`
		if canDualWrite(api) {
			tx, err := api.Writer.Begin(r.Context(), p.TenantID)
			if err != nil {
				return err
			}
			defer tx.Rollback(r.Context())
			tx.MarkAggregate("tenant_portal", p.TenantID)
			if err := dualwrite.ExecBoth(r.Context(), tx, sql, p.TenantID, body, platform.Now(), p.UserID); err != nil {
				return err
			}
			if err := tx.Commit(r.Context()); err != nil {
				return err
			}
		} else {
			if _, err := api.DBW.Exec(r.Context(), sql, p.TenantID, body, platform.Now(), p.UserID); err != nil {
				return err
			}
		}
		result["message"] = "系统设置已保存，弹出窗口下次打开即生效"
		return httpapi.JSON(w, http.StatusOK, result)
	})
}
