package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 操作手册按页面生成：只列该页面实际调用的接口，并带出对应权限点。
func TestBuildPageManual(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(rel, content string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("src/web/src/router.ts", `export const router = createRouter({
  routes: [
    { path: '/orders/C03', component: () => import('./pages/OrdersPage.vue') },
    { path: '/orders/:id/production-monitor', component: () => import('./pages/ProductOrderMonitorPage.vue') },
  ],
})`)
	mustWrite("src/web/src/pages/ProductOrderMonitorPage.vue", "<template><h1>产品订单生产全流程图</h1></template>")
	mustWrite("src/web/src/nav.ts", `export const nav = [
  { path: '/orders/C03', label: '产品订单管理', icon: 'x', group: '生产管理', permission: 'work_order:read' },
]`)
	mustWrite("src/web/src/pages/OrdersPage.vue", `const href = router.resolve(` + "`/orders/${item.id}/production-monitor`" + `).href
const a = await api<{ id: string }>('/work-orders', { method: 'POST' })
const b = await api('/projects/' + id)
`)
	mustWrite("src/internal/demo/orders.go", `package demo
import "clothp/internal/httpapi"
func r(api *httpapi.API) {
	api.Handle("GET /api/v1/work-orders", "work_order:read", nil)
	api.Handle("POST /api/v1/work-orders", "work_order:write", nil)
	api.Handle("GET /api/v1/quality/final", "work_order:read", nil)
}
`)

	out := buildPageManual(root, []string{"src/internal/demo/orders.go"})
	for _, want := range []string{
		"产品订单管理（/orders/C03）", "菜单分组：生产管理", "进入权限：`work_order:read`",
		"可跳转页面：产品订单生产全流程图（/orders/:id/production-monitor）",
		"`/api/v1/work-orders`", "GET（work_order:read）", "POST（work_order:write）",
		// 关联页面应有独立条目（否则“点按钮打开什么页面”答不上来）
		"## 产品订单生产全流程图（/orders/:id/production-monitor）",
		"入口：由「产品订单管理」页面跳转进入",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("手册缺少 %q：\n%s", want, out)
		}
	}
	// 页面没有调用质检接口，不应出现在该页面的手册里
	if strings.Contains(out, "/api/v1/quality/final") {
		t.Fatalf("手册不应包含页面未调用的接口：\n%s", out)
	}
}

// 缺少路由/导航数据时返回空，避免生成空手册。
func TestBuildPageManualEmpty(t *testing.T) {
	if out := buildPageManual(t.TempDir(), nil); out != "" {
		t.Fatalf("empty manual = %q", out)
	}
}
