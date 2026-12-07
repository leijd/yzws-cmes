<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api, formatTime } from '../api'
import { money as formatMoney } from '../money'
import PageState from '../components/PageState.vue'

type ColumnDef = { key: string; label: string; fixed: boolean }

const period = ref(new Date().toISOString().slice(0, 7))
const startDate = ref('')
const endDate = ref('')
const employeeID = ref('')
const dimension = ref('month')
const data = ref<any>(null)
const loading = ref(false)
/* 翻页只刷新表格，不隐藏整页内容 */
const tableLoading = ref(false)
const exporting = ref(false)
const savingLevels = ref(false)
const error = ref('')
const levels = ref<string[]>([])
const levelLabels = ref<Record<string, string>>({})
const availableLevels = ref<string[]>([])

/* 两个视图：分组明细账 / 计件明细 */
const activeTab = ref<'groups' | 'lines'>('groups')
/* 分组树折叠状态（按节点路径保存） */
const collapsedGroups = ref<Record<string, boolean>>({})
/* 分组层次鼠标拖动排序 */
const draggingLevelIndex = ref<number | null>(null)
const dragOverLevelIndex = ref<number | null>(null)
/* 计件明细列配置 */
const allColumns = ref<ColumnDef[]>([])
const columnOrder = ref<string[]>([])
const hiddenColumns = ref<string[]>([])
const columnPanelOpen = ref(false)
const savingColumns = ref(false)
/* 计件明细分页 */
const page = ref(1)
const pageSize = ref(50)

const dimensions = [
  { value: 'month', label: '按账期' },
  { value: 'product', label: '按款号' },
  { value: 'project', label: '按订单/项目' },
  { value: 'work_order', label: '按工单' },
  { value: 'cutting_bed', label: '按裁床单/床次' },
]

function filterParams(): Record<string, string> {
  const filter: Record<string, string> = { dimension: dimension.value }
  if (startDate.value && endDate.value) {
    filter.start_date = startDate.value
    filter.end_date = endDate.value
  } else {
    filter.period = period.value
  }
  if (employeeID.value.trim()) filter.employee_id = employeeID.value.trim()
  if (levels.value.length) filter.group_levels = levels.value.join(',')
  return filter
}

const groupRows = computed(() => {
  const out: any[] = []
  const ids = new Map<string, string>()
  const walk = (nodes: any[], parentPath: string, depth: number) => {
    for (const node of nodes || []) {
      const path = parentPath ? `${parentPath}\u0000${node.key}` : String(node.key)
      const rowId = String(out.length)
      const parentId = ids.get(parentPath) || ''
      const hasChildren = !!node.children?.length
      const isCollapsed = !!collapsedGroups.value[path]
      out.push({ ...node, path, rowId, parentId, depth, hasChildren, isCollapsed })
      ids.set(path, rowId)
      if (hasChildren && !isCollapsed) walk(node.children, path, depth + 1)
    }
  }
  walk(data.value?.tree || [], '', 0)
  return out
})

/* 树形表格滚动时，当前可见末级分组的上级行保持吸附显示 */
const treeScrollRef = ref<HTMLElement | null>(null)
const stickyTreeRows = ref<Record<string, number>>({})

type TreeRowMetric = {
  id: string
  parentId: string
  leaf: boolean
  depth: number
  top: number
  height: number
}

function toggleGroup(row: any) {
  collapsedGroups.value[row.path] = !collapsedGroups.value[row.path]
  void nextTick().then(() => onTreeScroll())
}

function onTreeScroll() {
  const container = treeScrollRef.value
  if (!container) { stickyTreeRows.value = {}; return }
  const headerHeight = (container.querySelector('thead th') as HTMLElement | null)?.getBoundingClientRect().height || 0
  const containerRect = container.getBoundingClientRect()
  const viewportTop = container.scrollTop
  const viewportBottom = viewportTop + container.clientHeight
  const metrics = Array.from(container.querySelectorAll<HTMLElement>('tbody tr[data-row-id]')).map(row => {
    const rect = row.getBoundingClientRect()
    return {
      id: row.dataset.rowId || '',
      parentId: row.dataset.parentRowId || '',
      leaf: row.dataset.leaf === '1',
      depth: Number(row.dataset.depth || 0),
      top: rect.top - containerRect.top + container.scrollTop,
      height: rect.height || 32,
    }
  })
  if (!metrics.length) { stickyTreeRows.value = {}; return }
  const byId = new Map(metrics.map(m => [m.id, m]))
  const leaves = metrics.filter(m => m.leaf && m.top + m.height > viewportTop + headerHeight && m.top < viewportBottom)
  if (!leaves.length) { stickyTreeRows.value = {}; return }

  /* 顶级父分组一直吸顶，直到其末级子孙完全离开视口；中间层级按剩余空间保留 */
  const maxLeafHeight = Math.max(...leaves.map(m => m.height))
  const maxStickyHeight = Math.max(0, container.clientHeight - headerHeight - maxLeafHeight)
  const ancestors = new Map<string, TreeRowMetric>()
  for (const leaf of leaves) {
    let current = byId.get(leaf.parentId)
    let guard = 0
    while (current && guard++ < 20) {
      ancestors.set(current.id, current)
      current = byId.get(current.parentId)
    }
  }
  const allAncestors = [...ancestors.values()]
  /* 顶级父分组始终吸顶；直接父分组滚出表头或已处于吸顶状态时也要保持 */
  const forced = new Map<string, TreeRowMetric>()
  for (const m of allAncestors) {
    if (m.depth === 0) forced.set(m.id, m)
  }
  let forcedCovered = viewportTop + headerHeight
  for (const m of forced.values()) forcedCovered += m.height
  for (const leaf of leaves) {
    const parent = byId.get(leaf.parentId)
    if (!parent || forced.has(parent.id)) continue
    if (parent.top <= forcedCovered + 1 || stickyTreeRows.value[parent.id] !== undefined) {
      forced.set(parent.id, parent)
      forcedCovered += parent.height
    }
  }
  const forcedIds = new Set(forced.keys())
  const candidates = allAncestors.filter(m => !forcedIds.has(m.id))
    .sort((a, b) => b.depth - a.depth || Number(a.id) - Number(b.id))
  const evaluate = (ids: Set<string>) => {
    let offset = headerHeight
    const effective: Array<TreeRowMetric & { stickyTop: number }> = []
    const ordered = [...ids].map(id => byId.get(id)).filter((m): m is TreeRowMetric => !!m)
      .sort((a, b) => a.depth - b.depth || Number(a.id) - Number(b.id))
    for (const m of ordered) {
      effective.push({ ...m, stickyTop: offset })
      offset += m.height
    }
    const coveredBottom = viewportTop + offset
    const visibleLeaves = leaves.filter(m => m.top >= coveredBottom - 1 && m.top < viewportBottom).length
    return { effective, stickyHeight: offset - headerHeight, visibleLeaves }
  }
  const fits = (res: ReturnType<typeof evaluate>) => res.stickyHeight <= maxStickyHeight + 1 && res.visibleLeaves >= 1

  const selected = new Set(forcedIds)
  let result = evaluate(selected)
  for (const candidate of candidates) {
    const trial = new Set(selected)
    trial.add(candidate.id)
    const next = evaluate(trial)
    if (fits(next)) { selected.add(candidate.id); result = next }
  }
  const sticky = result.effective
  stickyTreeRows.value = sticky.reduce<Record<string, number>>((acc, m) => {
    acc[m.id] = m.stickyTop
    return acc
  }, {})
}

function stickyRowStyle(row: any): Record<string, string> {
  const top = stickyTreeRows.value[row.rowId]
  return top === undefined ? {} : { top: `${top}px` }
}

const fixedColumnCount = computed(() => allColumns.value.filter(c => c.fixed).length)
const visibleColumns = computed(() => columnOrder.value.filter(key => !hiddenColumns.value.includes(key)))
const totalPages = computed(() => Math.max(1, Math.ceil(Number(data.value?.lines_total || 0) / pageSize.value)))

function columnLabel(key: string): string {
  return allColumns.value.find(c => c.key === key)?.label || key
}
function isFixedColumn(key: string): boolean {
  return !!allColumns.value.find(c => c.key === key)?.fixed
}
function toggleColumn(key: string, event: Event) {
  if (isFixedColumn(key)) return
  const checked = (event.target as HTMLInputElement).checked
  hiddenColumns.value = checked
    ? hiddenColumns.value.filter(k => k !== key)
    : [...new Set([...hiddenColumns.value, key])]
}
function moveColumn(index: number, delta: number) {
  const target = index + delta
  if (index < fixedColumnCount.value || target < fixedColumnCount.value || target < 0 || target >= columnOrder.value.length) return
  const next = [...columnOrder.value]
  const [item] = next.splice(index, 1)
  next.splice(target, 0, item)
  columnOrder.value = next
}

async function loadPrefs() {
  error.value = ''
  try {
    const res = await api<any>('/payroll-reconciliation/group-prefs')
    levels.value = res.levels || []
    levelLabels.value = res.labels || {}
    availableLevels.value = res.available || []
  } catch (e) { error.value = (e as Error).message }
  try {
    const res = await api<any>('/payroll-reconciliation/column-prefs')
    allColumns.value = res.all || []
    columnOrder.value = res.columns || allColumns.value.map(c => c.key)
    hiddenColumns.value = res.hidden || []
  } catch (e) { error.value = (e as Error).message }
}

async function load(quiet = false) {
  const scrollY = quiet && typeof window !== 'undefined' ? window.scrollY : 0
  if (quiet) tableLoading.value = true; else loading.value = true
  error.value = ''
  try {
    const query = new URLSearchParams({
      ...filterParams(),
      page: String(page.value),
      page_size: String(pageSize.value),
    })
    data.value = await api<any>(`/payroll-reconciliation?${query.toString()}`)
    if (!quiet) collapsedGroups.value = {}
  } catch (e) {
    error.value = (e as Error).message
    if (!quiet) data.value = null
  } finally {
    if (quiet) {
      tableLoading.value = false
      /* 表格重绘后还原滚动位置，避免翻页时页面跳动 */
      await nextTick()
      if (typeof window !== 'undefined') window.scrollTo({ top: scrollY })
    } else {
      loading.value = false
      await nextTick()
    }
    onTreeScroll()
  }
}

function reloadFromStart() {
  page.value = 1
  void load()
}
function goPage(target: number) {
  page.value = Math.min(Math.max(1, target), totalPages.value)
  void load(true)
}
function onPageSizeChange() {
  page.value = 1
  void load(true)
}

onMounted(async () => {
  window.addEventListener('resize', onTreeScroll)
  await loadPrefs()
  await load()
})
onBeforeUnmount(() => { window.removeEventListener('resize', onTreeScroll) })
watch(activeTab, () => { void nextTick().then(() => onTreeScroll()) })

function onLevelDragStart(index: number) {
  draggingLevelIndex.value = index
}
function onLevelDragOver(index: number) {
  dragOverLevelIndex.value = index
}
function onLevelDrop(index: number) {
  const from = draggingLevelIndex.value
  if (from === null || from === index) return
  const next = [...levels.value]
  const [item] = next.splice(from, 1)
  next.splice(index, 0, item)
  levels.value = next
  draggingLevelIndex.value = null
  dragOverLevelIndex.value = null
}
function onLevelDragEnd() {
  draggingLevelIndex.value = null
  dragOverLevelIndex.value = null
}

async function saveLevels() {
  savingLevels.value = true; error.value = ''
  try {
    const res = await api<any>('/payroll-reconciliation/group-prefs', {
      method: 'POST', body: JSON.stringify({ levels: levels.value }),
    })
    levels.value = res.levels || levels.value
    page.value = 1
    await load()
  } catch (e) { error.value = (e as Error).message } finally { savingLevels.value = false }
}

function resetLevels() {
  levels.value = [...availableLevels.value]
  saveLevels()
}

async function saveColumns() {
  savingColumns.value = true; error.value = ''
  try {
    const res = await api<any>('/payroll-reconciliation/column-prefs', {
      method: 'POST', body: JSON.stringify({ columns: columnOrder.value, hidden: hiddenColumns.value }),
    })
    columnOrder.value = res.columns || columnOrder.value
    hiddenColumns.value = res.hidden || hiddenColumns.value
    columnPanelOpen.value = false
  } catch (e) { error.value = (e as Error).message } finally { savingColumns.value = false }
}

function resetColumns() {
  columnOrder.value = allColumns.value.map(c => c.key)
  hiddenColumns.value = []
  saveColumns()
}

function money(value: unknown): string {
  return formatMoney(value)
}

function dateOnly(value: unknown): string {
  const n = Number(value || 0)
  return n ? formatTime(n).slice(0, 10) : '—'
}

function entryKindText(kind: string): string {
  if (kind === 'confirmed') return '确认计件'
  if (kind === 'reversal') return '冲销'
  return kind || '—'
}

async function exportXlsx() {
  exporting.value = true; error.value = ''
  try {
    const job = await api<any>('/export-jobs', {
      method: 'POST',
      body: JSON.stringify({ job_type: 'wage_reconciliation', format: 'xlsx', filter_snapshot: filterParams() }),
    })
    const response = await fetch(`/api/v1/export-jobs/${job.id}/content`, {
      headers: { Authorization: `Bearer ${localStorage.getItem('clothp_access_token')}` },
    })
    if (!response.ok) throw new Error('下载失败')
    const blob = await response.blob()
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    const label = startDate.value && endDate.value ? `${startDate.value}_${endDate.value}` : period.value
    link.download = `工资对账-${label}.xlsx`
    link.click()
    URL.revokeObjectURL(url)
  } catch (e) { error.value = (e as Error).message } finally { exporting.value = false }
}
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div><h2>工作与薪酬对账</h2><p class="sub">同一份计件流水，按账期或任意时间段核对 · 工资可按任意日期发放</p></div>
      <div class="head-actions">
        <input v-model="period" placeholder="账期 YYYY-MM" class="search">
        <input v-model="startDate" type="date" class="search" title="起始日期，与结束日期同时填写时按时间段查询">
        <input v-model="endDate" type="date" class="search" title="结束日期，与起始日期同时填写时按时间段查询">
        <input v-model="employeeID" placeholder="员工ID（可选）" class="search">
        <select v-model="dimension" class="filter">
          <option v-for="d in dimensions" :key="d.value" :value="d.value">{{ d.label }}</option>
        </select>
        <button type="button" class="btn-primary" @click="reloadFromStart">查询</button>
        <button type="button" class="button secondary" :disabled="exporting" @click="exportXlsx">{{ exporting ? '导出中…' : '导出 XLSX（总账+明细账）' }}</button>
      </div>
    </header>

    <div v-if="error" class="notice error">{{ error }}</div>
    <PageState :loading="loading"/>

    <template v-if="!loading && data">
      <section class="panel">
        <div class="panel-header"><h3>明细账分组层次</h3><span class="muted">按住拖动调整顺序，保存后按人员生效</span></div>
        <div style="display:flex;flex-wrap:wrap;gap:8px;padding:12px 16px">
          <div
            v-for="(lv, i) in levels"
            :key="lv"
            class="level-chip"
            :class="{ dragging: draggingLevelIndex === i, 'drag-over': dragOverLevelIndex === i && draggingLevelIndex !== i }"
            draggable="true"
            @dragstart="onLevelDragStart(i)"
            @dragover.prevent="onLevelDragOver(i)"
            @drop.prevent="onLevelDrop(i)"
            @dragend="onLevelDragEnd"
          >
            <span class="drag-handle" title="按住拖动">⋮⋮</span>
            <span class="muted">{{ i + 1 }}</span><b>{{ levelLabels[lv] || lv }}</b>
          </div>
        </div>
        <div class="form-actions" style="padding:0 16px 12px">
          <button type="button" class="button secondary" @click="resetLevels">恢复默认</button>
          <button type="button" class="button" :disabled="savingLevels" @click="saveLevels">{{ savingLevels ? '保存中…' : '保存分组层次' }}</button>
        </div>
      </section>

      <div class="kpi-grid">
        <div class="kpi"><span>计件流水合计</span><b>{{ money(data.summary.piecework_amount) }}</b></div>
        <div class="kpi"><span>工资单计件项</span><b>{{ money(data.summary.sheet_piecework_amount) }}</b></div>
        <div class="kpi"><span>差额</span><b :class="{ warn: Number(data.summary.difference) !== 0 }">{{ money(data.summary.difference) }}</b></div>
        <div class="kpi"><span>应发</span><b>{{ money(data.summary.gross_amount) }}</b></div>
        <div class="kpi"><span>实发</span><b>{{ money(data.summary.net_amount) }}</b></div>
        <div class="kpi"><span>{{ data.mode.range ? '区间发放' : '已发 / 有效付款' }}</span><b>{{ money(data.summary.paid_amount) }} / {{ money(data.summary.effective_paid_amount) }}</b></div>
        <div class="kpi"><span>{{ data.mode.range ? '累计未发' : '未发' }}</span><b>{{ money(data.summary.outstanding_amount) }}</b></div>
        <div class="kpi"><span>付款冲正</span><b>{{ money(data.summary.payment_reversal_amount) }}</b></div>
        <template v-if="data.mode.range">
          <div class="kpi"><span>累计计件</span><b>{{ money(data.summary.cumulative_earned_amount) }}</b></div>
          <div class="kpi"><span>累计付款</span><b>{{ money(data.summary.cumulative_paid_amount) }}</b></div>
        </template>
      </div>

      <div class="notice">
        勾稽口径：{{ data.summary.formula.piecework }}；{{ data.summary.formula.gross_amount }}；{{ data.summary.formula.net_amount }}；{{ data.summary.formula.outstanding }}。
      </div>

      <div class="view-tabs">
        <button type="button" :class="{ active: activeTab === 'groups' }" @click="activeTab = 'groups'">分组明细账</button>
        <button type="button" :class="{ active: activeTab === 'lines' }" @click="activeTab = 'lines'">计件明细（{{ data.lines_total }}）</button>
      </div>

      <template v-if="activeTab === 'groups'">
        <section class="panel">
          <div class="panel-header"><h3>口径分组小计</h3><span class="muted">{{ dimensions.find(d => d.value === data.dimension)?.label }}</span></div>
          <div class="table-wrap"><table>
            <thead><tr><th>分组</th><th>人数</th><th>计件数</th><th>完成数</th><th>合格数</th><th>次品数</th><th>金额</th></tr></thead>
            <tbody><tr v-for="g in data.groups" :key="g.key">
              <td>{{ g.label }}</td><td>{{ g.employee_count }}</td><td>{{ g.piecework_qty }}</td>
              <td>{{ g.completed_qty }}</td><td>{{ g.good_qty }}</td><td>{{ g.defect_qty }}</td>
              <td class="money">{{ money(g.amount) }}</td>
            </tr></tbody>
          </table></div>
          <PageState :empty="!data.groups.length"/>
        </section>

        <section class="panel">
          <div class="panel-header"><h3>分组明细账</h3><span class="muted">按当前分组层次展开 · 点击分组可折叠 / 展开下一层</span></div>
          <div ref="treeScrollRef" class="table-wrap tree-table-wrap" @scroll.passive="onTreeScroll"><table>
            <thead><tr><th>分组</th><th>计件数</th><th>合格数</th><th>报工日期</th><th>总检日期</th><th>单价</th><th>金额</th></tr></thead>
            <tbody><tr
              v-for="n in groupRows"
              :key="n.path"
              :data-row-id="n.rowId"
              :data-parent-row-id="n.parentId"
              :data-leaf="n.hasChildren ? '0' : '1'"
              :data-depth="n.depth"
              :data-sticky="stickyTreeRows[n.rowId] !== undefined ? '1' : undefined"
            >
              <td :style="{ paddingLeft: (12 + n.depth * 30) + 'px', ...stickyRowStyle(n) }">
                <button v-if="n.hasChildren" type="button" class="tree-toggle" @click="toggleGroup(n)">{{ n.isCollapsed ? '▸' : '▾' }}</button>
                <span v-else class="tree-toggle tree-placeholder"></span>
                {{ n.label }}
              </td>
              <td :style="stickyRowStyle(n)">{{ n.piecework_qty }}</td><td :style="stickyRowStyle(n)">{{ n.good_qty }}</td>
              <td :style="stickyRowStyle(n)">{{ n.report_date || '—' }}</td><td :style="stickyRowStyle(n)">{{ n.inspection_date || '—' }}</td>
              <td :style="stickyRowStyle(n)">{{ n.unit_price ? money(n.unit_price) : '—' }}</td><td class="money" :style="stickyRowStyle(n)">{{ money(n.amount) }}</td>
            </tr></tbody>
          </table></div>
          <PageState :empty="!groupRows.length"/>
        </section>
      </template>

      <section v-else class="panel">
        <div class="panel-header">
          <h3>计件明细（{{ data.lines_total }}）</h3>
          <div class="head-actions">
            <button type="button" class="button secondary" @click="columnPanelOpen = !columnPanelOpen">列设置</button>
            <span class="muted">共 {{ data.lines_total }} 条 · 当前第 {{ page }} / {{ totalPages }} 页</span>
          </div>
        </div>

        <div v-if="columnPanelOpen" class="column-panel">
          <div class="column-panel-title">
            <b>显示列与顺序</b>
            <span class="muted">固定必显列不可隐藏或调整；其余可勾选显示、用 ↑↓ 调整顺序</span>
          </div>
          <div class="column-list">
            <div v-for="(key, i) in columnOrder" :key="key" class="column-item">
              <input type="checkbox" :checked="!hiddenColumns.includes(key)" :disabled="isFixedColumn(key)" @change="toggleColumn(key, $event)">
              <span>{{ columnLabel(key) }}</span>
              <b v-if="isFixedColumn(key)" class="muted">固定</b>
              <button type="button" class="button link" :disabled="i <= fixedColumnCount" @click="moveColumn(i, -1)">↑</button>
              <button type="button" class="button link" :disabled="i < fixedColumnCount || i === columnOrder.length - 1" @click="moveColumn(i, 1)">↓</button>
            </div>
          </div>
          <div class="form-actions">
            <button type="button" class="button secondary" @click="resetColumns">恢复默认</button>
            <button type="button" class="button" :disabled="savingColumns" @click="saveColumns">{{ savingColumns ? '保存中…' : '保存列设置' }}</button>
          </div>
        </div>

        <div class="table-wrap" :class="{ 'table-muted': tableLoading }"><table>
          <thead><tr><th v-for="key in visibleColumns" :key="key" :class="{ wrap: key === 'work_order_id' }" :title="key === 'entry_kind' ? '计件流水类型：确认计件 / 冲销' : undefined">{{ columnLabel(key) }}</th></tr></thead>
          <tbody><tr v-for="l in data.lines" :key="l.entry_id">
            <td v-for="key in visibleColumns" :key="key" :class="{ money: key === 'unit_price' || key === 'amount', wrap: key === 'work_order_id', mono: key === 'report_id' }">
              <template v-if="key === 'employee'">{{ l.employee_name }}</template>
              <template v-else-if="key === 'process'">{{ l.process_name || '—' }}</template>
              <template v-else-if="key === 'product_code'">{{ l.product_code || '未归属' }}</template>
              <template v-else-if="key === 'product_name'">{{ l.product_name || '—' }}</template>
              <template v-else-if="key === 'order_no'">{{ l.order_no || '未归属' }}</template>
              <template v-else-if="key === 'work_order_id'">{{ l.work_order_id || '未归属' }}</template>
              <template v-else-if="key === 'cutting_bundle'">{{ l.cutting_no || '未归属' }}/{{ l.bed_no || '—' }}</template>
              <template v-else-if="key === 'bundle_no'">{{ l.bundle_no || '—' }}</template>
              <template v-else-if="key === 'occurred_at'">{{ l.occurred_at ? formatTime(l.occurred_at) : '—' }}</template>
              <template v-else-if="key === 'inspection_date'">{{ dateOnly(l.inspection_date) }}</template>
              <template v-else-if="key === 'reviewed_at'">{{ l.reviewed_at ? formatTime(l.reviewed_at) : '—' }}</template>
              <template v-else-if="key === 'payroll_period'">{{ l.payroll_period }}</template>
              <template v-else-if="key === 'quantities'">{{ l.completed_qty }} / {{ l.good_qty }} / {{ l.defect_qty }}</template>
              <template v-else-if="key === 'piecework_qty'">{{ l.piecework_qty }}</template>
              <template v-else-if="key === 'unit_price'">{{ money(l.unit_price) }}</template>
              <template v-else-if="key === 'amount'">{{ money(l.amount) }}</template>
              <template v-else-if="key === 'entry_kind'">{{ entryKindText(l.entry_kind) }}</template>
              <template v-else-if="key === 'settlement_status'">{{ l.settlement_status }}</template>
              <template v-else-if="key === 'report_id'">{{ l.report_id }}</template>
            </td>
          </tr></tbody>
        </table></div>
        <PageState :empty="!data.lines.length"/>

        <div class="pager">
          <span>每页</span>
          <select v-model.number="pageSize" @change="onPageSizeChange">
            <option v-for="size in [10, 20, 50, 100, 200, 500]" :key="size" :value="size">{{ size }}</option>
          </select>
          <span>条 · 共 {{ data.lines_total }} 条</span>
          <button type="button" class="button secondary" :disabled="page <= 1" @click="goPage(page - 1)">上一页</button>
          <span>{{ page }} / {{ totalPages }}</span>
          <button type="button" class="button secondary" :disabled="page >= totalPages" @click="goPage(page + 1)">下一页</button>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.view-tabs { display: flex; gap: 8px; margin: 16px 0 12px; border-bottom: 1px solid var(--border, #d9e2ec); }
.view-tabs button { border: 0; background: transparent; padding: 10px 18px; cursor: pointer; color: #64748b; font-weight: 600; }
.view-tabs button.active { color: #1d4ed8; border-bottom: 2px solid #1d4ed8; }
.level-chip { display: flex; align-items: center; gap: 6px; border: 1px solid #d9e2ec; border-radius: 6px; padding: 6px 10px; cursor: grab; user-select: none; background: #fff; }
.level-chip:active { cursor: grabbing; }
.level-chip.dragging { opacity: .45; }
.level-chip.drag-over { border-color: #1d4ed8; background: #eff6ff; }
.drag-handle { color: #94a3b8; letter-spacing: -2px; }
.tree-toggle { display: inline-block; width: 18px; border: 0; background: transparent; color: #2563eb; cursor: pointer; font-size: 13px; padding: 0; }
.tree-placeholder { cursor: default; }
.wrap { white-space: normal; word-break: break-all; min-width: 220px; }
.column-panel { margin: 0 16px 12px; padding: 12px; border: 1px solid #d9e2ec; border-radius: 8px; background: #f8fafc; }
.column-panel-title { display: flex; gap: 12px; align-items: baseline; margin-bottom: 10px; }
.column-list { display: grid; grid-template-columns: repeat(auto-fill, minmax(220px, 1fr)); gap: 6px 16px; }
.column-item { display: flex; align-items: center; gap: 6px; }
.column-item .button.link { padding: 0 4px; }
.pager { display: flex; align-items: center; gap: 10px; justify-content: flex-end; padding: 12px 16px; }
.pager select { padding: 4px 8px; }
.table-muted { opacity: .6; transition: opacity .15s; }
/* 树形表格：表头与分组列在双向滚动时保持可见 */
.tree-table-wrap { max-height: 58vh; scrollbar-gutter: stable; }
.tree-table-wrap thead th { position: sticky; top: 0; z-index: 4; background: #eaf3ff; }
.tree-table-wrap thead th:first-child { z-index: 6; }
.tree-table-wrap tbody td:first-child,
.tree-table-wrap thead th:first-child { position: sticky; left: 0; }
.tree-table-wrap tbody td:first-child { z-index: 3; background: #fff; }
.tree-table-wrap tbody tr:hover td:first-child { background: #f9fbff; }
.tree-table-wrap tbody tr[data-sticky='1'] td { position: sticky; z-index: 3; background: #f8fbff; box-shadow: inset 0 -1px #dbeafe; }
.tree-table-wrap tbody tr[data-sticky='1'] td:first-child { position: sticky; left: 0; z-index: 5; }
.tree-table-wrap tbody tr[data-sticky='1']:hover td,
.tree-table-wrap tbody tr[data-sticky='1']:hover td:first-child { background: #eff6ff; }
</style>
