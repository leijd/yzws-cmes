<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, formatTime, statusText } from '../api'
import ModalDialog from '../components/ModalDialog.vue'
import PageState from '../components/PageState.vue'
import ProductImage from '../components/ProductImage.vue'
import FilterSelect from '../components/FilterSelect.vue'

interface KVItem {
  k: string
  v: string | number
  cls?: string
}

interface DetailTable {
  cols: string[]
  rows: Array<Array<string | number>>
}

interface DetailNode {
  name: string
  note?: string
  fields: KVItem[]
  table?: DetailTable | null
  children?: DetailNode[]
}

interface FlowCardNode {
  id: string
  kind: 'module' | 'submodule'
  name: string
  code?: string
  tag?: string
  tagCls?: string
  tone?: string
  summary?: KVItem[]
  detail: DetailNode
}

interface EdgeSpec {
  id: string
  from: string
  to: string
  type: 'h-direct' | 'h-elbow' | 'v-branch' | 'u-bottom' | 'left-highway'
  cls: string
  label?: string
  fromX?: number
  toX?: number
  midY?: number
  corridor?: [number, number]
  drop?: number
}

interface RenderedEdge {
  id: string
  cls: string
  d: string
  label?: string
  lx?: number
  ly?: number
  pw?: number
  ph?: number
  vertical?: boolean
}

const route = useRoute()
const router = useRouter()
const projectId = computed(() => String(route.params.id || ''))

const loading = ref(false)
const error = ref('')
const raw = ref<any>(null)
const selectedWorkOrderId = ref('')
const canvasRef = ref<HTMLElement | null>(null)
const renderedEdges = ref<RenderedEdge[]>([])

const detailStack = ref<DetailNode[]>([])
const currentDetail = computed(() => detailStack.value[detailStack.value.length - 1] || null)

const kv = (k: string, v: any, cls = ''): KVItem => ({
  k,
  v: v === null || v === undefined || v === '' ? '—' : v,
  cls,
})

const pct = (a: any, b: any): string => {
  const num = Number(a || 0)
  const den = Number(b || 0)
  if (den <= 0) return '0.0%'
  return Math.min(100, (num / den) * 100).toFixed(1) + '%'
}

const fmtDateMicros = (micros: any): string => {
  const n = Number(micros || 0)
  if (!n) return '—'
  return new Date(n / 1000).toLocaleDateString('zh-CN')
}

const workOrderOptions = computed(() => {
  const list = raw.value?.work_orders || []
  return [{ value: '', label: `全部工单（共 ${list.length} 张）` }].concat(
    list.map((w: any) => ({
      value: w.id,
      label: `${w.work_order_code} · 计划 ${w.planned_product_qty} · ${statusText[w.status] || w.status}`,
    })),
  )
})

const processLayout = computed<{ stages: string[][]; edges: Array<{ from: string; to: string }> }>(() => {
  const list: any[] = raw.value?.production?.processes || []
  if (!list.length) return { stages: [['s-proc-empty']], edges: [] }
  const idOf = list.map((_: any, i: number) => `s-proc-${i}`)
  const keyOf = list.map((p: any) => `${p.process_code}:${p.process_name}`)
  const keyIndex = new Map<string, number>()
  keyOf.forEach((k: string, i: number) => {
    if (!keyIndex.has(k)) keyIndex.set(k, i)
  })
  /* prev_ids 由后端换算成 "process_code:process_name"，对应到本次数组下标 */
  const deps: number[][] = list.map((p: any) => {
    const arr = Array.isArray(p.prev_ids) ? p.prev_ids : []
    return arr
      .map((k: string) => keyIndex.get(k))
      .filter((v: number | undefined): v is number => typeof v === 'number')
  })
  const hasDeps = deps.some((d: number[]) => d.length > 0)
  if (!hasDeps) {
    /* 无依赖信息时保持原样：按顺序单行串联 */
    const stages = idOf.map((id: string) => [id])
    const edges = idOf.slice(0, -1).map((id: string, i: number) => ({ from: id, to: idOf[i + 1] }))
    return { stages, edges }
  }
  /* 最长路径分层：同层即并行工序，纵向堆叠成列 */
  const level = new Array<number>(list.length).fill(-1)
  const visit = (i: number, stack: Set<number>): number => {
    if (level[i] >= 0) return level[i]
    if (stack.has(i)) return 0
    stack.add(i)
    let lv = 0
    for (const p of deps[i]) lv = Math.max(lv, visit(p, stack) + 1)
    stack.delete(i)
    level[i] = lv
    return lv
  }
  list.forEach((_: any, i: number) => visit(i, new Set<number>()))
  const maxLv = Math.max(...level)
  const stages: string[][] = Array.from({ length: maxLv + 1 }, () => [])
  list.forEach((_: any, i: number) => stages[level[i]].push(idOf[i]))
  const edges: Array<{ from: string; to: string }> = []
  list.forEach((_: any, i: number) => {
    for (const p of deps[i]) edges.push({ from: idOf[p], to: idOf[i] })
  })
  return { stages: stages.filter((s) => s.length > 0), edges }
})

const flowModel = computed<Record<string, FlowCardNode>>(() => {
  const d = raw.value
  if (!d) return {}
  const p = d.project || {}
  const wos: any[] = d.work_orders || []
  const mat = d.materials || {}
  const cut = d.cutting || {}
  const prod = d.production || {}
  const qc = d.quality || {}
  const loop = d.loop || {}
  const rs = d.receipt_shipment || {}

  const nodes: Record<string, FlowCardNode> = {}
  const reg = (node: FlowCardNode) => {
    nodes[node.id] = node
    return node
  }

  const orderQty = Number(p.order_qty || 0)
  const receivedQty = Number(p.received_qty || 0)
  const shippedQty = Number(p.shipped_qty || 0)
  const unshippedQty = Number(p.unshipped_qty || 0)
  const cutQty = Number(p.cut_qty || 0)
  const wipQty = Number(p.wip_qty || 0)

  /* ================= Layer 1: Order ================= */
  const woChildren: DetailNode[] = wos.map((w: any) => ({
    name: `工单 ${w.work_order_code}`,
    fields: [
      kv('工单号', w.work_order_code),
      kv('计划数量', `${w.planned_product_qty} 件`),
      kv('已入库数', `${w.received_qty || 0} 件`),
      kv('状态', statusText[w.status] || w.status),
      kv('审核状态', statusText[w.review_status] || w.review_status || '—'),
      kv('工序快照版本', `v${w.snapshot_version || 1}`),
      kv('下发时间', formatTime(w.released_at)),
    ],
  }))

  const woListDetail: DetailNode = {
    name: `生产工单列表（共 ${wos.length} 张）`,
    fields: [
      kv('工单总数', `${wos.length} 张`),
      kv('计划排产合计', `${p.planned_qty || 0} 件`),
      kv('产品工序版本', `v${p.product_version || 1}`),
    ],
    table: wos.length
      ? {
          cols: ['工单号', '计划数', '已入库', '快照版本', '状态', '下发时间'],
          rows: wos.map((w: any) => [
            w.work_order_code,
            w.planned_product_qty,
            w.received_qty || 0,
            `v${w.snapshot_version || 1}`,
            statusText[w.status] || w.status,
            formatTime(w.released_at),
          ]),
        }
      : null,
    children: woChildren,
  }

  reg({
    id: 'm-order',
    kind: 'module',
    name: '产品订单模块',
    code: 'project / work_order',
    detail: {
      name: `产品订单模块 · ${p.project_code || ''}`,
      note: '数据取自 project、product、work_order 与 style_progress_projection 真实记录。',
      fields: [
        kv('订单号', p.project_code),
        kv('客户名称', p.customer_name),
        kv('产品名称', p.product_name),
        kv('客户款号', p.style_no),
        kv('款式名称', p.style_name),
        kv('订单数量', `${orderQty} 件`),
        kv('已入库数', `${receivedQty} 件`),
        kv('已出货数', `${shippedQty} 件`),
        kv('要求货期', p.required_delivery_date),
      ],
      children: [woListDetail],
    },
  })

  reg({
    id: 's-order-info',
    kind: 'submodule',
    name: '订单信息',
    tag: statusText[p.status] || p.status || '已确认',
    tagCls: receivedQty >= orderQty && orderQty > 0 ? 'ok' : 'info',
    summary: [
      kv('订单号', p.project_code),
      kv('客户', p.customer_name),
      kv('订单数', `${orderQty} 件`),
      kv('货期', p.required_delivery_date),
    ],
    detail: {
      name: '订单信息明细',
      fields: [
        kv('订单号', p.project_code),
        kv('客户名称', p.customer_name),
        kv('订单数量', `${orderQty} 件`),
        kv('已排产数', `${p.planned_qty || 0} 件`),
        kv('已出货数', `${shippedQty} 件`),
        kv('未出货数', `${unshippedQty} 件`),
        kv('要求货期', p.required_delivery_date),
        kv('剩余交期', p.remaining_days !== null && p.remaining_days !== undefined ? `${p.remaining_days} 天` : '—'),
        kv('当前节点', p.current_node),
      ],
      children: [woListDetail],
    },
  })

  const procs: any[] = prod.processes || []
  reg({
    id: 's-order-prod',
    kind: 'submodule',
    name: '产品资料',
    tag: `v${p.product_version || 1}`,
    tagCls: 'info',
    summary: [
      kv('产品', p.product_name),
      kv('款号', p.style_no),
      kv('规格', p.product_spec || p.style_name),
      kv('工序/工价', `${p.process_count || procs.length}道 / ¥${Number(p.theoretical_price || 0).toFixed(2)}`),
    ],
    detail: {
      name: '产品资料与工序路线',
      fields: [
        kv('产品名称', p.product_name),
        kv('产品编码', p.product_code),
        kv('客户款号', p.style_no),
        kv('款式名称', p.style_name),
        kv('规格', p.product_spec),
        kv('单位', p.product_unit || '件'),
        kv('产品版本', `v${p.product_version || 1}`),
        kv('工序总数', `${p.process_count || procs.length} 道`),
        kv('理论总工价', `¥${Number(p.theoretical_price || 0).toFixed(2)}`),
      ],
      table: procs.length
        ? {
            cols: ['序号', '工序编码', '工序名称', '单价(¥)', '配比', '标准工时(秒)'],
            rows: procs.map((pr: any) => [
              pr.sequence_no,
              pr.process_code,
              pr.process_name,
              Number(pr.unit_price || 0).toFixed(2),
              pr.report_ratio,
              pr.standard_work_seconds || 0,
            ]),
          }
        : null,
    },
  })

  reg({
    id: 's-order-prog',
    kind: 'submodule',
    name: '订单进度',
    tag: pct(receivedQty, orderQty),
    tagCls: receivedQty >= orderQty && orderQty > 0 ? 'ok' : 'warn',
    summary: [
      kv('实裁数', `${cutQty} 件`),
      kv('在制品 WIP', `${wipQty} 件`),
      kv('已入库', `${receivedQty} 件`, 'ok'),
      kv('当前节点', p.current_node),
    ],
    detail: {
      name: '订单总体进度明细',
      note: '整单完工进度统一按已审核成品入库数 / 订单数计算。',
      fields: [
        kv('订单数 (order_qty)', `${orderQty} 件`),
        kv('已排产 (planned_qty)', `${p.planned_qty || 0} 件`),
        kv('实裁数 (cut_qty)', `${cutQty} 件`),
        kv('在制品 (wip_qty)', `${wipQty} 件`),
        kv('已入库 (received_qty)', `${receivedQty} 件`),
        kv('已出货 (shipped_qty)', `${shippedQty} 件`),
        kv('缺件核销 (shortage_qty)', `${p.shortage_qty || 0} 件`),
        kv('入库完成率', pct(receivedQty, orderQty)),
        kv('当前节点', p.current_node),
      ],
    },
  })

  /* ================= Layer 2: Materials + Cutting ================= */
  const matReceipts: any[] = mat.receipts || []
  const matIssues: any[] = mat.issues || []

  reg({
    id: 'm-material',
    kind: 'module',
    name: '物料准备模块',
    code: 'material_receipt / material_issue',
    detail: {
      name: '物料准备模块 · 汇总',
      fields: [
        kv('来料入库单', `${mat.receipt_count || 0} 张`),
        kv('来料明细行', `${mat.receipt_line_count || 0} 行`),
        kv('生产领料单', `${mat.issue_count || 0} 张`),
        kv('累计领料量', mat.issue_total_qty || '0.00'),
      ],
      children: [
        {
          name: `物料入库单（${matReceipts.length} 张）`,
          fields: [kv('入库单数', `${matReceipts.length} 张`)],
          table: matReceipts.length
            ? {
                cols: ['入库单号', '供应商', '仓库', '明细行', '收货量', '合格入库', '状态'],
                rows: matReceipts.map((r: any) => [
                  r.receipt_no,
                  r.supplier_name || '—',
                  r.warehouse_name || '—',
                  r.line_count,
                  Number(r.received_qty || 0).toFixed(2),
                  Number(r.accepted_qty || 0).toFixed(2),
                  statusText[r.status] || r.status,
                ]),
              }
            : null,
        },
        {
          name: `生产领料单（${matIssues.length} 张）`,
          fields: [kv('领料单数', `${matIssues.length} 张`), kv('累计领料', mat.issue_total_qty || '0.00')],
          table: matIssues.length
            ? {
                cols: ['领料单号', '日期', '工单号', '仓库', '物料明细', '数量', '领料人', '状态'],
                rows: matIssues.map((i: any) => [
                  i.issue_no,
                  i.issue_date || '—',
                  i.work_order_code || '—',
                  i.warehouse_name || '—',
                  i.material_names || '—',
                  Number(i.qty || 0).toFixed(2),
                  i.receiver_name || '—',
                  statusText[i.status] || i.status,
                ]),
              }
            : null,
        },
      ],
    },
  })

  reg({
    id: 's-mat-in',
    kind: 'submodule',
    name: '物料来料',
    tag: `${mat.receipt_count || 0} 单`,
    tagCls: matReceipts.length > 0 ? 'ok' : '',
    summary: [
      kv('入库单数', `${mat.receipt_count || 0} 张`),
      kv('明细行数', `${mat.receipt_line_count || 0} 行`),
      kv('最新单号', matReceipts[0]?.receipt_no || '暂无'),
    ],
    detail: nodes['m-material'].detail.children![0],
  })

  reg({
    id: 's-mat-out',
    kind: 'submodule',
    name: '生产领料',
    tag: `${mat.issue_count || 0} 单`,
    tagCls: matIssues.length > 0 ? 'ok' : '',
    summary: [
      kv('领料单数', `${mat.issue_count || 0} 张`),
      kv('累计数量', mat.issue_total_qty || '0.00'),
      kv('最新领料', matIssues[0]?.issue_no || '暂无'),
    ],
    detail: nodes['m-material'].detail.children![1],
  })

  const cutMarkers: any[] = cut.markers || []
  const cutOrders: any[] = cut.orders || []
  const cutBundles: any[] = cut.bundles || []

  reg({
    id: 'm-cutting',
    kind: 'module',
    name: '裁剪模块',
    code: 'marker / cutting / bundle',
    detail: {
      name: '裁剪模块 · 汇总',
      fields: [
        kv('唛架记录', `${cut.marker_count || 0} 条`),
        kv('裁床单/床次', `${cut.cutting_order_count || 0} 条`),
        kv('实裁总数', `${cut.cut_qty || 0} 件`),
        kv('拉布总层数', `${cut.fabric_layers || 0} 层`),
        kv('生成总扎数', `${cut.bundle_count || 0} 扎`),
        kv('累计缺件', `${cut.shortage_qty || 0} 件`),
      ],
      children: [
        {
          name: `唛架记录（${cutMarkers.length} 条）`,
          fields: [kv('唛架数', cutMarkers.length)],
          table: cutMarkers.length
            ? {
                cols: ['唛架号', '工单号', '颜色', '拉布层数', '唛架长(m)', '利用率', '状态'],
                rows: cutMarkers.map((m: any) => [
                  m.marker_no,
                  m.work_order_code || '—',
                  m.color || '—',
                  m.fabric_layers,
                  m.marker_length_m,
                  m.utilization_rate ? `${m.utilization_rate}%` : '—',
                  statusText[m.review_status] || m.review_status,
                ]),
              }
            : null,
        },
        {
          name: `裁床记录（${cutOrders.length} 条）`,
          fields: [kv('裁床记录数', cutOrders.length), kv('实裁总数', `${cut.cut_qty || 0} 件`)],
          table: cutOrders.length
            ? {
                cols: ['裁床单号', '床次', '唛架号', '拉布层数', '裁片数', '状态', '日期'],
                rows: cutOrders.map((c: any) => [
                  c.cutting_no,
                  c.bed_no || '—',
                  c.marker_no || '—',
                  c.fabric_layers,
                  c.cut_qty,
                  statusText[c.status] || c.status,
                  fmtDateMicros(c.cutting_date),
                ]),
              }
            : null,
        },
        {
          name: `扎号明细（共 ${cut.bundle_count || 0} 扎）`,
          fields: [
            kv('总扎数', `${cut.bundle_count || 0} 扎`),
            kv('原裁片合计', `${cut.bundle_original_qty || 0} 件`),
            kv('当前在流件数', `${cut.bundle_current_qty || 0} 件`),
            kv('累计转缺件', `${cut.shortage_qty || 0} 件`),
          ],
          table: cutBundles.length
            ? {
                cols: ['扎号', '工单号', '床次', '颜色', '尺码', '原件数', '当前件数', '缺件数'],
                rows: cutBundles.map((b: any) => [
                  b.bundle_no,
                  b.work_order_code || '—',
                  b.bed_no || '—',
                  b.color,
                  b.size,
                  b.original_qty,
                  b.current_qty,
                  b.shortage_qty || 0,
                ]),
              }
            : null,
        },
      ],
    },
  })

  reg({
    id: 's-cut-marker',
    kind: 'submodule',
    name: '唛架',
    tag: `${cut.marker_count || 0} 条`,
    tagCls: cutMarkers.length > 0 ? 'ok' : '',
    summary: [
      kv('唛架数', `${cut.marker_count || 0} 条`),
      kv('最新唛架', cutMarkers[0]?.marker_no || '未关联'),
      kv('状态', cutMarkers[0] ? statusText[cutMarkers[0].review_status] || cutMarkers[0].review_status : '—'),
    ],
    detail: nodes['m-cutting'].detail.children![0],
  })

  reg({
    id: 's-cut-sheet',
    kind: 'submodule',
    name: '裁床单',
    tag: `${cut.cut_qty || 0} 件`,
    tagCls: (cut.cut_qty || 0) > 0 ? 'ok' : 'warn',
    summary: [
      kv('裁床记录', `${cut.cutting_order_count || 0} 条`),
      kv('实裁件数', `${cut.cut_qty || 0} 件`, 'ok'),
      kv('拉布层数', `${cut.fabric_layers || 0} 层`),
    ],
    detail: nodes['m-cutting'].detail.children![1],
  })

  reg({
    id: 's-cut-bundle',
    kind: 'submodule',
    name: '扎号 / 菲票',
    tag: `${cut.bundle_count || 0} 扎`,
    tagCls: (cut.bundle_count || 0) > 0 ? 'info' : '',
    summary: [
      kv('总扎数', `${cut.bundle_count || 0} 扎`),
      kv('原裁件数', `${cut.bundle_original_qty || 0} 件`),
      kv('缺件核销', `${cut.shortage_qty || 0} 件`, (cut.shortage_qty || 0) > 0 ? 'teal' : ''),
    ],
    detail: nodes['m-cutting'].detail.children![2],
  })

  /* ================= Layer 3: Production Processes ================= */
  const reports: any[] = prod.recent_reports || []
  const reportsDetail: DetailNode = {
    name: `最近生产报工记录（${reports.length} 条）`,
    fields: [
      kv('正常报工已审良品', `${prod.normal_report_good || 0} 件`),
      kv('返工补报已审良品', `${prod.rework_report_good || 0} 件`),
      kv('报工登记不良数', `${prod.report_defect_qty || 0} 件`),
    ],
    table: reports.length
      ? {
          cols: ['扎号', '工序', '作业人', '类型', '良品', '不良', '审核状态', '报工时间'],
          rows: reports.map((r: any) => [
            r.bundle_no || '—',
            `${r.process_code} ${r.process_name}`.trim() || '—',
            r.employee_name || '—',
            statusText[r.report_kind] || r.report_kind,
            r.good_qty,
            r.defect_qty,
            statusText[r.review_status] || r.review_status,
            formatTime(r.occurred_at),
          ]),
        }
      : null,
  }

  reg({
    id: 'm-prod',
    kind: 'module',
    name: '工序生产模块',
    code: d.mode === 'product_route_preview' ? 'product_process (工艺预览)' : 'work_order_process_snapshot / work_report',
    detail: {
      name: '工序生产模块 · 汇总',
      note:
        d.mode === 'product_route_preview'
          ? '当前订单尚未下发生产工单，以下展示产品当前版本的标准工序路线。'
          : '数据取自工单最新工序快照 (work_order_process_snapshot) 与已审批良品口径。',
      fields: [
        kv('工序总数', `${procs.length} 道`),
        kv('正常报工良品', `${prod.normal_report_good || 0} 件`),
        kv('返工补报良品', `${prod.rework_report_good || 0} 件`),
        kv('报工不良合计', `${prod.report_defect_qty || 0} 件`),
      ],
      table: procs.length
        ? {
            cols: ['序号', '工序编码', '工序名称', '计划量', '已审良品', '待审量', '完成率', '单价(¥)'],
            rows: procs.map((pr: any) => [
              pr.sequence_no,
              pr.process_code,
              pr.process_name,
              pr.planned_qty,
              pr.approved_good_qty,
              pr.pending_qty,
              pct(pr.approved_good_qty, pr.planned_qty),
              Number(pr.unit_price || 0).toFixed(2),
            ]),
          }
        : null,
      children: [reportsDetail],
    },
  })

  if (!procs.length) {
    reg({
      id: 's-proc-empty',
      kind: 'submodule',
      name: '暂未配置工序',
      tag: '待配置',
      tagCls: 'warn',
      summary: [kv('状态', '该产品尚未配置工序'), kv('订单数', `${orderQty} 件`)],
      detail: {
        name: '暂未配置工序',
        fields: [kv('说明', '请先在【产品工序】为该产品配置工序拓扑，或下发生产工单。')],
      },
    })
  } else {
    procs.forEach((pr: any, idx: number) => {
      const pPlan = Number(pr.planned_qty || 0)
      const pGood = Number(pr.approved_good_qty || 0)
      const workers: string[] = pr.workers || []
      const procReports = reports.filter((r: any) => r.process_code === pr.process_code)
      reg({
        id: `s-proc-${idx}`,
        kind: 'submodule',
        name: `${pr.sequence_no}. ${pr.process_name}`,
        tag: pct(pGood, pPlan),
        tagCls: pPlan > 0 && pGood >= pPlan ? 'ok' : pGood > 0 ? 'info' : '',
        summary: [
          kv('计划', `${pPlan} 件`),
          kv('完成', `${pGood} 件`, pPlan > 0 && pGood >= pPlan ? 'ok' : ''),
          kv('待审/在制扎', `${pr.pending_qty || 0}件 / ${pr.in_progress_bundle_count || 0}扎`),
          kv('工价/人', `¥${Number(pr.unit_price || 0).toFixed(2)} · ${workers.length ? workers.slice(0, 2).join('、') : '待报工'}`),
        ],
        detail: {
          name: `工序监控 · ${pr.sequence_no}. ${pr.process_name} (${pr.process_code})`,
          fields: [
            kv('工序编码', pr.process_code),
            kv('工序名称', pr.process_name),
            kv('顺序号', pr.sequence_no),
            kv('计划数量', `${pPlan} 件`),
            kv('已审良品', `${pGood} 件`),
            kv('待审数量', `${pr.pending_qty || 0} 件`),
            kv('完成率', pct(pGood, pPlan)),
            kv('工序单价', `¥${Number(pr.unit_price || 0).toFixed(2)}`),
            kv('参与员工', workers.length ? workers.join('、') : '暂无报工员工'),
          ],
          table: procReports.length
            ? {
                cols: ['扎号', '作业人', '报工类型', '良品', '不良', '状态', '时间'],
                rows: procReports.map((r: any) => [
                  r.bundle_no || '—',
                  r.employee_name || '—',
                  statusText[r.report_kind] || r.report_kind,
                  r.good_qty,
                  r.defect_qty,
                  statusText[r.review_status] || r.review_status,
                  formatTime(r.occurred_at),
                ]),
              }
            : null,
        },
      })
    })
  }

  /* ================= Layer 4: Quality Inspection ================= */
  const lineInsps: any[] = qc.line_inspections || []
  const finalInsps: any[] = qc.final_inspections || []
  const pieces: any[] = qc.problem_pieces || []

  const lineInspDetail: DetailNode = {
    name: `过程巡检记录（${lineInsps.length} 单）`,
    fields: [
      kv('巡检单数', `${lineInsps.length} 单`),
      kv('累计巡检', `${qc.line_inspected_qty || 0} 件`),
      kv('巡检合格', `${qc.line_passed_qty || 0} 件`),
      kv('次品返工', `${qc.line_rework_qty || 0} 件`),
      kv('巡检报废', `${qc.line_scrapped_qty || 0} 件`),
    ],
    table: lineInsps.length
      ? {
          cols: ['巡检单号', '工序', '扎号', '巡检数', '合格', '返工', '报废', '质检员', '状态'],
          rows: lineInsps.map((i: any) => [
            i.inspection_no,
            `${i.process_code} ${i.process_name}`.trim(),
            i.bundle_no || '—',
            i.inspected_qty,
            i.passed_qty,
            i.rework_qty,
            i.scrapped_qty,
            i.inspector_name || '—',
            statusText[i.status] || i.status,
          ]),
        }
      : null,
  }

  const pieceDetail: DetailNode = {
    name: `总检问题件明细（${pieces.length} 条记录）`,
    note: '同一问题件号多部位返工时按件号去重统计返工件数。',
    fields: [kv('问题件记录行', `${pieces.length} 行`)],
    table: pieces.length
      ? {
          cols: ['问题件号', '扎号', '处置方式', '责任工序', '原因', '原报工人'],
          rows: pieces.map((x: any) => [
            x.piece_no,
            x.bundle_no || '—',
            x.disposal === 'scrapped' ? '报废 (scrapped)' : '返工 (rework)',
            `${x.process_code} ${x.process_name}`.trim() || '—',
            x.reason || '—',
            x.operator_name || '—',
          ]),
        }
      : null,
  }

  const finalInspDetail: DetailNode = {
    name: `成品总检记录（${finalInsps.length} 单）`,
    fields: [
      kv('总检单数', `${finalInsps.length} 单`),
      kv('累计总检', `${qc.final_inspected_qty || 0} 件`),
      kv('一次合格', `${qc.final_passed_qty || 0} 件`),
      kv('总检返工', `${qc.final_rework_qty || 0} 件`),
      kv('总检报废', `${qc.final_scrapped_qty || 0} 件`),
    ],
    table: finalInsps.length
      ? {
          cols: ['总检单号', '扎号', '检验数', '合格', '返工', '报废', '质检员', '状态'],
          rows: finalInsps.map((i: any) => [
            i.inspection_no,
            i.bundle_no || '—',
            i.inspected_qty,
            i.passed_qty,
            i.rework_qty,
            i.scrapped_qty,
            i.inspector_name || '—',
            statusText[i.status] || i.status,
          ]),
        }
      : null,
    children: [pieceDetail],
  }

  reg({
    id: 'm-qc',
    kind: 'module',
    name: '质量检验模块',
    code: 'process_inspection / final_inspection',
    detail: {
      name: '质量检验模块 · 汇总',
      fields: [
        kv('过程巡检单', `${lineInsps.length} 单`),
        kv('巡检总数/合格', `${qc.line_inspected_qty || 0} / ${qc.line_passed_qty || 0}`),
        kv('成品总检单', `${finalInsps.length} 单`),
        kv('总检总数/合格', `${qc.final_inspected_qty || 0} / ${qc.final_passed_qty || 0}`),
        kv('检验返工合计', `${(qc.line_rework_qty || 0) + (qc.final_rework_qty || 0)} 件`),
        kv('检验报废合计', `${(qc.line_scrapped_qty || 0) + (qc.final_scrapped_qty || 0)} 件`),
      ],
      children: [lineInspDetail, finalInspDetail, pieceDetail],
    },
  })

  reg({
    id: 's-qc-line',
    kind: 'submodule',
    name: '过程巡检（线检）',
    tag: (qc.line_inspected_qty || 0) > 0 ? pct(qc.line_passed_qty, qc.line_inspected_qty) : `${lineInsps.length} 单`,
    tagCls: 'info',
    summary: [
      kv('巡检数', `${qc.line_inspected_qty || 0} 件`),
      kv('合格', `${qc.line_passed_qty || 0} 件`, 'ok'),
      kv('返工', `${qc.line_rework_qty || 0} 件`, (qc.line_rework_qty || 0) > 0 ? 'warn' : ''),
      kv('报废', `${qc.line_scrapped_qty || 0} 件`, (qc.line_scrapped_qty || 0) > 0 ? 'danger' : ''),
    ],
    detail: lineInspDetail,
  })

  reg({
    id: 's-qc-final',
    kind: 'submodule',
    name: '成品总检',
    tag: (qc.final_inspected_qty || 0) > 0 ? pct(qc.final_passed_qty, qc.final_inspected_qty) : `${finalInsps.length} 单`,
    tagCls: 'ok',
    summary: [
      kv('总检数', `${qc.final_inspected_qty || 0} 件`),
      kv('一次合格', `${qc.final_passed_qty || 0} 件`, 'ok'),
      kv('总检返工', `${qc.final_rework_qty || 0} 件`, (qc.final_rework_qty || 0) > 0 ? 'warn' : ''),
      kv('总检报废', `${qc.final_scrapped_qty || 0} 件`, (qc.final_scrapped_qty || 0) > 0 ? 'danger' : ''),
    ],
    detail: finalInspDetail,
  })

  /* ================= Layer 5: Rework / Remake / Scrapped / Shortage / Reinspection ================= */
  const rwOrders: any[] = loop.rework_orders || []
  const rmOrders: any[] = loop.remake_orders || []
  const reinspList: any[] = loop.reinspections || []
  const qSplit = loop.quality_split || {}

  const splitLedgerDetail: DetailNode = {
    name: '扎质量分量台账 (bundle_quality_split)',
    note: '一扎按质量状态拆分为 5 类分量，余额 = sum(in) - sum(out)。',
    fields: [kv('台账口径', 'sum(in) - sum(out)')],
    table: {
      cols: ['质量状态 (quality_state)', '累计流入 (in)', '累计流出 (out)', '当前余额'],
      rows: [
        ['normal (合格在流)', qSplit.normal?.in || 0, qSplit.normal?.out || 0, qSplit.normal?.balance || 0],
        ['rework (返工中)', qSplit.rework?.in || 0, qSplit.rework?.out || 0, qSplit.rework?.balance || 0],
        ['remake (补做中)', qSplit.remake?.in || 0, qSplit.remake?.out || 0, qSplit.remake?.balance || 0],
        ['scrapped (报废待处)', qSplit.scrapped?.in || 0, qSplit.scrapped?.out || 0, qSplit.scrapped?.balance || 0],
        ['shortage (缺件核销)', qSplit.shortage?.in || 0, qSplit.shortage?.out || 0, qSplit.shortage?.balance || 0],
      ],
    },
  }

  const rwDetail: DetailNode = {
    name: `返工单明细 kind=rework（${rwOrders.length} 单）`,
    note: 'reported_qty 表示车工已提交返工报工，最终是否合格以复检 (reinspection) 为准。',
    fields: [
      kv('返工单数', `${rwOrders.length} 单`),
      kv('返工总件数', `${loop.rework_total_qty || 0} 件`),
      kv('已报工件数', `${loop.rework_reported_qty || 0} 件`),
      kv('待报工余额', `${Math.max(0, (loop.rework_total_qty || 0) - (loop.rework_reported_qty || 0))} 件`),
    ],
    table: rwOrders.length
      ? {
          cols: ['返工单号', '来源单', '扎号', '责任工序', '数量', '已报工', '返工人', '状态', '原因'],
          rows: rwOrders.map((r: any) => [
            r.rework_no,
            r.inspection_no || '—',
            r.bundle_no || '—',
            `${r.process_code} ${r.process_name}`.trim() || '—',
            r.qty,
            r.reported_qty,
            r.employee_name || '—',
            statusText[r.status] || r.status,
            r.reason || '—',
          ]),
        }
      : null,
  }

  const rmDetail: DetailNode = {
    name: `补做单明细 kind=remake（${rmOrders.length} 单）`,
    note: '报废件生成补做单时，台账记录 scrapped out + remake in。',
    fields: [
      kv('补做单数', `${rmOrders.length} 单`),
      kv('补做总件数', `${loop.remake_total_qty || 0} 件`),
      kv('已报工件数', `${loop.remake_reported_qty || 0} 件`),
    ],
    table: rmOrders.length
      ? {
          cols: ['补做单号', '来源单', '扎号', '工序', '补做数', '已报工', '负责人', '状态', '原因'],
          rows: rmOrders.map((r: any) => [
            r.rework_no,
            r.inspection_no || '—',
            r.bundle_no || '—',
            `${r.process_code} ${r.process_name}`.trim() || '—',
            r.qty,
            r.reported_qty,
            r.employee_name || '—',
            statusText[r.status] || r.status,
            r.reason || '—',
          ]),
        }
      : null,
  }

  const reinspDetail: DetailNode = {
    name: `复检分流记录 reinspection（${reinspList.length} 条）`,
    note: '每次复检满足：复检数 = 合格回流 + 继续返工 + 再报废。',
    fields: [
      kv('复检记录数', `${reinspList.length} 条`),
      kv('累计复检数', `${loop.reinspect_total_qty || 0} 件`),
      kv('复检合格回流', `${loop.reinspect_passed || 0} 件`),
      kv('继续返工', `${loop.reinspect_rework || 0} 件`),
      kv('复检再报废', `${loop.reinspect_scrapped || 0} 件`),
    ],
    table: reinspList.length
      ? {
          cols: ['关联单号', '类型', '复检数', '合格', '继续返工', '再报废', '质检员', '备注'],
          rows: reinspList.map((r: any) => [
            r.rework_no,
            r.kind === 'remake' ? '补做单' : '返工单',
            r.inspected_qty,
            r.passed_qty,
            r.rework_qty,
            r.scrapped_qty,
            r.inspector_name || '—',
            r.remark || '—',
          ]),
        }
      : null,
  }

  const scrapDetail: DetailNode = {
    name: '报废台账与去向核销 (scrapped)',
    fields: [
      kv('过程巡检报废', `${qc.line_scrapped_qty || 0} 件`),
      kv('成品总检报废', `${qc.final_scrapped_qty || 0} 件`),
      kv('复检再次报废', `${loop.reinspect_scrapped || 0} 件`),
      kv('累计报废总数', `${loop.scrap_total_qty || 0} 件`),
      kv('已转补做 (remake)', `${loop.remake_total_qty || 0} 件`),
      kv('已转缺件 (shortage)', `${loop.shortage_qty || 0} 件`),
      kv('报废待处理余额', `${loop.scrap_remaining_qty || 0} 件`),
    ],
    children: [rmDetail, splitLedgerDetail],
  }

  const shortageBundles = cutBundles.filter((b: any) => Number(b.shortage_qty || 0) > 0)
  const shortageDetail: DetailNode = {
    name: '报废转缺件记录 (shortage)',
    note: '报废无法补做时由主管确认转缺件，台账记 scrapped out + shortage in，该扎允许继续流转。',
    fields: [
      kv('累计转缺件数', `${loop.shortage_qty || 0} 件`),
      kv('涉及扎数', `${shortageBundles.length} 扎`),
    ],
    table: shortageBundles.length
      ? {
          cols: ['扎号', '工单号', '颜色', '尺码', '原件数', '缺件数', '转缺件原因'],
          rows: shortageBundles.map((b: any) => [
            b.bundle_no,
            b.work_order_code || '—',
            b.color,
            b.size,
            b.original_qty,
            b.shortage_qty,
            b.shortage_reason || '—',
          ]),
        }
      : null,
  }

  reg({
    id: 'm-loop',
    kind: 'module',
    name: '返工 · 报废 · 补做 · 缺件闭环模块',
    code: 'rework_order / reinspection / bundle_quality_split',
    detail: {
      name: '质量异常闭环总览',
      fields: [
        kv('返工单 (rework)', `${loop.rework_total_qty || 0} 件（${rwOrders.length} 单）`),
        kv('累计报废 (scrapped)', `${loop.scrap_total_qty || 0} 件`),
        kv('补做单 (remake)', `${loop.remake_total_qty || 0} 件（${rmOrders.length} 单）`),
        kv('转缺件 (shortage)', `${loop.shortage_qty || 0} 件`),
        kv('复检合格回流', `${loop.reinspect_passed || 0} 件`),
        kv('报废待处理余额', `${loop.scrap_remaining_qty || 0} 件`),
      ],
      children: [rwDetail, reinspDetail, rmDetail, scrapDetail, shortageDetail, splitLedgerDetail],
    },
  })

  reg({
    id: 's-loop-rework',
    kind: 'submodule',
    name: '返工单',
    tag: 'kind=rework',
    tagCls: 'info',
    tone: 'tone-rework',
    summary: [
      kv('返工单/件数', `${rwOrders.length}单 / ${loop.rework_total_qty || 0}件`),
      kv('已报工', `${loop.rework_reported_qty || 0} 件`),
      kv('待处理', `${Math.max(0, (loop.rework_total_qty || 0) - (loop.rework_reported_qty || 0))} 件`, 'warn'),
    ],
    detail: rwDetail,
  })

  reg({
    id: 's-loop-reinspect',
    kind: 'submodule',
    name: '复检分流',
    tag: 'reinspection',
    tagCls: 'ok',
    tone: 'tone-reinspect',
    summary: [
      kv('已复检', `${loop.reinspect_total_qty || 0} 件`),
      kv('合格回流', `${loop.reinspect_passed || 0} 件`, 'ok'),
      kv('继续返工/再报废', `${loop.reinspect_rework || 0} / ${loop.reinspect_scrapped || 0}`, 'warn'),
    ],
    detail: reinspDetail,
  })

  reg({
    id: 's-loop-remake',
    kind: 'submodule',
    name: '补做单',
    tag: 'kind=remake',
    tagCls: 'purple',
    tone: 'tone-remake',
    summary: [
      kv('补做单/件数', `${rmOrders.length}单 / ${loop.remake_total_qty || 0}件`, 'purple'),
      kv('已报工', `${loop.remake_reported_qty || 0} 件`),
      kv('待补完', `${Math.max(0, (loop.remake_total_qty || 0) - (loop.remake_reported_qty || 0))} 件`),
    ],
    detail: rmDetail,
  })

  reg({
    id: 's-loop-scrap',
    kind: 'submodule',
    name: '报废登记',
    tag: 'scrapped',
    tagCls: 'danger',
    tone: 'tone-scrapped',
    summary: [
      kv('累计报废', `${loop.scrap_total_qty || 0} 件`, 'danger'),
      kv('待处余额', `${loop.scrap_remaining_qty || 0} 件`, 'danger'),
      kv('已补做/已缺件', `${loop.remake_total_qty || 0} / ${loop.shortage_qty || 0}`),
    ],
    detail: scrapDetail,
  })

  reg({
    id: 's-loop-shortage',
    kind: 'submodule',
    name: '转缺件',
    tag: 'shortage',
    tagCls: 'teal',
    tone: 'tone-shortage',
    summary: [
      kv('累计缺件', `${loop.shortage_qty || 0} 件`, 'teal'),
      kv('涉及扎数', `${shortageBundles.length} 扎`),
      kv('扎流转', '按缺件继续流转'),
    ],
    detail: shortageDetail,
  })

  /* ================= Layer 6: Finished Receipt & Shipment ================= */
  const frList: any[] = rs.finished_receipts || []
  const shList: any[] = rs.shipments || []

  const frDetail: DetailNode = {
    name: `成品入库单列表（${frList.length} 单）`,
    fields: [
      kv('入库单数', `${frList.length} 单`),
      kv('已审核入库总数', `${rs.received_qty || 0} 件`),
      kv('当前可发库存', `${rs.available_stock_qty || 0} 件`),
    ],
    table: frList.length
      ? {
          cols: ['入库单号', '工单号', '仓库', '入库数量', '入库日期', '状态'],
          rows: frList.map((r: any) => [
            r.receipt_no,
            r.work_order_code || '—',
            r.warehouse_name || '—',
            r.qty,
            fmtDateMicros(r.receipt_date),
            statusText[r.status] || r.status,
          ]),
        }
      : null,
  }

  reg({
    id: 'm-receipt',
    kind: 'module',
    name: '成品入库模块',
    code: 'finished_receipt / inventory',
    detail: frDetail,
  })

  reg({
    id: 's-rec-order',
    kind: 'submodule',
    name: '成品入库单',
    tag: `${frList.length} 单`,
    tagCls: receivedQty > 0 ? 'ok' : '',
    summary: [
      kv('累计入库', `${receivedQty} 件`, 'ok'),
      kv('入库单数', `${frList.length} 张`),
      kv('最新单号', frList[0]?.receipt_no || '暂无'),
    ],
    detail: frDetail,
  })

  reg({
    id: 's-rec-inv',
    kind: 'submodule',
    name: '成品库存',
    tag: `${rs.available_stock_qty || 0} 件可发`,
    tagCls: 'info',
    summary: [
      kv('总入库', `${receivedQty} 件`),
      kv('已出货', `${shippedQty} 件`),
      kv('当前可发', `${rs.available_stock_qty || 0} 件`, 'ok'),
    ],
    detail: {
      name: '成品库存核算',
      fields: [
        kv('已审核入库累计', `${receivedQty} 件`),
        kv('已确认发货净额', `${shippedQty} 件`),
        kv('当前可发结存', `${rs.available_stock_qty || 0} 件`),
      ],
    },
  })

  const shDetail: DetailNode = {
    name: `发货单列表（${shList.length} 单）`,
    fields: [
      kv('发货单数', `${shList.length} 单`),
      kv('净出货总数', `${shippedQty} 件`),
      kv('退货扣减', `${rs.returned_qty || 0} 件`),
      kv('未出货余额', `${unshippedQty} 件`),
    ],
    table: shList.length
      ? {
          cols: ['发货单号', '发货数量', '经办人', '发货日期', '状态'],
          rows: shList.map((s: any) => [
            s.shipment_no,
            s.qty,
            s.operator_name || '—',
            fmtDateMicros(s.shipment_date),
            statusText[s.status] || s.status,
          ]),
        }
      : null,
  }

  reg({
    id: 'm-ship',
    kind: 'module',
    name: '发货交付模块',
    code: 'shipment / shipment_line',
    detail: shDetail,
  })

  reg({
    id: 's-ship-order',
    kind: 'submodule',
    name: '发货单',
    tag: `${shList.length} 单`,
    tagCls: shippedQty > 0 ? 'ok' : '',
    summary: [
      kv('已出货', `${shippedQty} 件`, 'ok'),
      kv('发货单数', `${shList.length} 张`),
      kv('客户', p.customer_name),
    ],
    detail: shDetail,
  })

  reg({
    id: 's-ship-rem',
    kind: 'submodule',
    name: '交付 / 未出货',
    tag: pct(shippedQty, orderQty),
    tagCls: unshippedQty === 0 && orderQty > 0 ? 'ok' : 'warn',
    summary: [
      kv('订单数', `${orderQty} 件`),
      kv('未出货', `${unshippedQty} 件`, unshippedQty > 0 ? 'warn' : 'ok'),
      kv('缺件核销', `${p.shortage_qty || 0} 件`, 'teal'),
    ],
    detail: {
      name: '订单交付差异核算',
      fields: [
        kv('订单数量', `${orderQty} 件`),
        kv('已出货净额', `${shippedQty} 件`),
        kv('未出货数量', `${unshippedQty} 件`),
        kv('缺件核销数量', `${p.shortage_qty || 0} 件`),
        kv('出货完成率', pct(shippedQty, orderQty)),
      ],
    },
  })

  return nodes
})

const edgeSpecs = computed<EdgeSpec[]>(() => {
  const procEdges: EdgeSpec[] = processLayout.value.edges.map((ed, i) => ({
    id: `e-proc-${i}`,
    from: ed.from,
    to: ed.to,
    type: 'h-elbow',
    cls: 'flow',
  }))

  return [
    { id: 'e-o1', from: 's-order-info', to: 's-order-prod', type: 'h-direct', cls: 'flow' },
    { id: 'e-o2', from: 's-order-prod', to: 's-order-prog', type: 'h-direct', cls: 'flow' },

    { id: 'e-12a', from: 'm-order', to: 'm-material', type: 'v-branch', cls: 'flow', fromX: 0.28, toX: 0.5, midY: 0.5, corridor: [1, 2], label: '备料指令' },
    { id: 'e-12b', from: 'm-order', to: 'm-cutting', type: 'v-branch', cls: 'flow', fromX: 0.72, toX: 0.5, midY: 0.5, corridor: [1, 2], label: '裁床指令' },

    { id: 'e-m1', from: 's-mat-in', to: 's-mat-out', type: 'h-direct', cls: 'flow' },
    { id: 'e-c1', from: 's-cut-marker', to: 's-cut-sheet', type: 'h-direct', cls: 'flow' },
    { id: 'e-c2', from: 's-cut-sheet', to: 's-cut-bundle', type: 'h-direct', cls: 'flow' },

    { id: 'e-23a', from: 'm-material', to: 'm-prod', type: 'v-branch', cls: 'flow', fromX: 0.5, toX: 0.25, midY: 0.5, corridor: [2, 3], label: '发料到线' },
    { id: 'e-23b', from: 'm-cutting', to: 'm-prod', type: 'v-branch', cls: 'flow', fromX: 0.5, toX: 0.72, midY: 0.5, corridor: [2, 3], label: '扎号投产' },

    ...procEdges,

    { id: 'e-34a', from: 'm-prod', to: 's-qc-line', type: 'v-branch', cls: 'flow', fromX: 0.3, toX: 0.5, midY: 0.5, corridor: [3, 4], label: '工序报工巡检' },
    { id: 'e-34b', from: 'm-prod', to: 's-qc-final', type: 'v-branch', cls: 'flow', fromX: 0.7, toX: 0.5, midY: 0.5, corridor: [3, 4], label: '末道完工总检' },

    { id: 'e-q1', from: 's-qc-line', to: 's-qc-final', type: 'h-direct', cls: 'flow', label: '放行' },

    { id: 'e-45-rw', from: 'm-qc', to: 's-loop-rework', type: 'v-branch', cls: 'rework', fromX: 0.2, toX: 0.5, midY: 0.5, corridor: [4, 5], label: '次品返工 (rework)' },
    { id: 'e-45-sc', from: 'm-qc', to: 's-loop-scrap', type: 'v-branch', cls: 'scrapped', fromX: 0.8, toX: 0.5, midY: 0.5, corridor: [4, 5], label: '检验报废 (scrapped)' },

    { id: 'e-l-rw2ri', from: 's-loop-rework', to: 's-loop-reinspect', type: 'h-direct', cls: 'rework', label: '报工' },
    { id: 'e-l-sc2rm', from: 's-loop-scrap', to: 's-loop-remake', type: 'h-direct', cls: 'remake', label: '补做' },
    { id: 'e-l-rm2ri', from: 's-loop-remake', to: 's-loop-reinspect', type: 'h-direct', cls: 'remake', label: '报工' },
    { id: 'e-l-sc2sh', from: 's-loop-scrap', to: 's-loop-shortage', type: 'h-direct', cls: 'shortage', label: '缺件' },

    { id: 'e-l-loop-rw', from: 's-loop-reinspect', to: 's-loop-rework', type: 'u-bottom', cls: 'loop', fromX: 0.26, toX: 0.55, drop: 24, label: '继续返工' },
    { id: 'e-l-loop-sc', from: 's-loop-reinspect', to: 's-loop-scrap', type: 'u-bottom', cls: 'scrapped-dash', fromX: 0.74, toX: 0.45, drop: 36, label: '复检再报废' },

    { id: 'e-46-pass', from: 'm-qc', to: 'm-receipt', type: 'left-highway', cls: 'pass', label: '检验合格 · 直接入库' },

    { id: 'e-56-pass', from: 's-loop-reinspect', to: 'm-receipt', type: 'v-branch', cls: 'pass', fromX: 0.5, toX: 0.58, midY: 0.5, corridor: [5, 6], label: '复检合格回流' },
    { id: 'e-56-sh', from: 's-loop-shortage', to: 'm-ship', type: 'v-branch', cls: 'shortage', fromX: 0.5, toX: 0.78, midY: 0.5, corridor: [5, 6], label: '缺件核销继续流转' },

    { id: 'e-r1', from: 's-rec-order', to: 's-rec-inv', type: 'h-direct', cls: 'flow' },
    { id: 'e-6h', from: 'm-receipt', to: 'm-ship', type: 'h-direct', cls: 'flow', label: '发货' },
    { id: 'e-s1', from: 's-ship-order', to: 's-ship-rem', type: 'h-direct', cls: 'flow' },
  ]
})

function roundedPolyline(pts: Array<{ x: number; y: number }>, r = 10): string {
  if (pts.length < 2) return ''
  let d = `M ${pts[0].x.toFixed(1)} ${pts[0].y.toFixed(1)}`
  for (let i = 1; i < pts.length - 1; i++) {
    const prev = pts[i - 1]
    const curr = pts[i]
    const next = pts[i + 1]
    const v1x = curr.x - prev.x
    const v1y = curr.y - prev.y
    const v2x = next.x - curr.x
    const v2y = next.y - curr.y
    const len1 = Math.hypot(v1x, v1y)
    const len2 = Math.hypot(v2x, v2y)
    const rad = Math.min(r, len1 / 2, len2 / 2)
    if (rad < 1) {
      d += ` L ${curr.x.toFixed(1)} ${curr.y.toFixed(1)}`
      continue
    }
    const p1x = curr.x - (v1x / len1) * rad
    const p1y = curr.y - (v1y / len1) * rad
    const p2x = curr.x + (v2x / len2) * rad
    const p2y = curr.y + (v2y / len2) * rad
    d += ` L ${p1x.toFixed(1)} ${p1y.toFixed(1)} Q ${curr.x.toFixed(1)} ${curr.y.toFixed(1)} ${p2x.toFixed(1)} ${p2y.toFixed(1)}`
  }
  const last = pts[pts.length - 1]
  d += ` L ${last.x.toFixed(1)} ${last.y.toFixed(1)}`
  return d
}

const svgSize = ref({ w: 1200, h: 1600 })

function computeEdges() {
  const root = canvasRef.value
  if (!root) return
  const rootRect = root.getBoundingClientRect()
  svgSize.value = { w: Math.max(1, rootRect.width), h: Math.max(1, rootRect.height) }

  const boxOf = (id: string) => {
    const el = root.querySelector(`[data-id="${CSS.escape(id)}"]`) as HTMLElement | null
    if (!el) return null
    const r = el.getBoundingClientRect()
    return {
      left: r.left - rootRect.left,
      right: r.right - rootRect.left,
      top: r.top - rootRect.top,
      bottom: r.bottom - rootRect.top,
      w: r.width,
      h: r.height,
      cx: r.left - rootRect.left + r.width / 2,
      cy: r.top - rootRect.top + r.height / 2,
    }
  }

  /* 判断该卡片是否为其所在工序列的最底卡片：用于并行合流决定走底部通道还是中线折线 */
  const isBottomOfStage = (id: string) => {
    const el = root.querySelector(`[data-id="${CSS.escape(id)}"]`) as HTMLElement | null
    if (!el) return false
    const stage = el.closest('.proc-stage')
    if (!stage) return true
    const top = el.getBoundingClientRect().top
    const cards = Array.from(stage.querySelectorAll('.submodule')) as HTMLElement[]
    return cards.every((c) => c === el || c.getBoundingClientRect().top <= top + 1)
  }

  /* L3 全部工序卡片的画布坐标，用于检测横向连线是否被中间卡片挡住 */
  const procCardRects = (Array.from(root.querySelectorAll('.proc-stage .submodule')) as HTMLElement[]).map((el) => {
    const r = el.getBoundingClientRect()
    return { id: el.getAttribute('data-id') || '', left: r.left - rootRect.left, right: r.right - rootRect.left, top: r.top - rootRect.top, bottom: r.bottom - rootRect.top }
  })
  /* 横线 y 从 fromX 到 toX 是否穿过某个（非起止）卡片 */
  const horizontalBlocked = (fromX: number, toX: number, y: number, excl: Set<string>) => {
    const lo = Math.min(fromX, toX)
    const hi = Math.max(fromX, toX)
    return procCardRects.some((c) => !excl.has(c.id) && c.right > lo && c.left < hi && y >= c.top && y <= c.bottom)
  }

  const out: RenderedEdge[] = []
  const GAP = 4

  for (const e of edgeSpecs.value) {
    const a = boxOf(e.from)
    const b = boxOf(e.to)
    if (!a || !b) continue

    let pts: Array<{ x: number; y: number }> = []
    let lx = 0
    let ly = 0
    let vertical = false

    if (e.type === 'h-direct') {
      const goRight = b.cx >= a.cx
      const x1 = goRight ? a.right + GAP : a.left - GAP
      const x2 = goRight ? b.left - GAP : b.right + GAP
      const y = (a.cy + b.cy) / 2
      pts = [{ x: x1, y }, { x: x2, y }]
      lx = (x1 + x2) / 2
      ly = y - 16
    } else if (e.type === 'h-elbow') {
      /* 并行分支/合流：从源右缘出发，在中线折向目标左缘 */
      const goRight = b.cx >= a.cx
      const x1 = goRight ? a.right + GAP : a.left - GAP
      const x2 = goRight ? b.left - GAP : b.right + GAP
      const y1 = a.cy
      const y2 = b.cy
      if (y1 > y2 + 40 && isBottomOfStage(e.to)) {
        /* 并行合流（源更低、目标在本列最底）：优先两弯折路线——源右缘同高横移到目标中心正下方，
         * 再向上从目标卡片底部进入；仅当横线被中间列卡片挡住时才下探到底部通道绕行。 */
        const xb = b.cx
        const excl = new Set([e.from, e.to])
        if (!horizontalBlocked(x1, xb, y1, excl)) {
          pts = [
            { x: x1, y: y1 },
            { x: xb, y: y1 },
            { x: xb, y: b.bottom + GAP },
          ]
          lx = (x1 + xb) / 2
          ly = y1 - 16
        } else {
          const srcGapX = goRight ? x1 + 14 : x1 - 14
          const lowY = Math.max(a.bottom, b.bottom) + 28
          pts = [
            { x: x1, y: y1 },
            { x: srcGapX, y: y1 },
            { x: srcGapX, y: lowY },
            { x: xb, y: lowY },
            { x: xb, y: b.bottom + GAP },
          ]
          lx = (srcGapX + xb) / 2
          ly = lowY - 16
        }
      } else if (Math.abs(y1 - y2) < 2) {
        pts = [{ x: x1, y: y1 }, { x: x2, y: y1 }]
        lx = (x1 + x2) / 2
        ly = y1 - 16
      } else {
        const midX = (x1 + x2) / 2
        pts = [{ x: x1, y: y1 }, { x: midX, y: y1 }, { x: midX, y: y2 }, { x: x2, y: y2 }]
        lx = midX
        ly = (y1 + y2) / 2
      }
    } else if (e.type === 'v-branch') {
      const x1 = a.left + a.w * (e.fromX ?? 0.5)
      const y1 = a.bottom + GAP
      const x2 = b.left + b.w * (e.toX ?? 0.5)
      const y2 = b.top - GAP
      let midY = y1 + (y2 - y1) * (e.midY ?? 0.5)
      if (e.corridor) {
        const l1 = root.querySelector(`.layer[data-layer="${e.corridor[0]}"]`)
        const l2 = root.querySelector(`.layer[data-layer="${e.corridor[1]}"]`)
        if (l1 && l2) {
          const r1 = l1.getBoundingClientRect()
          const r2 = l2.getBoundingClientRect()
          const cTop = r1.bottom - rootRect.top
          const cBot = r2.top - rootRect.top
          midY = cTop + (cBot - cTop) * (e.midY ?? 0.5)
        }
      }
      if (Math.abs(x1 - x2) < 4) {
        pts = [{ x: x1, y: y1 }, { x: x2, y: y2 }]
        lx = x1
        ly = midY
      } else {
        pts = [{ x: x1, y: y1 }, { x: x1, y: midY }, { x: x2, y: midY }, { x: x2, y: y2 }]
        lx = (x1 + x2) / 2
        ly = midY
      }
    } else if (e.type === 'u-bottom') {
      const x1 = a.left + a.w * (e.fromX ?? 0.5)
      const y1 = a.bottom + GAP
      const x2 = b.left + b.w * (e.toX ?? 0.5)
      const y2 = b.bottom + GAP
      const lowY = Math.max(y1, y2) + (e.drop ?? 24)
      pts = [{ x: x1, y: y1 }, { x: x1, y: lowY }, { x: x2, y: lowY }, { x: x2, y: y2 }]
      lx = (x1 + x2) / 2
      ly = lowY
    } else if (e.type === 'left-highway') {
      const laneX = 93
      const x1 = a.left - GAP
      const y1 = a.cy
      const x2 = b.left - GAP
      const y2 = b.cy
      pts = [{ x: x1, y: y1 }, { x: laneX, y: y1 }, { x: laneX, y: y2 }, { x: x2, y: y2 }]
      lx = laneX
      ly = (y1 + y2) / 2
      vertical = true
    }

    const d = roundedPolyline(pts, 10)
    let pw = 0
    let ph = 0
    if (e.label) {
      if (vertical) {
        pw = 24
        ph = Math.max(96, e.label.length * 13 + 18)
      } else {
        const charW = [...e.label].reduce((s, ch) => s + (ch.charCodeAt(0) > 127 ? 11.2 : 6.4), 0)
        pw = Math.max(38, charW + 16)
        ph = 20
      }
    }
    out.push({ id: e.id, cls: e.cls, d, label: e.label, lx, ly, pw, ph, vertical })
  }

  renderedEdges.value = out
}

async function load() {
  if (!projectId.value) return
  loading.value = true
  error.value = ''
  try {
    const qs = selectedWorkOrderId.value ? `?work_order_id=${encodeURIComponent(selectedWorkOrderId.value)}` : ''
    raw.value = await api<any>(`/projects/${projectId.value}/production-monitor${qs}`)
    await nextTick()
    computeEdges()
    setTimeout(computeEdges, 220)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    loading.value = false
  }
}

function openDetail(nodeId: string) {
  const node = flowModel.value[nodeId]
  if (!node?.detail) return
  detailStack.value = [node.detail]
}

function drillDown(child: DetailNode) {
  detailStack.value.push(child)
}

function jumpCrumb(idx: number) {
  detailStack.value = detailStack.value.slice(0, idx + 1)
}

function popDetail() {
  if (detailStack.value.length > 1) detailStack.value.pop()
}

function closeDetail() {
  detailStack.value = []
}

function onResize() {
  requestAnimationFrame(computeEdges)
}

watch(() => route.params.id, () => {
  selectedWorkOrderId.value = ''
  void load()
})

onMounted(() => {
  void load()
  window.addEventListener('resize', onResize)
})

onUnmounted(() => {
  window.removeEventListener('resize', onResize)
})
</script>

<template>
  <div class="page-header">
    <div>
      <button class="button link" @click="router.push('/orders/C03')">← 返回产品订单管理</button>
      <h1>产品订单生产全流程图</h1>
      <p v-if="raw?.project">
        订单号 <strong>{{ raw.project.project_code }}</strong> · 产品 <strong>{{ raw.project.product_name || '—' }}</strong>
        <span v-if="raw.project.style_no">（{{ raw.project.style_no }}）</span> · 当前节点：<strong>{{ raw.project.current_node }}</strong>
      </p>
    </div>
    <div class="header-actions">
      <FilterSelect
        v-if="(raw?.work_orders || []).length > 1"
        v-model="selectedWorkOrderId"
        :options="workOrderOptions"
        placeholder="筛选生产工单"
        @change="load"
      />
      <button class="button secondary" :disabled="loading" @click="load">刷新实时数据</button>
    </div>
  </div>

  <div v-if="error" class="notice error">{{ error }}</div>
  <PageState :loading="loading" />

  <template v-if="!loading && raw?.project">
    <!-- Top summary banner -->
    <div class="flow-banner">
      <div class="flow-banner-main">
        <ProductImage :attachment-id="raw.project.image_attachment_id" :width="44" :height="44" />
        <div>
          <div class="flow-banner-title">
            {{ raw.project.project_code }} · {{ raw.project.product_name || '未命名产品' }}
            <span v-if="raw.project.style_no" class="text-muted">（{{ raw.project.style_no }}）</span>
          </div>
          <div class="flow-banner-sub">
            客户：{{ raw.project.customer_name || '—' }} · 货期：{{ raw.project.required_delivery_date || '—' }}
            · 工单：{{ (raw.work_orders || []).length }} 张 · 更新于 {{ formatTime(raw.generated_at) }}
          </div>
        </div>
      </div>
      <div class="flow-kpis">
        <span class="kpi-chip">订单数<strong>{{ raw.project.order_qty }}</strong></span>
        <span class="kpi-chip">实裁<strong>{{ raw.project.cut_qty }}</strong></span>
        <span class="kpi-chip">入库<strong>{{ raw.project.received_qty }}</strong></span>
        <span class="kpi-chip">未出货<strong>{{ raw.project.unshipped_qty }}</strong></span>
        <span class="kpi-chip warn">返工<strong>{{ raw.loop?.rework_total_qty || 0 }}</strong></span>
        <span class="kpi-chip danger">报废<strong>{{ raw.loop?.scrap_total_qty || 0 }}</strong></span>
        <span class="kpi-chip">补做<strong>{{ raw.loop?.remake_total_qty || 0 }}</strong></span>
        <span class="kpi-chip">缺件<strong>{{ raw.project.shortage_qty || 0 }}</strong></span>
      </div>
    </div>

    <!-- Legend bar -->
    <div class="legend-bar">
      <span class="legend-item"><i class="swatch-box dashed"></i>虚框：业务功能模块</span>
      <span class="legend-item"><i class="swatch-box solid"></i>实线框：子模块</span>
      <span class="legend-item"><i class="swatch-line"></i>正常流转</span>
      <span class="legend-item"><i class="swatch-line green"></i>合格直通 / 复检回流</span>
      <span class="legend-item"><i class="swatch-line rework"></i>返工 (rework)</span>
      <span class="legend-item"><i class="swatch-line loop"></i>继续返工</span>
      <span class="legend-item"><i class="swatch-line red"></i>报废 (scrapped)</span>
      <span class="legend-item"><i class="swatch-line purple"></i>补做 (remake)</span>
      <span class="legend-item"><i class="swatch-line teal"></i>转缺件 (shortage)</span>
    </div>

    <!-- 6-layer full process diagram -->
    <div class="canvas-scroll">
      <div ref="canvasRef" class="flow-canvas">
        <svg class="arrows-svg" :viewBox="`0 0 ${svgSize.w} ${svgSize.h}`" :width="svgSize.w" :height="svgSize.h" aria-hidden="true">
          <defs>
            <marker id="arr-blue" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6.5" markerHeight="6.5" orient="auto"><path d="M0,1 L9,5 L0,9 z" fill="#2563eb" /></marker>
            <marker id="arr-green" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6.5" markerHeight="6.5" orient="auto"><path d="M0,1 L9,5 L0,9 z" fill="#16a34a" /></marker>
            <marker id="arr-orange" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6.5" markerHeight="6.5" orient="auto"><path d="M0,1 L9,5 L0,9 z" fill="#ea580c" /></marker>
            <marker id="arr-red" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6.5" markerHeight="6.5" orient="auto"><path d="M0,1 L9,5 L0,9 z" fill="#dc2626" /></marker>
            <marker id="arr-purple" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6.5" markerHeight="6.5" orient="auto"><path d="M0,1 L9,5 L0,9 z" fill="#7c3aed" /></marker>
            <marker id="arr-teal" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6.5" markerHeight="6.5" orient="auto"><path d="M0,1 L9,5 L0,9 z" fill="#0d9488" /></marker>
          </defs>
          <g v-for="edge in renderedEdges" :key="edge.id">
            <path class="edge-path" :class="edge.cls" :d="edge.d" />
            <path class="edge-flow-overlay" :d="edge.d" />
            <g v-if="edge.label && edge.vertical" :transform="`translate(${edge.lx}, ${edge.ly})`">
              <rect class="edge-pill-rect" :x="-(edge.pw || 24) / 2" :y="-(edge.ph || 100) / 2" :width="edge.pw" :height="edge.ph" />
              <text class="edge-pill-text" :class="edge.cls" transform="rotate(-90)" x="0" y="0">{{ edge.label }}</text>
            </g>
            <template v-else-if="edge.label">
              <rect class="edge-pill-rect" :x="(edge.lx || 0) - (edge.pw || 40) / 2" :y="(edge.ly || 0) - (edge.ph || 20) / 2" :width="edge.pw" :height="edge.ph" />
              <text class="edge-pill-text" :class="edge.cls" :x="edge.lx" :y="edge.ly">{{ edge.label }}</text>
            </template>
          </g>
        </svg>

        <!-- Layer 1: Order -->
        <div class="layer" data-layer="1">
          <div class="layer-tag"><b>L1</b><span>订单计划层</span></div>
          <section class="module" data-id="m-order">
            <div class="module-head">
              <div class="module-title-wrap">
                <h2 class="module-name">{{ flowModel['m-order']?.name }}</h2>
                <span class="module-code">{{ flowModel['m-order']?.code }}</span>
              </div>
              <button class="btn-detail" type="button" @click="openDetail('m-order')">详细 →</button>
            </div>
            <div class="sub-row">
              <article v-for="sid in ['s-order-info', 's-order-prod', 's-order-prog']" :key="sid" class="submodule" :data-id="sid">
                <div class="sub-head">
                  <h3 class="sub-name">{{ flowModel[sid]?.name }}</h3>
                  <span v-if="flowModel[sid]?.tag" class="sub-tag" :class="flowModel[sid]?.tagCls">{{ flowModel[sid]?.tag }}</span>
                </div>
                <ul class="summary">
                  <li v-for="item in flowModel[sid]?.summary" :key="item.k">
                    <span>{{ item.k }}</span><strong :class="item.cls">{{ item.v }}</strong>
                  </li>
                </ul>
                <div class="sub-foot"><button class="btn-detail" type="button" @click="openDetail(sid)">详细 →</button></div>
              </article>
            </div>
          </section>
        </div>

        <!-- Layer 2: Material + Cutting -->
        <div class="layer" data-layer="2">
          <div class="layer-tag"><b>L2</b><span>物料与裁剪</span></div>
          <section class="module w-38" data-id="m-material">
            <div class="module-head">
              <div class="module-title-wrap">
                <h2 class="module-name">{{ flowModel['m-material']?.name }}</h2>
                <span class="module-code">{{ flowModel['m-material']?.code }}</span>
              </div>
              <button class="btn-detail" type="button" @click="openDetail('m-material')">详细 →</button>
            </div>
            <div class="sub-row tight">
              <article v-for="sid in ['s-mat-in', 's-mat-out']" :key="sid" class="submodule" :data-id="sid">
                <div class="sub-head">
                  <h3 class="sub-name">{{ flowModel[sid]?.name }}</h3>
                  <span v-if="flowModel[sid]?.tag" class="sub-tag" :class="flowModel[sid]?.tagCls">{{ flowModel[sid]?.tag }}</span>
                </div>
                <ul class="summary">
                  <li v-for="item in flowModel[sid]?.summary" :key="item.k">
                    <span>{{ item.k }}</span><strong :class="item.cls">{{ item.v }}</strong>
                  </li>
                </ul>
                <div class="sub-foot"><button class="btn-detail" type="button" @click="openDetail(sid)">详细 →</button></div>
              </article>
            </div>
          </section>

          <section class="module w-62" data-id="m-cutting">
            <div class="module-head">
              <div class="module-title-wrap">
                <h2 class="module-name">{{ flowModel['m-cutting']?.name }}</h2>
                <span class="module-code">{{ flowModel['m-cutting']?.code }}</span>
              </div>
              <button class="btn-detail" type="button" @click="openDetail('m-cutting')">详细 →</button>
            </div>
            <div class="sub-row tight">
              <article v-for="sid in ['s-cut-marker', 's-cut-sheet', 's-cut-bundle']" :key="sid" class="submodule" :data-id="sid">
                <div class="sub-head">
                  <h3 class="sub-name">{{ flowModel[sid]?.name }}</h3>
                  <span v-if="flowModel[sid]?.tag" class="sub-tag" :class="flowModel[sid]?.tagCls">{{ flowModel[sid]?.tag }}</span>
                </div>
                <ul class="summary">
                  <li v-for="item in flowModel[sid]?.summary" :key="item.k">
                    <span>{{ item.k }}</span><strong :class="item.cls">{{ item.v }}</strong>
                  </li>
                </ul>
                <div class="sub-foot"><button class="btn-detail" type="button" @click="openDetail(sid)">详细 →</button></div>
              </article>
            </div>
          </section>
        </div>

        <!-- Layer 3: Production Processes -->
        <div class="layer" data-layer="3">
          <div class="layer-tag"><b>L3</b><span>工序生产层</span></div>
          <section class="module" data-id="m-prod">
            <div class="module-head">
              <div class="module-title-wrap">
                <h2 class="module-name">{{ flowModel['m-prod']?.name }}</h2>
                <span class="module-code">{{ flowModel['m-prod']?.code }}</span>
              </div>
              <button class="btn-detail" type="button" @click="openDetail('m-prod')">详细 →</button>
            </div>
            <div class="proc-stages">
              <div v-for="(stage, si) in processLayout.stages" :key="si" class="proc-stage">
                <article v-for="sid in stage" :key="sid" class="submodule" :data-id="sid">
                  <div class="sub-head">
                    <h3 class="sub-name">{{ flowModel[sid]?.name }}</h3>
                    <span v-if="flowModel[sid]?.tag" class="sub-tag" :class="flowModel[sid]?.tagCls">{{ flowModel[sid]?.tag }}</span>
                  </div>
                  <ul class="summary">
                    <li v-for="item in flowModel[sid]?.summary" :key="item.k">
                      <span>{{ item.k }}</span><strong :class="item.cls">{{ item.v }}</strong>
                    </li>
                  </ul>
                  <div class="sub-foot"><button class="btn-detail" type="button" @click="openDetail(sid)">详细 →</button></div>
                </article>
              </div>
            </div>
          </section>
        </div>

        <!-- Layer 4: Quality Inspection -->
        <div class="layer" data-layer="4">
          <div class="layer-tag"><b>L4</b><span>质量检验层</span></div>
          <section class="module" data-id="m-qc">
            <div class="module-head">
              <div class="module-title-wrap">
                <h2 class="module-name">{{ flowModel['m-qc']?.name }}</h2>
                <span class="module-code">{{ flowModel['m-qc']?.code }}</span>
              </div>
              <button class="btn-detail" type="button" @click="openDetail('m-qc')">详细 →</button>
            </div>
            <div class="sub-row">
              <article v-for="sid in ['s-qc-line', 's-qc-final']" :key="sid" class="submodule" :data-id="sid">
                <div class="sub-head">
                  <h3 class="sub-name">{{ flowModel[sid]?.name }}</h3>
                  <span v-if="flowModel[sid]?.tag" class="sub-tag" :class="flowModel[sid]?.tagCls">{{ flowModel[sid]?.tag }}</span>
                </div>
                <ul class="summary">
                  <li v-for="item in flowModel[sid]?.summary" :key="item.k">
                    <span>{{ item.k }}</span><strong :class="item.cls">{{ item.v }}</strong>
                  </li>
                </ul>
                <div class="sub-foot"><button class="btn-detail" type="button" @click="openDetail(sid)">详细 →</button></div>
              </article>
            </div>
          </section>
        </div>

        <!-- Layer 5: Quality Exception Closed-Loop -->
        <div class="layer" data-layer="5">
          <div class="layer-tag"><b>L5</b><span>异常闭环层</span></div>
          <section class="module quality-loop" data-id="m-loop">
            <div class="module-head">
              <div class="module-title-wrap">
                <h2 class="module-name">{{ flowModel['m-loop']?.name }}</h2>
                <span class="module-code">{{ flowModel['m-loop']?.code }}</span>
              </div>
              <button class="btn-detail" type="button" @click="openDetail('m-loop')">详细 →</button>
            </div>
            <div class="sub-row loop-5">
              <article
                v-for="sid in ['s-loop-rework', 's-loop-reinspect', 's-loop-remake', 's-loop-scrap', 's-loop-shortage']"
                :key="sid"
                class="submodule"
                :class="flowModel[sid]?.tone"
                :data-id="sid"
              >
                <div class="sub-head">
                  <h3 class="sub-name">{{ flowModel[sid]?.name }}</h3>
                  <span v-if="flowModel[sid]?.tag" class="sub-tag" :class="flowModel[sid]?.tagCls">{{ flowModel[sid]?.tag }}</span>
                </div>
                <ul class="summary">
                  <li v-for="item in flowModel[sid]?.summary" :key="item.k">
                    <span>{{ item.k }}</span><strong :class="item.cls">{{ item.v }}</strong>
                  </li>
                </ul>
                <div class="sub-foot"><button class="btn-detail" type="button" @click="openDetail(sid)">详细 →</button></div>
              </article>
            </div>
          </section>
        </div>

        <!-- Layer 6: Finished Receipt & Shipment -->
        <div class="layer" data-layer="6">
          <div class="layer-tag"><b>L6</b><span>入库交付层</span></div>
          <section class="module w-50" data-id="m-receipt">
            <div class="module-head">
              <div class="module-title-wrap">
                <h2 class="module-name">{{ flowModel['m-receipt']?.name }}</h2>
                <span class="module-code">{{ flowModel['m-receipt']?.code }}</span>
              </div>
              <button class="btn-detail" type="button" @click="openDetail('m-receipt')">详细 →</button>
            </div>
            <div class="sub-row tight">
              <article v-for="sid in ['s-rec-order', 's-rec-inv']" :key="sid" class="submodule" :data-id="sid">
                <div class="sub-head">
                  <h3 class="sub-name">{{ flowModel[sid]?.name }}</h3>
                  <span v-if="flowModel[sid]?.tag" class="sub-tag" :class="flowModel[sid]?.tagCls">{{ flowModel[sid]?.tag }}</span>
                </div>
                <ul class="summary">
                  <li v-for="item in flowModel[sid]?.summary" :key="item.k">
                    <span>{{ item.k }}</span><strong :class="item.cls">{{ item.v }}</strong>
                  </li>
                </ul>
                <div class="sub-foot"><button class="btn-detail" type="button" @click="openDetail(sid)">详细 →</button></div>
              </article>
            </div>
          </section>

          <section class="module w-50" data-id="m-ship">
            <div class="module-head">
              <div class="module-title-wrap">
                <h2 class="module-name">{{ flowModel['m-ship']?.name }}</h2>
                <span class="module-code">{{ flowModel['m-ship']?.code }}</span>
              </div>
              <button class="btn-detail" type="button" @click="openDetail('m-ship')">详细 →</button>
            </div>
            <div class="sub-row tight">
              <article v-for="sid in ['s-ship-order', 's-ship-rem']" :key="sid" class="submodule" :data-id="sid">
                <div class="sub-head">
                  <h3 class="sub-name">{{ flowModel[sid]?.name }}</h3>
                  <span v-if="flowModel[sid]?.tag" class="sub-tag" :class="flowModel[sid]?.tagCls">{{ flowModel[sid]?.tag }}</span>
                </div>
                <ul class="summary">
                  <li v-for="item in flowModel[sid]?.summary" :key="item.k">
                    <span>{{ item.k }}</span><strong :class="item.cls">{{ item.v }}</strong>
                  </li>
                </ul>
                <div class="sub-foot"><button class="btn-detail" type="button" @click="openDetail(sid)">详细 →</button></div>
              </article>
            </div>
          </section>
        </div>
      </div>
    </div>
  </template>

  <!-- Recursive multi-level drill-down modal -->
  <ModalDialog v-if="currentDetail" :title="currentDetail.name" wide width="min(920px, 94vw)" @close="closeDetail">
    <div class="crumbs">
      <template v-for="(item, idx) in detailStack" :key="idx">
        <span v-if="idx > 0" class="sep">›</span>
        <span v-if="idx === detailStack.length - 1" class="cur">{{ item.name }}</span>
        <button v-else type="button" class="crumb-btn" @click="jumpCrumb(idx)">{{ item.name }}</button>
      </template>
      <button v-if="detailStack.length > 1" type="button" class="back-btn" @click="popDetail">← 返回上一级</button>
    </div>

    <p v-if="currentDetail.note" class="dlg-note">{{ currentDetail.note }}</p>

    <section v-if="currentDetail.fields?.length" class="dlg-section">
      <h3>关键数据</h3>
      <div class="kv-grid">
        <div v-for="f in currentDetail.fields" :key="f.k" class="kv-card">
          <span class="k">{{ f.k }}</span>
          <span class="v">{{ f.v }}</span>
        </div>
      </div>
    </section>

    <section v-if="currentDetail.table" class="dlg-section">
      <h3>明细记录</h3>
      <div class="table-wrap" style="max-height: 44vh; overflow: auto">
        <table class="dlg-table">
          <thead>
            <tr>
              <th v-for="col in currentDetail.table.cols" :key="col">{{ col }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(row, rIdx) in currentDetail.table.rows" :key="rIdx">
              <td v-for="(cell, cIdx) in row" :key="cIdx">{{ cell }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <section v-if="currentDetail.children?.length" class="dlg-section">
      <h3>下级明细（{{ currentDetail.children.length }}）</h3>
      <div class="drill-list">
        <div v-for="(ch, idx) in currentDetail.children" :key="idx" class="drill-row">
          <div>
            <div class="drill-title">{{ ch.name }}</div>
            <div class="drill-sub">
              {{ (ch.fields || []).slice(0, 3).map(f => `${f.k}: ${f.v}`).join(' · ') || '点击进入查看下级明细' }}
            </div>
          </div>
          <button class="btn-detail" type="button" @click="drillDown(ch)">进入详细 →</button>
        </div>
      </div>
    </section>

    <template #footer>
      <button v-if="detailStack.length > 1" class="button secondary" @click="popDetail">返回上一级</button>
      <button class="button secondary" @click="closeDetail">关闭</button>
    </template>
  </ModalDialog>
</template>

<style scoped>
.flow-banner {
  background: #fff;
  border: 1px solid #dbe3ef;
  border-radius: 12px;
  padding: 13px 18px;
  margin-bottom: 12px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  flex-wrap: wrap;
}
.flow-banner-main { display: flex; align-items: center; gap: 12px; }
.flow-banner-title { font-size: 16px; font-weight: 800; color: #0f172a; }
.flow-banner-sub { font-size: 12px; color: #64748b; margin-top: 2px; }
.flow-kpis { display: flex; flex-wrap: wrap; gap: 8px; }
.kpi-chip {
  padding: 4px 10px;
  border-radius: 8px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  font-size: 12px;
  color: #64748b;
}
.kpi-chip strong { color: #0f172a; margin-left: 4px; }
.kpi-chip.warn strong { color: #ea580c; }
.kpi-chip.danger strong { color: #dc2626; }

.legend-bar {
  background: #fff;
  border: 1px solid #dbe3ef;
  border-radius: 10px;
  padding: 9px 16px;
  margin-bottom: 14px;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 14px;
  font-size: 12px;
  color: #475569;
}
.legend-item { display: inline-flex; align-items: center; gap: 6px; }
.swatch-box { width: 18px; height: 12px; border-radius: 3px; display: inline-block; }
.swatch-box.dashed { border: 2px dashed #64748b; background: rgba(239, 246, 255, 0.58); }
.swatch-box.solid { border: 1.5px solid #94a3b8; background: #fff; }
.swatch-line { width: 22px; height: 0; border-top: 2.5px solid #2563eb; display: inline-block; }
.swatch-line.green { border-color: #16a34a; }
.swatch-line.rework { border-color: #2563eb; border-top-style: dashed; }
.swatch-line.loop { border-color: #ea580c; border-top-style: dashed; }
.swatch-line.red { border-color: #dc2626; }
.swatch-line.purple { border-color: #7c3aed; }
.swatch-line.teal { border-color: #0d9488; }

.canvas-scroll {
  overflow-x: auto;
  border-radius: 14px;
  border: 1px solid #dbe3ef;
  background:
    radial-gradient(circle at 1px 1px, #d8e2ee 1px, transparent 0) 0 0 / 22px 22px,
    #f8fafc;
}
.flow-canvas {
  position: relative;
  width: max-content;
  min-width: max(960px, 100%);
  max-width: none;
  margin: 0 auto;
  padding: 20px 18px 28px 116px;
  display: flex;
  flex-direction: column;
  gap: 64px;
}
.arrows-svg {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  pointer-events: none;
  overflow: visible;
  z-index: 6;
}

.layer {
  position: relative;
  display: flex;
  flex-direction: row;
  flex-wrap: nowrap;
  align-items: stretch;
  gap: 32px;
  z-index: 2;
}
.layer-tag {
  position: absolute;
  left: -106px;
  top: 50%;
  transform: translateY(-50%);
  width: 64px;
  padding: 5px 4px;
  border-radius: 8px;
  background: #fff;
  border: 1px solid #cbd5e1;
  text-align: center;
  box-shadow: 0 2px 6px rgba(15, 23, 42, 0.05);
}
.layer-tag b { display: block; font-size: 11px; color: #2563eb; }
.layer-tag span { display: block; font-size: 10px; color: #475569; margin-top: 2px; line-height: 1.2; }

.module {
  flex: 1 1 auto;
  min-width: max-content;
  padding: 11px 13px 13px;
  border: 2px dashed #64748b;
  border-radius: 13px;
  background: rgba(239, 246, 255, 0.58);
  display: flex;
  flex-direction: column;
}
.module.quality-loop {
  background: rgba(254, 242, 242, 0.35);
  border-color: #94a3b8;
  padding-bottom: 62px;
}
.module.w-38 { flex: 0 0 38%; }
.module.w-62 { flex: 1 1 0; }
.module.w-50 { flex: 1 1 0; }

.module-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 10px;
  padding-bottom: 7px;
  border-bottom: 1px dashed #cbd5e1;
}
.module-title-wrap { display: flex; align-items: baseline; gap: 7px; min-width: 0; flex-wrap: wrap; }
.module-name { margin: 0; font-size: 14px; font-weight: 800; color: #0f172a; }
.module-code { font-size: 10.5px; color: #64748b; font-family: ui-monospace, SFMono-Regular, Consolas, monospace; }

.btn-detail {
  padding: 2.5px 8px;
  font-size: 11px;
  color: #1d4ed8;
  border: 1px solid #bfdbfe;
  border-radius: 6px;
  background: #fff;
  font-weight: 600;
  cursor: pointer;
}
.btn-detail:hover { background: #dbeafe; border-color: #2563eb; }

.sub-row {
  display: flex;
  flex-direction: row;
  flex-wrap: nowrap;
  align-items: stretch;
  gap: 36px;
  flex: 1;
}
.sub-row.tight { gap: 28px; }
.sub-row.loop-5 { gap: 30px; }

/* L3 工序：按依赖分层，同层并行工序纵向堆叠，层间横排；
 * 底部预留通道空间，供并行合流边沿底部绕行后从目标卡片底部进入 */
.proc-stages {
  display: flex;
  flex-direction: row;
  flex-wrap: nowrap;
  align-items: flex-start;
  gap: 52px;
  flex: 1;
  padding-bottom: 48px;
}
.proc-stage {
  display: flex;
  flex-direction: column;
  gap: 18px;
  flex: 0 0 260px;
  width: 260px;
}
.proc-stage .submodule { flex: 0 0 auto; width: 260px; }

.submodule {
  flex: 1 0 260px;
  min-width: 260px;
  padding: 9px 9px;
  border: 1.5px solid #94a3b8;
  border-radius: 9px;
  background: #fff;
  box-shadow: 0 2px 6px rgba(15, 23, 42, 0.05);
  display: flex;
  flex-direction: column;
  gap: 5px;
  transition: border-color .18s, box-shadow .18s;
}
.submodule:hover { border-color: #2563eb; box-shadow: 0 6px 18px rgba(15, 23, 42, 0.1); }
.submodule.tone-rework { border-color: #60a5fa; background: #fbfdff; }
.submodule.tone-scrapped { border-color: #f87171; background: #fffafa; }
.submodule.tone-remake { border-color: #a78bfa; background: #fcfaff; }
.submodule.tone-shortage { border-color: #2dd4bf; background: #f8fffe; }
.submodule.tone-reinspect { border-color: #34d399; background: #f8fffb; }

.sub-head { display: flex; align-items: center; justify-content: space-between; gap: 6px; }
.sub-name { margin: 0; font-size: 12.5px; font-weight: 750; color: #0f172a; line-height: 1.25; }
.sub-tag {
  font-size: 10px;
  padding: 1.5px 6px;
  border-radius: 999px;
  background: #f1f5f9;
  color: #475569;
  font-weight: 600;
  white-space: nowrap;
}
.sub-tag.ok { background: #dcfce7; color: #15803d; }
.sub-tag.warn { background: #ffedd5; color: #c2410c; }
.sub-tag.danger { background: #fee2e2; color: #b91c1c; }
.sub-tag.info { background: #dbeafe; color: #1d4ed8; }
.sub-tag.purple { background: #ede9fe; color: #6d28d9; }
.sub-tag.teal { background: #ccfbf1; color: #0f766e; }

.summary { list-style: none; margin: 0; padding: 0; font-size: 11px; line-height: 1.45; }
.summary li {
  display: flex;
  justify-content: space-between;
  gap: 6px;
  padding: 2px 0;
  border-bottom: 1px dotted #e2e8f0;
}
.summary li:last-child { border-bottom: 0; }
.summary span { color: #64748b; white-space: nowrap; }
.summary strong { color: #0f172a; font-weight: 700; text-align: right; font-variant-numeric: tabular-nums; }
.summary strong.danger { color: #dc2626; }
.summary strong.warn { color: #ea580c; }
.summary strong.ok { color: #16a34a; }
.summary strong.purple { color: #7c3aed; }
.summary strong.teal { color: #0d9488; }

.sub-foot { margin-top: auto; padding-top: 3px; display: flex; justify-content: flex-end; }

.edge-path {
  fill: none;
  stroke: #2563eb;
  stroke-width: 2;
  stroke-linecap: round;
  stroke-linejoin: round;
  opacity: 0.92;
}
.edge-path.flow { stroke: #2563eb; marker-end: url(#arr-blue); }
.edge-path.pass { stroke: #16a34a; stroke-width: 2.3; marker-end: url(#arr-green); }
.edge-path.rework { stroke: #2563eb; stroke-dasharray: 6 4; marker-end: url(#arr-blue); }
.edge-path.loop { stroke: #ea580c; stroke-dasharray: 6 4; marker-end: url(#arr-orange); }
.edge-path.scrapped { stroke: #dc2626; marker-end: url(#arr-red); }
.edge-path.scrapped-dash { stroke: #dc2626; stroke-dasharray: 6 4; marker-end: url(#arr-red); }
.edge-path.remake { stroke: #7c3aed; marker-end: url(#arr-purple); }
.edge-path.shortage { stroke: #0d9488; stroke-dasharray: 6 4; marker-end: url(#arr-teal); }

.edge-flow-overlay {
  fill: none;
  stroke: #ffffff;
  stroke-opacity: 0.75;
  stroke-width: 2;
  stroke-dasharray: 4 14;
  animation: flowDash 1.4s linear infinite;
}
@keyframes flowDash {
  from { stroke-dashoffset: 36; }
  to { stroke-dashoffset: 0; }
}

.edge-pill-rect {
  fill: #ffffff;
  stroke: #cbd5e1;
  stroke-width: 1;
  rx: 9;
  ry: 9;
}
.edge-pill-text {
  font-size: 10.5px;
  font-weight: 700;
  fill: #334155;
  text-anchor: middle;
  dominant-baseline: central;
}
.edge-pill-text.pass { fill: #15803d; }
.edge-pill-text.rework { fill: #1d4ed8; }
.edge-pill-text.loop { fill: #c2410c; }
.edge-pill-text.scrapped, .edge-pill-text.scrapped-dash { fill: #b91c1c; }
.edge-pill-text.remake { fill: #6d28d9; }
.edge-pill-text.shortage { fill: #0f766e; }

.crumbs {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 5px;
  margin-bottom: 12px;
  padding: 8px 11px;
  border-radius: 8px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  font-size: 12px;
}
.crumb-btn { border: 0; padding: 2px 6px; background: transparent; color: #2563eb; font-weight: 600; cursor: pointer; }
.crumb-btn:hover { background: #dbeafe; border-radius: 5px; }
.crumbs .cur { font-weight: 800; color: #0f172a; padding: 2px 4px; }
.crumbs .sep { color: #94a3b8; }
.crumbs .back-btn { margin-left: auto; border: 1px solid #cbd5e1; border-radius: 6px; background: #fff; color: #334155; padding: 3px 9px; cursor: pointer; }

.dlg-note { margin: 0 0 12px; padding: 9px 12px; border-radius: 8px; background: #eff6ff; color: #1e40af; font-size: 12.5px; line-height: 1.5; }
.dlg-section { margin-top: 16px; }
.dlg-section h3 { margin: 0 0 8px; font-size: 13.5px; font-weight: 800; color: #334155; }
.kv-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 8px; }
.kv-card { padding: 8px 10px; border: 1px solid #e2e8f0; border-radius: 8px; background: #fff; }
.kv-card .k { display: block; font-size: 11px; color: #64748b; }
.kv-card .v { display: block; margin-top: 3px; font-size: 13px; font-weight: 700; color: #0f172a; overflow-wrap: anywhere; }

.dlg-table { width: 100%; border-collapse: collapse; font-size: 12px; }
.dlg-table th { background: #f8fafc; padding: 7px 10px; text-align: left; color: #475569; border-bottom: 1px solid #e2e8f0; }
.dlg-table td { padding: 7px 10px; border-bottom: 1px solid #eef2f7; }

.drill-list { display: grid; gap: 8px; }
.drill-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 12px;
  border: 1px solid #e2e8f0;
  border-radius: 9px;
  background: #f8fafc;
}
.drill-row:hover { border-color: #93c5fd; background: #eff6ff; }
.drill-title { font-weight: 750; font-size: 13px; color: #0f172a; }
.drill-sub { font-size: 11.5px; color: #64748b; margin-top: 2px; }
</style>
