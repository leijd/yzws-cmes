package main

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// SourceRule 一条语料规则：命中 glob 的文件按 kind/audience 标注。
type SourceRule struct {
	Name       string `yaml:"name"`
	Glob       string `yaml:"glob"`
	Kind       string `yaml:"kind"`
	Audience   string `yaml:"audience"`
	TenantID   string `yaml:"tenant_id"`
	Permission string `yaml:"permission"`
}

// Manifest 语料清单，见 kb/manifest.yaml。
type Manifest struct {
	Index   string       `yaml:"index"`
	Exclude []string     `yaml:"exclude"`
	Sources []SourceRule `yaml:"sources"`
}

func loadManifest(p string) (*Manifest, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := yaml.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m.Index == "" {
		m.Index = "kb/.index/index.json"
	}
	return &m, nil
}

// expandGlob 展开支持 ** 的 glob，返回相对 root 的 / 分隔路径（已排序）。
func expandGlob(root, pattern string) ([]string, error) {
	pattern = filepath.ToSlash(pattern)
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if d.IsDir() {
			// 跳过明显的无关目录，避免遍历 node_modules / .git
			base := path.Base(rel)
			if base == ".git" || base == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if matchGlob(pattern, rel) {
			out = append(out, rel)
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// matchGlob 逐段匹配，** 匹配任意数量（含零）的路径段。
func matchGlob(pattern, name string) bool {
	return matchSegments(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

func matchSegments(ps, ns []string) bool {
	if len(ps) == 0 {
		return len(ns) == 0
	}
	if ps[0] == "**" {
		for i := 0; i <= len(ns); i++ {
			if matchSegments(ps[1:], ns[i:]) {
				return true
			}
		}
		return false
	}
	if len(ns) == 0 {
		return false
	}
	if ok, _ := path.Match(ps[0], ns[0]); !ok {
		return false
	}
	return matchSegments(ps[1:], ns[1:])
}

// excluded 判断相对路径是否命中排除规则。
func excluded(rel string, patterns []string) bool {
	for _, p := range patterns {
		if matchGlob(p, rel) {
			return true
		}
	}
	return false
}
