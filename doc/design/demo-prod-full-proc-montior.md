# 产品订单生产全流程图 · 设计文档

| 项 | 内容 |
|---|---|
| 文档路径 | `doc/design/demo-prod-full-proc-montior.md`（文件名沿用需求拼写 `montior`） |
| 文档版本 | v1.0 |
| 日期 | 2026-12-09 |
| 需求 | 针对“产品订单生产全流程图实现”的需求，参考 `doc/demo/prod-full-proc/index.html` 编写设计 |
| 参考 Demo | `doc/demo/prod-full-proc/index.html`（单文件交互演示：多订单列表 →「全流程监控」→ 6 层分层流程图 → 逐级下钻；含 14 步自动演示动画） |
| 代码基线 | `src/` Go 后端 + `src/web/` Vue 3 + Vite + TypeScript 前端；见 `AGENTS.md` |
| 产品路由 | 订单列表 `/orders/C03`；目标流程图 `/orders/:id/production-monitor` |
| 接口 | `GET /api/v1/projects/{id}/production-monitor`（可选 `?work_order_id=`），权限 `project:read,progress:read`（任一满足），租户隔离 `p.TenantID` |
| 实现口径 | 本文标注“现状”的内容已在工作区核对；标注“目标”“待办”“待确认”的内容为设计要求，不代表已实现。本任务只产出设计文档，不改业务代码 |

---

## 1. 背景与目标

### 1.1 业务场景

制衣厂在**产品订单管理**页查看多个客户订单，需要对**任一产品订单**一键打开“生产全流程图”，把订单从下单、物料、裁剪、工序生产、质量检验、返工/报废/补做/缺件闭环、成品入库到发货交付，在一张分层流程图上呈现**真实业务数据、当前进度、异常分量与单据来源**。用户可对每个业务模块或子模块点击「详细 →」，逐级下钻查看关键指标、明细记录与子级明细，最终定位到订单、工单、单据、扎号、工序、问题件等具体记录。

### 1.2 核心目标

1. **一图看全流程**：固定 6 层、N 个业务模块、M 个子模块的分层布局，不随订单数据增删而破坏布局；子模块为单行横排，箭头只走预留通道，避免线条穿框、穿线、交叉。
2. **真实数据**：所有数字、状态、明细来自后端聚合查询，不使用 Demo 中的硬编码 `ORDERS`；未发生环节以 `0` / `—` /“暂无”呈现，不造假数据。
3. **可下钻**：任意模块与子模块均有 `detail`；`DetailNode` 递归 `children`；面包屑、返回上一级、回到任意层级；子级入口带前 3 个字段摘要。
4. **订单粒度**：从订单列表任意一行进入对应订单；支持按工单筛选（目标语义见 §9.4）；订单号、产品、客户、货期、交付、异常 KPI 在顶部横幅汇总。
5. **与现有系统融合**：复用 `api`、`formatTime`、`statusText`、`ModalDialog`、`PageState`、`ProductImage`、`FilterSelect`、`httpapi`、`production.Register`、租户/权限/审计约定；不另起一套组件库或 API 风格。
6. **只读监控**：本页是监控/查看页，不在图上直接创建/修改返工单、补做单、报废、缺件、入库或发货；业务动作仍在对应模块完成。允许刷新、筛选、下钻、返回。

### 1.3 Demo → 产品映射

| Demo（`doc/demo/prod-full-proc/index.html`） | 产品目标 |
|---|---|
| `ORDERS` 硬编码 5 单，含 `id/product/styleNo/customer/orderQty/...` | `project` + `product` + `customer` + `work_order` 真实记录；字段映射见 §8.3 |
| `renderOrdersTable()` | `OrdersPage.vue` 产品订单列表；已有「编辑 / 全流程监控 / 删除」按钮框架，「全流程监控」已调用 `openFullProcessMonitor` |
| `data-open-order` → `jumpDirectToOrderFlow(order)` | `openFullProcessMonitor(item)` → `window.open(router.resolve(\`/orders/${item.id}/production-monitor\`).href, '_blank', 'noopener,noreferrer')`；产品页可在当前页或新标签打开，推荐沿用新标签 |
| `renderFlowchart(order)` + `buildOrderModel(o)` | `ProductOrderMonitorPage.vue` + `build` 逻辑（`flowModel`）+ `GET /projects/{id}/production-monitor` |
| `renderModule()` / `renderSubmodule()` | `section.module` / `article.submodule`；模块/子模块 `FlowCardNode` |
| `EDGES` + `drawEdges()` + `roundedPolyline()` | `edgeSpecs` + `computeEdges()` + `roundedPolyline()`；SVG `RenderedEdge` |
| `openDetail()` + `renderDialog()` + `detailStack` + `data-drill` + `data-crumb` + `data-back` | `openDetail()` + `drillDown()` + `jumpCrumb()` + `popDetail()` + `closeDetail()` + `detailStack` + `ModalDialog` |
| 14 步 `STEPS` 播放器 + `applyStepIndex()` + `scheduleNext()` + 游标 + 波纹 | 核心为“全量展示 + 下钻”；14 步自动演示作为可选 `presentation mode`（§9.7） |
| 返回订单列表 `btn-back-orders` / `startReplay` | `router.push('/orders/C03')` / `load()` / 新标签关闭 |

### 1.4 非目标

- 不重建订单、工单、裁剪、报工、质检、返工、补做、缺件、入库、发货等业务表与状态机；本页只读聚合。
- 不把 Demo 的演示数据、假表格行、虚构库存、虚构人员、虚构单据带入生产。
- 不改变现有 `rework_order` `kind=rework|remake`、`bundle_quality_split` `normal|rework|remake|scrapped|shortage` 五分量口径。
- 不在本设计中要求引入第三方流程图库；现有自绘 SVG + CSS Grid/Flex 已满足“固定六层、单行横排、预留通道”的核心约束。
- 不承诺移动端窄屏的全图等比缩放；首版采用横向滚动（`.canvas-scroll` + `min-width`），响应式优化列入后续。

---

## 2. 现状基线与缺口

### 2.1 已存在（工作区核对）

**后端**

- `src/internal/production/production_monitor.go`：`registerProductionMonitor(api)`；`GET /api/v1/projects/{id}/production-monitor`；`getProjectProductionMonitor()` 聚合订单、工单、物料、裁剪、工序、质检、返工/补做/复检/报废/缺件、成品入库、发货与退货；`work_order_id` 查询参数；`mode=work_order|product_route_preview`；`remaining_days`；`current_node`；`generated_at`；错误 `404 NOT_FOUND 产品订单不存在`。
- `src/internal/production/catalog.go`：`Register()` 已调用 `registerProductionMonitor(api)`。
- `src/internal/httpapi/api.go`：`Handle()` 支持逗号分隔权限点，**任一满足即放行**；认证；密码改写检查；`RecordDenied`；60s `requestTimeout`（个别长任务豁免，本接口不豁免）。
- 权限点 `project:read`、`progress:read` 已存在；`project` / `progress` 等角色模板含相应权限。
- 数据库表（迁移中可见）：`project`, `product`, `customer`, `work_order`, `work_order_process_snapshot`, `product_process`, `process_definition`, `production_task`, `process_progress_projection`, `work_report`, `material_receipt`, `material_receipt_line`, `material_issue`, `material_issue_line`, `material`, `warehouse`, `supplier`, `employee`, `marker`, `cutting_order`, `cutting_sheet`, `cutting_bed`, `bundle`, `process_inspection`, `final_inspection`, `final_inspection_piece`, `rework_order`, `reinspection`, `bundle_quality_split`, `finished_receipt`, `finished_receipt_line`, `shipment`, `shipment_line`, `shipment_return`, `inventory_ledger`, `style_progress_projection`。
- DB 不变量：`process_inspection` `inspected_qty=passed_qty+rework_qty+scrapped_qty`；`final_inspection` `inspected_qty=passed_qty+rework_qty+scrapped_qty`；`reinspection` `inspected_qty=passed_qty+rework_qty+scrapped_qty`；`bundle_quality_split` `quality_state in (normal,rework,remake,scrapped,shortage)`, `direction in (in,out)`, 分量 `sum(in)-sum(out)`；`rework_order.kind in (rework,remake)`。
- `style_progress_projection` 表存在，但 `production_monitor.go` **实际进度字段由各业务表实时聚合**，并未查询该投影表；页面内 `m-order` 说明文案若提到 `style_progress_projection`，应以实际 SQL 为准。

**前端**

- `src/web/src/pages/ProductOrderMonitorPage.vue`：完整 6 层 `flowModel`；`m-*` / `s-*` 节点；`KVItem`、`DetailNode`、`DetailTable`、`FlowCardNode`、`EdgeSpec`、`RenderedEdge`；`edgeSpecs`；`roundedPolyline`；`computeEdges()`；四类边路由；SVG marker；edge pill；流动 overlay；`renderedEdges`；`formatTime`；`statusText`；KPI banner；legend；工单筛选；刷新；返回订单；递归 `ModalDialog`；`Prefers reduced motion` 由产品全局/CSS 另行核对。
- `src/web/src/pages/OrdersPage.vue`：`canMonitor = project:read || progress:read`；每行「全流程监控」；`openFullProcessMonitor(item)` 指向 `/orders/${item.id}/production-monitor`；新标签打开；订单列表已含订单号、产品/款号、客户、订单数、已入库/已出货、总体进度、未出货、货期、状态。
- `src/web/src/components/ModalDialog.vue`：title、wide、width、height、bodyClass、footer slot、关闭、背景点击关闭、拖拽。
- `src/web/src/api.ts`：`api<T>(path, options, config)`；自动抛错 + toast（可用 `silent`）；`formatTime(micros)`；`formatDuration`；`statusText`；`command`（本页只读不需要）。
- `src/web/src/router.ts`：`/orders/C03`；目标 `/orders/:id/production-monitor` **尚未显式注册**；末尾 `/:pathMatch(.*)*` redirect `/workbench/A03`；登录 `router.beforeEach`；`standalone` 控制是否隐藏应用外壳（**推荐本页保留应用外壳，不设 standalone**）。
- `AGENTS.md`：网页端 `cd src/web && npx vue-tsc --noEmit`；后端 `cd src && go build ./...`（可 `go vet`）；Web/后端改动后主动部署；部署命令 `powershell.exe -NoProfile -ExecutionPolicy Bypass -File deploy/deploy_v2.ps1`（`-WebOnly` / `-BackendOnly` / 全量）；成功标志 `==> 完成`、`{"mode":"center","status":"ok"}`、新 `index-XXXX.js` hash。**本设计文档任务不触发部署。**

### 2.2 缺口 / 待办（目标态）

| # | 缺口 | 证据 | 设计落点 |
|---|---|---|---|
| G1 | 路由未注册 | `router.ts` 无 `production-monitor`；catch-all 会重定向 | §10 |
| G2 | 组件未纳入基线 | `ProductOrderMonitorPage.vue` 为新增未跟踪文件；需 `vue-tsc` + 运行时验证 | §10.4 |
| G3 | L3 只渲染前 6 道工序 | `procs.slice(0, 6)`；`m-prod` detail 表却列出全部 `procs` | §4.3、§13.2 |
| G4 | 工单筛选不是全图过滤 | 后端仅把 `work_order_id` 收窄 `targetWOIDs`，即 `production.processes`；其他分区仍按订单全量聚合；前端文案“筛选生产工单”不完全准确 | §9.4 |
| G5 | 状态口径待核对 | `process_inspection` 基表 `status in (pending,confirmed)`、无 `reversed`；查询仅排除 `reversed`，未显式 `status='confirmed'`；`final_inspection` 查询仅排除 `reversed/voided`，未显式 `status='confirmed'`；需确认 pending 是否应进入 L4/L5 统计 | §7.4、§13.4 |
| G6 | `scrapped` remaining 估算 | `scrapRemaining` 以 `bundle_quality_split.scrapped` balance 为准，缺失时有 `scrapTotal - remake - shortage` fallback；需与质量模块实际写入验证 | §7.5 |
| G7 | 成品库存口径 | `available_stock_qty = max(0, receivedTotal - max(0, shippedTotal - returnedTotal))` 的订单级可发结存（即 `receivedTotal - netShipped` clamped 0），不是 `inventory_ledger` 仓库账面余额；页面应标注“订单可发结存”或另查真实库存 | §7.6、§13.7 |
| G8 | 工序匹配 | 进度按 `process_code + process_name` 聚合；详情进度表暂未把 `prev_ids` DAG 拓扑渲染为图，只列表；“前道/核心缝制”等 Demo 示例工序名不能硬编码 | §4.3、§7.3、§13.5 |
| G9 | 边路由需回归 | 产品 `setTimeout(computeEdges, 220)`；未见动态工序、异步字体、展开/折叠、容器缩放的统一 `ResizeObserver`；水平滚动通常不影响相对坐标但需验证 | §9.3 |
| G10 | 空态/错误态/加载态 | `PageState` 用于 loading；`error`；空工序 `s-proc-empty`；各子模块“暂无”；无订单/权限/工单空态需统一验收 | §9.6 |
| G11 | 自动演示动画 | Demo 有 14 步 + 游标 + 波纹；产品首版全量展示；是否移植需确认 | §9.7 |
| G12 | 可访问性 | 需验证 `type=button`、键盘、焦点、`aria-*`、对比度、`prefers-reduced-motion`、SVG `aria-hidden`、Modal focus restore | §9.8 |
| G13 | 性能 | 单请求 N+1 子查询；`bundles` 详情列表上限 120（总计完整）；`recent_reports` 上限 80；过程检验/总检/返工/发货等列表未见统一分页；需压测与分页策略 | §7.7、§13.8 |
| G14 | 实时性 | `load()` 手动刷新 + `generated_at`；无 websocket/SSE；需定义轮询/事件失效策略 | §9.5 |

---

## 3. 信息架构

### 3.1 页面结构

```text
ProductOrderMonitorPage (/orders/:id/production-monitor)
├─ page-header
│  ├─ ← 返回产品订单管理
│  ├─ h1 产品订单生产全流程图
│  ├─ 订单号 / 产品 / 款号 / 当前节点 / 客户 / 货期 / 工单数 / 更新于
│  ├─ FilterSelect 工单筛选（可选）
│  └─ 刷新实时数据
├─ notice.error（error）
├─ PageState（loading）
├─ flow-banner（KPI）
├─ legend-bar（虚框/实线/边类型）
├─ canvas-scroll
│  └─ flow-canvas
│     ├─ arrows-svg（边 + pill + overlay + marker defs）
│     ├─ L1 订单计划层
│     ├─ L2 物料与裁剪
│     ├─ L3 工序生产层
│     ├─ L4 质量检验层
│     ├─ L5 异常闭环层
│     └─ L6 入库交付层
└─ ModalDialog（递归下钻：crumbs + 关键数据 + 明细记录 + 下级明细）
```

### 3.2 六层固定结构

每一层 `div.layer[data-layer="n"]`；**每层严格一行**；层内模块 `section.module`；子模块 `article.submodule`；层间固定垂直通道；每个模块/子模块之间固定水平通道；层标签 `layer-tag`。模块为**虚线框**（`.module`, `border: 2px dashed`）；子模块为**实线框**（`.submodule`, `border: 1.5px solid`）；子模块含 `sub-head`、`sub-tag`、`summary`（key-value 列表）、`sub-foot`「详细 →」；模块头含名称、`module-code`（对应业务表/视图）、「详细 →」。

### 3.3 节点注册表

ID 必须稳定，作为 SVG 边 `from/to`、`data-id`、详情 `openDetail(id)` 的唯一键。`s-proc-*` 为 L3 动态工序；**目标：渲染全部工序，不静默截断**；当前基线 `slice(0,6)` 只渲染前 6 道，待修。空工序时渲染 `s-proc-empty`。`kind` = `module|submodule`。`tone` 用于 L5：`tone-rework|tone-reinspect|tone-remake|tone-scrapped|tone-shortage`。

#### L1 订单计划层 `m-order` · 订单计划层

| id | name | 子模块 / 摘要重点 | 来源 |
|---|---|---|---|
| `m-order` | 产品订单模块 | `project / work_order` | `project`, `product`, `customer`, `work_order`, `work_order_process_snapshot` |
| `s-order-info` | 订单信息 | 订单号、客户、订单数、货期；状态 tag；已排产、已出货、未出货、剩余交期、当前节点；工单列表 | `project`, `work_order` |
| `s-order-prod` | 产品资料 | 产品、款号、规格、版本、单位、理论工价、工序路线表（序号、工序编码、工序名称、单价、配比、标准工时；`product_process` 本身有 `sequence_no/is_parallel/is_critical/is_required`, **直接前驱 `prev_ids` 只在 `work_order_process_snapshot` 上，需单独查询/返回**） | `product`, `product_process`, `process_definition`, `work_order_process_snapshot` |
| `s-order-prog` | 订单进度 | 实裁、WIP、已入库、已出货、缺件、完成率、当前节点 | 全流程聚合 `project.*` + 本接口计算 |

工单明细 `woListDetail`：工单号、计划数、已入库、快照版本 `v{snapshot_version}`、状态、审核状态、产线（如可得）、下发时间、产品版本、计划排产合计；每张工单可逐级下钻。**不得虚构** Demo 中固定 `WO-001/WO-002/WO-003`。

#### L2 物料与裁剪 `m-material` + `m-cutting`

| id | name | 所属模块 | 摘要重点 | 来源 |
|---|---|---|---|---|
| `m-material` | 物料准备模块 | 物料 | `material_receipt / material_issue`；来料入库单数、明细行数、生产领料单数、累计领料量；来料验收；生产领料 | `material_receipt`, `material_receipt_line`, `material_issue`, `material_issue_line`, `material`, `warehouse`, `supplier`, `employee` |
| `s-mat-in` | 物料来料 | 物料 | 入库单数、明细行数、最新单号；表：入库单号、供应商、仓库、明细行、收货量、合格入库、状态 | `material_receipt`, `material_receipt_line`, `supplier`, `warehouse` |
| `s-mat-out` | 生产领料 | 物料 | 领料单数、累计数量、最新领料；表：领料单号、日期、工单号、仓库、物料明细、数量、领料人、状态；`reversed` 不计入累计但仍可展示并标记冲销 | `material_issue`, `material_issue_line`, `material`, `work_order`, `employee`, `warehouse` |
| `m-cutting` | 裁剪模块 | 裁剪 | `marker / cutting / bundle`；唛架数、裁床/床次、实裁总数、拉布层数、总扎数、原裁件数、当前在流件数、缺件 | `marker`, `cutting_order`, `cutting_sheet`, `cutting_bed`, `bundle` |
| `s-cut-marker` | 唛架 | 裁剪 | 唛架号、工单号、颜色、拉布层数、唛架长、利用率、状态；配码、单耗（如可得） | `marker`, `work_order` |
| `s-cut-sheet` | 裁床单 | 裁剪 | 裁床单号、床次、唛架号、拉布层数、裁片数、状态、日期；按颜色尺码分扎表 | `cutting_order`, `cutting_sheet`, `cutting_bed` |
| `s-cut-bundle` | 扎号 / 菲票 | 裁剪 | 总扎数、原裁件数、当前在流、缺件；表：扎号、工单号、床次、颜色、尺码、原件数、当前件数、缺件数、转缺件原因 | `bundle` |

**扎质量分量恒等式**（`bundle_quality_split` 注释 + Demo 示例）：`original_qty = normal + rework + remake + scrapped + shortage`（按每扎当前质量分量流水，`sum(in)-sum(out)`；实际字段以迁移 `099_quality_split.sql` 与质量模块写入为准）。

#### L3 工序生产层 `m-prod`

| id | name | 摘要重点 | 来源 |
|---|---|---|---|
| `m-prod` | 工序生产模块 | `work_order_process_snapshot / work_report` 或 `product_process (工艺预览)`；工序总数、正常报工、返工补报、报工不良；表：序号、工序编码、工序名称、计划、已审良品、待审、完成率、单价；子级最近生产报工记录 | `work_order_process_snapshot`, `production_task`, `process_progress_projection`, `work_report`, `bundle`, `employee`, `product_process`, `process_definition`, `project`, `product` |
| `s-proc-{i}` / `s-proc-{code}` | `{sequence_no}. {process_name}` | 计划、已完成、待审/在制扎、完成率、工价、参与员工、报工类型、不良、工序编码、责任人；**真实工序列表，不硬编码 Demo 的 PREP/SEW/PRESS/PACK 或“核心缝制”** | 同上；报工 `report_kind in normal / rework / reversal` 等以现有 `work_report` 为准，查询已排除 `reversal` 且排除已冲销原报工；已审 `approved` |

**L3 动态排布**：`processSubIds = procs.slice(0, N).map(...)`；目标 `N=procs.length`；模块宽度自适应；工序过多时保留横向滚动而非丢失；**不改变六层、不把工序拆成第二行**。`m-prod` 出边 `e-34a/e-34b` 仍从模块层连出，不要求每道工序各连质检；模块内 `e-proc-i` 只连接已渲染相邻子模块。Demo 的 `PREP → SEW → PRESS → PACK` 仅是示例；真实 `prev_ids` DAG 拓扑单独在产品工序页面展示，本页可在详情列出直接前驱。

#### L4 质量检验层 `m-qc`

| id | name | 摘要重点 | 来源 |
|---|---|---|---|
| `m-qc` | 质量检验模块 | `process_inspection / final_inspection`；过程巡检单、巡检总数/合格、成品总检单、总检总数/合格、检验返工合计、检验报废合计；子级 `lineInspDetail`、`finalInspDetail`、`pieceDetail` | `process_inspection`, `final_inspection`, `final_inspection_piece`, `bundle`, `employee`, `work_order_process_snapshot` |
| `s-qc-line` | 过程巡检（线检） | 巡检数、合格、返工、报废；表：巡检单号、工序、扎号、巡检、合格、返工、报废、质检员、状态；子级按工序/扎记录 | `process_inspection`, `bundle`, `employee`, `work_order_process_snapshot` |
| `s-qc-final` | 成品总检 | 总检数、一次合格、总检返工、总检报废；表：总检单号、扎号、检验数、合格、返工、报废、质检员、状态；子级问题件明细 `pieceDetail` | `final_inspection`, `final_inspection_piece`, `bundle`, `employee` |

**问题件明细**：问题件号 `piece_no`、扎号、处置 `rework|scrapped`（UI 中文“返工/报废”）、责任工序、原因、原报工人、巡检/总检来源；“同一问题件号多部位返工时按件号去重统计返工件数”以 `final_inspection_piece` 与质量模块口径为准；本接口当前按记录行返回 `problem_pieces`，去重展示需与质量模块对齐。

#### L5 异常闭环层 `m-loop` · 返工 · 报废 · 补做 · 缺件闭环模块

| id | name | tag | 核心数据 | 来源 |
|---|---|---|---|---|
| `m-loop` | 返工 · 报废 · 补做 · 缺件闭环模块 | — | `rework_order / reinspection / bundle_quality_split`；返工、累计报废、补做、转缺件、复检合格回流、报废待处理余额；子级 `rwDetail/reinspDetail/rmDetail/scrapDetail/shortageDetail/splitLedgerDetail` | `rework_order`, `reinspection`, `bundle_quality_split`, `bundle`, `process_inspection`, `final_inspection`, `employee` |
| `s-loop-rework` | 返工单 | `kind=rework` | 返工单/件数、已报工、待处理；来源过程巡检 + 成品总检；生命周期 `pending → assigned → reported → reinspect`（以实际 `rework_order.status` 为准）；责任工序、原因、返工人；表：返工单号、来源单、扎号、责任工序、数量、已报工、返工人、状态、原因 | `rework_order.kind=rework`, `reinspection`, `process_inspection`, `final_inspection`, `bundle`, `employee` |
| `s-loop-reinspect` | 复检分流 | `reinspection` | 已复检、合格回流 `passed_qty`、继续返工 `rework_qty`、再报废 `scrapped_qty`；恒等式 `inspected_qty=passed+rework+scrapped`；三路分流：合格→正常回流；仍不合格→继续返工；不可修→再次报废；`kind=rework / remake` | `reinspection`, `rework_order`, `bundle_quality_split`, `employee` |
| `s-loop-remake` | 补做单 | `kind=remake` | 补做单/件数、已报工、待补完；来源报废重做；`scrapped out + remake in`；完成后送复检，合格回流；单号前缀 `RM-`（若业务已定义）；负责人 | `rework_order.kind=remake`, `reinspection`, `bundle_quality_split`, `employee` |
| `s-loop-scrap` | 报废登记 | `scrapped` | 累计报废、待处余额、已转补做、已转缺件、过程巡检报废、成品总检报废、复检再次报废、报废待处理余额；去向 1 `remake`、去向 2 `shortage`、去向 3 保留报废待处；校验“补做数 ≤ 报废可补余额”、“转缺件由主管级确认”（以实际权限为准） | `process_inspection`, `final_inspection`, `reinspection`, `rework_order`, `bundle_quality_split`, `bundle.shortage_qty`, `employee` |
| `s-loop-shortage` | 转缺件 | `shortage` | 累计缺件、涉及扎数、缺件原因、审批人、台账 `scrapped out + shortage in`、“该扎允许继续流转 / 按缺件核销，不阻塞整单发货与结案”（以实际业务规则为准）；表：扎号、工单号、颜色、尺码、原件数、缺件数、转缺件原因 | `bundle.shortage_qty`, `bundle.shortage_reason`, `bundle_quality_split`, `work_order`, `employee` |

**明确区分** `rework` 返工（次品修复）/ `scrapped` 报废 / `remake` 补做（报废重做）/ `shortage` 转缺件；复检合格后回流成品入库；复检仍不合格回 `s-loop-rework`（`e-l-loop-rw`）；复检不可修回 `s-loop-scrap`（`e-l-loop-sc`）；报废可生成 `s-loop-remake`；报废可转 `s-loop-shortage`；转缺件继续流转。

#### L6 入库交付层 `m-receipt` + `m-ship`

| id | name | 摘要重点 | 来源 |
|---|---|---|---|
| `m-receipt` | 成品入库模块 | `finished_receipt / inventory`；累计入库、订单可发结存、入库完成率；表：入库单号、工单号、仓库、入库数量、入库日期、状态；子级入库单；仅 `approved` 入库计入 `received_qty` | `finished_receipt`, `finished_receipt_line`, `warehouse`, `work_order`, `inventory_ledger`（真实仓库库存需另查） |
| `s-rec-order` | 成品入库单 | 累计入库、入库单数、最新单号、单据状态、可入依据、仓库；来源一次总检合格、复检合格回流、补做合格等 | `finished_receipt`, `final_inspection`, `reinspection`, `rework_order`, `warehouse` |
| `s-rec-inv` | 成品库存 | 总入库、已出货、当前可发/订单可发结存、退货扣减（如可得）；**当前接口为订单级 `received - shipped` 结存，不等同 `inventory_ledger` 实际仓库库存** | `finished_receipt`, `shipment`, `shipment_return`, `inventory_ledger` |
| `m-ship` | 发货交付模块 | `shipment / shipment_line`；订单数、已出货、未出货、缺件核销、交付进度；表：发货单号、发货数量、经办人、发货日期、状态、客户；仅 `confirmed` 出货计入，`shipment_return` `posted` 扣减净出货；退货扣减 | `shipment`, `shipment_line`, `shipment_return`, `employee`, `project`, `customer` |
| `s-ship-order` | 发货单 | 已出货、发货单数、客户、发货批次、状态、退货扣减 | `shipment`, `shipment_line`, `shipment_return`, `customer` |
| `s-ship-rem` | 交付 / 未出货 | 订单数、已出货净额、未出货、缺件核销、出货完成率、剩余交期、交付差异 | `project`, `shipment`, `shipment_return`, `bundle.shortage_qty` |

---

## 4. 分层流程与边（Edges）

### 4.1 边模型

```ts
interface EdgeSpec {
  id: string
  from: string        // 源 data-id
  to: string          // 目标 data-id
  type: 'h-direct' | 'v-branch' | 'u-bottom' | 'left-highway'
  cls: string         // flow | pass | rework | loop | scrapped | scrapped-dash | remake | shortage
  label?: string
  fromX?: number      // 源宽度比例
  toX?: number        // 目标宽度比例
  midY?: number       // 层间通道占比
  corridor?: [number, number]  // 使用两层之间的保留通道
  drop?: number       // u-bottom 底部回环额外下探
}

interface RenderedEdge {
  id: string
  cls: string
  d: string           // SVG path
  label?: string
  lx?: number; ly?: number
  pw?: number; ph?: number
  vertical?: boolean
}
```

### 4.2 边类型与样式

| type | 路由 | 典型用途 |
|---|---|---|
| `h-direct` | 同层相邻盒子左右水平直连；根据目标/源中心决定左右；`GAP=4`；label 在线上方 | 模块内、L1 内、L2 内、L3 工序链、L4 放行、L5 内、L6 内 |
| `v-branch` | 从源底部到目标顶部；可选 `fromX/toX`；`midY`；`corridor=[n,n+1]` 把折线折点限定在层间通道；两段水平 + 两段垂直的正交折线；label pill 在中段 | 层间分叉/汇合、质量异常、L4→L6、L5→L6 |
| `u-bottom` | 从源底部出发，绕到目标底部；`lowY=max(y1,y2)+drop`；目标从底部回接；底部 U 回环只走 L5 `quality-loop` 预留 `padding-bottom` 通道 | L5 `s-loop-reinspect→s-loop-rework`、`s-loop-reinspect→s-loop-scrap` |
| `left-highway` | 从源左侧出，经 `laneX=93` 左侧空通道，到目标左侧；label 竖排 pill | `m-qc→m-receipt` 检验合格直接入库，**完全绕过 L5** |

**样式（当前产品 CSS）**

| cls | 颜色 / 线型 | marker | 含义 |
|---|---|---|---|
| `flow` | `#2563eb` solid | `arr-blue` | 正常流转 |
| `pass` | `#16a34a` solid, width 2.3 | `arr-green` | 合格直通 / 复检回流 |
| `rework` | `#2563eb` dashed `6 4` | `arr-blue` | 返工 `rework` |
| `loop` | `#ea580c` dashed `6 4` | `arr-orange` | 继续返工 |
| `scrapped` | `#dc2626` solid | `arr-red` | 报废 `scrapped` |
| `scrapped-dash` | `#dc2626` dashed `6 4` | `arr-red` | 复检再报废等 |
| `remake` | `#7c3aed` solid | `arr-purple` | 补做 `remake` |
| `shortage` | `#0d9488` dashed `6 4` | `arr-teal` | 转缺件 `shortage` |

所有 `edge-path` `fill:none`, `stroke-linecap:round`, `stroke-linejoin:round`。每条边叠加 `.edge-flow-overlay`：白色虚线 `4 14`, `stroke-opacity=.75`, `animation: flowDash 1.4s linear infinite`, `stroke-dashoffset 36→0`。边 label `rect.edge-pill-rect` + `text.edge-pill-text`，圆角 9，白底；文字色按 `cls`；中文宽度按 `ch.charCodeAt(0)>127 ? 11.2 : 6.4` 估算 + 16，最小宽 38，高 20；竖排 `pw=24`, `ph=max(96,label.length*13+18)`. `prefers-reduced-motion` 应禁用流动与过渡。

### 4.3 完整边清单

以下以产品 `ProductOrderMonitorPage.edgeSpecs` 为基线；Demo `EDGES` 同构。`—` 表示无 label。L3 `e-proc-i` 为动态生成；**不应为未渲染节点留下悬空边**；`computeEdges()` 必须 `if (!a || !b) continue`。

| id | from | to | type | cls | label | 通道/参数 |
|---|---|---|---|---|---|---|
| `e-o1` | `s-order-info` | `s-order-prod` | `h-direct` | `flow` | — | |
| `e-o2` | `s-order-prod` | `s-order-prog` | `h-direct` | `flow` | — | |
| `e-12a` | `m-order` | `m-material` | `v-branch` | `flow` | 备料指令 | `fromX=.28 toX=.5 midY=.5 corridor=[1,2]` |
| `e-12b` | `m-order` | `m-cutting` | `v-branch` | `flow` | 裁床指令 | `fromX=.72 toX=.5 midY=.5 corridor=[1,2]` |
| `e-m1` | `s-mat-in` | `s-mat-out` | `h-direct` | `flow` | — | |
| `e-c1` | `s-cut-marker` | `s-cut-sheet` | `h-direct` | `flow` | — | |
| `e-c2` | `s-cut-sheet` | `s-cut-bundle` | `h-direct` | `flow` | — | |
| `e-23a` | `m-material` | `m-prod` | `v-branch` | `flow` | 发料到线 | `fromX=.5 toX=.25 midY=.5 corridor=[2,3]` |
| `e-23b` | `m-cutting` | `m-prod` | `v-branch` | `flow` | 扎号投产 | `fromX=.5 toX=.72 midY=.5 corridor=[2,3]` |
| `e-proc-i` | `s-proc-{i}` | `s-proc-{i+1}` | `h-direct` | `flow` | — | `i=0..n-2`；仅已渲染节点；Demo 固定 `e-p1 s-proc-prep→s-proc-sew`, `e-p2→PRESS`, `e-p3→PACK` |
| `e-34a` | `m-prod` | `s-qc-line` | `v-branch` | `flow` | 工序报工巡检 | `fromX=.3 toX=.5 midY=.5 corridor=[3,4]` |
| `e-34b` | `m-prod` | `s-qc-final` | `v-branch` | `flow` | 末道完工总检 | `fromX=.7 toX=.5 midY=.5 corridor=[3,4]` |
| `e-q1` | `s-qc-line` | `s-qc-final` | `h-direct` | `flow` | 放行 | |
| `e-45-rw` | `m-qc` | `s-loop-rework` | `v-branch` | `rework` | 次品返工 (rework) | `fromX=.2 toX=.5 midY=.5 corridor=[4,5]` |
| `e-45-sc` | `m-qc` | `s-loop-scrap` | `v-branch` | `scrapped` | 检验报废 (scrapped) | `fromX=.8 toX=.5 midY=.5 corridor=[4,5]` |
| `e-l-rw2ri` | `s-loop-rework` | `s-loop-reinspect` | `h-direct` | `rework` | 报工 | |
| `e-l-sc2rm` | `s-loop-scrap` | `s-loop-remake` | `h-direct` | `remake` | 补做 | |
| `e-l-rm2ri` | `s-loop-remake` | `s-loop-reinspect` | `h-direct` | `remake` | 报工 | |
| `e-l-sc2sh` | `s-loop-scrap` | `s-loop-shortage` | `h-direct` | `shortage` | 缺件 | |
| `e-l-loop-rw` | `s-loop-reinspect` | `s-loop-rework` | `u-bottom` | `loop` | 继续返工 | `fromX=.26 toX=.55 drop=24` |
| `e-l-loop-sc` | `s-loop-reinspect` | `s-loop-scrap` | `u-bottom` | `scrapped-dash` | 复检再报废 | `fromX=.74 toX=.45 drop=36` |
| `e-46-pass` | `m-qc` | `m-receipt` | `left-highway` | `pass` | 检验合格 · 直接入库 | `laneX=93`；绕过 L5 |
| `e-56-pass` | `s-loop-reinspect` | `m-receipt` | `v-branch` | `pass` | 复检合格回流 | `fromX=.5 toX=.58 midY=.5 corridor=[5,6]` |
| `e-56-sh` | `s-loop-shortage` | `m-ship` | `v-branch` | `shortage` | 缺件核销继续流转 | `fromX=.5 toX=.78 midY=.5 corridor=[5,6]` |
| `e-r1` | `s-rec-order` | `s-rec-inv` | `h-direct` | `flow` | — | |
| `e-6h` | `m-receipt` | `m-ship` | `h-direct` | `flow` | 发货 | |
| `e-s1` | `s-ship-order` | `s-ship-rem` | `h-direct` | `flow` | — | |

**不可回归的布局约束**：每层只能一行；每个模块内只能一行子模块；`m-order` L1→L2 分叉；L2→L3 合流；L4 合格左侧高速直通 + L5 异常下沉 + L5→L6 汇入；L5 底部 U 回环在 `quality-loop.padding-bottom` 预留；左侧 `padding-left=116` 预留 layer-tag + `left-highway`；层间 `gap=64` 预留层间箭头 + pill；模块间 `gap=32`；子模块间 `gap=36`（`.tight=28`, `.loop-5=30`）；箭头不能穿框、不能互相穿插、不能与其他线重叠；箭头 label 必须放在预留通道。

### 4.4 SVG 渲染算法

```text
renderFlow() → DOM .layer/.module/.submodule (data-id)
  → nextTick
  → computeEdges()
       rootRect = canvasRef.getBoundingClientRect()
       svg viewBox = 0 0 rootRect.width rootRect.height; width/height 同步
       boxOf(id):
           el = root.querySelector(`[data-id="${CSS.escape(id)}"]`)
           return left/right/top/bottom/w/h/cx/cy (相对 canvas)
       for e in edgeSpecs:
           a = boxOf(e.from); b = boxOf(e.to); if (!a || !b) continue
           pts = route(e,a,b,rootRect)
           d = roundedPolyline(pts, r=10)   // 折点圆角
           label metrics...
  → renderedEdges = out
```

`roundedPolyline(pts,r=10)`：输出 `M`；每个中间折点 `v1=curr-prev`, `v2=next-curr`, `len1=|v1|`, `len2=|v2|`, `rad=min(r,len1/2,len2/2)`；`p1x=curr.x-(v1x/len1)*rad`, `p1y=curr.y-(v1y/len1)*rad`, `p2x=curr.x+(v2x/len2)*rad`, `p2y=curr.y+(v2y/len2)*rad`；输出 `L p1x p1y Q curr.x curr.y p2x p2y`（二次贝塞尔，**控制点是原折点 `curr`，不是 `p1`**；终点是 `p2`）；`rad<1` 退化 `L curr.x curr.y`；终点 `L last.x last.y`. `h-direct` `y=(a.cy+b.cy)/2`；`v-branch` `midY`；`corridor=[l1,l2]` 用两层之间 `cTop..cBot`；`midY` 默认 .5；`u-bottom`；`left-highway`.

**重新计算触发**（目标态收敛）：首次 `load()`；数据 `raw` 变化；工单筛选重新 `load()`；`window.resize`（`requestAnimationFrame`）；`ResizeObserver` 监听 `.flow-canvas`、`.layer`、`.module`、`.submodule` 与容器；字体加载完成；动态工序/节点增删；horizontal scroll 验证；`setTimeout(computeEdges, 220)` + `requestAnimationFrame` 双帧校正；`prefers-reduced-motion` 不影响坐标。**不要在 `computeEdges()` 内直接递归触发自身。**

---

## 5. 详细下钻（Recursive Drill-down）

### 5.1 数据模型

```ts
interface KVItem { k: string; v: string | number; cls?: string }

interface DetailTable { cols: string[]; rows: Array<Array<string | number>> }

interface DetailNode {
  name: string
  note?: string
  fields: KVItem[]      // 关键数据 kv-grid
  table?: DetailTable | null   // 明细记录
  children?: DetailNode[]      // 下级明细；递归
}

interface FlowCardNode {
  id: string
  kind: 'module' | 'submodule'
  name: string
  code?: string
  tag?: string
  tagCls?: string       // ok | warn | danger | info | purple | teal ...
  tone?: string         // L5 背景
  summary?: KVItem[]    // 卡片正面 3-5 条
  detail: DetailNode
}
```

`kv(k,v,cls='')`：`v===null||undefined||''→'—'`。`pct(a,b)`：分母 `<=0→'0.0%'`；产品 `pct` clamp 到 100；Demo `pct` 不 clamp；**必须在验收中明确选择“真实超完成率”还是“展示 clamp 100%”**。`formatTime(micros)`；`fmtDateMicros(micros)`；业务日期字符串（`required_delivery_date`, `material_issue.issue_date`, `work_order` 日期）不要误当 micros。

### 5.2 交互流程

```text
点击任意模块/子模块「详细 →」
→ openDetail(nodeId)
→ detailStack = [ node.detail ]
→ renderDialog()
   ├─ crumbs：当前路径；非末级 crumb 可 jumpCrumb(idx)
   ├─ note
   ├─ fields → kv-grid
   ├─ table → dlg-table / dlg-table table-wrap
   └─ children → drill-list；「进入详细 →」drillDown(child)
→ 子级 push → renderDialog()
→ 返回上一级 popDetail()（仅 len>1）
→ 任意层级 jumpCrumb(idx)（slice(0,idx+1)）
→ closeDetail()（stack=[]; ModalDialog close）
```

**规则**：任意框可下钻；不只模块头；按钮 `@click.stop`；没有 children 时显示“已到达最底层明细 / 点击进入查看下级明细”之外的明确空态；children 数量显示 `下级明细（n）`；子级摘要 `(fields||[]).slice(0,3).map(f=>f.k+': '+f.v).join(' · ') || '点击进入查看下级明细'`；面包屑 `›`；title 取 `cur.name`；面包屑路径保留每级 `name`；`Esc` / `×` / backdrop close；关闭恢复焦点到触发按钮；**节点数据 `detail` 不再以 `detailNode(...)` 第二个参数混淆 `fields/children/opts`**——产品 `DetailNode` 已是 `fields + table + children + note` 形状；Demo `detailNode(name, fields, children, opts.table/opts.note)` 必须逐字段映射。

### 5.3 已有逐级下钻内容

- `m-order` → `woListDetail` → 每张 `工单 {work_order_code}` → 工单工序快照 / 过程巡检等（目标按真实 schema 追加）。
- `s-order-info` → `woListDetail`。
- `s-order-prod` → `工艺路线快照 (DAG)` → 工序行；`work_order_process_snapshot.prev_ids` 直接前驱（**当前 `production_monitor` 未返回，需扩展**）；单价、标准工时；产品版本；当前 `product_process` / `work_order_process_snapshot`; `product_process` 本身**不含 `prev_ids`**。
- `m-material` → `物料入库单（n）` + `生产领料单（n）` → 明细表 + 行级明细（目标：按 `material_issue_line` / `material_receipt_line` 展开）。
- `m-cutting` → `唛架记录` → `裁床记录` → `扎号明细`；`扎号明细` → 示例扎 / 实际扎 → 五分量 `normal/rework/remake/scrapped/shortage` 明细。
- `m-prod` → `最近生产报工记录`；每道 `s-proc-i` → 该工序报工；`work_report` `normal/rework/reversal`；冲销不重复计；已冲销原报工不计。
- `m-qc` → `lineInspDetail` + `finalInspDetail` + `pieceDetail`；`s-qc-line` → 过程巡检 + 按工序巡检记录；`s-qc-final` → 成品总检 + 问题件；`pieceDetail` → 问题件号、扎号、处置、责任工序、原因、原报工人；**部位 `part_text` 当前存在于 `process_inspection`，但 `production_monitor` 的 `problem_pieces` / `pieceDetail` 未返回，如要展示需扩展接口**。
- `m-loop` → `rwDetail` + `reinspDetail` + `rmDetail` + `scrapDetail` + `shortageDetail` + `splitLedgerDetail`；`s-loop-rework` → 返工单 + 复检；`s-loop-remake` → 补做单 + 复检；`s-loop-reinspect` → 三路分流；`s-loop-scrap` → `remake` / `shortage` / remaining 去向；`s-loop-shortage` → 涉及扎。
- `m-receipt` → `frDetail`；`s-rec-order` → `frDetail`；`m-ship` → `shDetail`；`s-ship-order` → `shDetail`。
- `s-rec-inv` / `s-ship-rem` → 金额/数量核算明细；**不要把“理论工价”当成已结算工资或发票**。

---

## 6. KPI、状态与口径

### 6.1 顶部 KPI（`flow-banner`）

| KPI | 字段 | 说明 |
|---|---|---|
| 订单数 | `project.order_qty` | 原始订单数量 |
| 实裁 | `project.cut_qty` | `confirmedCutQty`；无裁剪时为 0，不用订单数冒充 |
| 入库 | `project.received_qty` | `approved` `finished_receipt` 合计；不是工序完成 |
| 未出货 | `project.unshipped_qty` | `orderQty - netShipped`, clamped `>=0` |
| 返工 | `loop.rework_total_qty` | `kind=rework`, 非 `cancelled` |
| 报废 | `loop.scrap_total_qty` | 过程巡检 + 成品总检 + 复检再次报废口径 `scrapTotal`；不等同当前 `scrapped` balance |
| 补做 | `loop.remake_total_qty` | `kind=remake`, 非 `cancelled` |
| 缺件 | `project.shortage_qty` / `loop.shortage_qty` | `bundle.shortage_qty` 合计 |

横幅身份：`image_attachment_id`, `project_code`, `product_name`, `style_no`, `customer_name`, `required_delivery_date`, `current_node`, `generated_at`, 工单数；已排产 `project.planned_qty` 非 `cancelled` 工单计划合计。**不要重复渲染同名 KPI 而互相矛盾。**

### 6.2 核心数量关系（目标 + 现状核对）

```text
order_qty      订单总数
planned_qty    Σ work_order.planned_product_qty (status<>'cancelled')
cut_qty        confirmed cutting output (see §7.2); not simply order_qty
wip_qty        max(0, cut_qty - received_qty - shortage_qty)
received_qty   Σ approved finished_receipt_line.qty
shipped_gross  Σ confirmed shipment_line.qty
returned_qty   Σ posted shipment_return.qty
shipped_qty    max(0, shipped_gross - returned_qty)      // net shipped
unshipped_qty  max(0, order_qty - shipped_qty)
available      max(0, received_qty - shipped_qty)       // order-level, shipped_qty=net shipped; not warehouse ledger
progress       min(1, received_qty / order_qty)          // orderQty>0
scrap_total    line_scrapped + final_scrapped + reinspect_scrapped
rework_total   Σ rework_order.kind=rework.qty where status<>'cancelled'
remake_total   Σ rework_order.kind=remake.qty where status<>'cancelled'
shortage_qty   Σ bundle.shortage_qty
```

**质量分量** `quality_split`：`normal/rework/remake/scrapped/shortage`，每态 `in/out/balance`；`balance=sum(in)-sum(out)`, clamp `scrap_remaining` to `>=0`. `original_qty` 与 `current_qty` 分开；`current_qty` 不能当 `original_qty`。一次合格率 `pct(final_passed, final_inspected)`；复检合格率 `pct(reinspect_passed, reinspect_total)`；过程合格率 `pct(line_passed, line_inspected)`；入库完成率 `pct(received, order_qty)`；出货完成率 `pct(shipped, order_qty)`。**当前 `pct()` 输出 clamp 到 100；若业务要展示超完成率需放开。**

### 6.3 `current_node` 计算（现状）

按顺序返回第一个命中：

1. `orderQty>0 && shipped>=orderQty` → `全部出货完成`
2. `orderQty>0 && received>=orderQty` → `已完工待出货`
3. `rework_total > rework_reported || remake_total > remake_reported` → `返工 / 补做处理中`
4. `final_inspected>0 && received < final_passed` → `总检合格待入库`
5. `processes` 非空 → 找 `planned>0 && approved_good < planned` 的第一道 `process_name`；否则 `工序生产中`
6. `cut_qty>0` → `裁床完成待投产`
7. `work_orders` 非空 → `工单已建待裁床`
8. `待排产`

`remaining_days`：`required_delivery_date` 与 `businessZone` 今天相差天数；无货期/不可解析为 `null`；逾期为负数；前端 `—`。**不能用 `remaining_days<=3` 冒充真实 `business_status='加急'`，除非业务要求派生预警。** 订单列表 `projectStatusInfo()` 的 `已出货/已完工/生产中/已确认` 是订单列表轻量推导，不等同 `project.status` 原值。

### 6.4 状态与枚举

- 订单/工单/单据 `statusText` 走 `statusText[code] || code`；不要把 `statusLabel` 硬编码。Demo `in_production / pending_release / completed` 只是演示状态；真实 `project` `status` 以 `OrdersPage` / DB 为准（`draft/confirmed/in_production/...` 等）。
- `work_order` `status`, `review_status`, `snapshot_version`, `released_at`, `created_at`, `product_version`, `priority`, `planned_product_qty`, `received_qty`.
- `process_inspection` `status` 至少 `pending/confirmed`；本接口当前不显式只取 `confirmed`；见 §13.4。
- `final_inspection` `status` 至少 `pending/...`；查询排除 `reversed/voided`；是否仅统计 `confirmed` 待定。
- `material_issue` `posted/reversed`；`reversed` 不进 `mat_issue_total`；返回明细可带状态。
- `material_receipt` 状态以实际 `material_receipt` 为准；来料 `received/accepted` 数量不等同生产已发料。
- `shipment` `confirmed` 才计出货；`shipment_return` `posted` 才扣减；其他状态可列表展示但不计 KPI。
- `rework_order.kind=rework|remake`；`rework_order.source_type=final_inspection|process_inspection`；`origin_type/origin_id` 与 `source_type` 双字段并存时以实际迁移为准。
- `bundle.shortage_qty` `>=0`；`shortage_reason`；`shortage_closed_at`；`status` 不阻塞 `shortage` 扎继续流转（以质量模块规则为准）。

---

## 7. 后端设计

### 7.1 接口契约

```http
GET /api/v1/projects/{id}/production-monitor?work_order_id={workOrderId}
Authorization: Bearer <token>
```

- `id`：`project.id`（路由参数名 `id`；前端 `projectId=route.params.id`）；不是 `project_code`。
- `work_order_id`：可选；空串=全部工单；**必须校验 id 属于同一 `tenant_id` + `project_id`**；不存在/越权返回 `404 NOT_FOUND` 或 `400 VALIDATION_ERROR`，不得跨租户查询；**目标语义见 §9.4；现状仅过滤 `production.processes`**。
- 响应 `200 OK` JSON；错误走 `httpapi.WriteError`；`401` 未认证；`403 FORBIDDEN` 无 `project:read` 且无 `progress:read`；`404 NOT_FOUND 产品订单不存在`；`504` 请求超时；DB 错误 `500`。
- `Content-Type: application/json`；时间 `int64` Unix **microseconds**（`platform.Now()` `UnixMicro`；前端 `formatTime` `micros/1000`；`fmtDateMicros` 同）；金额 `string`（`unit_price`, `customer_unit_price`, `external_unit_price`, `theoretical_price`, `report_ratio`, `materials.issue_total_qty`, `received_qty`, `accepted_qty`, `qty` 在物料场景以接口实际 string/number 为准；**业务数量多为 `int64` 件数**）；百分比 `0.0%` 字符串由前端格式化，`progress_ratio` 后端 `0..1`。
- `GET` 只读；不加 `Idempotency-Key`；不加 CSRF 要求以 `httpapi` 为准。

### 7.2 响应 Schema

```json
{
  "generated_at": 1765248000000000,
  "mode": "work_order",
  "project": {
    "id": "...", "project_code": "...", "customer_name": "...",
    "product_id": "...", "product_code": "...", "product_name": "...",
    "product_spec": "...", "product_unit": "件", "product_version": 1,
    "process_count": 4, "theoretical_price": "68.50",
    "style_no": "...", "style_name": "...", "order_qty": 900,
    "planned_qty": 900, "cut_qty": 900, "wip_qty": 0,
    "received_qty": 480, "shipped_qty": 320, "returned_qty": 0,
    "unshipped_qty": 580, "shortage_qty": 27, "progress_ratio": 0.533,
    "customer_unit_price": "68.50", "external_unit_price": "0",
    "required_delivery_date": "2026-12-20", "remaining_days": 5,
    "status": "in_production", "version": 3, "current_node": "工序生产中",
    "image_attachment_id": "..."
  },
  "work_orders": [
    {"id":"...","work_order_code":"WO-001","planned_product_qty":300,
     "status":"in_production","priority":"normal","product_version":1,
     "review_status":"approved","released_at":1765248000000000,
     "created_at":1765248000000000,"snapshot_version":1,"received_qty":100}
  ],
  "materials": {
    "receipt_count": 4, "receipt_line_count": 12, "issue_count": 4,
    "issue_total_qty": "100.00",
    "receipts": [], "issues": []
  },
  "cutting": {
    "marker_count": 1, "cutting_order_count": 1, "cut_qty": 900,
    "fabric_layers": 60, "bundle_count": 60, "bundle_original_qty": 900,
    "bundle_current_qty": 800, "shortage_qty": 27,
    "markers": [], "orders": [], "bundles": []
  },
  "production": {
    "process_count": 4, "normal_report_good": 600, "rework_report_good": 30,
    "report_defect_qty": 20, "processes": [], "recent_reports": []
  },
  "quality": {
    "line_inspection_count": 3, "line_inspected_qty": 800,
    "line_passed_qty": 760, "line_rework_qty": 32, "line_scrapped_qty": 8,
    "final_inspection_count": 3, "final_inspected_qty": 700,
    "final_passed_qty": 650, "final_rework_qty": 40, "final_scrapped_qty": 10,
    "line_inspections": [], "final_inspections": [], "problem_pieces": []
  },
  "loop": {
    "rework_order_count": 3, "rework_total_qty": 70, "rework_reported_qty": 60,
    "remake_order_count": 2, "remake_total_qty": 10, "remake_reported_qty": 8,
    "scrap_total_qty": 30, "scrap_remaining_qty": 2, "shortage_qty": 27,
    "reinspect_count": 3, "reinspect_total_qty": 60, "reinspect_passed": 50,
    "reinspect_rework": 8, "reinspect_scrapped": 2,
    "rework_orders": [], "remake_orders": [], "reinspections": [],
    "quality_split": {
      "normal":   {"in": 800, "out": 20, "balance": 780},
      "rework":   {"in": 70,  "out": 50, "balance": 20},
      "remake":   {"in": 10,  "out": 8,  "balance": 2},
      "scrapped": {"in": 30,  "out": 20, "balance": 10},
      "shortage": {"in": 27,  "out": 0,  "balance": 27}
    }
  },
  "receipt_shipment": {
    "receipt_count": 3, "received_qty": 480, "available_stock_qty": 160,
    "shipment_count": 2, "shipped_qty": 320, "returned_qty": 0,
    "unshipped_qty": 580, "shortage_qty": 27,
    "finished_receipts": [], "shipments": []
  }
}
```

**materials.receipts[]**：`id, receipt_no, receipt_date(micros), status, warehouse_name, supplier_name, line_count, received_qty(string), accepted_qty(string)`.
**materials.issues[]**：`id, issue_no, issue_date(string), work_order_id, work_order_code, warehouse_name, status, receiver_name, material_names, qty(string)`.
**cutting.markers[]**：`id, marker_no, work_order_id, work_order_code, color, fabric_layers, marker_length_m, utilization_rate, review_status`.
**cutting.orders[]**：`id, cutting_no, work_order_id, work_order_code, bed_no, marker_no, fabric_layers, cut_qty, status, cutting_date(micros), source=cutting_order|cutting_sheet, color(optional)`.
**cutting.bundles[]**：`id, work_order_id, work_order_code, bundle_no, bed_no, color, size, original_qty, current_qty, shortage_qty, shortage_reason, status`；**返回最多 120 条明细，`bundle_count` 与总量按全量统计**。
**production.processes[]**：`product_process_id, process_code, process_name, sequence_no, planned_qty, approved_good_qty, pending_qty, in_progress_bundle_count, pending_bundle_count, progress_ratio, unit_price(string), report_ratio(string), standard_work_seconds, workers[]`.
**production.recent_reports[]**：`id, bundle_no, process_code, process_name, employee_name, report_kind, good_qty, defect_qty, review_status, occurred_at(micros)`；**最近 80 条；`reversal` 与已被冲销原报工排除；`approved` 才计 KPI；`report_kind=rework` 与 `normal` 分计**。
**quality.line_inspections[]**：`id, inspection_no, process_code, process_name, bundle_no, inspected_qty, passed_qty, rework_qty, scrapped_qty, status, inspector_name, created_at(micros)`.
**quality.final_inspections[]**：`id, inspection_no, bundle_no, inspected_qty, passed_qty, rework_qty, scrapped_qty, status, handling_result, inspector_name, created_at(micros)`.
**quality.problem_pieces[]**：`piece_no, disposal=rework|scrapped, process_code, process_name, reason, operator_name, bundle_no`；其他字段（`process_inspection.part_text`、`responsibility_process_id`、原报工 ID `operator_employee_id`、图片）如业务需要需扩展，不能伪造；**注意 `part_text` 当前在 `process_inspection`，不在 `final_inspection_piece`**。**final_inspection_piece 现有字段**：`id, final_inspection_id, bundle_id, piece_no, disposal, process_snapshot_id, process_code, process_name, reason, operator_employee_id, operator_name, created_at`.
**loop.rework_orders[] / remake_orders[]**：`id, rework_no, kind, source_type, inspection_no, bundle_no, process_code, process_name, qty, reported_qty, employee_name, status, reason, created_at(micros)`.
**loop.reinspections[]**：`id, rework_order_id, rework_no, kind=rework|remake, inspected_qty, passed_qty, rework_qty, scrapped_qty, inspector_name, remark, created_at(micros)`.
**receipt_shipment.finished_receipts[]**：`id, receipt_no, work_order_id, work_order_code, warehouse_name, receipt_date(micros), status, qty`.
**receipt_shipment.shipments[]**：`id, shipment_no, shipment_date(micros), status, operator_name, qty`；`customer` 可从 `project` 展示；`shipment_line` 行明细需按业务要求下钻。

### 7.3 数据源与聚合

| 分区 | SQL 来源（现状） | 聚合 / 注意 |
|---|---|---|
| project | `project p LEFT customer c LEFT product pr` | `pr.id=p.product_id OR (p.product_id IS NULL AND pr.name=p.product_name)`；`style_no/style_name`；`order_qty`；`customer_unit_price`,`external_unit_price`；`required_delivery_date`; `status`,`version`; `image_attachment_id` fallback attachment link；**所有 WHERE `tenant_id=$1` + `p.id=$2`** |
| work_orders | `work_order w WHERE project_id=$2` | `ORDER BY created_at,work_order_code`；每单 `received_qty` 来自 approved `finished_receipt_line`；`snapshot_version=MAX(work_order_process_snapshot.snapshot_version)`；`plannedTotal` 非 cancelled |
| materials receipts | `material_receipt mr LEFT warehouse/supplier/material_receipt_line` | `WHERE mr.project_id=$2`；group; `received_qty`,`accepted_qty` sum; `ORDER BY receipt_date DESC,id DESC` |
| materials issues | `material_issue mi LEFT work_order/warehouse/employee` | `mi.project_id=$2 OR mi.work_order_id = ANY(allWOIDs)`；`material_names` `string_agg`；`qty` `SUM(material_issue_line.qty)` fallback `mi.qty`; `reversed` 不计 `issue_total_qty`; `ORDER BY created_at DESC` |
| cutting markers | `marker m LEFT work_order` | `m.work_order_id = ANY(allWOIDs)`; `marker_length_m`, `utilization_rate`, `review_status`, `fabric_layers`, `color`; `ORDER BY created_at DESC` |
| cutting orders | `cutting_order` + `cutting_sheet/cutting_bed` | `cutting_order` confirmed `cut_qty`,`fabric_layers`; `cutting_sheet` saved/published 只在 `confirmedCutQty==0` fallback; `cutting_bed` link `project_id OR work_order_id OR style_no`; `source` 标记 |
| bundles | `bundle b LEFT work_order` | `work_order_id=ANY(allWOIDs)`; totals full; `shortage_qty`,`shortage_reason`; list cap 120; `original_qty/current_qty/shortage_qty`; `color`,`size` |
| production snapshots | `work_order_process_snapshot s LEFT process_progress_projection pp` | 取每单 `MAX(snapshot_version)`; filter `work_order_id=ANY(targetWOIDs)`; `s.tenant_id`; `process_code+process_name` key; `planned/approved/pending`; `prev_ids` 详情需单独查询 |
| production reports | `work_report wr JOIN production_task t LEFT snapshot/bundle/employee` | `t.work_order_id=ANY(allWOIDs)`; exclude `reversal`; exclude `original_report_id` reversal; `ORDER BY occurred_at DESC LIMIT 80`; `approved` KPI; `rework_report_good` vs `normal_report_good`; workers from employee name |
| fallback route | `product_process pp JOIN process_definition pd` | 无 released snapshot 时 `mode=product_route_preview`; `planned_qty = round(report_ratio * order_qty)`; `product_version`; 仍为 `product` 产品路线预览，**不是真实已生产数据** |
| quality line | `process_inspection pi LEFT bundle/employee` | `pi.project_id=$2 OR pi.work_order_id=ANY(allWOIDs)`; `ORDER BY created_at DESC`; totals `st<>'reversed'`; **确认 pending/confirmed 口径** |
| quality final | `final_inspection fi LEFT bundle/employee` | `fi.work_order_id=ANY(allWOIDs)`; `ORDER BY created_at DESC`; exclude `reversed`,`voided`; `final_inspection_piece` `final_inspection_id=ANY(fiIDs)`; `disposal`,`reason`,`operator_name`,`process_code/name`,`piece_no`,`bundle_no`; **`part_text` 不在本表，当前在 `process_inspection`** |
| loop rework/remake | `rework_order rw LEFT final_inspection/process_inspection/bundle/employee` | `COALESCE(rw.work_order_id,fi.work_order_id,pi.work_order_id)=ANY(allWOIDs)`; `kind=rework` vs `kind=remake`; `status<>'cancelled'` KPI; `reported_qty`; `source_type`; `reason`; `created_at` |
| reinspection | `reinspection ri JOIN rework_order rw LEFT employee` | `rework_id=ANY(reworkIDs)`; totals `inspected/passed/rework/scrapped`; `kind`; `remark`; conservation check |
| quality_split | `bundle_quality_split qs JOIN bundle b` | `b.work_order_id=ANY(allWOIDs)`; `GROUP BY quality_state,direction`; `sum(qty)`; `balance=in-out`; states `normal/rework/remake/scrapped/shortage` |
| receipts | `finished_receipt fr LEFT work_order/warehouse` | `work_order_id=ANY(allWOIDs)`; `qty=SUM(finished_receipt_line.qty)`; only `approved` `receivedTotal`; `ORDER BY receipt_date DESC,id DESC` |
| shipments | `shipment sh LEFT employee` | `project_id=$2`; `qty=SUM(shipment_line.qty)`; only `confirmed` `shippedTotal`; `ORDER BY shipment_date DESC,id DESC` |
| returns | `shipment_return` | `project_id=$2`; `status='posted'`; `SUM(qty) returnedTotal`; `netShipped=max(0,shippedTotal-returnedTotal)` |
| inventory | `inventory_ledger` | 当前 `available_stock_qty` **不查询真实仓库余额**；订单级 `receivedTotal - netShipped`; 若产品要求仓库可发库存，需按 `inventory_type=finished`,`warehouse_id`,`material_id`,`source`,`reversal` 规则另查 |

### 7.4 业务规则与正确性

1. **租户隔离**：每个 query `tenant_id=$1` / `tenant_id=p.TenantID`; 子查询也带 `tenant_id`; `ANY(ids)` ids 只能来自同租户同订单已查出的 id; `project_id` + `work_order_id` 双重约束; `work_order_id` 外部输入不得拼 SQL。
2. **工单范围**：`allWOIDs` = 订单全部工单；`targetWOIDs` = 当前选择；**目标 `scope` 规则**：空=订单级全量；选择工单时，所有 KPI / 分区按工单过滤；项目级 `material_receipt`、`shipment` 若无 `work_order_id` 不能硬过滤，必须在 UI 标注“订单级”或补数据模型。**现状仅 `production` 使用 `targetWOIDs`**。
3. **工序路线**：`work_order_process_snapshot` `DAG prev_ids`；不要把所有工序强行渲染成线性 `s-proc` 链；全流程图只表达模块级流转，工序内部 DAG 在 `s-order-prod` / `m-prod` 详情列出；若要求工序级流程图，需单独设计 `snapshot_version`、并行、前驱、返工路由。
4. **检验守恒**：`process_inspection.inspected = passed + rework + scrapped`; `final_inspection.inspected = passed + rework + scrapped`; `reinspection.inspected = passed + rework + scrapped`; `bundle_quality_split` `in/out` 守恒; `scrapped out + remake in`; `scrapped out + shortage in`; `rework/remake out + normal in`; `rework/remake out + scrapped in`.**查询不得重复计算 `reversal` / `cancelled` / `reversed` / `voided` / `withdrawn` / `rejected` / `draft` / `pending`**，具体排除以各业务模块为准；**当前 L4 查询未完全排除 pending**，验收需拍板。
5. **返工 / 补做 / 报废 / 缺件**：
   - `rework`：次品修复，回原责任工序返工，复检 `passed→normal`, `rework→continue rework`, `scrapped→scrapped/remake/shortage`（以质量模块实际允许为准）。
   - `scrapped`：不可直接作为合格；可转 `remake` 或 `shortage`；剩余 `scrap_remaining`；报废不自动删除原记录。
   - `remake`：报废件重新投产；`scrapped out + remake in`; 完成后 `remake out + normal in`（复检合格）；**`reported_qty` 不等于复检合格**，以 `reinspection.passed_qty` 为准。
   - `shortage`：主管级确认转缺件；`scrapped out + shortage in`; 该扎可继续流转 / 不阻塞整单（以业务规则为准）；`shortage_qty` 记录缺口但不伪造补齐。
6. **报工口径**：已审良品 `approved_good_qty`; `pending_qty`; `in_progress_bundle_count`; `pending_bundle_count`; `report_kind=normal/rework/reversal`; `reversal` 冲销不重复计；已冲销原报工 `NOT EXISTS reversal original_report_id`; `rework_report_good` 只表示返工已报工，不代表复检合格。
7. **裁剪口径**：`original_qty`; `current_qty`; `cut_qty`; `shortage_qty`; `confirmed` / `saved` / `published` / `bundleOrigQty` fallback **必须与质量分量恒等式核对**；实裁不得用订单数冒充。
8. **入库 / 出货口径**：`approved` finished receipt; `confirmed` shipment; `posted` return; `shortage` 不等于已出货；`order-level unshipped` 与 `warehouse available` 分开；`received_qty` 与 `order_qty`、`cut_qty`、工序完成不能互相替代。
9. **生产进度口径**：整单完工按 `approved` `finished_receipt` / `order_qty`; **不用**工序报工、裁剪、总检合格、已排产冒充入库；`product_route_preview` 必须在 UI 明确“尚未下发工单，展示产品标准工艺预览”。
10. **产品版本**：`product.version`, `work_order.product_version`, `work_order_process_snapshot.snapshot_version`, `project.version` 区分；工单已发布工序快照固化；产品工艺修改不追溯改变已发布工单。
11. **空 / 负 / 异常数据**：`order_qty=0`、`planned=0`、`finalQty=0`、`cutQty=0`、`received>order`、`shipped>received`、`returned>shipped`、`scrap_remaining<0`、`wip<0`、`unshipped<0` 全部 clamp + `0.0%` / `—`; 不出现 `NaN`, `Infinity`, 负库存；真实数据不一致要在“数据核对”提示而不是静默修正（生产显示可 clamp，但报表需保留原始值）。**注意当前 `project.order_qty` DB `CHECK(order_qty>0)`；`order_qty=0` 只作纯前端/纯函数防御与 `pct(0,0)` 测试，不能作为 `project` 表正常 fixture，除非先确认其他迁移已放宽约束。**
12. **撤销 / 冲销**：保留历史记录并展示状态，但 KPI 只计有效分量；返工 `cancelled`; `material_issue.reversed`; `shipment_return.reversed`; shipment `voided` / `reversed`（按实际 `shipment` 状态为准）；质量 `reversal`; 订单 `cancelled` 工单不计 `plannedTotal`；**不物理删除审计记录**。

### 7.5 报废 `scrap_remaining` 计算（现状）

```text
scrapTotal = piScrapped + fiScrapped + reinspectScrapped
scrapRemaining = quality_split.scrapped.balance (clamped >=0)
if scrapRemaining == 0 && scrapTotal > 0 && quality_split.scrapped.in == 0:
    scrapRemaining = max(0, scrapTotal - remakeTotalQty - bundleShortageQty)
```

因此：`scrapTotal`（累计发生报废）≠ `scrapped` current balance（当前仍为报废待处）≠ `remake`（已转补做）≠ `shortage`（已转缺件）。UI 文案必须区分“累计报废”与“报废待处理余额”。若 `scrapped.in=0` 但 `scrapTotal>0` 的 fallback 与质量模块实际流水不一致，应以 `bundle_quality_split` 为准并修正 fallback。

### 7.6 成品库存与仓库库存

- `available_stock_qty`（当前）= `max(0, received_qty - shipped_qty_net)`，**订单级可发结存**；它假设已入库且未出货，不证明指定仓库 `inventory_ledger` 实际有库存。
- `order-level unshipped` = `order_qty - shipped`; `unshipped` 含尚未生产、在制、缺件、已入库未出货；`shortage_qty` 不能直接从 `unshipped` 扣，因为 `shortage` 表示某些扎/件缺件核销，整单发货差异还含其他原因。
- 若目标 KPI 文案为“当前成品库存”，**必须改查真实仓库库存**；不能把订单 `received-shipped` 冒充仓库账面余额。
- `inventory_ledger` `qty_delta` `inventory_type` `warehouse_id` `source_type` `source_id` `reversal_of_id` `material_id` `bundle_id`; finished inventory 过滤 `inventory_type='finished'`; `material_id` 为空; `bundle_id` 按业务; 退货/冲销分量以 `reversal_of_id` 处理。

### 7.7 性能与一致性

- 单订单聚合接口一次性返回各分区；避免前端 N+1；后端 SQL 必须为每个子查询建立 `(tenant_id, work_order_id, ...)`, `(tenant_id, project_id, ...)`, `(tenant_id, created_at)`, `(tenant_id, bundle_id, quality_state)`, `(tenant_id, original_report_id, report_kind)`, `(tenant_id, rework_order_id)` 等索引（现有索引逐项核对）。
- `production_monitor.go` 现有实现单请求含多条独立 SELECT + per-row scalar subquery；对大订单可重构为 CTE / materialized snapshot / 分页明细；**KPI 总计必须仍按全量，不因明细 list cap 120/80 而失真**。
- 明细分页建议：卡片只拿 counts + recent；详情弹窗按 child 再查 `GET .../detail?type=...&page=...` 或独立 endpoint；**只有需求要求完整逐级下钻到所有行时再加**；不要一次塞数千行。
- 请求级 `ctx` cancellation；`requestTimeout=60s`；慢查询日志；`lock_timeout`（如平台全局要求）；`statement_timeout`；只读事务 `REPEATABLE READ` 可保证一次响应各分区同一快照（当前多 query 可能读到生产同时写入的不完全一致状态；若验收要求强一致，需加只读 repeatable-read tx）。
- `generated_at` 显示数据生成时间；`loading` 不清空旧图；刷新失败保留旧数据 + error 提示；避免 `loading` + `v-if` 空图闪烁。
- 轮询：默认不轮询；如启用 `setInterval` 建议 15–30s、仅页面可见、避免重叠请求、保留 `work_order_id`、手动刷新优先；**不能每次轮询重建 Modal 下钻栈**；事件失效 `project/work_order/process_inspection/final_inspection/rework_order/reinspection/finished_receipt/shipment` `project_id` 匹配当前 id。

---

## 8. 前端详细设计

### 8.1 组件拆分（目标）

```text
src/web/src/pages/ProductOrderMonitorPage.vue      // 页面：路由、加载、KPI、布局、Modal
  ├─ FlowBanner.vue                                // KPI + product image + current_node
  ├─ FlowLegend.vue
  ├─ FlowCanvas.vue                                // canvasRef + SVG + six layers + computeEdges
  │   ├─ FlowModule.vue
  │   ├─ FlowSubmodule.vue
  │   └─ FlowEdgeLayer.vue
  ├─ DetailDialog.vue                              // recursive DetailNode + crumbs
  └─ (pure) flowModel.ts                           // buildOrderModel(raw) -> Record<id,FlowCardNode>
  └─ (pure) edgeRouting.ts                         // roundedPolyline/routeEdge/measureLabel
  └─ (pure) format.ts                              // kv/pct/fmtDate/time/status
```

首版可以保持单文件，但**必须抽出纯函数** `roundedPolyline`, `computeEdges`, `buildOrderModel`, `pct`, `kv`, `fmtDateMicros`, `formatTime` 做单测；不要为了拆组件牺牲边对齐。

### 8.2 状态与数据流

```ts
const projectId = computed(() => String(route.params.id || ''))
const raw = ref<any>(null)
const selectedWorkOrderId = ref('')
const loading = ref(false)
const error = ref('')
const renderedEdges = ref<RenderedEdge[]>([])
const canvasRef = ref<HTMLElement | null>(null)
const svgSize = ref({ w: 1200, h: 1600 })
const detailStack = ref<DetailNode[]>([])
const currentDetail = computed(() => detailStack.value[detailStack.value.length - 1] || null)
```

`flowModel = computed(() => build(raw.value))`；**不在 `flowModel` 中塞 DOM 坐标**；DOM 坐标只在 `computeEdges()` 读取；卡片 `summary` 与 `detail.fields` 可共享 `kv`；`detail.children` 在 `openDetail` 时传引用或深拷贝？**推荐只读深 `Readonly<DetailNode>`；下钻 `push(child)` 不修改 `raw`。**

`load()`：
```ts
if (!projectId.value) return
loading=true; error=''
const qs = selectedWorkOrderId ? `?work_order_id=${encodeURIComponent(selectedWorkOrderId)}` : ''
raw = await api(`/projects/${projectId}/production-monitor${qs}`)   // api 自动加 /api/v1
await nextTick(); computeEdges(); setTimeout(computeEdges, 220)
```
注意 `api` 实现会对非 silent 错误 `toastError` + `throw`；页面 `catch` 设 `error`，避免重复 toast 时传 `{ silent: true }`. `watch(route.params.id, reset + load)`. `watch(selectedWorkOrderId, load)` 或 `FilterSelect @change=load`, 不要双重请求；目标统一 `watch`. `onMounted(load + resize + ResizeObserver + fonts.ready)`; `onUnmounted(remove + disconnect + clear timer + cancel in-flight token)`. **乱序响应防护**：每次 `load` `requestSeq++`; 只接受最新 `projectId + work_order_id + seq`; 切单时清 `raw`, `detailStack`, `selectedWorkOrderId`. **空 `raw?.project`** `PageState`; `product_route_preview` banner note; `formatTime(raw.generated_at)`.

### 8.3 Demo → 真实字段映射

| Demo `ORDERS` | 产品字段 / 处理 |
|---|---|
| `id` | `project.id` 路由；显示 `project.project_code`; `renderOrdersTable` `data-order-id=id`; 产品 `ProductImage :attachment-id=image_attachment_id` |
| `product` | `project.product_name` |
| `styleNo` | `project.style_no` |
| `styleName/spec` | `project.style_name`, `project.product_spec`; `product.spec`, `product.unit` |
| `color` | Demo only；产品需从 `cutting.bundles.color` / marker / product 取真实颜色，不能固定“黑色” |
| `customer` | `project.customer_name` / `customer.name`; `customer_id` 内部 |
| `orderQty` | `project.order_qty` |
| `cutQty` | `project.cut_qty` / `cutting.cut_qty` |
| `sewDone` | `production.processes` 中真实 `SEW` 或“核心缝制”工序 `approved_good_qty`；**不硬编码工序编码除非业务确认** |
| `pressDone` | 对应 `PRESS` / “整烫定型” `approved_good_qty` |
| `packDone` | 对应 `PACK` / “后道包装” `approved_good_qty` |
| `inspectQty` | `quality.line_inspected_qty`; 注意 Demo `inspectQty` 是过程巡检，不是成品总检 `finalQty` |
| `inspectPass/Rework/Scrap` | `quality.line_passed_qty`, `line_rework_qty`, `line_scrapped_qty` |
| `finalQty` | `quality.final_inspected_qty` |
| `finalPass` | `quality.final_passed_qty` |
| `finalRework` | `quality.final_rework_qty`（按件号去重语义以质量模块为准） |
| `finalScrap` | `quality.final_scrapped_qty`（按件号去重语义以质量模块为准） |
| `reworkTotal` | `loop.rework_total_qty` |
| `reworkReported` | `loop.rework_reported_qty` |
| `scrapTotal` | `loop.scrap_total_qty` |
| `scrapRemaining` | `loop.scrap_remaining_qty` |
| `remakeTotal` | `loop.remake_total_qty` |
| `remakeReported` | `loop.remake_reported_qty` |
| `shortageQty` | `project.shortage_qty` / `loop.shortage_qty` / `cutting.shortage_qty` |
| `reinspectTotal` | `loop.reinspect_total_qty` |
| `reinspectPass` | `loop.reinspect_passed` |
| `reinspectRework` | `loop.reinspect_rework` |
| `reinspectScrap` | `loop.reinspect_scrapped` |
| `receivedQty` | `project.received_qty` / `receipt_shipment.received_qty` |
| `shippedQty` | `project.shipped_qty` / `receipt_shipment.shipped_qty` |
| `dueDate` | `project.required_delivery_date` |
| `remainingDays` | `project.remaining_days` |
| `status/statusLabel` | `project.status` + `statusText` / 业务 `business_status`；不要只用 Demo `in_production/pending_release/completed` |
| `version` | `project.product_version` / `product.version` / `project.version` 区分；工单 `snapshot_version` |
| `unitPrice` | `project.theoretical_price`, `project.customer_unit_price`, `project.external_unit_price`, process `unit_price`; **不要混为工资** |
| `currentNode` | `project.current_node` |
| `thumbBg/thumbText` | Demo only；产品 `image_attachment_id` `ProductImage`, fallback 首字 |
| `material...` / `cutting...` / `loop...` details in Demo | `materials`, `cutting`, `quality`, `loop`, `receipt_shipment`; 缺字段列为“待后端补充”，不要 `Math.round(orderQty * 1.45)` 伪造领料量 |
| Demo `styleNo/color/spec` 示例 | 真实产品/扎号/裁剪数据；Demo 固定 `MK-021/CT-088/FR-031/SH-1206-01` 不能照搬 |

**i18n / 文案**：标题 `产品订单生产全流程图`; `全流程监控`; `详细 →`; `返回产品订单管理`; `刷新实时数据`; `全部工单（共 n 张）`; legend; quality states `rework/scrapped/remake/shortage/normal`. 英文 code `kind`, `source_type`, `process_code`, `process_snapshot_id` 保留英文；用户文案中文。**不声称已支持多语言，若产品无 i18n 则沿用中文。**

### 8.4 展示规则

- `summary` 卡片字段 3–5 条；不要在窄模块塞全表；完整数据放 `detail.table` / `children`。
- `tag` 只显示短状态/比例/数量；`tagCls` 不影响数据正确性；`sub-tag` 与 `status` `ok/warn/danger/info/purple/teal`.
- `strong.cls` `danger/warn/ok/purple/teal`.
- 表格 `dlg-table`, `kv-grid`, `drill-list`; 空表 `table=null`, 空 children `[]`, 空 fields `[]`, `v='—'`.
- **不伪造**：无数据显示 `—`, `0`, `暂无`, `未关联`, `待配置`, `待发货`, `待报工`, `待排产`；不用 `Math.round(o.orderQty * .35)` 生成工单，不用 `Math.round(o.cutQty/15)` 生成菲票，不用 `Math.max(10,...)` 生成库存，不用 `Math.round(orderQty*1.45)` 生成领料。
- 数字 `font-variant-numeric: tabular-nums`; `formatTime` `hour12:false`; 日期 `fmtDateMicros` vs `issue_date` 业务日期分清。
- `product_process` 拼写以 repo schema 为准；`style_progress_projection` 仅在真正查询时提及。
- `renderOrdersTable` `edit` / `delete` disabled 仅 Demo；产品按 `canProjectWrite`, `canMonitor`, `canProjectWrite`; 本页不新增写操作。

### 8.5 布局 CSS 约束（沿用 + 补强）

```css
.flow-canvas { position:relative; min-width:960px; max-width:1360px; padding-left:116px; }
.layer { display:flex; flex-direction:row; flex-wrap:nowrap; align-items:stretch; gap:32px; }
.sub-row { display:flex; flex-direction:row; flex-wrap:nowrap; align-items:stretch; gap:36px; }
.module { flex:1 1 0; border:2px dashed; }
.submodule { flex:1 1 0; border:1.5px solid; }
.module.w-38 { flex:0 0 38%; } .module.w-50 { flex:1 1 0; } .module.w-62 { flex:1 1 0; }
.module.quality-loop { padding-bottom:62px; }
.layer + .layer { margin-top:64px; }   /* 或父 flex gap:64 */
.arrows-svg { position:absolute; inset:0; width:100%; height:100%; pointer-events:none; z-index:6; overflow:visible; }
.edge-flow-overlay { animation:flowDash 1.4s linear infinite; }
@media (prefers-reduced-motion: reduce) { *,*::before,*::after { animation-duration:.01ms !important; transition-duration:.01ms !important; } }
```

实际父级 `.flow-canvas display:flex; flex-direction:column; gap:64px`; `.canvas-scroll overflow-x:auto`. 移动端横向滚动 + sticky layer-tag 可选，**不破坏单行**。**不要用 JS `scrollWidth` 硬编码**；SVG `viewBox` 用 `getBoundingClientRect` 实测。

---

## 9. 交互与行为规范

### 9.1 订单入口

- `OrdersPage` 中每个订单行「全流程监控」`@click="openFullProcessMonitor(item)"`; `item.id`; 权限 `v-if="canMonitor"`; `canMonitor=project:read||progress:read`.
- 路由 `/orders/:id/production-monitor`; 订单 id 用 `encodeURIComponent`（router 会处理）; `window.open(..., '_blank', 'noopener,noreferrer')`; 产品内跳转用 `router.push`.
- 新页面 back `router.push('/orders/C03')`; 新标签 `window.close()` 不用。
- 订单列表字段不为本页重复造数据；`orderQty`,`received`,`shipped`,`unshipped`,`progress`,`due`,`status` 由 `OrdersPage` 已有字段；**编辑/删除仍受 `canProjectWrite`**。

### 9.2 详细点击

任意 `[data-detail]` / `@click="openDetail(sid)"`; `ev.stopPropagation()`（Demo）; `ModalDialog` 在 body; `data-drill`, `data-crumb`, `data-back` / Vue `drillDown`,`jumpCrumb`,`popDetail`; `Esc`, `×`, backdrop; **不要把点击边或卡片其他区域误当下钻**；“详细 →”按钮 `type="button"`; `disabled` 仅 Demo 不带入。

### 9.3 箭头重算

`computeEdges()` 必须在**DOM 渲染完成 + CSS transition + 字体 + 数据高度稳定**后运行；`await nextTick()`; `requestAnimationFrame(() => { computeEdges(); requestAnimationFrame(computeEdges); })`; `setTimeout(computeEdges, 220)`; `ResizeObserver`. 只在 `sceneFlow.classList.contains('active')` 的 Demo 条件在产品中改为 `v-if` 渲染后 `nextTick`. `renderedEdges=[]` 时不能留旧边；`renderedEdges` 用 edge `id` `:key`. **当前 `computeEdges` 不过滤 `.visible`**，产品 `v-if` 全量展示；若移植 Demo progressive reveal，必须 `if !visibleNodes.has(from/to) continue`, 边/节点状态更新后重算。

**scroll**：相对 `canvas` 的 `getBoundingClientRect` + absolute SVG inside scroll content 时 horizontal scroll 不改变相对坐标；但 window scroll/resize、横向 scrollbar 出现/消失、容器宽度变化会；必须实测。**overlay `pointer-events:none`** 不挡按钮。

### 9.4 工单筛选

- `workOrderOptions`：`[{value:'', label:'全部工单（共 n 张）'}] + work_orders.map(w=>({ value:w.id, label: `${w.work_order_code} · 计划 ${w.planned_product_qty} · ${statusText[w.status]||w.status}` }))`.
- `v-if work_orders.length>1`; `@change=load`; query `work_order_id=encodeURIComponent(id)`; **URL query 是否同步 `router.replace({query:{work_order_id}})` 需产品约定**；当前只本地 `selectedWorkOrderId`.
- **目标语义**：空=全部工单；选择工单后 KPI + L1~L6 全部按该工单过滤；L1 订单总量字段若只能订单级，必须改标签“订单级”，不能显示误导；工单列表保留全量并高亮当前；订单级 `material_receipt`、`shipment` 按可用 `work_order_id` / `project_id` / `created_at` 规则处理；无工单级数据的分区返回 `null` + “仅订单级数据”而不是错误地显示订单全量。
- **现状核对**：后端 `targetWOIDs` 仅 `production.processes`; `allWOIDs` 其他分区仍全量；**若首版只承诺“工单筛选工序生产”，UI 文案必须改为“筛选工序生产工单”**；否则后端需扩展 `scopeWorkOrderID` 并逐 query 添加 `work_order_id=$n`; project `order_qty`,`received`,`shipped`,`unshipped`,`progress`,`shortage` 不能未经数据来源就声称已按工单过滤。
- `material_receipt` 关联 `project_id` 而未必关联 `work_order_id`; `shipment` 关联 `project_id` 而未必 `work_order_id`; 明确“订单级节点不受工单筛选影响”是最诚实的首版。

### 9.5 刷新 / 实时

- 手动 `load()`; `generated_at`; `formatTime`.
- 空闲不轮询；启用自动刷新需可见性检查、去抖、避免竞态、避免覆盖 `detailStack`、保持 scroll、重算边。
- 外部业务动作完成后 `queryClient invalidate` / `router` 返回本页 `load`; 本页不提供写按钮。
- 错误 `error` `notice error`; toast 与 inline 二选一；`api(path, options, { silent: true })` 避免重复 toast；网络失败可重试「刷新实时数据」; `403` 显示“没有查看权限”; `404` 显示“产品订单不存在或无权访问”; `504` 显示“查询超时”; **不要把旧 `raw` 当成最新**。

### 9.6 空 / 加载 / 异常

| 状态 | 呈现 |
|---|---|
| `loading && !raw` | `PageState` + skeleton; 不渲染半图 |
| `loading && raw` | 旧图保留 + 刷新中; `aria-busy=true` |
| `!raw.project` | `PageState` + empty + 返回订单 |
| `project` 存在但 `work_orders=[]` | L1 订单信息 + `m-order`; L3 `mode=product_route_preview` 或 `s-proc-empty`; 其他分区“暂无”; `current_node`; 不渲染悬空边 |
| `processes=[]` | `s-proc-empty` “暂未配置工序”; 说明“请先在【产品工序】为该产品配置工序拓扑，或下发生产工单。”; `m-prod` detail `table=null` |
| `materials=[]/cutting=[]/quality=[]/loop=[]` | 卡片 `0` / `—`; 表 `null`; “暂无”; 图上节点仍在但边只在端点存在 |
| `order_qty=0`（仅防御；当前 DB `project.order_qty CHECK(order_qty>0)`） | `pct→0.0%`; `progress_ratio=0`; `unshipped=0`; `current_node=待排产`; 纯前端 `orderQty=0` 测试；**不能直接作 `project` 表 fixture** |
| `product_route_preview` | banner `m-prod.code`; note“当前订单尚未下发生产工单，以下展示产品当前版本的标准工序路线。”; 不显示 approved 真实进度 |
| `remaining_days<0` | 显示逾期天数；不 clamp 业务事实；预警样式 |
| `remaining_days=null` | `—` |
| `error` | `notice error`; `PageState`; retry; `console` 不吞错 |
| `permission` | 入口隐藏；直接 URL 显示 `403`; 不用客户端 `v-if` 代替后端鉴权 |
| `cancelled` | 订单/工单显示状态；不计 KPI；不删除历史明细 |

### 9.7 可选 14 步演示动画（Demo parity）

核心验收不强制；若要求“参考 Demo 的交互演示”，实现 `presentation=true` + `STEPS`。`stepIdx`, `playing`, `timer`, `speed`, `manual`, `visibleNodes`, `visibleEdges`, `visibleLayers`; `applyStepIndex(target)` **cumulative rebuild**; `scheduleNext()` `delay/speed`; `clearTimer`; `speed min=.25 max=4 step=.25 output=1×`; `btn-play` `暂停/播放`; `btn-prev`,`btn-next`,`btn-replay`,`chk-manual`,`btn-back-orders`; `step-badge` `n/14`; `step-desc`; `progress-fill`. Step list见附录 C. Demo `demo-cursor`, `click-ripple`, `positionCursorOnTarget`, `row-target`, `hovered`, `clicked`, `.scene.leaving`, `.scene.active`, `transition` 为演示页装饰；**产品监控不要为真实用户伪造鼠标点击**。动画必须 `prefers-reduced-motion`. 产品当前未实现，不能在验收中宣称已支持。

### 9.8 可访问性与响应式

- `h1`, `h2`, `h3`, `button type=button`, `label`, `input`, `output`, `aria-label`, `aria-hidden=true` on decorative SVG, `aria-modal=true`, `role=dialog`, `aria-live=polite` for status; `title`; keyboard `Tab`,`Shift+Tab`,`Enter`,`Space`,`Esc`,arrow keys optional.
- 颜色不是唯一信号：线型、label、图标、状态文本；对比度；focus-visible；按钮 `disabled`；`prefers-reduced-motion`.
- SVG 边 `aria-hidden`; **节点关系也要在详情/表格中有文本替代**; `renderedEdges` label 不能只依赖 SVG.
- 横向滚动 + min-width; `ResizeObserver`; `window resize`; `print`; `forced-colors`; `zh-CN`; `tabular-nums`. `@media(max-width)` 仅优化弹窗 KV grid，不破坏 `.layer` / `.sub-row`.
- `ModalDialog` title + focus; body `max-height` + `overflow`; table `.table-wrap`; long text `overflow-wrap:anywhere`; `ProductImage` alt/fallback.

---

## 10. 路由 / 权限 / 集成

### 10.1 Router（必做）

```ts
{
  path: '/orders/:id/production-monitor',
  component: () => import('./pages/ProductOrderMonitorPage.vue'),
  // meta: { standalone: true }  // 不建议；保留应用外壳
}
```
**必须插入在 `/:pathMatch(.*)*` 之前**（目前 catch-all 在末尾）。`/orders/C03` 订单列表也注册。路由参数 `id`, **不是 `projectId`**；组件 `projectId=String(route.params.id||'')`. 目标 URL `/orders/${item.id}/production-monitor`. `OrdersPage.openFullProcessMonitor()` 已存在；**不重复添加第二个入口**。如需保持全流程页全屏，才 `meta.standalone`, 但 back + 权限 + 导航要重验。

### 10.2 Permissions

- Backend `api.Handle(..., "project:read,progress:read", ...)` = any-of；**不要改成 `project:read progress:read`**.
- Frontend `canMonitor = has('project:read') || has('progress:read')`; 订单列表进入前 `project:read`; `ready`.
- `OrdersPage` `canProjectWrite` 不等于 `canMonitor`; 不要要求编辑权限才能看流程。
- Tenant 来自 `auth.Principal`, 不从 query/body 取 `tenant_id`; user scope 以 `auth` / production scope 为准；**订单级 `id` 也必须在 SQL `tenant_id` 下查**。
- 前端 `v-if` 只隐藏按钮；后端必须 `403`; 未登录 `router.beforeEach` `/login`; `PHONE_GATE_FREE` 是否加入本路由取产品规则（不建议，本页非补资料页）。

### 10.3 API 注册

```go
func registerProductionMonitor(api *httpapi.API) {
    api.Handle("GET /api/v1/projects/{id}/production-monitor", "project:read,progress:read", func(...) error {
        return getProjectProductionMonitor(api, w, r, p)
    })
}
```
`production.Register` 已 `registerProductionMonitor(api)`. `getProjectProductionMonitor` `projectID=r.PathValue("id")`. `selectedWOID=r.URL.Query().Get("work_order_id")`. **不新建 `/orders/{id}`**；产品订单实体是 `project`. API 前缀 `/api/v1` 由 `api` helper 添加；`web` 调 `/projects/{id}/production-monitor`, **不写 `/api/v1`**. 

### 10.4 实现步骤

1. **Router**：注册 `/orders/:id/production-monitor`; 跑 `vue-tsc`; 从 `OrdersPage` 新标签打开真实订单。
2. **Render baseline**：确认 six layers / modules / submodules / SVG edges / KPI / legend / `product_route_preview`; `computeEdges` 与 `roundedPolyline` 单测。
3. **Data wiring**：确认 `production_monitor.go` 字段名与前端 `raw` 路径逐一对齐；空数据不 NaN；`formatTime`; `statusText`; `ProductImage`.
4. **Drill-down**：遍历每个 `m-*`,`s-*` `detail`; 逐级 children; table; note; crumbs; `ModalDialog`.
5. **Correctness**：按 §13 checklist; 跑 DB fixture; `go test ./internal/production -run Monitor`; `go test ./...`; `go vet ./...`; `npx vue-tsc --noEmit`; e2e.
6. **Gaps**：L3 不截断; `work_order_id`; pending; scrap; inventory; `ResizeObserver`; a11y; error; permission; performance; optional animation.
7. **Deploy**（实现任务，非本文档任务）：`cd src && powershell.exe -NoProfile -ExecutionPolicy Bypass -File deploy/deploy_v2.ps1`（全量）或 `-WebOnly` / `-BackendOnly`; 验证 `==> 完成`, `{"mode":"center","status":"ok"}`, new `index-XXXX.js`. AGENTS 要求改 web/src 或 backend 后主动部署。

---

## 11. 安全 / 审计 / 数据治理

- 只读接口仍需认证 + `project:read/progress:read`; `RecordDenied`; `httpapi.Audit` 本页不产生业务写；访问日志按平台。
- SQL **参数化**; `CSS.escape`; HTML `esc`（Demo `esc()`）/ Vue 自动转义; `innerHTML` 不直接拼未转义数据; `href` `router.resolve`; `window.open(...,noopener,noreferrer)`.
- 不把 Secrets / token / employee sensitive fields 渲染; `fields` 只放业务显示字段; `image_attachment_id` 通过 `ProductImage` 取附件且后端校验租户/权限。
- `NULLIF`, `COALESCE`, `json.Unmarshal prev_ids`, `decimal`; 数量 `int64` vs `numeric(20,6)` 分清; `money` 不用 `float64` 结算; 显示 `toFixed(2)` 不等于会计准确.
- 不输出“已创建/已完成/已报废”等虚假状态；**设计文档本身不声称运行测试或部署**。

---

## 12. 验收标准 Checklist

### A. 功能验收

- [ ] `/orders/C03` 每行「全流程监控」打开**对应** `item.id`, 不固定 `ORDERS[0]`.
- [ ] `/orders/:id/production-monitor` 路由注册，catch-all 不抢先；新标签/直连/刷新均可加载；返回 `/orders/C03`.
- [ ] 从任一订单进入时 `raw.project` 是该订单；`work_order_id` 清空；切单 no stale.
- [ ] L1/L2/L3/L4/L5/L6 全部六层；固定 ids；全部模块/子模块；L3 真实工序；L3 **不截断**；空工序 `s-proc-empty`；`product_route_preview`.
- [ ] 每个模块/子模块「详细 →」; `detail.fields`, `detail.table`, `detail.children`, `detail.note`; 逐级 `drillDown`; `jumpCrumb`; `popDetail`; `closeDetail`; 面包屑; 空 children; keyboard; 不丢 `detailStack`.
- [ ] KPI `order/cut/received/unshipped/rework/scrapped/remake/shortage`, `current_node`, `generated_at`, `customer`, `due`, `version`, `image`, `product`, `style`.
- [ ] legend 与实际 edge classes 一致；`flow/pass/rework/loop/scrapped/scrapped-dash/remake/shortage`; `arr-*`.
- [ ] 边 `e-*` 全部存在端点才渲染；无悬空；无交叉；无穿框；层内单行；层间通道；L5 bottom loops; L4→L6 highway; L4→L5; L5→L6; shortage; remake; scrap; rework; reinspect. **不可回归** §4.3.
- [ ] 刷新 `load()`; `work_order_id`; `selectedWorkOrderId`; `FilterSelect`; `workOrderOptions`; loading/error/empty; `prefers-reduced-motion`.
- [ ] 未出货 / 入库 / 已出货 / 已报废 / 返工 / 补做 / 缺件数字来自真实 DB; **不 hardcode Demo**.
- [ ] 订单级 vs 工单级 vs 仓库级 KPI 文案准确；`product_route_preview` 明确。

### B. 数据验收

- [ ] 找真实订单覆盖：空订单 / 无工单 / 无工序 / `product_route_preview`; 裁剪确认; 部分已生产; 已完工未出货; 已出货; 退货; 缺件核销.
- [ ] 找质量案例覆盖：`process_inspection`; `final_inspection`; `rework`; `remake`; `reinspection passed/rework/scrapped`; `scrapped→remake`; `scrapped→shortage`; `scrapped remaining`; `rework reported`; `reversal`; `cancelled`.
- [ ] `inspected=passed+rework+scrapped`; `reinspect` 守恒; `bundle_quality_split in/out/balance`; `scrap_total vs scrap_remaining vs remake vs shortage`; `normal`; `original/current/shortage`.
- [ ] `approved` / `confirmed` / `posted`; `pending`; `reversed`; `voided`; `cancelled`; `withdrawn`; `rejected`; `draft`.
- [ ] `received + wip + shortage + ...` 与业务恒等式; `unshipped`; `returned`; `available`; `progress`; `orderQty=0`（纯前端 `pct(0,0)`; DB `project.order_qty CHECK(order_qty>0)`); `planned=0`; `finalQty=0`.
- [ ] **当前 G5/G7 pending/inventory 问题已拍板并修正或明确口径**。
- [ ] `work_order_id` 不能跨租户 / 跨订单；非法 id 处理；**当前 G4**。

### C. 非功能验收

- [ ] `cd src/web && npx vue-tsc --noEmit`; `cd src && go build ./...`; `go vet ./...`; backend + frontend unit/integration; e2e.
- [ ] `go test` fixtures **不修改真实测试数据**; 不污染生产; `tenant_id` 隔离测试.
- [ ] `prefers-reduced-motion`; `zh-CN`; responsive horizontal scroll; `ResizeObserver`; print optional; `aria`.
- [ ] 性能：大订单 `order_qty`, 多工序, 多工单, 多扎; 60s timeout; list caps; pagination; query plan; no N+1; no repeated requests; no race; cancellation.
- [ ] 部署（实现任务）按 AGENTS `deploy_v2.ps1`; `==> 完成`; `{"mode":"center","status":"ok"}`; new `index-XXXX.js`; web-only/backend-only as needed.

---

## 13. 测试方案

### 13.1 Demo → Fixture

- 把 `doc/demo/prod-full-proc/index.html` 的 `ORDERS[0]` / `buildOrderModel()` / `EDGES` / `STEPS` 转成 **design fixture**; **不要直接 ship Demo 硬编码**.
- Fixture `FULL_ORDER` `PARTIAL_ORDER` `EMPTY_ORDER` `REWORK_ORDER` `REMAKE_ORDER` `SCRAPPED_ORDER` `SHORTAGE_ORDER` `COMPLETED_ORDER` `CANCELLED_ORDER`.
- 金样字段：`orderQty=900`, `reworkTotal=104`, `reworkReported=96`, `scrapTotal=59`, `scrapRemaining=12`, `remakeTotal=20`, `remakeReported=18`, `shortageQty=27`, `reinspectTotal=84`, `reinspectPassed=72`, `reinspectRework=8`, `reinspectScrap=4`, `receivedQty=480`, `shippedQty=320`, `finalQty=540`, `finalPass=458`, `finalRework=55`, `finalScrap=27`, `inspectQty=812`, `inspectPass=731`, `inspectRework=49`, `inspectScrap=32`, `cutQty=900`, `sewDone=760`, `pressDone=650`, `packDone=560`. 真实 DB fixture 要满足 §7.4 守恒；Demo 金样数字**不一定满足跨分区恒等式**，不能作为 DB 完整闭环 fixture。

### 13.2 Frontend unit / component

- `kv`: `null/undefined/''→—`; number; `cls`.
- `pct`: `0`, negative, `a>b`, `b=0`, `NaN`, `Infinity`, string; **clamp 100 vs real overcompletion decision**; `0.0%`; `toFixed(1)`.
- `fmtDateMicros`; `formatTime`; `statusText`; `formatDuration`.
- `roundedPolyline`: empty, one, two, collinear, right angle, U, `rad<1`, `len1/2`,`len2/2`,`r=10`, output `M/L/Q`, `.toFixed(1)`.
- `edge routing` `h-direct` left/right; `v-branch` with/without `corridor`, `midY`, `fromX/toX`, `abs(x1-x2)<4`, `corridor` rect; `u-bottom drop`; `left-highway laneX=93`; label `pw/ph/vertical`, CJK width; **no NaN**.
- `computeEdges` mocked `getBoundingClientRect`; `CSS.escape`; `viewBox`; `svgSize`; `rootRect`; `GAP=4`; `boxOf`; `renderedEdges` `key`; re-render on `ResizeObserver`; missing `a/b`.
- `flowModel` each node `id`, `kind`, `name`, `summary`, `detail`, `tag`, `tagCls`, `tone`, `code`; `children`; `table`; `note`; `fields`. 
- `renderSubmodule`, `renderModule`, `renderFlowchart` equivalents; L1/L2/L3/L4/L5/L6 ids; `processSubIds` dynamic; `s-proc-empty`; `processSubIds` **no slice(0,6)**; edges only for rendered.
- `renderDialog`: fields/table/children/note; `esc`; `detailStack`; `jumpCrumb`, `drillDown`, `popDetail`, `closeDetail`; `ModalDialog` `wide width=min(920px,94vw)`; `crumbs`; `formatTime`.
- `OrdersPage.openFullProcessMonitor`: `router.resolve`, `window.open`, `noopener,noreferrer`, `_blank`, `canMonitor`, `item.id`, path `/orders/${id}/production-monitor`.
- `load`: `api` URL `/projects/${id}/production-monitor?work_order_id=...`; `encodeURIComponent`; `nextTick`; `setTimeout`; `loading/error/raw`; `watch`; `onMounted`; `onUnmounted`; `silent`; `requestSeq`; reset; `formatTime(raw.generated_at)`.
- `renderFlowchart` order fields mapping §8.3; **no fabricated** `Math.round`,`thumb`,`color`,`MK-`,`CT-`,`FR-`,`SH-`,`WO-`,`P-`,`RW-`,`RM-`,`PREP`,`SEW`,`PRESS`,`PACK` leakage.
- Styles snapshot + screenshot vs Demo scenes; `aria`; reduced motion; widths.

### 13.3 Backend unit / integration

```bash
cd src
go test ./internal/production -run 'Monitor|ProductionMonitor' 
go test ./internal/production
go test ./...
go vet ./...
```
(命令为实施建议；本文档未运行。)

- `404` no project; `404` other tenant; `403` no permission; `403` one permission any-of passes (`project:read`, `progress:read`); authenticated; `PASSWORD_CHANGE_REQUIRED`.
- `work_order_id` empty/selected/other project/other tenant/cancelled; **full filter tests**; `product_route_preview`.
- `project` fields null/empty `style`, `product_id`, `image`, `remaining_days`, `delivery`, `product_version`, `status`.
- `work_orders` `snapshot_version`, `review_status`, `released_at`, `received_qty`, `planned`, `cancelled`, `order`; `planned_qty`.
- `materials` receipts/issues accepted/received/reversed/project vs work_order links; `issue_total_qty` decimal; `material_names`; null.
- `cutting` `confirmedCutQty`, `cutting_order`, `cutting_sheet`, `cutting_bed`, `bundleOrigQty`, `bundleShortageQty`, `fabric_layers`, `original/current`, `shortage`, `cap120`, `style_no`, `project_id`, `work_order_id`; `confirmedCutQty==0` fallback; `orderQty!=cutQty`.
- `processes`: no snapshot fallback; `product_route_preview` `report_ratio * orderQty`; aggregation key; `prev_ids`; `sequence_no`; `approved`, `pending`, `reversal`, `rework`, `normal`, `original_report_id` reversal; `in_progress`,`pending_bundle`; `workers`; `unit_price`,`report_ratio`,`standard_work_seconds`.
- `quality`: `process_inspection`, `final_inspection`, `piece`; `confirmed`, `pending`, `reversed`, `voided`; conservation; `rework` `scrapped`; `handling_result`; `disposal`; `final_inspection_piece`; `process_inspection.part_text`; **pending policy G5**.
- `loop`: `kind`, `source_type`, `status=cancelled`, `reported_qty`, `rework`, `remake`, `reinspection`, `scrapTotal`, `scrapRemaining`, `quality_split in/out/balance`, `shortage`, `shortage_reason`, `reversal`, `remake + shortage`, `scrapped→remake`, `scrapped→shortage`, `continue rework`, `re-inspection scrapped`, `normal`.
- `receipt_shipment`: `approved`, `confirmed`, `posted`, `shipment_return`, `netShipped`, `unshipped`, `progress`, `available`, `order-level vs inventory`, `receivedTotal`, `shippedTotal`, `returnedTotal`, `frList`, `shList`, `cap`.
- `current_node` branch tests all §6.3; `remaining_days` timezone `businessZone`, today, past, null.
- `generated_at`; `mode`; `tenant_id`; `project_id`; SQL injection; `CSS.escape`; transaction read consistency; `reversal`; `decimal`.
- `handler` `httpapi.JSON` `StatusOK`; error `WriteError`; `requestTimeout`; context cancel.

### 13.4 检验数据口径确认（必须拍板）

1. L4 `process_inspection` / `final_inspection` 是否仅统计 `confirmed`; `pending` 是否显示但不计 KPI; `reversed/voided` 如何反冲销。
2. `scrap_remaining` fallback 是否保留; `scrap_total` 是否要包含复检再次报废; `scrapTotal` vs `scrapped` balance 文案。
3. `final_rework/final_scrapped` 是否按问题件号去重; 同件多部位返工; `process_inspection` 是否按件或按件数。
4. `reported_qty` vs `reinspection.passed`; `reworkTotal/reworkReported` vs reinspect totals.
5. `shortage` 是否影响 `unshipped` / `order completion`; `shortage` 扎是否继续流转。
6. `received_qty` vs `final_passed` vs `scrapped/remake`; `orderQty - shipped - shortage` 是否为“已核销未出货”.

### 13.5 工序匹配

- 不要按 `process_name` 显示名硬编码；优先 `process_code` + `snapshot_version` + `product_process_id` + `process_snapshot_id`. `production_monitor.go` aggregation key currently `process_code + process_name`; 验收要确认重名工序、产品版本、已发布快照、工序改名、工序并行。
- Demo `PREP/SEW/PRESS/PACK` 不能当所有产品真实工序；L3 使用 `procs`; `processSubIds`.
- `process_code + process_name` 已在 `recent_reports` join `pCode+pName` `agg.Workers`; **recent reports 与 process KPI 是否一致需测试**。

### 13.6 E2E

1. 登录 `canMonitor`; 打开 `/orders/C03`; 找真实订单; 点击「全流程监控」; 新标签 `/orders/{id}/production-monitor`.
2. 核对 banner KPI; six layers; legend; process; quality; loop; receipt; shipment; `generated_at`.
3. 对每个 `m-*`,`s-*`,`s-proc-*` 点「详细 →」; 逐级 `drillDown`; `jumpCrumb`; `popDetail`; `close`.
4. 选择 `work_order_id`; 清空; 刷新; `product_route_preview`; `s-proc-empty`.
5. 横向滚动; resize; zoom; 字体; reduced motion; mobile; back; 返回订单.
6. 订单 list `canProjectWrite=false canMonitor=true`; `canMonitor=false`; `progress:read only`; `project:read only`; `other tenant`; `404`; `504`; `error`.
7. 截图对照 `doc/demo/prod-full-proc/index.html` scene flow; **不把 Demo `ORDERS` 当真实数据断言**。

---

## 14. 实施计划

### Phase 0 · 基线确认（本文档）

- 读 Demo `ORDERS`, `buildOrderModel`, `EDGES`, `render*`, `drawEdges`, `renderDialog`, `STEPS`, CSS.
- 核对 `ProductOrderMonitorPage.vue`, `OrdersPage`, `router`, `api`, `ModalDialog`, `production_monitor.go`, `catalog`, `httpapi`, DB migrations.
- **Git status 有既有未提交改动**；实现前 `git diff`; 不覆盖用户改动; `production_monitor.go`,`ProductOrderMonitorPage.vue`,`OrdersPage.vue` 可能已被其他工作修改。
- 明确“只写文档” vs “实现”; 本文档不改代码。

### Phase 1 · 最小可用路由 + 真实聚合

- 注册 router `/orders/:id/production-monitor`.
- `production_monitor.go` build + test + migration check.
- `OrdersPage` 入口验证；`canMonitor`。
- `ProductOrderMonitorPage` loading/error/empty; KPI; six layers; `formatTime`; `statusText`.
- `vue-tsc`, `go build`, e2e. 
- **G1/G2**.

### Phase 2 · 边与布局像素级校正

- `roundedPolyline`, `computeEdges`, `edgeSpecs`, `renderedEdges`; `corridor`, `midY`, `fromX/toX`, `u-bottom`, `left-highway`; `pill`; `ResizeObserver`; font; scroll; `setTimeout`.
- **G9**; no-crossing visual tests; `prefers-reduced-motion`.

### Phase 3 · L3 全工序 + 下钻完整

- `processSubIds` no cap; **G3**; `prev_ids`, `snapshot_version`, `product_version`, `process_code`.
- `detail` tree; table; note; `piece`; `splitLedger`; `quality_split`; `material`; `cutting`; `receipt`; `shipment`.
- `FlowCardNode`; `DetailNode`; `KVItem`; `DetailTable`; JSON schema versioning.

### Phase 4 · 口径与一致性

- **G4 work_order filter**; **G5 pending**; **G6 scrap**; **G7 inventory**; **G8 matching**; **G10 empty**; **G14 realtime**.
- `scrapTotal`, `scrapRemaining`, `rework`, `remake`, `reinspect`, `shortage`, `returned`, `unshipped`, `available`, `wip`, `progress`, `current_node`, `mode`.
- `process_inspection`, `final_inspection`, `reinspection`, `bundle_quality_split`, `shipment_return`, `material_issue`, `cutting` reconciliation scripts.
- read-only repeatable-read snapshot; `generated_at`; ordering; `cancelled/reversed`; tenant; permission; audit.

### Phase 5 · 性能 / 可访问性 / 打磨

- **G9/G12/G13**; query plan; caps→pagination; list virtualization; `ResizeObserver`; request cancel; `debounce`; responsive; a11y; print; i18n; screenshot.
- manual refresh + optional invalidation/polling; **G14**.

### Phase 6 · 可选 Demo 演示模式

- 14-step `STEPS`, progressive reveal, `playing/manual/speed`, scene transition, replay, back; **G11**; reduced motion. 与核心监控路径隔离，不影响真实页面。

### Phase 7 · 验证 + 部署（实现任务）

- `npx vue-tsc --noEmit`, `go build ./...`, `go vet`, `go test`, e2e, visual.
- 验证 §12 checklist. 
- `deploy_v2.ps1`; `-WebOnly` / `-BackendOnly` / full; `==> 完成`, `{"mode":"center","status":"ok"}`, `index-XXXX.js`.

---

## 15. 风险与开放问题

### 15.1 风险

| 风险 | 影响 | 对策 |
|---|---|---|
| 固定六层 + 动态工序 + 零交叉 | 工序数增加后边条拥挤 | `processSubIds` no cap; 横向滚动; 模块等宽; label 预留; DAG 详情另开; visual regression |
| 真实工序 vs Demo 固定 4 道 | 硬编码 `PREP/SEW/PRESS/PACK` 会错 | 以 `work_order_process_snapshot` `product_process` 为准; 按 `process_code`,`sequence_no`,`snapshot_version` |
| pending 检验被计入 | KPI 虚高 | §13.4; query `status='confirmed'` or explicit pending display-only |
| `scrap_remaining` 估算 | 与质量台账不一致 | 以 `bundle_quality_split.scrapped.balance` 为 source-of-truth; reconciliation |
| `work_order_id` 半过滤 | 用户以为全图按工单过滤但 KPI 全单 | §9.4; full scope or rename UI |
| order-level vs warehouse stock | “可发”误导 | 分开 `unshipped` / `order available` / `inventory_ledger`; rename |
| `product_route_preview` 被当真实进度 | 未下发订单看到工序但以为已生产 | banner + zeros + note |
| `cutQty` / `receivedQty` / `finalPassed` 混用 | 完成率错误 | 分列裁剪/总检/入库/出货; tests |
| `reversal` / `cancelled` / `reversed` / `voided` | 重复或虚增 | per-module filtering; original_report reversal; `shipment_return` |
| `material` quantities `numeric` vs `int64` | 物料数量被截断 | API string for numeric; pieces int64; `decimal`; display `toFixed(2)` only display |
| `formatTime` micros vs `fmtDateMicros` vs `issue_date` | 时间显示错 | `platform.Now()` `UnixMicro`; DB micros; business date separate |
| `remaining_days` timezone | 货期差一天 | `businessZone`; `2006-01-02`; tests |
| 空数据 `NaN` / `Infinity` | 图崩或数字错 | `pct`, `Math.max`, `Number`, clamp; test |
| 过期响应 / 切单 | A 单数据显示 B 单 | `requestSeq`; cancel; route id watch; clear |
| `setTimeout(computeEdges,220)` 不够 | 边偏移 | `ResizeObserver`, `requestAnimationFrame`, fonts, `nextTick`, `settled`; no hardcode only |
| `ResizeObserver` + computeEdges loop | 渲染抖动 | observe canvas not edges; RAF; no self-trigger |
| `detailStack` 引用 `raw` 更新 | 下钻内容过期 | readonly; `load` preserve/rebuild carefully; `closeDetail` on order change; **不覆盖用户正在看的详情，或提示刷新** |
| 60s `requestTimeout` | 大订单超时 | CTE; indexes; pagination; `ctx`; partial empty; error; no silent partial |
| 只 `WHERE project_id` 忘 `tenant_id` | 跨租户泄漏 | checklist; tests; repo `tenant isolation` |
| `work_order_id` 外部输入 | 跨单/跨租户 | validate belongs to project + tenant; no raw id trust |
| `inventory` 文案错误 | `inventory_ledger`, no `inventory` table | correct source naming |
| `product_process` / `work_order_process_snapshot` `prev_ids` 渲染 | 工艺路线错 | `prev_ids` 只在 `work_order_process_snapshot`, **不在 `product_process`**; `report_ratio`, `standard_work_seconds`, `process_definition`; `product_process.is_parallel/is_critical/is_required`; `snapshot_version` |
| Source `rework_order.origin_*` vs `source_*` | 来源单据错 | actual migration fields `source_type`,`process_inspection_id`,`origin_type`,`origin_id`,`inspection_id`; display only populated |
| `cutting_sheet` status `saved/published` vs `cutting_order confirmed` | 实裁统计重复 | `confirmedCutQty` fallback only when 0; reconciliation; no double count |
| `material_issue` `reversed` vs `reversal` | 物料重复 | actual `material_issue.status reversed`; material movements `reversal_of_id`; don't infer |
| 自动部署 | 未验证改动上线 | only after implementation + checklist; `deploy_v2.ps1`; check `==> 完成` |

### 15.2 开放问题（需用户/业务确认）

1. **动画**：产品首版是否要求移植 Demo 14 步演示动画，还是“全流程图 + 下钻”即可？
2. **工单筛选粒度**：`work_order_id` 要不要全图过滤？项目级/仓库级单据无工单 id 时如何显示？
3. **检验统计口径**：`pending` 只展示不计 KPI？只 `confirmed`？`reversal/voided/reversed` 如何反冲销？`final_rework/final_scrapped` 是否按件号去重？
4. **报废补做**：`scrapped→remake` / `scrapped→shortage` 权限、审批人、数量校验；`scrap_remaining` 公式；`shortage` 是否影响订单完成/发货。
5. **库存**：卡片 `available_stock_qty` 保留“订单可发结存”还是查询 `inventory_ledger` 真实仓库库存？指定仓库？
6. **货期 / 状态**：`remaining_days<=3` 预警；`remaining_days<0` 逾期；`projectStatusInfo` 与 `current_node` 是否要统一。
7. **数据量**：120 扎 / 80 报工 / 全量 inspections 是否分页；详情下钻是否懒加载。
8. **实时**：手动刷新 / 轮询 / 事件推送；刷新时保留下钻位置、scroll、筛选；多人同时修改。
9. **移动端**：横向滚动 / 响应式 / standalone；触控下钻。
10. **工艺**：L3 真实 `DAG prev_ids` 是否需要在全流程图内展开，还是模块级全流程 + 工序 DAG 详情。

---

## 16. 参考文件

- `doc/demo/prod-full-proc/index.html`
- `doc/design/树形表格吸顶逻辑.md`（本仓库 `doc/design` 文风参考）
- `AGENTS.md`（构建、验证、部署约定）
- `src/web/src/pages/ProductOrderMonitorPage.vue`
- `src/web/src/pages/OrdersPage.vue`
- `src/web/src/router.ts`
- `src/web/src/api.ts`
- `src/web/src/components/ModalDialog.vue`
- `src/web/src/components/PageState.vue`
- `src/web/src/components/ProductImage.vue`
- `src/web/src/components/FilterSelect.vue`
- `src/web/src/permissions.ts`
- `src/internal/production/production_monitor.go`
- `src/internal/production/catalog.go`
- `src/internal/production/process_inspections.go`
- `src/internal/production/quality.go`
- `src/internal/production/rework.go`
- `src/internal/production/inventory.go`
- `src/internal/production/orders.go`
- `src/internal/httpapi/api.go`
- `src/internal/platform/platform.go`
- `src/internal/database/migrations/039_material_issue.sql`
- `src/internal/database/migrations/041_process_inspection_rework.sql`
- `src/internal/database/migrations/099_quality_split.sql`
- `src/internal/database/migrations/027_new_design_supplement.sql`
- `src/internal/database/migrations/019_platform_permission_catalog.sql`

---

## 附录 A · 节点 ID 全表

```text
L1: m-order
    s-order-info s-order-prod s-order-prog

L2: m-material s-mat-in s-mat-out
    m-cutting  s-cut-marker s-cut-sheet s-cut-bundle

L3: m-prod
    s-proc-prep s-proc-sew s-proc-press s-proc-pack   // Demo 固定工序
    s-proc-0 s-proc-1 s-proc-2 ...                     // 产品动态工序；目标不截断
    s-proc-empty                                       // 空工序

L4: m-qc s-qc-line s-qc-final

L5: m-loop
    s-loop-rework s-loop-reinspect s-loop-remake s-loop-scrap s-loop-shortage

L6: m-receipt s-rec-order s-rec-inv
    m-ship   s-ship-order s-ship-rem
```

**模块 `m-*`, 子模块 `s-*`, 边 `e-*`.** `data-layer="1..6"`. `data-id`. `data-detail`. `data-order-id`. `data-open-order`. `monitor-btn`. `status-pill`. `sub-tag`. `edge-path`. `edge-flow-overlay`. `edge-pill-rect`. `edge-pill-text`. `demo-cursor`,`click-ripple`,`row-target`,`hovered`,`clicked`,`leaving` 仅 Demo 动画。

---

## 附录 B · 边 class / marker / 颜色

```text
flow        #2563eb  solid    arr-blue     正常流转
pass        #16a34a  solid    arr-green    合格直通 / 复检回流
rework      #2563eb  dashed   arr-blue     返工
loop        #ea580c  dashed   arr-orange   继续返工
scrapped    #dc2626  solid    arr-red      报废
scrapped-dash #dc2626 dashed  arr-red      复检再报废 / 虚线报废
remake      #7c3aed  solid    arr-purple   补做
shortage    #0d9488  dashed   arr-teal     转缺件 / 缺件核销
```

```text
arr-blue arr-green arr-orange arr-red arr-purple arr-teal
```
edge-flow-overlay `stroke=#fff`, `stroke-opacity=.75`, `stroke-width=2`, `stroke-dasharray="4 14"`, `flowDash 1.4s`.

---

## 附录 C · Demo 14 步

| Step | scene | title | reveal / action | delay(ms @1x) |
|---|---|---|---|---|
| 1 | orders | 多产品订单列表页 | render; cursor=start; `row-target`,`hovered`,`clicked` clear; cursor show at 48,150 | 1400 |
| 2 | orders | 鼠标移动至目标订单行操作栏 | `positionCursorOnTarget(false)`; `hovered`; `row-target`; cursor move | 1300 |
| 3 | orders | 悬停并点击「全流程监控」按钮 | `positionCursorOnTarget(true)`; `clicked`; `clicking`; `click-ripple.pop`; `hovered`; `clicked` | 1100 |
| 4 | transition | 产品订单列表渐隐，切换至该产品全流程图 | `scene-orders.leaving`; `scene-flow` waiting; hide cursor; `renderFlowchart(order)`; `applyStepIndex(4)` in `jumpDirectToOrderFlow` | 950 |
| 5 | flow L1 | L1 订单计划层：产品订单模块（同层一行） | `m-order s-order-info s-order-prod s-order-prog`; `e-o1 e-o2` | 1300 |
| 6 | flow L2 | L2 产前准备层：物料准备 & 裁剪模块并行 | `m-material s-mat-in s-mat-out m-cutting s-cut-marker s-cut-sheet s-cut-bundle`; `e-12a e-12b e-m1 e-c1 e-c2` | 1400 |
| 7 | flow L3 | L3 工序生产层：领料与扎号汇合投产 | `m-prod` + 4 Demo processes; `e-23a e-23b` + `e-p1 e-p2 e-p3` | 1400 |
| 8 | flow L4 | L4 质量检验层：过程巡检 → 成品总检 | `m-qc s-qc-line s-qc-final`; `e-34a e-34b e-q1` | 1300 |
| 9 | flow L5 | L5 异常闭环（返工）：次品返工 → 返工单 → 复检 | `m-loop s-loop-rework s-loop-reinspect`; `e-45-rw e-l-rw2ri` | 1500 |
| 10 | flow L5 | L5 异常闭环（报废与补做）：报废 → 补做单 → 复检 | `s-loop-scrap s-loop-remake`; `e-45-sc e-l-sc2rm e-l-rm2ri` | 1500 |
| 11 | flow L5 | L5 异常闭环（转缺件与复检回环）：转缺件 / 继续返工 / 再报废 | `s-loop-shortage`; `e-l-sc2sh e-l-loop-rw e-l-loop-sc` | 1600 |
| 12 | flow L6 | L6 入库交付层：一次合格直通 + 复检合格汇入成品入库 | `m-receipt s-rec-order s-rec-inv`; `e-46-pass e-56-pass e-r1` | 1500 |
| 13 | flow L6 | L6 入库交付层：出库发货 + 缺件核销汇入交付核算 | `m-ship s-ship-order s-ship-rem`; `e-6h e-56-sh e-s1` | 1500 |
| 14 | flow | 全流程图演示完成 · 点击任意框「详细」可逐级下钻 | all accumulated | 800 |

`applyStepIndex` 从 1 到 `stepIdx` 累积 `visibleLayers`,`visibleNodes`,`visibleEdges`; **只有两个端点 `visibleNodes` 都存在且 `visibleEdges` 包含边时才绘制**. `requestAnimationFrame(drawEdges); setTimeout(drawEdges,380); window resize`. `scheduleNext` `delay = current.delay / speedVal()`; `playing`, `manual`, `stepIdx < STEPS.length`. `speedVal = max(.25, Number(range)||1)`, UI min `.25`,max `4`,step `.25`. `chk-manual`. `btnPlay`, `btnPrev`, `btnNext`, `btnReplay`, `btnBackOrders`. `close detail on startReplay`. `startReplay(order=activeOrder)`. `jumpDirectToOrderFlow(order)`. `renderOrdersTable(); startReplay(ORDERS[0]);` 仅 Demo boot；产品用真实 `projectId` 不 `ORDERS[0]`.
