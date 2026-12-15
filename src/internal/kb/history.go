package kb

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/jackc/pgx/v5"
)

const (
	maxHistoryMessages  = 100
	maxHistoryBodyBytes = 4 << 20
)

// decodeHistory 校验并规范化聊天记录保存请求：只保留最后 maxHistoryMessages 条，
// 每条必须是 JSON 对象；返回规范化后的 JSON 数组文本（可直接写入 JSONB）。
func decodeHistory(w http.ResponseWriter, r *http.Request) (string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxHistoryBodyBytes)
	var in struct {
		Messages json.RawMessage `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return "", httpapi.Error(http.StatusBadRequest, "INVALID_ARGUMENT", "请求体不是有效的 JSON")
	}
	raw := bytes.TrimSpace(in.Messages)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		raw = []byte("[]")
	}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return "", httpapi.Error(http.StatusBadRequest, "INVALID_ARGUMENT", "messages 必须是数组")
	}
	for _, item := range list {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(item, &obj); err != nil || obj == nil {
			return "", httpapi.Error(http.StatusBadRequest, "INVALID_ARGUMENT", "messages 的每一项必须是对象")
		}
	}
	if len(list) > maxHistoryMessages {
		list = list[len(list)-maxHistoryMessages:]
	}
	if list == nil {
		list = []json.RawMessage{}
	}
	out, err := json.Marshal(list)
	if err != nil {
		return "", httpapi.Error(http.StatusBadRequest, "INVALID_ARGUMENT", "messages 序列化失败")
	}
	return string(out), nil
}

func (s *server) doGetHistory(w http.ResponseWriter, r *http.Request, scope, tenantID, userID string) error {
	var raw []byte
	var updatedAt int64
	err := s.api.DBW.QueryRow(r.Context(),
		`SELECT messages::text, updated_at FROM kb_chat_history WHERE scope=$1 AND tenant_id=$2 AND user_id=$3`,
		scope, tenantID, userID).Scan(&raw, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.JSON(w, http.StatusOK, map[string]any{"messages": []any{}, "updated_at": int64(0)})
	}
	if err != nil {
		return err
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil || list == nil {
		list = []json.RawMessage{}
	}
	return httpapi.JSON(w, http.StatusOK, map[string]any{"messages": list, "updated_at": updatedAt})
}

func (s *server) doPutHistory(w http.ResponseWriter, r *http.Request, scope, tenantID, userID string) error {
	body, err := decodeHistory(w, r)
	if err != nil {
		return err
	}
	now := platform.Now()
	_, err = s.api.DBW.Exec(r.Context(),
		`INSERT INTO kb_chat_history(scope, tenant_id, user_id, messages, updated_at)
		 VALUES($1,$2,$3,$4::jsonb,$5)
		 ON CONFLICT (scope, tenant_id, user_id) DO UPDATE
		 SET messages=EXCLUDED.messages, updated_at=EXCLUDED.updated_at`,
		scope, tenantID, userID, body, now)
	if err != nil {
		return err
	}
	return httpapi.JSON(w, http.StatusOK, map[string]any{"ok": true, "updated_at": now})
}

// 租户端：记录只按「当前租户 + 当前登录用户」读写，客户端不能指定归属人。
func (s *server) historyTenantGet(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	return s.doGetHistory(w, r, "tenant", p.TenantID, p.UserID)
}

func (s *server) historyTenantPut(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	return s.doPutHistory(w, r, "tenant", p.TenantID, p.UserID)
}

// 平台端：按平台管理员保存，与租户端记录互不可见。
func (s *server) historyPlatformGet(w http.ResponseWriter, r *http.Request, p auth.PlatformPrincipal) error {
	return s.doGetHistory(w, r, "platform", "", p.AdminID)
}

func (s *server) historyPlatformPut(w http.ResponseWriter, r *http.Request, p auth.PlatformPrincipal) error {
	return s.doPutHistory(w, r, "platform", "", p.AdminID)
}
