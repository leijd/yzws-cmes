package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"clothp/internal/config"
)

func testRateLimitConfig() config.RateLimitConfig {
	return config.RateLimitConfig{
		APIWindow: time.Minute, APIMaxRequests: 3,
		UserWindow: 30 * time.Minute, UserMaxRequests: 1,
		TenantWindow: 30 * time.Minute, TenantMaxRequests: 1,
	}
}

func doRateLimitRequest(t *testing.T, method, url string) (int, http.Header, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	body := map[string]any{}
	_ = json.Unmarshal(raw, &body)
	return resp.StatusCode, resp.Header, body
}

func TestServerRateLimiterAPIWindow(t *testing.T) {
	l := newServerRateLimiter(testRateLimitConfig())
	base := time.Unix(1_700_000_000, 0)
	for i := 0; i < 3; i++ {
		if retryAfter, ok := l.allowAPI(base); !ok {
			t.Fatalf("request %d should pass, retryAfter=%v", i+1, retryAfter)
		}
	}
	retryAfter, ok := l.allowAPI(base.Add(time.Second))
	if ok {
		t.Fatal("4th request within window should be rejected")
	}
	if retryAfter <= 0 || retryAfter > time.Minute {
		t.Fatalf("unexpected retryAfter %v", retryAfter)
	}
	/* 被拒请求不记入窗口：窗口滑出后立即可用 */
	if _, ok := l.allowAPI(base.Add(time.Minute + time.Second)); !ok {
		t.Fatal("request after window slid should pass")
	}
}

func TestServerRateLimiterCreationReserveRelease(t *testing.T) {
	l := newServerRateLimiter(testRateLimitConfig())
	base := time.Unix(1_700_000_000, 0)

	res, scope, _, ok := l.reserveCreation(base, true, false)
	if !ok {
		t.Fatalf("first user reserve should pass, scope=%s", scope)
	}
	if _, scope, _, ok := l.reserveCreation(base.Add(time.Minute), true, false); ok || scope != "user" {
		t.Fatalf("second user within 30m should be rejected as user, got ok=%v scope=%s", ok, scope)
	}
	/* 失败释放后名额恢复 */
	l.release(res)
	if _, _, _, ok := l.reserveCreation(base.Add(time.Minute), true, false); !ok {
		t.Fatal("user reserve after release should pass")
	}
	/* 成功落账后窗口内（30 分钟）仍不可再加，窗外可加 */
	if _, _, _, ok := l.reserveCreation(base.Add(29*time.Minute), true, false); ok {
		t.Fatal("user reserve at +29m should still be rejected")
	}
	if _, _, _, ok := l.reserveCreation(base.Add(31*time.Minute), true, false); !ok {
		t.Fatal("user reserve after window should pass")
	}
}

func TestServerRateLimiterDualReserveAtomic(t *testing.T) {
	l := newServerRateLimiter(testRateLimitConfig())
	base := time.Unix(1_700_000_000, 0)
	/* 先占用租户名额（落账） */
	if _, _, _, ok := l.reserveCreation(base, false, true); !ok {
		t.Fatal("first tenant reserve should pass")
	}
	/* 租户+用户：被租户窗口挡住时不应消耗用户名额 */
	if _, scope, _, ok := l.reserveCreation(base.Add(time.Minute), true, true); ok || scope != "tenant" {
		t.Fatalf("dual reserve should be rejected as tenant, got ok=%v scope=%s", ok, scope)
	}
	if _, _, _, ok := l.reserveCreation(base.Add(time.Minute), true, false); !ok {
		t.Fatal("user quota must not be consumed by rejected dual reserve")
	}
}

func TestCreationScopeFor(t *testing.T) {
	cases := []struct {
		method, path string
		want         creationScope
	}{
		{"POST", "/api/v1/public/tenant-register", creationTenant},
		{"POST", "/api/v1/public/trial-register", creationTenant},
		{"POST", "/api/v1/platform/tenants", creationTenantAndUser},
		{"POST", "/api/v1/users", creationUser},
		{"POST", "/api/v1/people", creationUser},
		{"POST", "/api/v1/employees/emp-1/account", creationUser},
		{"POST", "/api/v1/public/trial-auth/register", creationUser},
		{"POST", "/api/v1/platform/tenant-registrations/t1/approve", creationUser},
		{"POST", "/api/v1/employees", creationNone}, // 仅建员工档案、无登录账号
		{"POST", "/api/v1/employees/emp-1/account/reset-password", creationNone},
		{"POST", "/api/v1/platform/tenants/t1/disable", creationNone},
		{"POST", "/api/v1/public/tenant-register/send-code", creationNone},
		{"GET", "/api/v1/users", creationNone},
		{"DELETE", "/api/v1/users/u1", creationNone},
	}
	for _, tc := range cases {
		if got := creationScopeFor(tc.method, tc.path); got != tc.want {
			t.Errorf("%s %s: got %d want %d", tc.method, tc.path, got, tc.want)
		}
	}
}

func TestGlobalAPIRateLimitHandler(t *testing.T) {
	api := New(nil, nil, config.Config{RateLimit: testRateLimitConfig()})
	api.Public("GET /api/v1/ping", func(w http.ResponseWriter, r *http.Request) error {
		return JSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	server := httptest.NewServer(api.Handler())
	defer server.Close()

	/* 健康检查豁免：多次探活不消耗 API 额度 */
	for i := 0; i < 5; i++ {
		if status, _, _ := doRateLimitRequest(t, "GET", server.URL+"/api/v1/system/health/live"); status != 200 {
			t.Fatalf("health check %d should be 200, got %d", i+1, status)
		}
	}
	for i := 0; i < 3; i++ {
		if status, _, _ := doRateLimitRequest(t, "GET", server.URL+"/api/v1/ping"); status != 200 {
			t.Fatalf("ping %d should be 200, got %d", i+1, status)
		}
	}
	status, header, body := doRateLimitRequest(t, "GET", server.URL+"/api/v1/ping")
	if status != http.StatusTooManyRequests || body["code"] != "RATE_LIMITED" {
		t.Fatalf("4th api request should be 429 RATE_LIMITED, got %d %v", status, body)
	}
	if header.Get("Retry-After") == "" {
		t.Fatal("429 should carry Retry-After header")
	}
	/* 健康检查在限流后仍可用 */
	if status, _, _ := doRateLimitRequest(t, "GET", server.URL+"/api/v1/system/health/live"); status != 200 {
		t.Fatalf("health check after limit should still be 200, got %d", status)
	}
}

func TestGlobalCreationRateLimitHandler(t *testing.T) {
	api := New(nil, nil, config.Config{RateLimit: config.RateLimitConfig{
		APIWindow: time.Minute, APIMaxRequests: 1000,
		UserWindow: 30 * time.Minute, UserMaxRequests: 1,
		TenantWindow: 30 * time.Minute, TenantMaxRequests: 1,
	}})
	peopleFails := true
	trialReturnsExisting := true
	api.Public("POST /api/v1/users", func(w http.ResponseWriter, r *http.Request) error {
		return JSON(w, http.StatusCreated, map[string]any{"id": "u1"})
	})
	api.Public("POST /api/v1/people", func(w http.ResponseWriter, r *http.Request) error {
		if peopleFails {
			return Error(http.StatusBadRequest, "VALIDATION_ERROR", "bad")
		}
		return JSON(w, http.StatusOK, map[string]any{"account_id": "u2"})
	})
	api.Public("POST /api/v1/platform/tenants", func(w http.ResponseWriter, r *http.Request) error {
		return JSON(w, http.StatusCreated, map[string]any{"id": "t9"})
	})
	api.Public("POST /api/v1/public/trial-register", func(w http.ResponseWriter, r *http.Request) error {
		if trialReturnsExisting {
			return JSON(w, http.StatusOK, map[string]any{"returning": true})
		}
		return JSON(w, http.StatusCreated, map[string]any{"id": "t10"})
	})
	server := httptest.NewServer(api.Handler())
	defer server.Close()

	/* 新建失败（400）释放额度，随后成功不被挡 */
	if status, _, _ := doRateLimitRequest(t, "POST", server.URL+"/api/v1/people"); status != 400 {
		t.Fatalf("failing people create should be 400, got %d", status)
	}
	peopleFails = false
	if status, _, _ := doRateLimitRequest(t, "POST", server.URL+"/api/v1/people"); status != 200 {
		t.Fatalf("people create after failed attempt should pass, got %d", status)
	}
	/* 全局口径：另一入口再建用户也被挡（scope=user） */
	status, header, body := doRateLimitRequest(t, "POST", server.URL+"/api/v1/users")
	if status != http.StatusTooManyRequests || body["code"] != "RATE_LIMITED" {
		t.Fatalf("second global user create should be 429, got %d %v", status, body)
	}
	if details, _ := body["details"].(map[string]any); details["scope"] != "user" {
		t.Fatalf("expected scope=user details, got %v", body["details"])
	}
	if header.Get("Retry-After") == "" {
		t.Fatal("creation 429 should carry Retry-After header")
	}
	/* 平台建租户同时需要用户额度：同样被挡，且报告 user scope */
	if status, _, body := doRateLimitRequest(t, "POST", server.URL+"/api/v1/platform/tenants"); status != http.StatusTooManyRequests {
		t.Fatalf("platform tenant create while user quota exhausted should be 429, got %d %v", status, body)
	} else if details, _ := body["details"].(map[string]any); details["scope"] != "user" {
		t.Fatalf("dual create should report user scope first, got %v", body["details"])
	}
	/* 体验注册返回既有厂（200）不消耗租户额度；翻到真正新建（201）后才落账 */
	for i := 0; i < 2; i++ {
		if status, _, _ := doRateLimitRequest(t, "POST", server.URL+"/api/v1/public/trial-register"); status != 200 {
			t.Fatalf("returning trial-register %d should be 200, got %d", i+1, status)
		}
	}
	trialReturnsExisting = false
	if status, _, _ := doRateLimitRequest(t, "POST", server.URL+"/api/v1/public/trial-register"); status != 201 {
		t.Fatalf("new trial tenant should be 201, got %d", status)
	}
	status, _, body = doRateLimitRequest(t, "POST", server.URL+"/api/v1/public/trial-register")
	if status != http.StatusTooManyRequests {
		t.Fatalf("second new tenant within 30m should be 429, got %d %v", status, body)
	} else if details, _ := body["details"].(map[string]any); details["scope"] != "tenant" {
		t.Fatalf("expected scope=tenant details, got %v", body["details"])
	}
}
