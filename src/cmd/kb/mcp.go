package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"clothp/internal/kbsearch"
)

// cmdMCP 以 MCP（Model Context Protocol）stdio server 方式暴露知识库，
// 供 AI 代理（OpenCode / Claude / Cursor 等）直接调用。
// 协议：JSON-RPC 2.0，stdin/stdout 逐行 JSON；日志只能写 stderr。
func cmdMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	manifestPath := fs.String("manifest", "kb/manifest.yaml", "语料清单路径")
	root := fs.String("root", ".", "仓库根目录")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	store, err := openIndex(*manifestPath, *root)
	if err != nil {
		return err
	}
	searcher := kbsearch.NewSearcher(store)

	dec := json.NewDecoder(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	for {
		var req rpcRequest
		if err := dec.Decode(&req); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		// 通知（无 id，如 notifications/initialized）不需要响应
		if req.ID == nil {
			continue
		}
		var result any
		var rerr *rpcError
		switch req.Method {
		case "initialize":
			var in struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			_ = json.Unmarshal(req.Params, &in)
			ver := in.ProtocolVersion
			if ver == "" {
				ver = "2024-11-05"
			}
			result = map[string]any{
				"protocolVersion": ver,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "clothp-kb", "version": "0.1.0"},
			}
		case "ping":
			result = map[string]any{}
		case "tools/list":
			result = map[string]any{"tools": mcpTools()}
		case "tools/call":
			var in struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := json.Unmarshal(req.Params, &in); err != nil {
				rerr = &rpcError{Code: -32602, Message: "参数无效: " + err.Error()}
				break
			}
			res, err := callMCPTool(searcher, store, in.Name, in.Arguments)
			if err != nil {
				rerr = &rpcError{Code: -32602, Message: err.Error()}
			} else {
				result = res
			}
		default:
			rerr = &rpcError{Code: -32601, Message: "method not found: " + req.Method}
		}
		if err := enc.Encode(rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result, Error: rerr}); err != nil {
			return err
		}
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// mcpTools 声明对外暴露的工具及其入参 schema。
func mcpTools() []map[string]any {
	obj := func(props map[string]any, required ...string) map[string]any {
		m := map[string]any{"type": "object", "properties": props}
		if len(required) > 0 {
			m["required"] = required
		}
		return m
	}
	return []map[string]any{
		{
			"name":        "kb_search",
			"description": "在平台知识库中检索（设计文档、需求、测试记录、代码、帮助内容）。返回块ID、来源、标题路径与摘录。",
			"inputSchema": obj(map[string]any{
				"query": map[string]any{"type": "string", "description": "检索关键词，中文或英文"},
				"kind":  map[string]any{"type": "string", "description": "可选类型：design/requirement/testcase/help/guide/code/schema/doc"},
				"limit": map[string]any{"type": "integer", "description": "返回条数，默认 5"},
			}, "query"),
		},
		{
			"name":        "kb_get",
			"description": "按块ID（如 doc/x.md#004）或文档路径取知识库原文。",
			"inputSchema": obj(map[string]any{
				"id": map[string]any{"type": "string", "description": "块ID或文档路径"},
			}, "id"),
		},
		{
			"name":        "kb_stats",
			"description": "知识库规模统计（按类型的文档数与块数）。",
			"inputSchema": obj(map[string]any{}),
		},
	}
}

// callMCPTool 执行工具调用，返回 MCP 的 content 结果。
func callMCPTool(s *kbsearch.Searcher, store *kbsearch.Store, name string, raw json.RawMessage) (map[string]any, error) {
	switch name {
	case "kb_search":
		var in struct {
			Query string `json:"query"`
			Kind  string `json:"kind"`
			Limit int    `json:"limit"`
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		if strings.TrimSpace(in.Query) == "" {
			return nil, errors.New("query 不能为空")
		}
		if in.Limit <= 0 {
			in.Limit = 5
		}
		var b strings.Builder
		hits := s.Search(in.Query, in.Kind, in.Limit)
		if len(hits) == 0 {
			b.WriteString("没有命中。")
		}
		for i, h := range hits {
			heading := h.Chunk.Heading
			if heading == "" {
				heading = "（无标题）"
			}
			fmt.Fprintf(&b, "%d) [%s] %s › %s（score %.2f）\n%s\nchunk: %s\n\n",
				i+1, h.Chunk.Kind, h.Chunk.DocID, heading, h.Score,
				kbsearch.Snippet(h.Chunk.Content, in.Query, 160), h.Chunk.ID)
		}
		return toolText(b.String()), nil
	case "kb_get":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		text, ok := kbsearch.DocumentText(store, in.ID)
		if !ok {
			return toolText("未找到: " + in.ID), nil
		}
		return toolText(text), nil
	case "kb_stats":
		return toolText(store.FormatStats()), nil
	default:
		return nil, fmt.Errorf("未知工具 %s", name)
	}
}

func toolText(s string) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": s}}}
}
