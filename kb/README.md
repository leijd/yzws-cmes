# 平台知识库（KB）

把 `doc/`、`req/`、`wo/`、代码等语料切块索引，供 AI 代理和其他工具检索。
完整方案见 [`doc/知识库设计方案.md`](../doc/知识库设计方案.md)。

## 快速开始

在仓库根目录执行：

```powershell
# 1. 构建（一次即可）
cd src
go build -o ../kb/bin/kb.exe ./cmd/kb
cd ..

# 2. 增量索引（docx/xlsx 自动转 Markdown 文本）
kb/bin/kb.exe sync -manifest kb/manifest.yaml

# 3. 检索
kb/bin/kb.exe search "物料入库 没有权限"
kb/bin/kb.exe search "证据直播 存储" -kind design -limit 3

# 4. 查看命中块原文 / 整篇文档
kb/bin/kb.exe get "doc/YZWS-MES-详细设计-v0.02.md#004"
kb/bin/kb.exe get doc/YZWS-MES-详细设计-v0.02.md

# 5. 统计
kb/bin/kb.exe stats -manifest kb/manifest.yaml

# 5.1 AI 问答（默认 OpenRouter / Muse Ember 1.1，Key 读 OPENROUTER_API_KEY）
$env:OPENROUTER_API_KEY = "sk-or-..."
kb/bin/kb.exe ask "物料入库没有权限怎么办"

# 5.2 检索质量评测（hit@1 / hit@5 / MRR）
kb/bin/kb.exe eval -file kb/eval/core.yaml -v

# 6. 供其他工具读取：HTTP JSON 接口（默认仅本机）
kb/bin/kb.exe serve -addr 127.0.0.1:8770
#   GET /api/v1/kb/search?q=关键词&kind=design&limit=5
#   GET /api/v1/kb/doc/{块ID或文档路径}
#   GET /api/v1/kb/stats

# 7. 供 AI 代理读取：MCP stdio server（在 AI 工具的 MCP 配置里指向该命令）
kb/bin/kb.exe mcp

# 8. 导出给其他 RAG/工具
kb/bin/kb.exe export -format jsonl -out kb/.index/export.jsonl
kb/bin/kb.exe export -format md -kind design -out kb/.index/design.md
```

## 当前能力（P0+）

- 语料：Markdown / TXT / DOCX / XLSX / Go / SQL / TS / Vue / YAML 等纯文本格式。
- 切块：按 Markdown 标题层级，超长段落按窗口切分并重叠。
- 检索：BM25（中文按相邻二元组、拉丁按词），带元数据过滤与摘录。
- 读取端：CLI（`search/get/stats`）、HTTP JSON（`serve`）、MCP（`mcp`）、导出（`export`）。
- 索引：`kb/.index/index.json`（已 gitignore，可随时重建）。

## 后续（见设计方案）

P1 后端 KB 表 + `/api/v1/kb/search`（产品内权限过滤）；P2 向量检索与 `/api/v1/kb/ask`；P3 增量索引与评测。
