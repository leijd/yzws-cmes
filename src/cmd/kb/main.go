// kb 平台知识库工具：把文档/代码语料切块索引，供 AI 代理与其他工具检索。
//
// 构建与使用（在仓库根目录执行）：
//
//	cd src && go build -o ../kb/bin/kb.exe ./cmd/kb
//	kb/bin/kb.exe sync   -manifest kb/manifest.yaml
//	kb/bin/kb.exe search "物料入库 没有权限"
//	kb/bin/kb.exe stats  -manifest kb/manifest.yaml
//
// P0 能力：docx/xlsx/txt/md/代码 → Markdown 文本 → 按标题切块 → BM25 关键词检索（中文二元组）。
// 后续 P1+：写入 Postgres、向量检索、/api/v1/kb/* 接口、MCP server（见 doc/知识库设计方案.md）。
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
)

func usage() {
	fmt.Fprint(os.Stderr, `平台知识库工具（kb）

用法：
  kb sync   [-manifest kb/manifest.yaml] [-root .] [-full] [-dry-run]
  kb search <关键词...> [-manifest kb/manifest.yaml] [-kind design] [-limit 5] [-json]
  kb get    <块ID|文档路径> [-manifest kb/manifest.yaml]
  kb stats  [-manifest kb/manifest.yaml]
  kb export [-format jsonl|md] [-out 文件] [-kind design]
  kb eval   [-file kb/eval/core.yaml] [-limit 5] [-min 0.8] [-v]
  kb gaps   [-design doc/YZWS-MES-详细设计-v0.02-003.md] [-out 文件]   # 代码 vs 设计文档差异清单
  kb ask    <问题> [-model ...] [-limit 5]     # 检索知识库并让大模型回答（需 OPENROUTER_API_KEY）
  kb serve  [-addr 127.0.0.1:8770]        # HTTP JSON 接口，供其他工具读取
  kb mcp                                 # MCP stdio server，供 AI 代理读取

示例：
  kb sync -manifest kb/manifest.yaml
  kb search "物料入库 没有权限"
  kb get "doc/YZWS-MES-详细设计-v0.02.md#004"
`)
}

// parseArgs 允许 flag 出现在位置参数之后（如 kb search "关键词" -limit 3）：
// Go 标准 flag 遇到第一个位置参数即停止解析，这里先把 flag 及其取值提到前面。
func parseArgs(fs *flag.FlagSet, args []string) error {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if len(a) > 1 && a[0] == '-' && a != "--" {
			flags = append(flags, a)
			name := strings.TrimLeft(a, "-")
			if !strings.Contains(name, "=") {
				if f := fs.Lookup(name); f != nil && !isBoolFlag(f) && i+1 < len(args) {
					i++
					flags = append(flags, args[i])
				}
			}
		} else {
			pos = append(pos, a)
		}
	}
	return fs.Parse(append(flags, pos...))
}

func isBoolFlag(f *flag.Flag) bool {
	type boolFlag interface{ IsBoolFlag() bool }
	bf, ok := f.Value.(boolFlag)
	return ok && bf.IsBoolFlag()
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "sync":
		err = cmdSync(args)
	case "search":
		err = cmdSearch(args)
	case "get":
		err = cmdGet(args)
	case "stats":
		err = cmdStats(args)
	case "export":
		err = cmdExport(args)
	case "serve":
		err = cmdServe(args)
	case "mcp":
		err = cmdMCP(args)
	case "eval":
		err = cmdEval(args)
	case "gaps":
		err = cmdGaps(args)
	case "ask":
		err = cmdAsk(args)
	case "help", "-h", "--help":
		usage()
	default:
		usage()
		os.Exit(1)
	}
	if err != nil && err != flag.ErrHelp {
		fmt.Fprintln(os.Stderr, "kb:", err)
		os.Exit(1)
	}
}
