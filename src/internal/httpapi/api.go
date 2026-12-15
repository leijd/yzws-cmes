package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"clothp/internal/auth"
	"clothp/internal/config"
	"clothp/internal/datastore"
	"clothp/internal/dualwrite"
	"clothp/internal/platform"
	"clothp/internal/seccrypto"
	"clothp/internal/sms"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type HandlerFunc func(http.ResponseWriter, *http.Request, auth.Principal) error

type API struct {
	DB     *pgxpool.Pool
	DBW    *dualwrite.PgxDB
	Auth   *auth.Service
	Config config.Config
	SMS    *sms.Router
	/* 双写与加密依赖：由 main 注入；未配置（单库旧模式）时 Store/Writer 可为 nil */
	Store  *datastore.Store
	Writer *dualwrite.Writer
	Crypto *seccrypto.Service
	mux    *http.ServeMux
	/* 全局限流器：惰性初始化（见 rateLimiter），未建时为 nil */
	limiter     *serverRateLimiter
	limiterOnce sync.Once
}

/* phoneCrypto 手机号识别用加密服务：密文库读模式（secure）下 employee.phone /
 * tenant.contact_phone 列内是 enc:v1 密文，必须走盲索引 phone_hash；明文库模式
 * 这些列是明文，返回 nil（走明文等值比较路径）。 */
func (a *API) phoneCrypto() *seccrypto.Service {
	if a.Crypto == nil || a.Config.DataStore.ReadSource == "plain" {
		return nil
	}
	return a.Crypto
}

type AppError struct {
	Status    int
	Code      string
	Message   string
	Retryable bool
	Details   any
}

func (e *AppError) Error() string { return e.Message }
func Error(status int, code, message string) *AppError {
	return &AppError{Status: status, Code: code, Message: message}
}

/* RetryableError 临时性失败（依赖不可用、锁冲突、连接中断）：语义是"稍后原样重试即可"，
 * 响应体 retryable=true，前端可自动重试而不必让用户改数据。 */
func RetryableError(status int, code, message string) *AppError {
	return &AppError{Status: status, Code: code, Message: message, Retryable: true}
}

func New(db *pgxpool.Pool, authService *auth.Service, cfg config.Config) *API {
	api := &API{DB: db, DBW: dualwrite.NewPgxDB(db, nil), Auth: authService, Config: cfg, SMS: sms.NewRouter(cfg.SMS), mux: http.NewServeMux()}
	api.Public("GET /api/v1/system/health/live", func(w http.ResponseWriter, r *http.Request) error {
		return JSON(w, http.StatusOK, map[string]any{"status": "ok"})
	})
	api.Public("GET /api/v1/system/health/ready", func(w http.ResponseWriter, r *http.Request) error {
		if err := db.Ping(r.Context()); err != nil {
			return Error(http.StatusServiceUnavailable, "DATABASE_UNAVAILABLE", "数据库不可用")
		}
		return JSON(w, http.StatusOK, map[string]any{"status": "ok", "mode": cfg.Mode})
	})
	return api
}

func (a *API) Public(pattern string, handler func(http.ResponseWriter, *http.Request) error) {
	a.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if err := handler(w, r); err != nil {
			WriteError(w, r, err)
		}
	})
}

func (a *API) Handle(pattern, permission string, handler HandlerFunc) {
	a.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		principal, err := a.Auth.AuthenticateRequest(r)
		if err == nil && principal.RenewedAccessToken != "" {
			w.Header().Set("X-Access-Token", principal.RenewedAccessToken)
		}
		if err == nil && principal.PasswordChangeRequired {
			switch r.URL.Path {
			case "/api/v1/auth/password/change", "/api/v1/me", "/api/v1/auth/logout":
			default:
				err = Error(http.StatusForbidden, "PASSWORD_CHANGE_REQUIRED", "请先设置新密码再进入业务系统")
				a.RecordDenied(r.Context(), principal, "api", r.URL.Path, "PASSWORD_CHANGE_REQUIRED")
			}
		}
		/* permission 支持逗号分隔的多个权限点，任一满足即放行（空串表示无需权限） */
		if err == nil && permission != "" {
			allowed := false
			for _, code := range strings.Split(permission, ",") {
				if principal.Permissions[strings.TrimSpace(code)] {
					allowed = true
					break
				}
			}
			if !allowed {
				err = Error(http.StatusForbidden, "FORBIDDEN", "没有执行此操作的权限")
				a.RecordDenied(r.Context(), principal, "api", r.Method+" "+r.URL.Path, "missing permission: "+permission)
			}
		}
		if err == nil {
			err = handler(w, r, principal)
		}
		if err != nil {
			WriteError(w, r, err)
		}
	})
}

func (a *API) PlatformHandle(pattern string, handler func(http.ResponseWriter, *http.Request, auth.PlatformPrincipal) error) {
	a.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		principal, err := a.Auth.AuthenticatePlatformRequest(r)
		if err == nil && principal.RenewedAccessToken != "" {
			w.Header().Set("X-Access-Token", principal.RenewedAccessToken)
		}
		if err == nil && principal.Role == "assistant" {
			// 辅助人员按路由权限点放行；assistants.manage（平台人员管理）仅限超管
			if perm := platformRoutePermission(r); perm != "" {
				if perm == platformPermAssistantsManage || !principal.Permissions[perm] {
					err = Error(http.StatusForbidden, "FORBIDDEN", "平台辅助人员没有执行此操作的权限")
				}
			}
		}
		if err == nil {
			err = handler(w, r, principal)
		}
		if err != nil {
			if err == auth.ErrUnauthenticated {
				err = Error(http.StatusUnauthorized, "PLATFORM_UNAUTHENTICATED", "平台管理员会话已失效")
			}
			WriteError(w, r, err)
		}
	})
}

const platformPermAssistantsManage = "assistants.manage"

// platformPermBackupsManage 数据库备份属高危操作，辅助人员一律拒绝（该码不在可分配权限表中）
const platformPermBackupsManage = "backups.manage"

// platformRoutePermission 平台接口 → 辅助人员权限点映射（按路径前缀 + 请求方法）。
func platformRoutePermission(r *http.Request) string {
	path, write := r.URL.Path, r.Method != http.MethodGet
	pick := func(read, writePerm string) string {
		if write {
			return writePerm
		}
		return read
	}
	switch {
	case strings.HasPrefix(path, "/api/v1/platform/database-backups"),
		strings.HasPrefix(path, "/api/v1/platform/database-restores"):
		return platformPermBackupsManage
	case strings.HasPrefix(path, "/api/v1/platform/assistants"):
		return platformPermAssistantsManage
	case strings.HasPrefix(path, "/api/v1/platform/auth/"):
		return "" // 登录/登出/自身会话所有人可用
	case strings.HasPrefix(path, "/api/v1/platform/tenant-registrations"):
		return pick("registrations.read", "registrations.write")
	case strings.HasPrefix(path, "/api/v1/platform/trial-extensions"):
		return pick("registrations.read", "registrations.write")
	case strings.HasPrefix(path, "/api/v1/platform/settings"):
		return pick("settings.read", "settings.write")
	case strings.HasPrefix(path, "/api/v1/platform/audit-logs"):
		return "audit.read"
	case strings.HasPrefix(path, "/api/v1/platform/modules"):
		return pick("modules.read", "modules.write")
	case strings.HasPrefix(path, "/api/v1/platform/role-templates"),
		strings.HasPrefix(path, "/api/v1/platform/permissions"):
		return pick("role_templates.read", "role_templates.write")
	case strings.HasPrefix(path, "/api/v1/platform/phone-lookup"):
		return "phone.lookup"
	case strings.HasPrefix(path, "/api/v1/platform/statistics"):
		return "tenants.read"
	case strings.HasPrefix(path, "/api/v1/platform/tenants"):
		return pick("tenants.read", "tenants.write")
	}
	return ""
}

/* requestTimeout 单请求处理上限：超时后 ctx 取消使数据库等阻塞调用快速失败
 * （映射 504），避免某一步卡死导致前端无限转圈。 */
const requestTimeout = 60 * time.Second

/* longRunningPath 豁免请求超时的慢操作（明文备份导出/下载等大任务）。
 * 直播的实时流（MJPEG/SSE）是长连接，必须同时豁免 60 秒请求超时。 */
func longRunningPath(path string) bool {
	if strings.Contains(path, "/plain-backups") || strings.Contains(path, "/platform/database-backups") {
		return true
	}
	return strings.HasSuffix(path, "/stream.mjpg") || strings.HasSuffix(path, "/events")
}

func (a *API) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := r.Header.Get("X-Request-Id")
		if requestID == "" {
			requestID = "req-" + platform.ID()
		}
		w.Header().Set("X-Request-Id", requestID)
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization,Content-Type,Idempotency-Key,If-Match,X-Request-Id")
		w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PUT,PATCH,DELETE,OPTIONS")
		w.Header().Set("Access-Control-Expose-Headers", "X-Access-Token,X-Request-Id")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		/* 全局限流（当前云服务器单实例口径，见 rate_limit.go）：健康检查豁免；
		 * 被拒请求不计入 API 窗口。新建用户/租户先预留额度，成功才落账、失败释放。 */
		limiter := a.rateLimiter()
		now := time.Now()
		if !strings.HasPrefix(r.URL.Path, "/api/v1/system/health/") {
			if retryAfter, ok := limiter.allowAPI(now); !ok {
				writeRateLimited(w, r, requestID, "API访问过于频繁，请稍后再试", map[string]any{
					"scope": "api", "limit": limiter.apiMax, "window_seconds": int(limiter.apiWindow.Seconds()),
					"retry_after_seconds": retryAfterSeconds(retryAfter),
				}, retryAfter)
				return
			}
		}
		scope := creationScopeFor(r.Method, r.URL.Path)
		committed := false
		if scope != creationNone {
			needUser := scope == creationUser || scope == creationTenantAndUser
			needTenant := scope == creationTenant || scope == creationTenantAndUser
			reservation, limitedScope, retryAfter, ok := limiter.reserveCreation(now, needUser, needTenant)
			if !ok {
				message, limit, window := limiter.creationLimitMessage(limitedScope)
				writeRateLimited(w, r, requestID, message, map[string]any{
					"scope": limitedScope, "limit": limit, "window_seconds": int(window.Seconds()),
					"retry_after_seconds": retryAfterSeconds(retryAfter),
				}, retryAfter)
				return
			}
			defer func() {
				if !committed {
					limiter.release(reservation)
				}
			}()
		}
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("panic %s: %v\n%s", requestID, recovered, debug.Stack())
				WriteError(recorder, r, Error(http.StatusInternalServerError, "INTERNAL_ERROR", "服务处理失败"))
			}
			if !strings.HasPrefix(r.URL.Path, "/api/v1/system/health/") {
				log.Printf("http request %s method=%s path=%s status=%d duration=%s", requestID, r.Method, r.URL.Path, recorder.status, time.Since(started).Round(time.Millisecond))
			}
		}()
		ctx := r.Context()
		if !longRunningPath(r.URL.Path) {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, requestTimeout)
			defer cancel()
		}
		a.mux.ServeHTTP(recorder, r.WithContext(context.WithValue(ctx, requestIDKey{}, requestID)))
		if scope != creationNone && creationCommitted(scope, recorder.status) {
			committed = true /* 新建成功：预留额度落账（defer 不再释放） */
		}
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

/* Flush 透传给底层连接（SSE/MJPEG 长连接逐帧推送需要立即刷出缓冲）。 */
func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

type requestIDKey struct{}

func RequestID(ctx context.Context) string {
	value, _ := ctx.Value(requestIDKey{}).(string)
	return value
}

func Decode(r *http.Request, target any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 2<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return Error(http.StatusBadRequest, "INVALID_REQUEST", "请求参数格式不正确: "+err.Error())
	}
	return nil
}

func JSON(w http.ResponseWriter, status int, value any) error {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(value)
}

func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, auth.ErrUnauthenticated) {
		err = Error(http.StatusUnauthorized, "UNAUTHENTICATED", "登录状态已失效，请重新登录")
	}
	/* 终端范围校验失败（设计 4.7）：工人手机会话访问 PC API 等一律 403 */
	if errors.Is(err, auth.ErrClientForbidden) {
		err = Error(http.StatusForbidden, "CLIENT_FORBIDDEN", "该账号不允许在此终端访问")
	}
	/* 请求超时：ctx 取消传到数据库/外部调用后原样返回，映射为明确可重试的 504 */
	if errors.Is(err, context.DeadlineExceeded) {
		err = Error(http.StatusGatewayTimeout, "REQUEST_TIMEOUT", "处理超时，请稍后重试")
	}
	/* 锁等待超限（lock_timeout，SQLSTATE 55P03）：悬挂事务/并发写占用，提示稍后重试 */
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "55P03" {
		err = Error(http.StatusConflict, "RESOURCE_LOCKED", "数据正被其他操作占用，请稍后重试")
	}
	var appError *AppError
	if !errors.As(err, &appError) {
		log.Printf("request exception %s error=%v", RequestID(r.Context()), err)
		appError = Error(http.StatusInternalServerError, "INTERNAL_ERROR", "服务处理失败")
	}
	log.Printf("http error request=%s method=%s path=%s status=%d code=%s message=%q details=%v", RequestID(r.Context()), r.Method, r.URL.Path, appError.Status, appError.Code, appError.Message, appError.Details)
	_ = JSON(w, appError.Status, map[string]any{
		"code": appError.Code, "message": appError.Message, "request_id": RequestID(r.Context()),
		"retryable": appError.Retryable, "details": appError.Details,
	})
}

func IdempotencyKey(r *http.Request) (string, error) {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		return "", Error(http.StatusBadRequest, "IDEMPOTENCY_KEY_REQUIRED", "写请求必须提供 Idempotency-Key")
	}
	if len(key) > 200 {
		return "", Error(http.StatusBadRequest, "INVALID_IDEMPOTENCY_KEY", "幂等键过长")
	}
	return key, nil
}

func Page(r *http.Request) (int, string) {
	limit := 30
	if raw := r.URL.Query().Get("limit"); raw != "" {
		var parsed int
		if _, err := fmt.Sscanf(raw, "%d", &parsed); err == nil && parsed >= 1 && parsed <= 100 {
			limit = parsed
		}
	}
	return limit, r.URL.Query().Get("cursor")
}
