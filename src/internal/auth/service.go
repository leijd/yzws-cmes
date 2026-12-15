package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"clothp/internal/dualwrite"
	"clothp/internal/platform"
	"clothp/internal/seccrypto"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/argon2"
)

var ErrUnauthenticated = errors.New("unauthenticated")
var ErrInvalidCredentials = errors.New("invalid credentials")
var ErrForbidden = errors.New("forbidden")

/* defaultAccessTokenCheckTTL 访问令牌活跃检测窗口：默认每 30 分钟检测一次，
 * 窗口内有过用户操作（点击、打开页面、按钮等）则保持登录并续期；超过窗口无操作才注销会话。 */
const defaultAccessTokenCheckTTL = 30 * time.Minute

type Principal struct {
	TenantID               string
	UserID                 string
	EmployeeID             string
	LoginName              string
	SessionID              string
	PasswordChangeRequired bool
	Permissions            map[string]bool
	/* ClientType 会话终端（pc/mobile，设计 5.6.1）；工人账号仅允许 mobile */
	ClientType string
	/* ClientScope 账号允许的终端范围（all/pc/mobile，设计 4.7）：每个请求都校验，防手机会话访问 PC API */
	ClientScope string
	/* RenewedAccessToken 访问令牌过期但检测窗口内有操作时签发的新令牌（响应头 X-Access-Token 下发给前端替换） */
	RenewedAccessToken string
}

type Service struct {
	db                      *pgxpool.Pool
	dbw                     *dualwrite.PgxDB
	secret                  []byte
	nodeID                  string
	accessTokenTTL          time.Duration
	accessTokenExtensionTTL time.Duration
	accessTokenCheckTTL     time.Duration
	offlineSessionTTL       time.Duration
}

type claims struct {
	TenantID   string `json:"tenant_id"`
	UserID     string `json:"user_id"`
	SessionID  string `json:"session_id"`
	ClientType string `json:"client_type,omitempty"`
	Platform   bool   `json:"platform,omitempty"`
	jwt.RegisteredClaims
}

type LoginInput struct {
	TenantCode string `json:"tenant_code"`
	LoginName  string `json:"login_name"`
	Password   string `json:"password"`
	NodeID     string `json:"node_id"`
}

func NewService(db *pgxpool.Pool, secret, nodeID string, accessTokenTTL, offlineSessionTTL time.Duration) *Service {
	return NewServiceWithExtension(db, secret, nodeID, accessTokenTTL, offlineSessionTTL, 30*time.Minute, defaultAccessTokenCheckTTL)
}

/* NewServiceWithExtension 支持配置访问令牌过期检测到活跃操作时的延长期限与检测间隔（默认均为 30 分钟）。 */
func NewServiceWithExtension(db *pgxpool.Pool, secret, nodeID string, accessTokenTTL, offlineSessionTTL, accessTokenExtensionTTL, accessTokenCheckTTL time.Duration) *Service {
	if accessTokenExtensionTTL <= 0 {
		accessTokenExtensionTTL = 30 * time.Minute
	}
	if accessTokenCheckTTL <= 0 {
		accessTokenCheckTTL = defaultAccessTokenCheckTTL
	}
	return &Service{db: db, dbw: dualwrite.NewPgxDB(db, nil), secret: []byte(secret), nodeID: nodeID,
		accessTokenTTL: accessTokenTTL, offlineSessionTTL: offlineSessionTTL,
		accessTokenExtensionTTL: accessTokenExtensionTTL, accessTokenCheckTTL: accessTokenCheckTTL}
}

func (s *Service) SetDualWrite(writer *dualwrite.Writer) { s.dbw.SetWriter(writer) }

func (s *Service) Bootstrap(ctx context.Context, adminPassword string) error {
	var count int
	if err := s.db.QueryRow(ctx, "SELECT COUNT(*) FROM tenant").Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	// 平台控制面已初始化时不再自动创建默认租户：租户统一由平台管理员注册，
	// 否则清空租户数据后每次启动都会重新生成 DEFAULT 租户。
	var platformAdmins int
	if err := s.db.QueryRow(ctx, "SELECT COUNT(*) FROM platform_admin").Scan(&platformAdmins); err != nil {
		return err
	}
	if platformAdmins > 0 {
		log.Printf("bootstrap: platform admin initialized, skip default tenant seeding")
		return nil
	}
	tx, err := s.dbw.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := s.SeedTenant(ctx, tx, TenantSeed{Code: "DEFAULT", AdminLoginName: "admin", Name: "默认工厂", AdminPassword: adminPassword}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Service) Login(ctx context.Context, input LoginInput) (map[string]any, error) {
	var tenantID, userID, employeeID, verifier, status string
	var tenantStatus string
	err := s.db.QueryRow(ctx, `SELECT t.id,t.status,u.id,u.employee_id,u.password_verifier,u.status
		FROM tenant t JOIN user_account u ON u.tenant_id=t.id WHERE t.code=$1 AND u.login_name=$2`,
		input.TenantCode, input.LoginName).Scan(&tenantID, &tenantStatus, &userID, &employeeID, &verifier, &status)
	if err != nil || tenantStatus != "active" || status != "active" || !verifyPassword(verifier, input.Password) {
		return nil, ErrInvalidCredentials
	}
	return s.issueTokens(ctx, tenantID, userID, employeeID, input.NodeID, "", "pc")
}

/** 手机号 + 制衣厂登录（短信验证通过后凭一次性 ticket 换取真实会话）：一个手机号可在多个厂各绑定员工账号。
 * 匹配规则：员工档案手机号（e.phone），或该厂「制衣厂信息」登记的注册联系电话（t.contact_phone，限厂管理员账号）。
 * 短信验证码是恒开的基础验证；只有账号开通了「密码验证」时才额外校验密码，首次登录不再需要初始密码。 */
func (s *Service) LoginByPhone(ctx context.Context, phone, tenantCode, password, nodeID string, crypto *seccrypto.Service) (map[string]any, error) {
	phone = strings.TrimSpace(phone)
	/* 短信登录同样写 auth_login_log（设计 4.9）：成功与各类失败都留痕，便于安全统计与排查 */
	attempt := &loginLogAttempt{
		Method: "phone_sms", ClientType: "mobile", RequestID: "req-" + platform.ID(),
	}
	if phone != "" {
		attempt.IdentifierMasked = maskIdentifier(phone)
		attempt.IdentifierHash = identifierHMAC(ctx, crypto, phone)
	}
	fail := func(code, reason string, err error) (map[string]any, error) {
		attempt.Result, attempt.FailureCode, attempt.FailureReason = "failure", code, reason
		s.writeLoginLog(ctx, attempt)
		return nil, err
	}
	account, err := s.lookupPhoneAccount(ctx, []string{phone}, tenantCode, crypto)
	if err != nil {
		return fail("ACCOUNT_NOT_FOUND", "该手机号在此制衣厂没有绑定账号", err)
	}
	/* 验证方式按账号配置，不再按「首次登录 / 是否管理员」硬编码。 */
	if LoadAuthMethods(ctx, s.db, account.tenantID, account.userID).Password {
		if strings.TrimSpace(password) == "" {
			return fail("PASSWORD_REQUIRED", "该账号已开通密码验证，请补充密码", ErrPasswordRequired)
		}
		if !verifyPassword(account.verifier, password) {
			return fail("INVALID_PASSWORD", "密码错误", ErrInvalidCredentials)
		}
	}
	/* 短信验证通过后不再强制改密（后续仅凭验证码登录，除非开通了密码验证）。 */
	if _, err := s.dbw.Exec(ctx, `UPDATE user_account SET password_change_required=FALSE
		WHERE tenant_id=$1 AND id=$2`, account.tenantID, account.userID); err != nil {
		return fail("INTERNAL_ERROR", "更新账号状态失败", err)
	}
	result, err := s.issueTokens(ctx, account.tenantID, account.userID, account.employeeID, nodeID, phone, "mobile")
	if err != nil {
		return fail("INTERNAL_ERROR", "签发会话失败", err)
	}
	attempt.Result = "success"
	attempt.TenantID = &account.tenantID
	attempt.UserID = &account.userID
	if session, ok := result["session"].(map[string]any); ok {
		if sid, ok2 := session["id"].(string); ok2 {
			attempt.SessionID = &sid
		}
	}
	s.writeLoginLog(ctx, attempt)
	return result, nil
}

type phoneAccount struct {
	tenantID, userID, employeeID, verifier string
	lastLogin                              *int64
	isAdmin                                bool
}

/** 按手机号定位某制衣厂下可登录的账号：优先员工档案手机号，其次厂联系电话对应的管理员账号。
 * crypto 非 nil（密文库读模式）时手机号列已是 enc:v1 密文，必须按盲索引 phone_hash 匹配
 * （哈希按租户密钥计算，先定位租户再算哈希）；crypto 为 nil（明文库模式）用明文等值比较。 */
func (s *Service) lookupPhoneAccount(ctx context.Context, phones []string, tenantCode string, crypto *seccrypto.Service) (phoneAccount, error) {
	var account phoneAccount
	/* 盲索引（phone_hash）为主，明文等值兜底兼容历史明文行（早期写入路径未加密/未建盲索引）；
	 * 密文行等值比较自然不中，不会绕过盲索引。 */
	match := `(e.phone = ANY($2::text[]) OR (t.contact_phone = ANY($2::text[]) AND EXISTS(
			SELECT 1 FROM user_role ur JOIN role r ON r.tenant_id=ur.tenant_id AND r.id=ur.role_id
			WHERE ur.tenant_id=t.id AND ur.user_id=u.id AND r.code='tenant_admin')))`
	matchOrder := `COALESCE(e.phone = ANY($2::text[]),FALSE)`
	args := []any{tenantCode, phones, platform.Now()}
	if crypto != nil {
		var tenantID string
		if err := s.db.QueryRow(ctx, `SELECT id FROM tenant WHERE code=$1`, strings.TrimSpace(tenantCode)).Scan(&tenantID); err != nil {
			return phoneAccount{}, ErrInvalidCredentials
		}
		hashes, err := s.phoneHashes(ctx, crypto, tenantID, phones)
		if err != nil || len(hashes) == 0 {
			return phoneAccount{}, ErrInvalidCredentials
		}
		match = `(e.phone_hash = ANY($2::text[]) OR e.phone = ANY($4::text[]) OR ((t.contact_phone_hash = ANY($2::text[]) OR t.contact_phone = ANY($4::text[])) AND EXISTS(
			SELECT 1 FROM user_role ur JOIN role r ON r.tenant_id=ur.tenant_id AND r.id=ur.role_id
			WHERE ur.tenant_id=t.id AND ur.user_id=u.id AND r.code='tenant_admin')))`
		matchOrder = `COALESCE(e.phone_hash = ANY($2::text[]),FALSE)`
		args = []any{tenantCode, hashes, platform.Now(), normalizedPhones(phones)}
	}
	err := s.db.QueryRow(ctx, fmt.Sprintf(`SELECT t.id,u.id,COALESCE(u.employee_id,''),u.password_verifier,u.last_login_at,
		EXISTS(SELECT 1 FROM user_role ur JOIN role r ON r.tenant_id=ur.tenant_id AND r.id=ur.role_id
			WHERE ur.tenant_id=t.id AND ur.user_id=u.id AND r.code='tenant_admin')
		FROM tenant t
		JOIN user_account u ON u.tenant_id=t.id AND u.status='active'
		LEFT JOIN employee e ON e.tenant_id=t.id AND e.id=u.employee_id AND e.status='active'
		LEFT JOIN tenant_subscription ts ON ts.tenant_id=t.id
		WHERE t.code=$1 AND t.status='active' AND t.registration_status='approved'
		AND %s
		AND (t.customer_type<>'trial' OR (ts.status='trial' AND ts.trial_ends_at>$3))
		ORDER BY %s DESC,
		EXISTS(SELECT 1 FROM user_role ur JOIN role r ON r.tenant_id=ur.tenant_id AND r.id=ur.role_id
			WHERE ur.tenant_id=t.id AND ur.user_id=u.id AND r.code='tenant_admin') DESC,
		u.created_at ASC LIMIT 1`, match, matchOrder), args...).
		Scan(&account.tenantID, &account.userID, &account.employeeID, &account.verifier, &account.lastLogin, &account.isAdmin)
	if err != nil {
		return phoneAccount{}, ErrInvalidCredentials
	}
	return account, nil
}

/* normalizedPhones 去空格去重的明文手机号列表（密文库明文兜底比较用）。 */
func normalizedPhones(phones []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, p := range phones {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

/* phoneHashes 按租户密钥计算手机号在 employee.phone / tenant.contact_phone 两个域的盲索引值。 */
func (s *Service) phoneHashes(ctx context.Context, crypto *seccrypto.Service, tenantID string, phones []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, phone := range phones {
		phone = strings.TrimSpace(phone)
		if phone == "" || seen[phone] {
			continue
		}
		seen[phone] = true
		for _, domain := range []string{"employee.phone", "tenant.contact_phone"} {
			h, err := crypto.PhoneHash(ctx, tenantID, domain, phone)
			if err != nil {
				return nil, err
			}
			out = append(out, h)
		}
	}
	return out, nil
}

/* PhoneTenant 手机号可进入的制衣厂（员工档案手机号或该厂注册联系电话）。 */
type PhoneTenant struct {
	Code      string
	Name      string
	ShortCode string
	LoginName string
	UserName  string
}

/** 按手机号列出可进入的收费制衣厂（已审批）：员工手机号命中，或注册联系电话命中且账号为厂管理员。
 * 同一厂只返回一条，优先员工手机号匹配的账号，其次厂管理员账号；厂按注册时间倒序。
 * crypto 非 nil（密文库读模式）时按盲索引 phone_hash 逐候选厂匹配（哈希按租户密钥，
 * 无法单条 SQL；租户数量级小、仅在登录/切换厂时触发）。 */
func (s *Service) PhoneTenants(ctx context.Context, phones []string, crypto *seccrypto.Service) ([]PhoneTenant, error) {
	if len(phones) == 0 {
		return []PhoneTenant{}, nil
	}
	if crypto != nil {
		return s.phoneTenantsHashed(ctx, phones, crypto)
	}
	rows, err := s.db.Query(ctx, `SELECT t.code,t.name,t.short_code,u.login_name,COALESCE(e.name,'')
		FROM tenant t
		JOIN user_account u ON u.tenant_id=t.id AND u.status='active'
		LEFT JOIN employee e ON e.tenant_id=t.id AND e.id=u.employee_id AND e.status='active'
		WHERE (e.phone = ANY($1::text[]) OR (t.contact_phone = ANY($1::text[]) AND EXISTS(
			SELECT 1 FROM user_role ur JOIN role r ON r.tenant_id=ur.tenant_id AND r.id=ur.role_id
			WHERE ur.tenant_id=t.id AND ur.user_id=u.id AND r.code='tenant_admin')))
		AND t.status='active' AND t.registration_status='approved' AND t.customer_type<>'trial'
		ORDER BY COALESCE(e.phone = ANY($1::text[]),FALSE) DESC, t.registered_at DESC,
		EXISTS(SELECT 1 FROM user_role ur JOIN role r ON r.tenant_id=ur.tenant_id AND r.id=ur.role_id
			WHERE ur.tenant_id=t.id AND ur.user_id=u.id AND r.code='tenant_admin') DESC,
		u.created_at ASC`, phones)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]PhoneTenant, 0, 4)
	seen := map[string]bool{}
	for rows.Next() {
		var item PhoneTenant
		if err := rows.Scan(&item.Code, &item.Name, &item.ShortCode, &item.LoginName, &item.UserName); err != nil {
			return nil, err
		}
		if seen[item.Code] {
			continue
		}
		seen[item.Code] = true
		items = append(items, item)
	}
	return items, rows.Err()
}

/* phoneTenantsHashed 盲索引模式的收费厂列表：候选厂 × 手机号逐厂计算哈希匹配 phone_hash。 */
func (s *Service) phoneTenantsHashed(ctx context.Context, phones []string, crypto *seccrypto.Service) ([]PhoneTenant, error) {
	candRows, err := s.db.Query(ctx, `SELECT id,code,name,COALESCE(short_code,'') FROM tenant
		WHERE status='active' AND registration_status='approved' AND customer_type<>'trial'
		ORDER BY registered_at DESC`)
	if err != nil {
		return nil, err
	}
	type cand struct{ id, code, name, short string }
	var cands []cand
	for candRows.Next() {
		var c cand
		if err := candRows.Scan(&c.id, &c.code, &c.name, &c.short); err != nil {
			candRows.Close()
			return nil, err
		}
		cands = append(cands, c)
	}
	candRows.Close()
	if err := candRows.Err(); err != nil {
		return nil, err
	}
	hitIDs := []string{}
	allHashes := []string{}
	plainPhones := normalizedPhones(phones)
	for _, c := range cands {
		empSet := []string{}
		contactSet := []string{}
		for _, phone := range phones {
			phone = strings.TrimSpace(phone)
			if phone == "" {
				continue
			}
			if h, err := crypto.PhoneHash(ctx, c.id, "employee.phone", phone); err == nil {
				empSet = append(empSet, h)
				allHashes = append(allHashes, h)
			}
			if h, err := crypto.PhoneHash(ctx, c.id, "tenant.contact_phone", phone); err == nil {
				contactSet = append(contactSet, h)
				allHashes = append(allHashes, h)
			}
		}
		if len(empSet) == 0 && len(contactSet) == 0 {
			continue
		}
		var empHit, contactHit bool
		if len(empSet) > 0 {
			_ = s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM employee WHERE tenant_id=$1 AND status='active' AND (phone_hash=ANY($2::text[]) OR phone=ANY($3::text[])))`, c.id, empSet, plainPhones).Scan(&empHit)
		}
		if !empHit && len(contactSet) > 0 {
			_ = s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tenant WHERE id=$1 AND (contact_phone_hash=ANY($2::text[]) OR contact_phone=ANY($3::text[])))`, c.id, contactSet, plainPhones).Scan(&contactHit)
		}
		if empHit || contactHit {
			hitIDs = append(hitIDs, c.id)
		}
	}
	if len(hitIDs) == 0 {
		return []PhoneTenant{}, nil
	}
	rows, err := s.db.Query(ctx, `SELECT t.code,t.name,t.short_code,u.login_name,COALESCE(e.name,'')
		FROM tenant t
		JOIN user_account u ON u.tenant_id=t.id AND u.status='active'
		LEFT JOIN employee e ON e.tenant_id=t.id AND e.id=u.employee_id AND e.status='active'
		WHERE t.id=ANY($1::text[])
		AND (e.phone_hash=ANY($2::text[]) OR e.phone=ANY($3::text[]) OR ((t.contact_phone_hash=ANY($2::text[]) OR t.contact_phone=ANY($3::text[])) AND EXISTS(
			SELECT 1 FROM user_role ur JOIN role r ON r.tenant_id=ur.tenant_id AND r.id=ur.role_id
			WHERE ur.tenant_id=t.id AND ur.user_id=u.id AND r.code='tenant_admin')))
		ORDER BY t.registered_at DESC,
		COALESCE(e.phone_hash=ANY($2::text[]) OR e.phone=ANY($3::text[]),FALSE) DESC,
		EXISTS(SELECT 1 FROM user_role ur JOIN role r ON r.tenant_id=ur.tenant_id AND r.id=ur.role_id
			WHERE ur.tenant_id=t.id AND ur.user_id=u.id AND r.code='tenant_admin') DESC,
		u.created_at ASC`, hitIDs, allHashes, plainPhones)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]PhoneTenant, 0, 4)
	seen := map[string]bool{}
	for rows.Next() {
		var item PhoneTenant
		if err := rows.Scan(&item.Code, &item.Name, &item.ShortCode, &item.LoginName, &item.UserName); err != nil {
			return nil, err
		}
		if seen[item.Code] {
			continue
		}
		seen[item.Code] = true
		items = append(items, item)
	}
	return items, rows.Err()
}

/** 当前会话在登录时验证过的手机号（短信/微信登录时写入，切换制衣厂后仍沿用）。 */
func (s *Service) sessionLoginPhone(ctx context.Context, p Principal) string {
	var phone string
	_ = s.db.QueryRow(ctx, `SELECT COALESCE(login_phone,'') FROM auth_session WHERE tenant_id=$1 AND id=$2`,
		p.TenantID, p.SessionID).Scan(&phone)
	return strings.TrimSpace(phone)
}

/** 当前用户可用于识别名下制衣厂的手机号：优先会话验证过的登录手机号，其次员工手机号与本厂注册联系电话。
 * 登录手机号在切换制衣厂后保持不变，保证同一手机号名下的多个厂可以互相切换。
 * crypto 非 nil（密文库读模式）时读出的手机号列是 enc:v1 密文，先解密再返回。 */
func (s *Service) PrincipalPhones(ctx context.Context, p Principal, crypto *seccrypto.Service) ([]string, error) {
	if phone := s.sessionLoginPhone(ctx, p); phone != "" {
		return []string{phone}, nil
	}
	var employeePhone, contactPhone string
	err := s.db.QueryRow(ctx, `SELECT COALESCE(e.phone,''),COALESCE(t.contact_phone,'')
		FROM tenant t
		LEFT JOIN user_account u ON u.tenant_id=t.id AND u.id=$2
		LEFT JOIN employee e ON e.tenant_id=t.id AND e.id=u.employee_id
		WHERE t.id=$1`, p.TenantID, p.UserID).Scan(&employeePhone, &contactPhone)
	if err != nil {
		return nil, ErrInvalidCredentials
	}
	if crypto != nil {
		if seccrypto.IsEncrypted(employeePhone) && p.EmployeeID != "" {
			if plain, err := crypto.DecryptField(ctx, p.TenantID, "employee", p.EmployeeID, "phone", employeePhone); err == nil {
				employeePhone = plain
			} else {
				employeePhone = ""
			}
		}
		if seccrypto.IsEncrypted(contactPhone) {
			if plain, err := crypto.DecryptField(ctx, p.TenantID, "tenant", p.TenantID, "contact_phone", contactPhone); err == nil {
				contactPhone = plain
			} else {
				contactPhone = ""
			}
		}
	}
	phones := make([]string, 0, 2)
	for _, phone := range []string{employeePhone, contactPhone} {
		phone = strings.TrimSpace(phone)
		if phone == "" || (len(phones) == 1 && phones[0] == phone) {
			continue
		}
		phones = append(phones, phone)
	}
	return phones, nil
}

/** 已登录用户切换到名下另一家制衣厂门户：手机号须登记在该厂（员工手机号或注册联系电话）。
 * 手机号在短信登录时已验证，切换门户不再重复要求首次登录密码。 */
func (s *Service) SwitchTenant(ctx context.Context, p Principal, tenantCode, nodeID string, crypto *seccrypto.Service) (map[string]any, error) {
	attempt := &loginLogAttempt{Method: "tenant_switch", ClientType: "mobile", RequestID: "req-" + platform.ID()}
	fail := func(code, reason string, err error) (map[string]any, error) {
		attempt.Result, attempt.FailureCode, attempt.FailureReason = "failure", code, reason
		s.writeLoginLog(ctx, attempt)
		return nil, err
	}
	phones, err := s.PrincipalPhones(ctx, p, crypto)
	if err == nil && len(phones) > 0 {
		attempt.IdentifierMasked = maskIdentifier(phones[0])
		attempt.IdentifierHash = identifierHMAC(ctx, crypto, phones[0])
	}
	if err != nil || len(phones) == 0 {
		return fail("ACCOUNT_NOT_FOUND", "当前会话没有可识别手机号", ErrInvalidCredentials)
	}
	account, err := s.lookupPhoneAccount(ctx, phones, tenantCode, crypto)
	if err != nil {
		return fail("NO_TENANT_ACCESS", "该手机号在目标制衣厂没有绑定账号", err)
	}
	if _, err := s.dbw.Exec(ctx, `UPDATE user_account SET password_change_required=FALSE
		WHERE tenant_id=$1 AND id=$2`, account.tenantID, account.userID); err != nil {
		return fail("INTERNAL_ERROR", "更新账号状态失败", err)
	}
	/* 新会话沿用同一登录手机号（老会话无记录时用当前识别出的手机号），切换后仍能切回其他厂。 */
	result, err := s.issueTokens(ctx, account.tenantID, account.userID, account.employeeID, nodeID, phones[0], "mobile")
	if err != nil {
		return fail("INTERNAL_ERROR", "签发会话失败", err)
	}
	attempt.Result = "success"
	attempt.TenantID = &account.tenantID
	attempt.UserID = &account.userID
	if session, ok := result["session"].(map[string]any); ok {
		if sid, ok2 := session["id"].(string); ok2 {
			attempt.SessionID = &sid
		}
	}
	s.writeLoginLog(ctx, attempt)
	return result, nil
}

func (s *Service) issueTokens(ctx context.Context, tenantID, userID, employeeID, nodeID, loginPhone, clientType string) (map[string]any, error) {
	if clientType == "" {
		clientType = "pc"
	}
	if nodeID == "" {
		nodeID = s.nodeID
	}
	sessionID := platform.ID()
	refreshToken := platform.Token(48)
	expiresAt := time.Now().Add(s.accessTokenTTL)
	offlineExpiresAt := time.Now().Add(s.offlineSessionTTL)
	_, err := s.dbw.Exec(ctx, `INSERT INTO auth_session(tenant_id,id,user_id,node_id,refresh_token_hash,expires_at,offline_expires_at,created_at,login_phone,last_active_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,''),$8)`, tenantID, sessionID, userID, nodeID, platform.Hash([]byte(refreshToken)),
		expiresAt.UnixMicro(), offlineExpiresAt.UnixMicro(), platform.Now(), strings.TrimSpace(loginPhone))
	if err != nil {
		return nil, err
	}
	accessToken, err := s.accessToken(tenantID, userID, sessionID, clientType, expiresAt)
	if err != nil {
		return nil, err
	}
	principal, err := s.loadPrincipal(ctx, tenantID, userID, sessionID)
	if err != nil {
		return nil, err
	}
	principal.ClientType = clientType
	_, _ = s.dbw.Exec(ctx, "UPDATE user_account SET last_login_at=$1 WHERE tenant_id=$2 AND id=$3", platform.Now(), tenantID, userID)
	permissions := make([]string, 0, len(principal.Permissions))
	for permission := range principal.Permissions {
		permissions = append(permissions, permission)
	}
	/* 登录后进入制衣厂门户：带上厂编码/名称/版本类型（体验用户=trial，注册用户=paid） */
	var tenantCode, tenantName, customerType, contactPhone string
	var trialEnds *int64
	_ = s.db.QueryRow(ctx, `SELECT t.code,t.name,t.customer_type,ts.trial_ends_at,COALESCE(t.contact_phone,'')
		FROM tenant t LEFT JOIN tenant_subscription ts ON ts.tenant_id=t.id AND ts.customer_type='trial'
		WHERE t.id=$1`, tenantID).Scan(&tenantCode, &tenantName, &customerType, &trialEnds, &contactPhone)
	contactPhone = strings.TrimSpace(contactPhone)
	edition := "paid"
	if customerType == "trial" {
		edition = "trial"
	}
	/* 旧数据租户的注册信息里没有手机号（一直用账号密码登录）：厂管理员登录后先补录，再进入工作台。
	 * 普通员工账号不强制，避免影响车间日常使用。 */
	needContactPhone := false
	if contactPhone == "" {
		if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM user_role ur JOIN role r ON r.tenant_id=ur.tenant_id AND r.id=ur.role_id
			WHERE ur.tenant_id=$1 AND ur.user_id=$2 AND r.code='tenant_admin')`, tenantID, userID).Scan(&needContactPhone); err != nil {
			needContactPhone = false
		}
	}
	return map[string]any{
		"access_token": accessToken, "refresh_token": refreshToken, "expires_at": expiresAt.UnixMicro(),
		"user":        map[string]any{"id": userID, "employee_id": employeeID, "tenant_id": tenantID},
		"tenant":      map[string]any{"code": tenantCode, "name": tenantName, "edition": edition, "trial_ends_at": trialEnds, "contact_phone": contactPhone},
		"permissions": permissions, "session": map[string]any{"id": sessionID, "offline_expires_at": offlineExpiresAt.UnixMicro()},
		"password_change_required": principal.PasswordChangeRequired,
		"need_contact_phone":       needContactPhone,
	}, nil
}

func (s *Service) accessToken(tenantID, userID, sessionID, clientType string, expiresAt time.Time) (string, error) {
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		TenantID: tenantID, UserID: userID, SessionID: sessionID, ClientType: clientType,
		RegisteredClaims: jwt.RegisteredClaims{ID: platform.ID(), Issuer: "clothp", ExpiresAt: jwt.NewNumericDate(expiresAt), IssuedAt: jwt.NewNumericDate(time.Now())},
	})
	return token.SignedString(s.secret)
}

/* countsAsActivity 后台定时轮询不算用户操作；显式活动上报由 /auth/activity 强制刷新。 */
func countsAsActivity(path string) bool {
	switch path {
	case "/api/v1/notifications", "/api/v1/workflow-badges", "/api/v1/auth/activity":
		return false
	}
	return true
}

/* touchSession 记录会话最近操作时间：5 秒内已写过则跳过，降低高频接口写放大。 */
func (s *Service) touchSession(ctx context.Context, tenantID, sessionID, userID string, now int64) {
	_, _ = s.dbw.Exec(ctx, `UPDATE auth_session SET last_active_at=$1
		WHERE tenant_id=$2 AND id=$3 AND user_id=$4 AND (last_active_at IS NULL OR last_active_at < $1 - 5000000)`,
		now, tenantID, sessionID, userID)
}

/* TouchActivity 显式用户操作上报（点击菜单/按钮、打开页面等）：强制刷新最近操作时间。 */
func (s *Service) TouchActivity(ctx context.Context, p Principal) error {
	_, err := s.dbw.Exec(ctx, `UPDATE auth_session SET last_active_at=$1 WHERE tenant_id=$2 AND id=$3 AND user_id=$4`,
		platform.Now(), p.TenantID, p.SessionID, p.UserID)
	return err
}

func (s *Service) AuthenticateRequest(r *http.Request) (Principal, error) {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") {
		return Principal{}, ErrUnauthenticated
	}
	token, err := jwt.ParseWithClaims(strings.TrimPrefix(header, "Bearer "), &claims{}, func(token *jwt.Token) (any, error) {
		if token.Method != jwt.SigningMethodHS256 {
			return nil, ErrUnauthenticated
		}
		return s.secret, nil
	})
	tokenExpired := false
	if err != nil {
		/* 访问令牌到固定有效期时先不直接判失效：由下面的会话最近操作时间决定是否续期/换发 */
		if !errors.Is(err, jwt.ErrTokenExpired) || token == nil {
			return Principal{}, ErrUnauthenticated
		}
		tokenExpired = true
	}
	claims, ok := token.Claims.(*claims)
	if !ok || claims.Platform {
		return Principal{}, ErrUnauthenticated
	}
	var revokedAt *int64
	var lastActive int64
	err = s.db.QueryRow(r.Context(), `SELECT revoked_at, COALESCE(last_active_at,0) FROM auth_session WHERE tenant_id=$1 AND id=$2 AND user_id=$3`,
		claims.TenantID, claims.SessionID, claims.UserID).Scan(&revokedAt, &lastActive)
	if err != nil || revokedAt != nil {
		return Principal{}, ErrUnauthenticated
	}
	now := platform.Now()
	if lastActive <= 0 {
		lastActive = now
	}
	/* 检测窗口（默认 30 分钟）内有操作：不注销，换发新访问令牌（过期期限延长可配置时长）；
	 * 超过窗口无操作：吊销会话要求重新登录。 */
	if now-lastActive > s.accessTokenCheckTTL.Microseconds() {
		_, _ = s.dbw.Exec(r.Context(), `UPDATE auth_session SET revoked_at=$1,reason='idle_timeout'
			WHERE tenant_id=$2 AND id=$3 AND revoked_at IS NULL`, now, claims.TenantID, claims.SessionID)
		return Principal{}, ErrUnauthenticated
	}
	principal, err := s.loadPrincipal(r.Context(), claims.TenantID, claims.UserID, claims.SessionID)
	if err != nil {
		return Principal{}, err
	}
	principal.ClientType = claims.ClientType
	/* 每个请求校验终端范围（设计 4.7/5.6.1）：刷新令牌沿用原终端，
	 * 工人（client_scope=mobile）不得用手机会话访问 PC API，反之 pc 账号也不得走手机端。 */
	switch principal.ClientScope {
	case "mobile":
		if principal.ClientType != "mobile" {
			return Principal{}, ErrClientForbidden
		}
	case "pc":
		if principal.ClientType != "pc" {
			return Principal{}, ErrClientForbidden
		}
	}
	/* 访问令牌已过期但检测窗口内有操作：换发新令牌并延长会话过期期限，用户保持登录原有状态 */
	if tokenExpired {
		newExpiresAt := time.Now().Add(s.accessTokenExtensionTTL)
		if renewed, err := s.accessToken(claims.TenantID, claims.UserID, claims.SessionID, claims.ClientType, newExpiresAt); err == nil {
			principal.RenewedAccessToken = renewed
			_, _ = s.dbw.Exec(r.Context(), `UPDATE auth_session SET expires_at=$1 WHERE tenant_id=$2 AND id=$3`,
				newExpiresAt.UnixMicro(), claims.TenantID, claims.SessionID)
		}
	}
	if countsAsActivity(r.URL.Path) {
		s.touchSession(r.Context(), claims.TenantID, claims.SessionID, claims.UserID, now)
	}
	return principal, nil
}

func (s *Service) loadPrincipal(ctx context.Context, tenantID, userID, sessionID string) (Principal, error) {
	var principal Principal
	var employeeID *string
	/* 每次请求都校验租户可用性：驳回/待审/停用的租户，其现存会话也立即失效 */
	err := s.db.QueryRow(ctx, `SELECT u.login_name,u.employee_id,u.password_change_required,COALESCE(u.client_scope,'all') FROM user_account u JOIN tenant t ON t.id=u.tenant_id WHERE u.tenant_id=$1 AND u.id=$2 AND u.status='active' AND t.status='active' AND t.registration_status='approved'`, tenantID, userID).Scan(&principal.LoginName, &employeeID, &principal.PasswordChangeRequired, &principal.ClientScope)
	if err != nil {
		return Principal{}, ErrUnauthenticated
	}
	principal.TenantID, principal.UserID, principal.SessionID = tenantID, userID, sessionID
	if employeeID != nil {
		principal.EmployeeID = *employeeID
	}
	rows, err := s.db.Query(ctx, `SELECT DISTINCT p.code FROM user_role ur JOIN role_permission rp ON rp.tenant_id=ur.tenant_id AND rp.role_id=ur.role_id
		JOIN permission p ON p.tenant_id=rp.tenant_id AND p.id=rp.permission_id
		WHERE ur.tenant_id=$1 AND ur.user_id=$2 AND ur.valid_from<=$3 AND (ur.valid_to IS NULL OR ur.valid_to>$3)`, tenantID, userID, platform.Now())
	if err != nil {
		return Principal{}, err
	}
	defer rows.Close()
	principal.Permissions = map[string]bool{}
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			return Principal{}, err
		}
		principal.Permissions[code] = true
	}
	/* 写权限默认包含读权限：统一在加载层展开，路由校验、/me/permissions
	 * 菜单和业务内判断共用同一份集合。 */
	expandImpliedPermissions(principal.Permissions)
	/* 产线线长自动获得报工审批权限：以生产线资源配置中的 manager_employee_id 为准，
	 * 避免角色命名（组长/主管）不一致导致线长无法审核。 */
	if principal.EmployeeID != "" {
		var isLineManager bool
		if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM line_resource WHERE tenant_id=$1 AND manager_employee_id=$2 AND status='active')`, tenantID, principal.EmployeeID).Scan(&isLineManager); err != nil {
			return Principal{}, err
		}
		if isLineManager {
			principal.Permissions["review:approve"] = true
			principal.Permissions["report:read"] = true
		}
	}
	return principal, nil
}

/* expandImpliedPermissions 任何 resource:write 都蕴含 resource:read。 */
func expandImpliedPermissions(perms map[string]bool) {
	var writes []string
	for code, granted := range perms {
		if granted && strings.HasSuffix(code, ":write") {
			writes = append(writes, code)
		}
	}
	for _, code := range writes {
		read := strings.TrimSuffix(code, ":write") + ":read"
		if !perms[read] {
			perms[read] = true
		}
	}
}

/* Refresh 刷新会话：clientType 沿用原会话终端，由调用方（客户端刷新请求）带入，
 * 不得用手机会话刷新出 PC 令牌（设计 5.6.1）。 */
func (s *Service) Refresh(ctx context.Context, refreshToken, nodeID, clientType string) (map[string]any, error) {
	hash := platform.Hash([]byte(refreshToken))
	attempt := &loginLogAttempt{Method: "token_refresh", ClientType: strings.TrimSpace(clientType), RequestID: "req-" + platform.ID()}
	if attempt.ClientType == "" {
		attempt.ClientType = "pc"
	}
	var tenantID, sessionID, userID, employeeID, loginPhone string
	var lastActive int64
	nowMicro := platform.Now()
	err := s.db.QueryRow(ctx, `SELECT s.tenant_id,s.id,s.user_id,u.employee_id,COALESCE(s.login_phone,''),COALESCE(s.last_active_at,0) FROM auth_session s
		JOIN user_account u ON u.tenant_id=s.tenant_id AND u.id=s.user_id
		WHERE s.refresh_token_hash=$1 AND s.revoked_at IS NULL AND s.offline_expires_at>$2`, hash, nowMicro).Scan(&tenantID, &sessionID, &userID, &employeeID, &loginPhone, &lastActive)
	if err != nil {
		attempt.Result, attempt.FailureCode, attempt.FailureReason = "failure", "SESSION_EXPIRED", "刷新令牌不存在或已过期"
		s.writeLoginLog(ctx, attempt)
		return nil, ErrUnauthenticated
	}
	/* 超过检测窗口无用户操作：刷新也拒绝并吊销会话，需重新登录 */
	if lastActive > 0 && nowMicro-lastActive > s.accessTokenCheckTTL.Microseconds() {
		_, _ = s.dbw.Exec(ctx, `UPDATE auth_session SET revoked_at=$1,reason='idle_timeout' WHERE tenant_id=$2 AND id=$3 AND revoked_at IS NULL`, nowMicro, tenantID, sessionID)
		attempt.Result, attempt.FailureCode, attempt.FailureReason = "failure", "IDLE_TIMEOUT", fmt.Sprintf("超过%d分钟无操作，会话已失效", int(s.accessTokenCheckTTL.Minutes()))
		s.writeLoginLog(ctx, attempt)
		return nil, ErrUnauthenticated
	}
	attempt.TenantID, attempt.UserID = &tenantID, &userID
	if strings.TrimSpace(loginPhone) != "" {
		attempt.IdentifierMasked = maskIdentifier(strings.TrimSpace(loginPhone))
		attempt.IdentifierHash = platform.Hash([]byte(strings.TrimSpace(loginPhone)))
	}
	if _, err = s.dbw.Exec(ctx, "UPDATE auth_session SET revoked_at=$1,reason='rotated' WHERE tenant_id=$2 AND id=$3", platform.Now(), tenantID, sessionID); err != nil {
		attempt.Result, attempt.FailureCode, attempt.FailureReason = "failure", "INTERNAL_ERROR", "轮换会话失败"
		s.writeLoginLog(ctx, attempt)
		return nil, err
	}
	result, err := s.issueTokens(ctx, tenantID, userID, employeeID, nodeID, loginPhone, clientType)
	if err != nil {
		attempt.Result, attempt.FailureCode, attempt.FailureReason = "failure", "INTERNAL_ERROR", "签发会话失败"
		s.writeLoginLog(ctx, attempt)
		return nil, err
	}
	attempt.Result = "success"
	if session, ok := result["session"].(map[string]any); ok {
		if sid, ok2 := session["id"].(string); ok2 {
			attempt.SessionID = &sid
		}
	}
	s.writeLoginLog(ctx, attempt)
	return result, nil
}

/* Logout 平台注销：吊销当前会话，并顺手吊销该手机号在本厂的「体验进入令牌」。
 * 体验令牌是无状态 JWT，只清浏览器本地副本时旧令牌仍能换取新会话，
 * 用户退出后直接用地址（/trial/home）又能以原身份进工作台。 */
func (s *Service) Logout(ctx context.Context, p Principal) error {
	if _, err := s.dbw.Exec(ctx, "UPDATE auth_session SET revoked_at=$1,reason='logout' WHERE tenant_id=$2 AND id=$3", platform.Now(), p.TenantID, p.SessionID); err != nil {
		return err
	}
	if phone := s.sessionLoginPhone(ctx, p); phone != "" {
		/* 体验令牌吊销失败不阻断退出（例如厂从未签发过令牌） */
		if err := s.RevokeTrialEntryTokens(ctx, p.TenantID, phone); err != nil {
			return err
		}
	}
	return nil
}

/* HashPassword 生成 Argon2id 密码验证器（供人员建档/密码重置使用；密码明文不落库）。 */
func HashPassword(password string) (string, error) {
	return hashPassword(password)
}

/* VerifyPassword 校验指定用户的当前登录密码（敏感信息查看等二次确认场景）。
 * 用户不存在与密码错误都返回 false，防用户枚举。 */
func (s *Service) VerifyPassword(ctx context.Context, tenantID, userID, password string) (bool, error) {
	var verifier string
	err := s.db.QueryRow(ctx, "SELECT password_verifier FROM user_account WHERE tenant_id=$1 AND id=$2", tenantID, userID).Scan(&verifier)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return verifyPassword(verifier, password), nil
}

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, 2, 64*1024, 4, 32)
	return fmt.Sprintf("$argon2id$v=19$m=65536,t=2,p=4$%s$%s", base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(hash)), nil
}

func verifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	expected, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil {
		return false
	}
	actual := argon2.IDKey([]byte(password), salt, 2, 64*1024, 4, uint32(len(expected)))
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

func IsNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
