package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 权限目录从 Go 路由注册与前端导航自动生成，包含模块名、权限点含义与接口关联。
func TestBuildPermissionCatalog(t *testing.T) {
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
	mustWrite("src/internal/demo/cutting.go", `package demo
import "clothp/internal/httpapi"
func register(api *httpapi.API) {
	api.Handle("GET /api/v1/cutting-sheets", "cutting:read", nil)
	api.Handle("POST /api/v1/cutting-sheets", "cutting:write", nil)
	api.Handle("GET /api/v1/live/storage", "video:view,evidence:export", nil)
}
`)
	mustWrite("src/web/src/nav.ts", `export const nav = [
  { path: '/cutting/sheets', label: '裁床', icon: 'x', group: '生产管理', permission: 'cutting:read' },
]
`)

	out := buildPermissionCatalog(root, []string{"src/internal/demo/cutting.go"})
	for _, want := range []string{
		"裁床（cutting）", "cutting:write", "维护（新增/添加/修改/删除）",
		"POST /api/v1/cutting-sheets", "/cutting/sheets",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("权限目录缺少 %q：\n%s", want, out)
		}
	}
	// 多权限接口应出现在每个相关模块下
	for _, want := range []string{"video（video）", "evidence（evidence）"} {
		if !strings.Contains(out, want) {
			t.Fatalf("权限目录缺少模块 %q：\n%s", want, out)
		}
	}
}

// 没有路由时返回空（避免生成空目录）。
func TestBuildPermissionCatalogEmpty(t *testing.T) {
	if out := buildPermissionCatalog(t.TempDir(), nil); out != "" {
		t.Fatalf("empty catalog = %q", out)
	}
}
