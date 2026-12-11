package live

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

/* 观看票据：<img>/<video> 标签无法携带 Authorization 头，
 * 因此观看票据接口在校验 video:view + 直播间可见性后签发短时 HMAC 票据，
 * MJPEG/SSE/帧/分片文件接口凭票据放行（每次连接仍回查数据库确认观看资格）。 */

type ticketClaims struct {
	TenantID   string `json:"t"`
	RoomID     string `json:"r"`
	SessionID  string `json:"s"`
	UserID     string `json:"u"`
	EmployeeID string `json:"e"`
	LoginName  string `json:"n"`
	Exp        int64  `json:"exp"`
}

const ticketTTL = 2 * time.Hour

var errTicketInvalid = errors.New("票据无效或已过期")

func (s *server) issueTicket(c ticketClaims) string {
	c.Exp = time.Now().Add(ticketTTL).Unix()
	body, _ := json.Marshal(c)
	payload := base64.RawURLEncoding.EncodeToString(body)
	sig := s.sign(payload)
	return payload + "." + sig
}

func (s *server) parseTicket(token string) (ticketClaims, error) {
	var out ticketClaims
	dot := strings.LastIndex(token, ".")
	if dot <= 0 {
		return out, errTicketInvalid
	}
	payload, sig := token[:dot], token[dot+1:]
	if !hmac.Equal([]byte(sig), []byte(s.sign(payload))) {
		return out, errTicketInvalid
	}
	body, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return out, errTicketInvalid
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return out, errTicketInvalid
	}
	if out.Exp <= time.Now().Unix() || out.TenantID == "" || out.SessionID == "" {
		return out, errTicketInvalid
	}
	return out, nil
}

func (s *server) sign(payload string) string {
	mac := hmac.New(sha256.New, []byte(s.api.Config.JWTSecret))
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
