package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var createTableRe = regexp.MustCompile(`(?i)CREATE TABLE (?:IF NOT EXISTS )?([a-z_][a-z0-9_]*)`)

// cmdGaps 生成「代码 vs 最新设计文档」差异清单，作为补写设计文档的输入。
// 判断规则：页面按路由路径、接口按资源名、数据表按表名在基准文档中全文匹配（可能有误报）。
func cmdGaps(args []string) error {
	fs := flag.NewFlagSet("gaps", flag.ExitOnError)
	root := fs.String("root", ".", "仓库根目录")
	design := fs.String("design", "doc/YZWS-MES-详细设计-v0.02-003.md", "最新设计文档路径")
	outPath := fs.String("out", "", "输出文件（相对仓库根目录，默认 stdout）")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	docBytes, err := os.ReadFile(filepath.Join(*root, filepath.FromSlash(*design)))
	if err != nil {
		return err
	}
	doc := string(docBytes)

	// 1) 页面：菜单页面 + 路由表中其他静态页面
	routerMap := parseRouter(*root)
	navs := parseNav(*root)
	navPaths := make(map[string]bool)
	var pages []string
	for _, n := range navs {
		base := strings.Split(n.Path, "?")[0]
		navPaths[base] = true
		if !strings.Contains(doc, base) {
			pages = append(pages, n.Label+"（"+base+"）")
		}
	}
	for p := range routerMap {
		if navPaths[p] || strings.Contains(doc, p) {
			continue
		}
		// 动态路由（如 /orders/:id/production-monitor）按最后一个静态段判断是否被文档覆盖
		check := p
		if strings.Contains(p, ":") {
			check = ""
			for _, seg := range strings.Split(p, "/") {
				if seg != "" && !strings.HasPrefix(seg, ":") {
					check = seg
				}
			}
		}
		if check != "" && strings.Contains(doc, check) {
			continue
		}
		pages = append(pages, p)
	}
	sort.Strings(pages)

	// 2) 接口资源：/api/v1/<资源> 的第一段
	goFiles, err := expandGlob(*root, "src/internal/**/*.go")
	if err != nil {
		return err
	}
	lowerDoc := strings.ToLower(doc)
	resSeen := make(map[string]bool)
	var resources []string
	for _, rt := range extractRoutes(*root, goFiles) {
		segs := strings.Split(strings.TrimPrefix(routePath(rt.Pattern), "/api/v1/"), "/")
		res := segs[0]
		if res == "" || resSeen[res] {
			continue
		}
		resSeen[res] = true
		if !strings.Contains(lowerDoc, strings.ToLower(res)) {
			resources = append(resources, "/api/v1/"+res)
		}
	}
	sort.Strings(resources)

	// 3) 数据表：迁移脚本中的 CREATE TABLE
	migrations, err := expandGlob(*root, "src/internal/database/migrations/*.sql")
	if err != nil {
		return err
	}
	tblSeen := make(map[string]bool)
	var tables []string
	for _, rel := range migrations {
		b, err := os.ReadFile(filepath.Join(*root, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		for _, m := range createTableRe.FindAllStringSubmatch(string(b), -1) {
			tbl := strings.ToLower(m[1])
			if tblSeen[tbl] {
				continue
			}
			tblSeen[tbl] = true
			if !strings.Contains(lowerDoc, tbl) {
				tables = append(tables, tbl)
			}
		}
	}
	sort.Strings(tables)

	var b strings.Builder
	b.WriteString("# 代码与最新设计文档差异清单（自动生成）\n\n")
	b.WriteString("对比基准：`" + *design + "`\n\n")
	b.WriteString("说明：以下条目在前后端代码中存在，但基准设计文档未提及（按名称全文匹配，可能有误报）。\n")
	b.WriteString("处理方式：逐项确认后补写进设计文档；确认无需补充的勾掉即可。\n\n")
	writeGapList(&b, "页面（前端路由/菜单）", pages)
	writeGapList(&b, "接口资源（后端路由 `/api/v1/<资源>`）", resources)
	writeGapList(&b, "数据表（迁移脚本 `CREATE TABLE`）", tables)

	text := b.String()
	if *outPath == "" {
		fmt.Print(text)
		return nil
	}
	if err := os.WriteFile(filepath.Join(*root, filepath.FromSlash(*outPath)), []byte(text), 0o644); err != nil {
		return err
	}
	fmt.Printf("已写入 %s\n", *outPath)
	return nil
}

func writeGapList(b *strings.Builder, title string, items []string) {
	fmt.Fprintf(b, "## %s（%d 项）\n\n", title, len(items))
	if len(items) == 0 {
		b.WriteString("（无差异）\n\n")
		return
	}
	for _, it := range items {
		b.WriteString("- [ ] " + it + "\n")
	}
	b.WriteString("\n")
}
