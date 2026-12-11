package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"clothp/internal/config"
)

/* 服务端全局限流（当前云服务器单实例运行口径，进程内滚动窗口计数，不按 IP/账号/租户拆分）：
 * - API 访问：滚动窗口内最多 1000 次（健康检查豁免），超出返回 429；
 * - 新增用户：滚动 30 分钟窗口内最多 1 个登录账号；
 * - 新增租户：滚动 30 分钟窗口内最多 1 个租户（正式注册、体验注册、平台建租户均计）。
 * 新增以「成功创建」为准：请求进入时先预留额度，处理失败（用户类非 2xx、租户类非 201，
 * 如体验注册返回既有厂 200）时释放，不占用名额；重启后计数清零。
 * 多实例部署时须改用共享存储，否则各实例分别计数。 */

const (
	defaultAPIWindow        = 5 * time.Minute
	defaultAPIMaxRequests   = 1000
	defaultUserWindow       = 30 * time.Minute
	defaultUserMaxRequests  = 1
	defaultTenantWindow     = 30 * time.Minute
	defaultTenantMaxRequest = 1
)

type rateEvent struct {
	id uint64
	at time.Time
}

/* creationReservation 一次新建请求的额度预留（租户+用户同建时两份额度一起预留/释放）。 */
type creationReservation struct {
	userID    uint64
	tenantID  uint64
	hasUser   bool
	hasTenant bool
}

type serverRateLimiter struct {
	mu sync.Mutex
	// seq 为事件序号，释放预留时按序号定位删除
	seq uint64

	apiWindow    time.Duration
	apiMax       int
	userWindow   time.Duration
	userMax      int
	tenantWindow time.Duration
	tenantMax    int

	apiEvents    []rateEvent
	userEvents   []rateEvent
	tenantEvents []rateEvent
}

func newServerRateLimiter(cfg config.RateLimitConfig) *serverRateLimiter {
	l := &serverRateLimiter{
		apiWindow: cfg.APIWindow, apiMax: cfg.APIMaxRequests,
		userWindow: cfg.UserWindow, userMax: cfg.UserMaxRequests,
		tenantWindow: cfg.TenantWindow, tenantMax: cfg.TenantMaxRequests,
	}
	/* 零值配置（手工构造的 API）按默认口径兜底，避免窗口为 0 时全量拒绝 */
	if l.apiWindow <= 0 {
		l.apiWindow = defaultAPIWindow
	}
	if l.apiMax < 1 {
		l.apiMax = defaultAPIMaxRequests
	}
	if l.userWindow <= 0 {
		l.userWindow = defaultUserWindow
	}
	if l.userMax < 1 {
		l.userMax = defaultUserMaxRequests
	}
	if l.tenantWindow <= 0 {
		l.tenantWindow = defaultTenantWindow
	}
	if l.tenantMax < 1 {
		l.tenantMax = defaultTenantMaxRequest
	}
	return l
}

/* rateLimiter 惰性初始化限流器：直接构造的 API（绕过 New）也可用，配置以请求时 Config 为准。 */
func (a *API) rateLimiter() *serverRateLimiter {
	a.limiterOnce.Do(func() {
		a.limiter = newServerRateLimiter(a.Config.RateLimit)
	})
	return a.limiter
}

/* pruneRateEvents 删除窗口外事件（at <= cutoff 视为已过期），保持时间顺序。 */
func pruneRateEvents(events []rateEvent, cutoff time.Time) []rateEvent {
	kept := events[:0]
	for _, e := range events {
		if e.at.After(cutoff) {
			kept = append(kept, e)
		}
	}
	return kept
}

/* allowAPI 记入一次 API 访问；窗口已满时返回最老事件出窗的等待时间（不记入，避免拒绝续期锁死窗口）。 */
func (l *serverRateLimiter) allowAPI(now time.Time) (retryAfter time.Duration, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.apiEvents = pruneRateEvents(l.apiEvents, now.Add(-l.apiWindow))
	if len(l.apiEvents) >= l.apiMax {
		return l.apiEvents[0].at.Add(l.apiWindow).Sub(now), false
	}
	l.seq++
	l.apiEvents = append(l.apiEvents, rateEvent{id: l.seq, at: now})
	return 0, true
}

/* reserveCreation 原子预留新建额度：用户与租户两个窗口都未满才同时记入，任一已满则都不记入，
 * 并返回先被挡住的 scope（"user"/"tenant"）与等待时间。 */
func (l *serverRateLimiter) reserveCreation(now time.Time, needUser, needTenant bool) (creationReservation, string, time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var res creationReservation
	l.userEvents = pruneRateEvents(l.userEvents, now.Add(-l.userWindow))
	l.tenantEvents = pruneRateEvents(l.tenantEvents, now.Add(-l.tenantWindow))
	if needUser && len(l.userEvents) >= l.userMax {
		return res, "user", l.userEvents[0].at.Add(l.userWindow).Sub(now), false
	}
	if needTenant && len(l.tenantEvents) >= l.tenantMax {
		return res, "tenant", l.tenantEvents[0].at.Add(l.tenantWindow).Sub(now), false
	}
	if needUser {
		l.seq++
		res.userID, res.hasUser = l.seq, true
		l.userEvents = append(l.userEvents, rateEvent{id: l.seq, at: now})
	}
	if needTenant {
		l.seq++
		res.tenantID, res.hasTenant = l.seq, true
		l.tenantEvents = append(l.tenantEvents, rateEvent{id: l.seq, at: now})
	}
	return res, "", 0, true
}

/* release 释放未成功创建的预留额度（按序号从窗口中移除）。 */
func (l *serverRateLimiter) release(res creationReservation) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if res.hasUser {
		l.userEvents = removeRateEvent(l.userEvents, res.userID)
	}
	if res.hasTenant {
		l.tenantEvents = removeRateEvent(l.tenantEvents, res.tenantID)
	}
}

func removeRateEvent(events []rateEvent, id uint64) []rateEvent {
	for i, e := range events {
		if e.id == id {
			return append(events[:i], events[i+1:]...)
		}
	}
	return events
}

/* creationLimitMessage 被挡 scope 的提示文案与额度参数。 */
func (l *serverRateLimiter) creationLimitMessage(scope string) (message string, limit int, window time.Duration) {
	if scope == "tenant" {
		return fmt.Sprintf("新增租户过于频繁：每%s最多新增%d个租户，请稍后再试", formatRateWindow(l.tenantWindow), l.tenantMax), l.tenantMax, l.tenantWindow
	}
	return fmt.Sprintf("新增用户过于频繁：每%s最多新增%d个用户，请稍后再试", formatRateWindow(l.userWindow), l.userMax), l.userMax, l.userWindow
}

func formatRateWindow(d time.Duration) string {
	if d%time.Minute == 0 {
		return fmt.Sprintf("%d分钟", int(d/time.Minute))
	}
	return fmt.Sprintf("%d秒", int(d/time.Second))
}

func retryAfterSeconds(d time.Duration) int {
	secs := int(d / time.Second)
	if d%time.Second != 0 {
		secs++
	}
	if secs < 1 {
		secs = 1
	}
	return secs
}

/* writeRateLimited 写 429（带 Retry-After 头）；请求上下文注入 request_id 以便响应体带回。 */
func writeRateLimited(w http.ResponseWriter, r *http.Request, requestID string, message string, details map[string]any, retryAfter time.Duration) {
	w.Header().Set("Retry-After", fmt.Sprint(retryAfterSeconds(retryAfter)))
	err := Error(http.StatusTooManyRequests, "RATE_LIMITED", message)
	err.Details = details
	WriteError(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, requestID)), err)
}

type creationScope int

const (
	creationNone creationScope = iota
	creationUser
	creationTenant
	creationTenantAndUser
)

/* creationScopeFor 判定请求是否属于「新建用户/新建租户」：
 * - 新建租户：正式注册、体验注册（返回 201 才算新建，返回既有厂 200 不计）、平台直接建租户；
 * - 新建用户：租户内建员工账号/开通账号、人员建档（含登录账号）、公开体验账号注册、
 *   平台审批注册时新建管理员账号、平台建租户时新建管理员账号。
 * 仅建员工档案不建登录账号的入口（POST /api/v1/employees、批量导入）不在此列：
 * 其新增需经开通账号接口才产生登录用户，会在开通时计数。 */
func creationScopeFor(method, path string) creationScope {
	if method != http.MethodPost {
		return creationNone
	}
	switch path {
	case "/api/v1/public/tenant-register", "/api/v1/public/trial-register":
		return creationTenant
	case "/api/v1/platform/tenants":
		return creationTenantAndUser
	case "/api/v1/users", "/api/v1/people", "/api/v1/public/trial-auth/register":
		return creationUser
	}
	if isSingleSegmentBetween(path, "/api/v1/employees/", "/account") {
		return creationUser
	}
	if isSingleSegmentBetween(path, "/api/v1/platform/tenant-registrations/", "/approve") {
		return creationUser
	}
	return creationNone
}

func isSingleSegmentBetween(path, prefix, suffix string) bool {
	if !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, suffix) {
		return false
	}
	mid := path[len(prefix) : len(path)-len(suffix)]
	return mid != "" && !strings.Contains(mid, "/")
}

/* creationCommitted 判定预留额度是否落账：租户类以 201（真正新建一行租户）为准，
 * 用户类以 2xx 为准（各入口成功码有 200/201 两种）；其余状态释放额度。 */
func creationCommitted(scope creationScope, status int) bool {
	switch scope {
	case creationTenant, creationTenantAndUser:
		return status == http.StatusCreated
	case creationUser:
		return status >= 200 && status < 300
	default:
		return true
	}
}
