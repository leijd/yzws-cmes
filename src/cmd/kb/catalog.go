package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// routePerm 一条接口权限：pattern 形如 "GET /api/v1/cutting-sheets"。
type routePerm struct {
	Pattern string
	Perms   string
}

// navEntry 前端导航项：页面路径、中文名、分组、所需权限点。
type navEntry struct {
	Path       string
	Label      string
	Group      string
	Permission string
}

// buildPermissionCatalog 从 Go 路由注册与前端导航生成面向用户的权限目录（Markdown）。
// 它给出准确的「页面 ↔ 接口 ↔ 权限点」关联，随代码自动更新。
func buildPermissionCatalog(root string, goFiles []string) string {
	routes := extractRoutes(root, goFiles)
	if len(routes) == 0 {
		return ""
	}
	navs := parseNav(root)

	type module struct {
		prefix string
		label  string
		pages  []string
		routes []routePerm
		codes  map[string]bool
	}
	modules := make(map[string]*module)
	get := func(prefix string) *module {
		m := modules[prefix]
		if m == nil {
			m = &module{prefix: prefix, label: prefix, codes: make(map[string]bool)}
			modules[prefix] = m
		}
		return m
	}
	for _, n := range navs {
		for _, code := range splitPerms(n.Permission) {
			m := get(prefixOf(code))
			page := n.Label + "（" + n.Path + "）"
			if !containsStr(m.pages, page) {
				m.pages = append(m.pages, page)
			}
			if m.label == m.prefix {
				m.label = n.Label // 用导航中文名作为模块名
			}
		}
	}
	for _, rt := range routes {
		for _, code := range splitPerms(rt.Perms) {
			m := get(prefixOf(code))
			m.codes[code] = true
			if !containsRoute(m.routes, rt) {
				m.routes = append(m.routes, rt)
			}
		}
	}

	keys := make([]string, 0, len(modules))
	for k := range modules {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if modules[keys[i]].label != modules[keys[j]].label {
			return modules[keys[i]].label < modules[keys[j]].label
		}
		return keys[i] < keys[j]
	})

	var b strings.Builder
	b.WriteString("# 平台权限目录（自动生成）\n\n")
	b.WriteString("本目录由代码中的接口注册（api.Handle）与前端导航自动生成，回答“做什么操作需要哪个权限点”。\n\n")
	b.WriteString("使用说明：\n")
	b.WriteString("- 遇到「没有执行此操作的权限」（403）时，按模块找到对应权限点，请管理员在「用户角色权限」中为角色勾选并保存；权限实时生效，无需重新登录。\n")
	b.WriteString("- 一行 `接口 → 权限点` 表示访问该接口所需的权限；多个权限点用逗号分隔时，具备任一即可。\n")
	b.WriteString("- 页面能打开但按钮不可用/保存报错，通常是缺少带 write（维护）类的权限点。\n\n")

	for _, k := range keys {
		m := modules[k]
		if len(m.routes) == 0 && len(m.pages) == 0 {
			continue
		}
		b.WriteString("## " + m.label + "（" + m.prefix + "）\n\n")
		if len(m.pages) > 0 {
			sort.Strings(m.pages)
			b.WriteString("使用该权限点的页面（各自功能见操作手册，不要互相混用）：" + strings.Join(m.pages, "、") + "\n\n")
		}
		if len(m.codes) > 0 {
			b.WriteString("权限点：\n")
			codes := make([]string, 0, len(m.codes))
			for c := range m.codes {
				codes = append(codes, c)
			}
			sort.Strings(codes)
			for _, c := range codes {
				b.WriteString("- `" + c + "`：" + codeMeaning(c) + "\n")
			}
			b.WriteString("\n")
			if m.codes[m.prefix+":write"] {
				b.WriteString("常见问题：页面能打开但不能新增、添加、保存或删除时，通常是缺少 `" + m.prefix + ":write` 权限点。\n\n")
			}
		}
		if len(m.routes) > 0 {
			sort.Slice(m.routes, func(i, j int) bool { return m.routes[i].Pattern < m.routes[j].Pattern })
			b.WriteString("接口：\n")
			for _, rt := range m.routes {
				b.WriteString("- `" + rt.Pattern + "` → `" + rt.Perms + "`\n")
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// extractRoutes 用 go/ast 提取 api.Handle / api.PlatformHandle 的字面量参数（接口模式、权限点）。
func extractRoutes(root string, goFiles []string) []routePerm {
	fset := token.NewFileSet()
	var out []routePerm
	for _, rel := range goFiles {
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		f, err := parser.ParseFile(fset, rel, src, 0)
		if err != nil {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			ident, ok := sel.X.(*ast.Ident)
			if !ok || ident.Name != "api" {
				return true
			}
			if sel.Sel.Name != "Handle" && sel.Sel.Name != "PlatformHandle" {
				return true
			}
			if len(call.Args) < 2 {
				return true
			}
			pattern, ok1 := stringLit(call.Args[0])
			perms, ok2 := stringLit(call.Args[1])
			if !ok1 || !ok2 {
				return true
			}
			out = append(out, routePerm{Pattern: pattern, Perms: perms})
			return true
		})
	}
	return out
}

func stringLit(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	return s, true
}

var navLineRe = regexp.MustCompile(`path:\s*'([^']*)'[^}]*?label:\s*'([^']*)'[^}]*?group:\s*'([^']*)'[^}]*?permission:\s*'([^']*)'`)

// parseNav 解析前端导航（src/web/src/nav.ts）中的页面与权限点。
func parseNav(root string) []navEntry {
	b, err := os.ReadFile(filepath.Join(root, "src", "web", "src", "nav.ts"))
	if err != nil {
		return nil
	}
	var out []navEntry
	for _, line := range strings.Split(string(b), "\n") {
		m := navLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		out = append(out, navEntry{Path: m[1], Label: m[2], Group: m[3], Permission: m[4]})
	}
	return out
}

func splitPerms(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func prefixOf(code string) string {
	if i := strings.Index(code, ":"); i > 0 {
		return code[:i]
	}
	return code
}

// codeMeaning 权限动作的中文含义。
func codeMeaning(code string) string {
	action := ""
	if i := strings.Index(code, ":"); i >= 0 {
		action = code[i+1:]
	}
	names := map[string]string{
		"read": "查看", "write": "维护（新增/添加/修改/删除）", "manage": "管理",
		"export": "导出", "seal": "封存", "issue": "出库", "issue_confirm": "出库确认",
		"receipt": "入库", "confirm": "确认", "assign": "派工", "settle": "结算",
		"screen": "考勤屏", "record": "打卡", "view": "查看", "create": "新增",
		"print": "打印", "review": "审核", "approve": "审批", "void": "作废",
	}
	if n, ok := names[action]; ok {
		return n
	}
	return action
}

func containsStr(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func containsRoute(list []routePerm, v routePerm) bool {
	for _, r := range list {
		if r == v {
			return true
		}
	}
	return false
}
