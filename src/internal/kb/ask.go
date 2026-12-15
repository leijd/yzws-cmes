package kb

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"

	"clothp/internal/aiclient"
	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"clothp/internal/kbsearch"
)

// maxAskContext 送给模型的资料片段数。
const maxAskContext = 5

// maxHistory 送入模型的历史消息数上限，避免长对话挤占资料上下文。
const maxHistory = 6

// 图片提问限制：最多 2 张，单张 data URL 不超过 3MB（约 2MB 原图），请求体不超过 8MB。
const (
	maxImages       = 2
	maxImageDataLen = 3 << 20
	maxAskBodyBytes = 8 << 20
)

const askSystemPrompt = `你是制衣 MES 平台的问答助手，面向制衣厂的管理员与员工。只依据给出的资料片段回答，不要编造。
回答结构（按此顺序，主次分明）：
1. 第一句直接回答问题（是什么/在哪/能不能）。
2. 主体：按页面或业务的层次组织 3-5 条要点（例如：页面结构分层 → 每层有什么模块 → 关键指标字段）；先讲整体与核心，再讲细节，不要把所有字段平铺成一串。
3. 最后一句给出可立即执行的动作或下一步建议（可选）。

画流程图：
- 当问题涉及流程、流转、环节、节点，或用户要求“画一下/图示/流程图”时，在文字说明之后追加一个 Mermaid 流程图代码块（用三个反引号包围，语言标记写 mermaid），代码块内容示例如下：
  flowchart LR
    A[节点名] -->|单据或动作| B[节点名]
- 图要小（节点 ≤ 20 个），节点名用资料里的中文名词，箭头标签写单据/动作（如「备料指令」「扎号投产」）；不要编造资料中没有的节点。
- 若资料里已经有现成的 mermaid 代码，直接沿用，不要改写。
- 文字部分仍需先概括，图只作为补充。

涉及“全流程/流程/流转/节点”时，必须按以下顺序讲清楚（可参考资料中的《生产全流程说明》与 page-manual 的“全流程分层”）：
- 先分类：L1 订单计划层 → L2 物料与裁剪 → L3 工序生产层 → L4 质量检验层 → L5 异常闭环层 → L6 入库交付层（只说名称，不展开）；
- 再讲层内节点：每层有哪些模块（如 L2 有物料准备模块、裁剪模块）；
- 再讲流向：节点之间用什么单据/动作流动（如「产品订单模块 —备料指令→ 物料准备模块」），说明异常闭环会回到入库/交付；
- 最后讲关键指标：订单数、实裁、入库、未出货、返工、报废、补做、缺件。

硬性要求：
- 不问权限就不谈权限，不问接口就不列接口；禁止输出「### 权限核对」「### 主要数据接口」这类附加章节。
- 问“这个页面是什么/有什么内容/有什么功能”时，只讲界面上能看到的内容（区块、分层、指标、按钮），不要列接口清单。
- 如果提供了“用户当前所在页面”且问题与该页面有关，只回答该页面，不要罗列其他共用同一权限点的页面。
- 页面功能优先参考《平台操作手册》（page-manual）条目，按其中的“页面结构/页面内容/页面操作”组织答案。
- 涉及权限问题时，对照“当前登录账号已拥有的权限点”指出缺少哪个权限点，并说明由谁、在哪里开通（用户角色权限 → 勾选 → 保存）。
- 资料不足以回答时，坦诚说明“资料中没有找到”，给出 1-3 个可尝试的关键词或下一步建议。
- 只使用资料中出现的专有名词、页面名与业务术语；不要引入资料中没有的同义词或行业叫法，拿不准时直接使用页面标题或原文用词。
- 用户询问某类业务数据（如裁床单、工单、任务、返工单、订单、待办）的数量、状态、列表时，系统会自动附上「实时数据」，请基于它概括回答；若没有实时数据，说明该数据暂不支持查询或当前账号缺少权限，不要说“资料中没有”。
- 如果用户问题上方提供了「实时数据」，系统会把它单独以表格展示在回答下方，你**不要重复粘贴表格内容**，只需用 1-3 句概括要点（共几条、状态/类型分布、值得注意的记录、缺少哪些权限等）；不得编造数据。
- 若实时数据显示「权限不足……（需要 xxx）」，必须如实告知用户缺少哪个权限点、由管理员在「用户角色权限」中开通后再查询，绝不能编造数据；不要尝试绕过权限。
- 用户要求查看/展示数据时，先对照《平台接口目录》（api-catalog）判断需要哪个权限点；没有权限就不要承诺可以获取数据。
- 当用户问“某个页面/某功能在哪”时，回答末尾给出可点击进入的页面路径（如 /orders/C03）。
- 用简体中文，语言通顺：每条要点用名词短语开头（如「页面结构」「关键指标」），避免直接堆砌代码字段名或英文字段；分点简洁，不超过 500 字；不要输出与问题无关的免责声明。`

type askRequest struct {
	Question string           `json:"question"`
	History  []askHistoryItem `json:"history,omitempty"`
	Page     string           `json:"page,omitempty"`   // 用户当前所在页面，如「产品订单管理（/orders/C03）」
	Images   []string         `json:"images,omitempty"` // 图片 data URL（最多 maxImages 张）
	Model    string           `json:"model,omitempty"`  // 选择的模型；空或 auto 表示自动混用
}

// askHistoryItem 多轮对话中的一条历史（仅文本，不含知识卡片）。
type askHistoryItem struct {
	Role string `json:"role"` // user|bot
	Text string `json:"text"`
}

// pagePathRe 从页面描述中提取路由路径，如「生产工单管理（/tasks/D01）」→ /tasks/D01。
var pagePathRe = regexp.MustCompile(`/[A-Za-z0-9_\-./:]+`)

func extractPagePath(page string) string {
	m := pagePathRe.FindString(page)
	return strings.TrimRight(m, "/.,;；）)")
}

// retrieve 检索当前身份可见的知识片段。
// 当前页面问题优先返回该页的操作手册条目（按路由路径精确匹配），
// 再补充问题相关的其他资料，避免通用提问被其他页面手册挤掉。
func retrieve(q, page string, searcher *kbsearch.Searcher, keep visible) []hitView {
	seen := make(map[string]bool)
	out := make([]hitView, 0, maxAskContext)
	add := func(hits []kbsearch.Hit) {
		for _, h := range hits {
			if len(out) >= maxAskContext || seen[h.Chunk.ID] || !keep(h.Chunk) {
				continue
			}
			seen[h.Chunk.ID] = true
			out = append(out, viewOf(h, q))
		}
	}
	pageHit := false
	if page = strings.TrimSpace(page); page != "" {
		if path := extractPagePath(page); path != "" {
			hits := searcher.ChunksByHeading(path, "manual", 2)
			if len(hits) > 0 {
				pageHit = true
				add(hits)
			}
		}
		if !pageHit {
			hits := searcher.Search(page, "manual", 2)
			if len(hits) > 0 {
				pageHit = true
				add(hits)
			}
		}
	}
	if !pageHit {
		add(searcher.Search(q, "manual", 2))
	}
	add(searcher.Search(q, "", 40))
	return out
}

// buildMessages 组装系统提示、历史与当前问题（含编号资料与可选的图片）。
func buildMessages(q string, history []askHistoryItem, ctxHits []hitView, granted []string, page string, images []string, liveText string) []chatMessage {
	msgs := []chatMessage{{Role: "system", Content: askSystemPrompt}}
	if len(history) > maxHistory {
		history = history[len(history)-maxHistory:]
	}
	for _, it := range history {
		text := strings.TrimSpace(it.Text)
		if text == "" {
			continue
		}
		role := "user"
		if it.Role == "bot" {
			role = "assistant"
		}
		msgs = append(msgs, chatMessage{Role: role, Content: text})
	}
	last := chatMessage{Role: "user", Content: buildAskPrompt(q, ctxHits, granted, page, liveText)}
	if len(images) > 0 {
		parts := []aiclient.ContentPart{{Type: "text", Text: last.Content.(string)}}
		for _, img := range images {
			parts = append(parts, aiclient.ContentPart{Type: "image_url", ImageURL: &aiclient.ImageURL{URL: img}})
		}
		last.Content = parts
	}
	return append(msgs, last)
}

// buildAskPrompt 组装带编号的资料片段，并附上当前账号权限与所在页面，便于准确回答。
func buildAskPrompt(q string, hits []hitView, granted []string, page string, liveText string) string {
	var b strings.Builder
	b.WriteString("问题：" + q + "\n\n")
	if liveText = strings.TrimSpace(liveText); liveText != "" {
		b.WriteString(liveText + "\n\n")
	}
	if page = strings.TrimSpace(page); page != "" {
		if rs := []rune(page); len(rs) > 200 {
			page = string(rs[:200])
		}
		b.WriteString("用户当前所在页面：" + page + "\n\n")
	}
	if len(granted) > 0 {
		if granted[0] == "*" {
			b.WriteString("当前账号：平台超级管理员（拥有全部权限）。\n\n")
		} else {
			b.WriteString("当前登录账号已拥有的权限点（英文码）：" + strings.Join(granted, "、") + "\n")
			b.WriteString("（若问题与“没有权限”有关，请对照此列表指出缺少的权限点，不要臆造列表中不存在的权限。）\n\n")
		}
	}
	b.WriteString("资料：\n")
	for i, h := range hits {
		fmt.Fprintf(&b, "[%d] 来源：%s", i+1, h.DocID)
		if h.Heading != "" {
			b.WriteString(" › " + h.Heading)
		}
		b.WriteString("\n" + h.Content + "\n\n")
	}
	return b.String()
}

// grantedPermissions 返回账号已授权的权限点（排序、去重、最多 300 个）。
func grantedPermissions(perms map[string]bool) []string {
	out := make([]string, 0, len(perms))
	for code, ok := range perms {
		if ok {
			out = append(out, code)
		}
	}
	sort.Strings(out)
	if len(out) > 300 {
		out = out[:300]
	}
	return out
}

// askReady 校验 AI 配置与 API Key，返回可读错误。
func (s *server) askReady() error {
	cfg := s.api.Config.AI
	hasProviders := len(cfg.Providers) > 0
	if !hasProviders && (cfg.BaseURL == "" || cfg.ChatModel == "") {
		return httpapi.Error(http.StatusServiceUnavailable, "AI_NOT_CONFIGURED", "AI 问答未配置（ai.base_url / ai.chat_model）")
	}
	// Key 只从环境变量读取：取不到时明确告知变量名，便于排查；多个 Key/提供方时任一有值即可
	var names []string
	names = append(names, aiclient.EnvNames(cfg.APIKeyEnv)...)
	for _, p := range cfg.Providers {
		names = append(names, aiclient.EnvNames(p.APIKeyEnv)...)
	}
	if len(names) > 0 {
		hasKey := false
		for _, n := range names {
			if os.Getenv(n) != "" {
				hasKey = true
				break
			}
		}
		if !hasKey {
			return httpapi.Error(http.StatusServiceUnavailable, "AI_NOT_CONFIGURED", "服务器缺少 AI API Key（环境变量 "+strings.Join(names, " / ")+" 均未设置）")
		}
	}
	return nil
}

// decodeAsk 解析并校验问答请求。
func decodeAsk(r *http.Request) (askRequest, string, error) {
	var in askRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return in, "", httpapi.Error(http.StatusBadRequest, "INVALID_ARGUMENT", "请求体不是有效的 JSON")
	}
	q := strings.TrimSpace(in.Question)
	if q == "" {
		return in, "", httpapi.Error(http.StatusBadRequest, "INVALID_ARGUMENT", "question 不能为空")
	}
	if len(in.Images) > maxImages {
		return in, "", httpapi.Error(http.StatusBadRequest, "INVALID_ARGUMENT", fmt.Sprintf("最多上传 %d 张图片", maxImages))
	}
	for _, img := range in.Images {
		if !strings.HasPrefix(img, "data:image/") || !strings.Contains(img, ";base64,") {
			return in, "", httpapi.Error(http.StatusBadRequest, "INVALID_ARGUMENT", "图片格式无效（需为 base64 data URL）")
		}
		if len(img) > maxImageDataLen {
			return in, "", httpapi.Error(http.StatusBadRequest, "INVALID_ARGUMENT", "图片过大（单张不超过约 2MB）")
		}
	}
	return in, q, nil
}

// doAsk 检索相关知识片段后调用 LLM 生成带引用的回答。
func (s *server) doAsk(w http.ResponseWriter, r *http.Request, searcher *kbsearch.Searcher, keep visible, granted []string, live ...func(string) string) error {
	liveFn := func(string) string { return "" }
	if len(live) > 0 && live[0] != nil {
		liveFn = live[0]
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAskBodyBytes)
	in, q, err := decodeAsk(r)
	if err != nil {
		return err
	}
	ctxHits := retrieve(q, in.Page, searcher, keep)
	liveText := liveFn(q)
	if len(ctxHits) == 0 && liveText == "" {
		// 不返回兜底话术：前端继续回退到检索/本地静态知识，也避免无意义的 LLM 调用
		return httpapi.JSON(w, http.StatusOK, map[string]any{"answer": "", "hits": []any{}})
	}
	if err := s.askReady(); err != nil {
		return err
	}
	answer, err := s.chat(r.Context(), buildMessages(q, in.History, ctxHits, granted, in.Page, in.Images, liveText), in.Model)
	if err != nil {
		return httpapi.Error(http.StatusBadGateway, "AI_UPSTREAM_FAILED", "AI 服务调用失败："+err.Error())
	}
	return httpapi.JSON(w, http.StatusOK, map[string]any{"answer": answer, "hits": ctxHits, "live": liveText})
}

// doAskStream 以 SSE 流式返回：先发 hits，再逐段发 delta，最后 done/error。
func (s *server) doAskStream(w http.ResponseWriter, r *http.Request, searcher *kbsearch.Searcher, keep visible, granted []string, live ...func(string) string) error {
	liveFn := func(string) string { return "" }
	if len(live) > 0 && live[0] != nil {
		liveFn = live[0]
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAskBodyBytes)
	in, q, err := decodeAsk(r)
	if err != nil {
		return err
	}
	ctxHits := retrieve(q, in.Page, searcher, keep)
	liveText := liveFn(q)
	if len(ctxHits) == 0 && liveText == "" {
		return httpapi.JSON(w, http.StatusOK, map[string]any{"answer": "", "hits": []any{}})
	}
	if err := s.askReady(); err != nil {
		return err
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		return httpapi.Error(http.StatusInternalServerError, "STREAM_UNSUPPORTED", "当前服务器不支持流式响应")
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_ = writeSSE(w, "hits", map[string]any{"hits": ctxHits})
	if liveText != "" {
		_ = writeSSE(w, "live", map[string]any{"text": liveText})
	}
	flusher.Flush()

	answer, err := s.chatStream(r.Context(), buildMessages(q, in.History, ctxHits, granted, in.Page, in.Images, liveText), in.Model, func(delta string) error {
		if err := writeSSE(w, "delta", map[string]any{"text": delta}); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	})
	if err != nil {
		_ = writeSSE(w, "error", map[string]any{"message": err.Error()})
	} else {
		_ = writeSSE(w, "done", map[string]any{"answer": answer})
	}
	flusher.Flush()
	return nil
}

// writeSSE 输出一条 SSE 事件（data 为带 type 字段的 JSON）。
func writeSSE(w http.ResponseWriter, typ string, payload map[string]any) error {
	if payload == nil {
		payload = map[string]any{}
	}
	payload["type"] = typ
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "data: %s\n\n", b)
	return err
}

func (s *server) askTenant(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	_, _, tenant := s.snapshot()
	return s.doAsk(w, r, tenant, visibleToTenant(p), grantedPermissions(p.Permissions), func(q string) string { return s.liveData(r.Context(), p, q) })
}

func (s *server) askPlatform(w http.ResponseWriter, r *http.Request, p auth.PlatformPrincipal) error {
	_, all, _ := s.snapshot()
	return s.doAsk(w, r, all, visibleToPlatform(p), platformGranted(p), func(string) string { return "" })
}

func (s *server) askStreamTenant(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	_, _, tenant := s.snapshot()
	return s.doAskStream(w, r, tenant, visibleToTenant(p), grantedPermissions(p.Permissions), func(q string) string { return s.liveData(r.Context(), p, q) })
}

func (s *server) askStreamPlatform(w http.ResponseWriter, r *http.Request, p auth.PlatformPrincipal) error {
	_, all, _ := s.snapshot()
	return s.doAskStream(w, r, all, visibleToPlatform(p), platformGranted(p), func(string) string { return "" })
}

// platformGranted 平台人员的权限点；超级管理员用 "*" 表示全部。
func platformGranted(p auth.PlatformPrincipal) []string {
	if p.Role == "super" {
		return []string{"*"}
	}
	return grantedPermissions(p.Permissions)
}
