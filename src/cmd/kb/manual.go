package main

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

var (
	// router 行：{ path: '/orders/C03', component: () => import('./pages/OrdersPage.vue') }
	routerLineRe = regexp.MustCompile(`path:\s*'([^']+)'[^}]*?import\('\./pages/([^']+)'\)`)
	// 页面代码中的接口调用：api(...)、api<T>(...)、command(...) 后跟的第一个字面量路径
	apiCallRe = regexp.MustCompile("(?:api|command)(?:<[^>]*>)?\\(\\s*[`'\"]([^`'\"]+)")
	// 页面代码中的页面跳转：router.push/replace/resolve(...) 或 to="..."
	pageLinkRe = regexp.MustCompile("(?:router\\.(?:push|replace|resolve)\\(|\\bto=)\\s*[`'\"]([^`'\"]+)")
	// 页面一级标题（h1），用作页面中文名
	h1Re = regexp.MustCompile(`<h1[^>]*>([^<]{1,40})</h1>`)
	// 模板中的按钮，用于提取页面操作
	buttonRe = regexp.MustCompile(`<button[^>]*>(.*?)</button>`)
	tagRe    = regexp.MustCompile(`<[^>]+>`)
	// 合法的按钮文案：2-12 个中文/字母/数字/常见符号
	labelOK = regexp.MustCompile(`^[\p{Han}A-Za-z0-9（）()/+·、\s]{2,12}$`)
	// 模板中的文本节点（用于提取界面区块/字段名）
	textNodeRe = regexp.MustCompile(`>([^<>]+)<`)
)

// pageEntry 一个可导航页面的手册条目。
type pageEntry struct {
	Path       string
	Label      string
	Group      string
	Permission string
	Component  string
	Via        string // 不在菜单中时的入口说明（如「由 产品订单管理 的按钮跳转」）
}

// buildPageManual 从前端路由、导航与页面实际代码生成「制衣厂操作手册」。
// 依据：router.ts（页面 → 组件）、nav.ts（页面 → 菜单名/分组/权限）、
// 页面组件中的实际接口调用、页面跳转与按钮文案；接口 → 权限来自后端路由注册。
func buildPageManual(root string, goFiles []string) string {
	routes := extractRoutes(root, goFiles)
	navs := parseNav(root)
	routerMap := parseRouter(root)
	if len(routes) == 0 || len(navs) == 0 || len(routerMap) == 0 {
		return ""
	}

	// 按菜单顺序（从租户主页「工作台」开始）排列；同一页面多个菜单项合并名称。
	var pages []*pageEntry
	byPath := make(map[string]*pageEntry)
	for _, n := range navs {
		base := strings.Split(n.Path, "?")[0]
		if pe := byPath[base]; pe != nil {
			if !strings.Contains(pe.Label, n.Label) {
				pe.Label += " / " + n.Label
			}
			continue
		}
		comp := routerMap[base]
		if comp == "" {
			continue
		}
		pe := &pageEntry{Path: base, Label: n.Label, Group: n.Group, Permission: n.Permission, Component: comp}
		byPath[base] = pe
		pages = append(pages, pe)
	}

	var out strings.Builder
	out.WriteString("# 制衣厂操作手册（按页面，自动生成）\n\n")
	out.WriteString("本手册从租户主页「工作台」开始，按左侧菜单顺序逐页整理，内容来自前端页面代码的**实际实现**（接口调用、页面跳转、按钮操作）与后端路由注册（接口 → 权限点）。\n")
	out.WriteString("若与设计文档不一致，以代码为准。每个页面只描述它自己，不代表其他页面。\n\n")

	for _, pe := range pages {
		writePageSection(&out, root, pe, routes, routerMap)
	}

	// 关联页面：菜单页面代码里跳转到的页面（自身不在菜单中，如 /orders/:id/production-monitor）。
	// 这些页面同样需要手册条目，否则“点这个按钮打开什么页面”会答不上来。
	linked := make(map[string]string) // 路由 → 来源菜单页名称
	var linkedOrder []string
	for _, pe := range pages {
		for _, l := range extractPageLinks(root, pe.Component) {
			target, _ := resolveRouter(l, routerMap)
			if target == "" || byPath[target] != nil {
				continue
			}
			if _, ok := linked[target]; !ok {
				linked[target] = pe.Label
				linkedOrder = append(linkedOrder, target)
			}
		}
	}
	if len(linkedOrder) > 0 {
		out.WriteString("## 关联页面（不在菜单中，由菜单页面跳转进入）\n\n")
		sort.Strings(linkedOrder)
		for _, target := range linkedOrder {
			writePageSection(&out, root, &pageEntry{
				Path: target, Label: pageTitleOrComp(root, routerMap[target]), Group: "关联页面",
				Component: routerMap[target], Via: "由「" + linked[target] + "」页面跳转进入",
			}, routes, routerMap)
		}
	}

	// 附录：不在菜单中的页面（登录、门户、员工端等），保证不遗漏。
	out.WriteString("## 附录：其他页面（不在菜单中）\n\n")
	var rest []string
	for p := range routerMap {
		if byPath[p] != nil || linked[p] != "" {
			continue
		}
		rest = append(rest, p)
	}
	sort.Strings(rest)
	for _, p := range rest {
		out.WriteString("- " + pageTitleOrComp(root, routerMap[p]) + "（" + p + "）\n")
	}
	out.WriteString("\n")
	return out.String()
}

// pageTitleOrComp 页面 h1 标题，缺失时用组件名。
func pageTitleOrComp(root, component string) string {
	if t := pageTitle(root, component); t != "" {
		return t
	}
	return component
}

// writePageSection 输出单个页面的手册小节。
func writePageSection(out *strings.Builder, root string, pe *pageEntry, routes []routePerm, routerMap map[string]string) {
	intro := extractPageIntro(root, pe.Component)
	cols := extractTableColumns(root, pe.Component)
	actions := extractActionLabels(root, pe.Component)
	mods := extractModuleNames(root, pe.Component)

	out.WriteString("## " + pe.Label + "（" + pe.Path + "）\n\n")
	// 一句话简介：标题下的说明 + 主要构成，便于直接阅读与引用
	if intro != "" {
		out.WriteString("- 简介：" + intro + "\n")
	} else {
		// 没有说明段落时，用页面名 + 菜单分组/模块拼一句简介
		var parts []string
		if pe.Group != "" && pe.Group != "关联页面" {
			parts = append(parts, "属于「"+pe.Group+"」菜单")
		}
		if len(mods) > 0 {
			parts = append(parts, "主要模块有"+joinLimited(mods, 5))
		}
		if len(parts) > 0 {
			out.WriteString("- 简介：" + pe.Label + "页面，" + strings.Join(parts, "，") + "。\n")
		}
	}
	var compose []string
	if len(mods) > 0 {
		compose = append(compose, "页面模块包括"+joinLimited(mods, 6))
	}
	if len(cols) > 0 {
		compose = append(compose, "列表字段含"+joinLimited(cols, 10))
	}
	if len(actions) > 0 {
		compose = append(compose, "可执行操作有"+joinLimited(actions, 8))
	}
	if len(compose) > 0 {
		out.WriteString("- 页面构成：" + strings.Join(compose, "；") + "。\n")
	}
	if pe.Via != "" {
		out.WriteString("- 入口：" + pe.Via + "\n")
	}
	if pe.Group != "" {
		out.WriteString("- 菜单分组：" + pe.Group + "\n")
	}
	if pe.Permission != "" {
		out.WriteString("- 进入权限：`" + pe.Permission + "`\n")
	}
	if title := pageTitle(root, pe.Component); title != "" && title != pe.Label {
		out.WriteString("- 页面标题：" + title + "\n")
	}
	out.WriteString("- 页面组件：`src/web/src/pages/" + pe.Component + "`\n")

	// 页面跳转：从页面代码中的 router.push/replace/resolve 与 to= 解析，映射到路由表。
	var links []string
	for _, l := range extractPageLinks(root, pe.Component) {
		target, comp := resolveRouter(l, routerMap)
		if target == "" {
			continue
		}
		title := pageTitle(root, comp)
		if title == "" {
			title = comp
		}
		line := title + "（" + target + "）"
		if !containsStr(links, line) {
			links = append(links, line)
		}
	}
	if len(links) > 0 {
		out.WriteString("- 可跳转页面：" + strings.Join(links, "、") + "\n")
	}

	// 页面操作（按钮）已并入「页面构成」，这里不再重复；页面内容仅在未提取到列表字段时补充
	if len(cols) == 0 {
		if items := extractPageLabels(root, pe.Component); len(items) > 0 {
			out.WriteString("- 页面内容：" + strings.Join(items, "、") + "\n")
		}
	}

	// 模块说明：页面代码中为各模块写的注释（note），用于说明“这个模块展示/统计什么”
	if notes := extractModuleNotes(root, pe.Component); len(notes) > 0 {
		out.WriteString("- 模块说明：" + strings.Join(notes, "；") + "\n")
	}

	// 全流程类页面：分层 → 节点 → 流向 → 关键指标（“全流程”是系统的核心特点，须写清主次与流动方向）
	writeFlowSection(out, root, pe.Component)

	// 页面结构：标题层级 + 层级标签/图例，保留主次关系（避免回答时把层次拍平成一串）
	if tree := extractPageStructure(root, pe.Component); len(tree) > 0 {
		out.WriteString("- 页面结构（按界面层次）：\n")
		for _, line := range tree {
			out.WriteString("  - " + line + "\n")
		}
	}

	// 接口与权限：按资源分组压缩。
	matched := routesFor(extractPageAPIs(root, pe.Component), routes)
	if len(matched) == 0 {
		out.WriteString("- 接口：未从页面代码中识别到接口调用\n\n")
		return
	}
	permSet := make(map[string]bool)
	for _, rt := range matched {
		for _, code := range splitPerms(rt.Perms) {
			permSet[code] = true
		}
	}
	perms := make([]string, 0, len(permSet))
	for code := range permSet {
		perms = append(perms, code)
	}
	sort.Strings(perms)
	out.WriteString("- 本页涉及权限点：" + strings.Join(wrapCode(perms), "、") + "\n")

	groups := make(map[string][]string)
	var resOrder []string
	for _, rt := range matched {
		method, path := rt.Pattern, routePath(rt.Pattern)
		if i := strings.Index(method, " "); i >= 0 {
			method = method[:i]
		}
		segs := strings.Split(strings.TrimPrefix(strings.TrimPrefix(path, "/api/v1"), "/"), "/")
		res := segs[0]
		sub := ""
		if len(segs) > 1 {
			sub = " " + strings.Join(segs[1:], "/")
		}
		op := method + sub + "（" + rt.Perms + "）"
		if !containsStr(groups[res], op) {
			groups[res] = append(groups[res], op)
		}
		if len(groups[res]) == 1 {
			resOrder = append(resOrder, res)
		}
	}
	sort.Strings(resOrder)
	out.WriteString("- 主要接口（按资源）：\n")
	for _, res := range resOrder {
		out.WriteString("  - `/api/v1/" + res + "`：" + strings.Join(groups[res], "、") + "\n")
	}
	out.WriteString("\n")
}

// wrapCode 给每个权限点加反引号。
func wrapCode(codes []string) []string {
	out := make([]string, 0, len(codes))
	for _, c := range codes {
		out = append(out, "`"+c+"`")
	}
	return out
}

// parseRouter 解析路由表：页面基准路径 → 组件文件名。
func parseRouter(root string) map[string]string {
	b, err := os.ReadFile(filepath.Join(root, "src", "web", "src", "router.ts"))
	if err != nil {
		return nil
	}
	out := make(map[string]string)
	for _, line := range strings.Split(string(b), "\n") {
		m := routerLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		out[strings.Split(m[1], "?")[0]] = m[2]
	}
	return out
}

// pageTitle 取页面组件的 h1 标题（没有则为空）。
func pageTitle(root, component string) string {
	b, err := os.ReadFile(filepath.Join(root, "src", "web", "src", "pages", component))
	if err != nil {
		return ""
	}
	if m := h1Re.FindStringSubmatch(string(b)); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// resolveRouter 把页面代码中的跳转目标解析到路由表。
// 支持模板字符串（如 /orders/${id}/production-monitor）：占位段按通配处理，按段数与静态段匹配。
func resolveRouter(raw string, routerMap map[string]string) (string, string) {
	raw = strings.SplitN(raw, "?", 2)[0]
	if raw == "" {
		return "", ""
	}
	if comp, ok := routerMap[raw]; ok {
		return raw, comp
	}
	rawSegs := strings.Split(strings.Trim(raw, "/"), "/")
	best, bestComp := "", ""
	for p, comp := range routerMap {
		ps := strings.Split(strings.Trim(p, "/"), "/")
		if len(ps) != len(rawSegs) {
			continue
		}
		match := true
		for i := range ps {
			rs := rawSegs[i]
			if strings.Contains(rs, "${") || strings.HasPrefix(ps[i], ":") {
				continue // 模板占位或路由参数：通配
			}
			if ps[i] != rs {
				match = false
				break
			}
		}
		if match && (best == "" || len(p) < len(best)) {
			best, bestComp = p, comp
		}
	}
	return best, bestComp
}

// extractPageLinks 提取页面代码中的跳转路径（保留模板占位，去掉查询串）。
func extractPageLinks(root, component string) []string {
	b, err := os.ReadFile(filepath.Join(root, "src", "web", "src", "pages", component))
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, m := range pageLinkRe.FindAllStringSubmatch(string(b), -1) {
		p := strings.SplitN(m[1], "?", 2)[0]
		if !strings.HasPrefix(p, "/") || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// extractPageLabels 提取模板中的界面文本（区块标题、字段名、指标名等），用于描述“页面展示什么”。
func extractPageLabels(root, component string) []string {
	b, err := os.ReadFile(filepath.Join(root, "src", "web", "src", "pages", component))
	if err != nil {
		return nil
	}
	tpl := string(b)
	if i := strings.Index(tpl, "<template>"); i >= 0 {
		tpl = tpl[i:]
	}
	seen := make(map[string]bool)
	var out []string
	for _, m := range textNodeRe.FindAllStringSubmatch(tpl, -1) {
		text := strings.TrimSpace(m[1])
		text = strings.Join(strings.Fields(text), "")
		if text == "" || strings.ContainsAny(text, "{}<>=;:()（）[]{}$|&*#@\\/") || !hasHan(text) || len([]rune(text)) > 14 || seen[text] {
			continue
		}
		seen[text] = true
		out = append(out, text)
		if len(out) >= 24 {
			break
		}
	}
	return out
}

// moduleNameRe 页面脚本中定义的模块名：name: '产品订单模块'
var moduleNameRe = regexp.MustCompile(`\bname:\s*['"` + "`" + `]([^'"` + "`" + `\n]{2,20})['"` + "`" + `]`)

// moduleNoteRe 页面脚本中为模块写的说明：note: '数据取自 …'
var moduleNoteRe = regexp.MustCompile(`\bnote:\s*(['"` + "`" + `])([^'"` + "`" + `\n]{6,80})['"` + "`" + `]`)

// extractModuleNotes 提取模块说明（note 注释），补充“这个模块展示/统计什么”。
func extractModuleNotes(root, component string) []string {
	b, err := os.ReadFile(filepath.Join(root, "src", "web", "src", "pages", component))
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, m := range moduleNoteRe.FindAllStringSubmatch(string(b), -1) {
		note := strings.TrimSpace(m[2])
		if note == "" || !hasHan(note) || seen[note] {
			continue
		}
		seen[note] = true
		out = append(out, note)
		if len(out) >= 6 {
			break
		}
	}
	return out
}

// writeFlowSection 输出“全流程”结构：分层（先分类）→ 层内节点 → 节点间流向（含单据名）→ 关键指标。
// 数据来自页面代码中的 layer-tag、模块注册（reg: id/name）与连线定义（from/to/label）。
func writeFlowSection(out *strings.Builder, root, component string) {
	b, err := os.ReadFile(filepath.Join(root, "src", "web", "src", "pages", component))
	if err != nil {
		return
	}
	src := string(b)
	layers := flowLayerRe.FindAllStringSubmatch(src, -1)
	edges := flowEdgeRe.FindAllStringSubmatch(src, -1)
	if len(layers) == 0 && len(edges) == 0 {
		return // 非全流程页面
	}
	names := make(map[string]string)
	for _, m := range moduleIdNameRe.FindAllStringSubmatch(src, -1) {
		names[m[1]] = m[2]
	}
	out.WriteString("- 全流程分层（先分类，再细化节点）：\n")
	layerNames := make([]string, 0, len(layers))
	for _, m := range layers {
		line := m[1] + " " + m[2]
		layerNames = append(layerNames, line)
	}
	if len(layerNames) > 0 {
		out.WriteString("  - 分层顺序：" + strings.Join(layerNames, " → ") + "\n")
	}
	var nodes []string
	for _, m := range moduleIdNameRe.FindAllStringSubmatch(src, -1) {
		if !containsStr(nodes, m[2]) {
			nodes = append(nodes, m[2])
		}
	}
	if len(nodes) > 0 {
		out.WriteString("  - 流程节点：" + joinLimited(nodes, 16) + "\n")
	}
	var flows []string
	for _, m := range edges {
		to, ok := names[m[2]]
		if !ok {
			continue
		}
		from, ok := names[m[1]]
		if !ok {
			continue
		}
		flows = append(flows, from+" —"+m[3]+"→ "+to)
	}
	if len(flows) > 0 {
		out.WriteString("  - 流向（节点之间的单据/动作）：" + strings.Join(flows, "；") + "\n")
	}
	if kpis := extractKpiLabels(root, component); len(kpis) > 0 {
		out.WriteString("  - 关键指标：" + strings.Join(kpis, "、") + "\n")
	}
	// 流程图（Mermaid）：分层用 subgraph 表示，节点之间的箭头标注单据/动作
	if chart := buildFlowMermaid(src); chart != "" {
		out.WriteString("\n```mermaid\n" + chart + "```\n\n")
	}
}

// 分层块与模块：data-layer="1" 块内的 <section class="module" data-id="m-xxx">
var (
	layerBlockRe = regexp.MustCompile(`<div class="layer" data-layer="(\d+)">`)
	moduleSecRe  = regexp.MustCompile(`<section class="module[^"]*" data-id="([a-z0-9-]+)"`)
)

// buildFlowMermaid 依据页面代码生成 Mermaid 流程图源码（分层 subgraph + 带单据标签的箭头）。
func buildFlowMermaid(src string) string {
	layers := flowLayerRe.FindAllStringSubmatch(src, -1)
	if len(layers) == 0 {
		return ""
	}
	names := make(map[string]string)
	for _, m := range moduleIdNameRe.FindAllStringSubmatch(src, -1) {
		names[m[1]] = m[2]
	}
	// 按 data-layer 块切分，得到层 → 模块集合
	starts := layerBlockRe.FindAllStringSubmatchIndex(src, -1)
	layerOf := make(map[string]string) // 模块 id → 层号
	for i, s := range starts {
		end := len(src)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		num := src[s[2]:s[3]]
		for _, m := range moduleSecRe.FindAllStringSubmatch(src[s[0]:end], -1) {
			layerOf[m[1]] = num
		}
	}
	sanitize := func(id string) string { return "n_" + strings.ReplaceAll(id, "-", "_") }
	var b strings.Builder
	b.WriteString("flowchart LR\n")
	for _, m := range layers {
		num, label := strings.TrimPrefix(m[1], "L"), m[2]
		b.WriteString("  subgraph L" + num + "[\"" + m[1] + " " + label + "\"]\n")
		for id, l := range layerOf {
			if l == num {
				if name, ok := names[id]; ok {
					b.WriteString("    " + sanitize(id) + "[\"" + name + "\"]\n")
				}
			}
		}
		b.WriteString("  end\n")
	}
	for _, m := range flowEdgeRe.FindAllStringSubmatch(src, -1) {
		from, to, label := m[1], m[2], m[3]
		if _, ok := layerOf[from]; !ok {
			continue
		}
		if _, ok := layerOf[to]; !ok {
			continue
		}
		b.WriteString("  " + sanitize(from) + " -->|\"" + label + "\"| " + sanitize(to) + "\n")
	}
	return b.String()
}

// 全流程图相关：分层标签、模块注册、连线、KPI 卡片
var (
	flowLayerRe  = regexp.MustCompile(`class="layer-tag"[^>]*>\s*<b>(L\d+)</b>\s*<span>([^<{]+)</span>`)
	moduleIdNameRe = regexp.MustCompile(`id:\s*'([a-z0-9-]+)',\s*kind:\s*'[^']*',\s*name:\s*'([^']+)'`)
	flowEdgeRe   = regexp.MustCompile(`from:\s*'([a-z0-9-]+)',\s*to:\s*'([a-z0-9-]+)'[^}]*?label:\s*'([^']*)'`)
	kpiRe        = regexp.MustCompile(`class="kpi-chip[^"]*"[^>]*>\s*([^<{]+?)\s*<strong>`)
)

// extractKpiLabels 提取全流程图顶部的关键指标名称。
func extractKpiLabels(root, component string) []string {
	b, err := os.ReadFile(filepath.Join(root, "src", "web", "src", "pages", component))
	if err != nil {
		return nil
	}
	var out []string
	for _, m := range kpiRe.FindAllStringSubmatch(string(b), -1) {
		s := strings.TrimSpace(m[1])
		if s != "" && hasHan(s) && !containsStr(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// extractModuleNames 提取页面脚本里定义的模块/环节名称（保留出现顺序）。
func extractModuleNames(root, component string) []string {
	b, err := os.ReadFile(filepath.Join(root, "src", "web", "src", "pages", component))
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, m := range moduleNameRe.FindAllStringSubmatch(string(b), -1) {
		name := strings.TrimSpace(m[1])
		if name == "" || !hasHan(name) || strings.ContainsAny(name, "${}()") || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
		if len(out) >= 30 {
			break
		}
	}
	return out
}

// hasHan 是否包含汉字。
func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// 页面简介：h1 之后的说明段落（如「产品订单、裁床确认、工单下发与工序快照一体化管理」）
var introRe = regexp.MustCompile(`<h1[^>]*>[^<]*</h1>\s*<p[^>]*>(.*?)</p>`)

func extractPageIntro(root, component string) string {
	b, err := os.ReadFile(filepath.Join(root, "src", "web", "src", "pages", component))
	if err != nil {
		return ""
	}
	// 只在模板部分查找
	tpl := string(b)
	if i := strings.Index(tpl, "<template>"); i >= 0 {
		tpl = tpl[i:]
	}
	m := introRe.FindStringSubmatch(tpl)
	if m == nil {
		return ""
	}
	s := stripTagRe.ReplaceAllString(m[1], "")
	s = strings.Join(strings.Fields(s), "")
	if !hasHan(s) {
		return ""
	}
	return s
}

// 列表字段：模板中的表头（th）
var thRe = regexp.MustCompile(`<th[^>]*>(.*?)</th>`)

func extractTableColumns(root, component string) []string {
	b, err := os.ReadFile(filepath.Join(root, "src", "web", "src", "pages", component))
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, m := range thRe.FindAllStringSubmatch(string(b), -1) {
		s := stripTagRe.ReplaceAllString(m[1], "")
		s = strings.Join(strings.Fields(s), "")
		if s == "" || strings.ContainsAny(s, "{}") || !hasHan(s) || len([]rune(s)) > 12 || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if len(out) >= 12 {
			break
		}
	}
	return out
}

// joinLimited 用、「」连接并限制条数。
func joinLimited(items []string, n int) string {
	if len(items) > n {
		items = items[:n]
	}
	quoted := make([]string, 0, len(items))
	for _, it := range items {
		quoted = append(quoted, "「"+it+"」")
	}
	return strings.Join(quoted, "")
}

// 结构提取：标题（h2~h4）与层级/图例标签（layer-tag、legend-item 等）
var (
	hRe        = regexp.MustCompile(`<h([2-4])[^>]*>(.*?)</h[2-4]>`)
	labelItemRe = regexp.MustCompile(`<([a-z]+)[^>]*class="[^"]*(layer-tag|legend-item|module-title|section-title|card-title|group-title)[^"]*"[^>]*>(.*?)</[a-z]+>`)
	layerNoRe   = regexp.MustCompile(`^L\d+`)
	stripTagRe  = regexp.MustCompile(`<[^>]+>`)
)

// extractPageStructure 按界面层级提取“页面结构”：标题在前，其下的层级标签/图例缩进。
// 目的是让手册体现主次（而不是把所有文字拍平成一串），便于回答时按重点组织内容。
func extractPageStructure(root, component string) []string {
	b, err := os.ReadFile(filepath.Join(root, "src", "web", "src", "pages", component))
	if err != nil {
		return nil
	}
	tpl := string(b)
	if i := strings.Index(tpl, "<template>"); i >= 0 {
		tpl = tpl[i:]
	}
	text := func(raw string) string {
		s := stripTagRe.ReplaceAllString(raw, "")
		s = strings.Join(strings.Fields(s), "")
		s = strings.TrimSpace(s)
		// 跳过 Vue 模板表达式（如 {{flowModel['m-order']?.name}}）与空值
		if strings.ContainsAny(s, "{}") || strings.HasPrefix(s, ":") || !hasHan(s) {
			return ""
		}
		return s
	}
	var out []string
	seen := make(map[string]bool)
	add := func(line string) {
		if line == "" || seen[line] {
			return
		}
		seen[line] = true
		out = append(out, line)
	}
	for _, m := range hRe.FindAllStringSubmatch(tpl, -1) {
		if t := text(m[2]); t != "" && len([]rune(t)) <= 30 {
			add(t)
		}
	}
	var items []string
	for _, m := range labelItemRe.FindAllStringSubmatch(tpl, -1) {
		// layer-tag 里通常有 <b>L1</b><span>订单计划层</span>：合成后去掉 L 编号，只留名称
		raw := stripTagRe.ReplaceAllString(m[3], " ")
		t := strings.Join(strings.Fields(raw), "")
		t = layerNoRe.ReplaceAllString(t, "")
		if t == "" || strings.ContainsAny(t, "{}") || !hasHan(t) || len([]rune(t)) > 20 {
			continue
		}
		items = append(items, t)
	}
	for _, it := range items {
		add("  · " + it)
	}
	if len(out) > 40 {
		out = out[:40]
	}
	return out
}
func extractActionLabels(root, component string) []string {
	b, err := os.ReadFile(filepath.Join(root, "src", "web", "src", "pages", component))
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, m := range buttonRe.FindAllStringSubmatch(string(b), -1) {
		inner := tagRe.ReplaceAllString(m[1], "")
		inner = strings.Join(strings.Fields(inner), "")
		if inner == "" || strings.Contains(inner, "{{") || !labelOK.MatchString(inner) || seen[inner] {
			continue
		}
		seen[inner] = true
		out = append(out, inner)
		if len(out) >= 40 {
			break
		}
	}
	return out
}

// extractPageAPIs 提取页面组件中调用的接口路径前缀（模板字符串截到第一个 ${ 之前）。
func extractPageAPIs(root, component string) []string {
	b, err := os.ReadFile(filepath.Join(root, "src", "web", "src", "pages", component))
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, m := range apiCallRe.FindAllStringSubmatch(string(b), -1) {
		p := normalizeAPIPath(m[1])
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// normalizeAPIPath 截掉模板占位符与查询串；非绝对路径（如变量 path）返回空。
func normalizeAPIPath(p string) string {
	if i := strings.Index(p, "${"); i >= 0 {
		p = p[:i]
	}
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	p = strings.TrimRight(p, "/")
	if !strings.HasPrefix(p, "/") {
		return ""
	}
	return p
}

// routesFor 找出与页面接口前缀匹配的后端路由（按模式去重排序）。
func routesFor(apiPaths []string, routes []routePerm) []routePerm {
	seen := make(map[string]bool)
	var out []routePerm
	for _, rt := range routes {
		path := routePath(rt.Pattern)
		matched := false
		for _, ap := range apiPaths {
			if strings.HasPrefix(path, "/api/v1"+ap) {
				matched = true
				break
			}
		}
		if !matched || seen[rt.Pattern+" "+rt.Perms] {
			continue
		}
		seen[rt.Pattern+" "+rt.Perms] = true
		out = append(out, rt)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pattern < out[j].Pattern })
	return out
}

// buildAPICatalog 生成「接口目录」：接口 → 所需权限 → 使用它的页面（全部来自代码）。
// 让问答助手知道“要取某个数据可以调用哪个接口、需要什么权限”，并在无权限时拒绝取数。
func buildAPICatalog(root string, goFiles []string) string {
	routes := extractRoutes(root, goFiles)
	if len(routes) == 0 {
		return ""
	}
	routerMap := parseRouter(root)
	navs := parseNav(root)
	type pageInfo struct{ label, comp string }
	pages := make(map[string]pageInfo)
	for _, n := range navs {
		base := strings.Split(n.Path, "?")[0]
		if comp := routerMap[base]; comp != "" {
			if _, ok := pages[base]; !ok {
				pages[base] = pageInfo{label: n.Label, comp: comp}
			}
		}
	}
	// 反向映射：接口 → 调用它的页面
	usedBy := make(map[string][]string)
	for path, pi := range pages {
		for _, rt := range routesFor(extractPageAPIs(root, pi.comp), routes) {
			key := rt.Pattern + "|" + rt.Perms
			label := pi.label + "（" + path + "）"
			if !containsStr(usedBy[key], label) {
				usedBy[key] = append(usedBy[key], label)
			}
		}
	}
	// 按资源分组
	groups := make(map[string][]routePerm)
	var resOrder []string
	for _, rt := range routes {
		if strings.HasPrefix(rt.Pattern, "GET /api/v1/system/health") || strings.Contains(rt.Pattern, "/kb/") {
			continue
		}
		segs := strings.Split(strings.TrimPrefix(routePath(rt.Pattern), "/api/v1/"), "/")
		res := segs[0]
		if res == "" {
			continue
		}
		if _, ok := groups[res]; !ok {
			resOrder = append(resOrder, res)
		}
		groups[res] = append(groups[res], rt)
	}
	sort.Strings(resOrder)
	var out strings.Builder
	out.WriteString("# 平台接口目录（自动生成）\n\n")
	out.WriteString("本目录由后端路由注册（api.Handle）与前端页面代码自动生成：列出接口、所需权限点以及使用该接口的页面。\n")
	out.WriteString("使用规则：**当前账号没有对应权限点时，不得调用该接口获取数据**；回答时应说明缺少哪个权限点及如何开通。\n\n")
	for _, res := range resOrder {
		out.WriteString("## /api/v1/" + res + "\n\n")
		list := groups[res]
		sort.Slice(list, func(i, j int) bool { return list[i].Pattern < list[j].Pattern })
		for _, rt := range list {
			perm := rt.Perms
			if perm == "" {
				perm = "登录即可"
			} else {
				perm = "`" + perm + "`"
			}
			out.WriteString("- `" + rt.Pattern + "` → 需要 " + perm)
			if ps := usedBy[rt.Pattern+"|"+rt.Perms]; len(ps) > 0 {
				if len(ps) > 4 {
					ps = ps[:4]
				}
				out.WriteString("；页面：" + strings.Join(ps, "、"))
			}
			out.WriteString("\n")
		}
		out.WriteString("\n")
	}
	return out.String()
}

// routePath 取 "GET /api/v1/x" 中的路径部分。
func routePath(pattern string) string {
	if i := strings.Index(pattern, " "); i >= 0 {
		return pattern[i+1:]
	}
	return pattern
}
