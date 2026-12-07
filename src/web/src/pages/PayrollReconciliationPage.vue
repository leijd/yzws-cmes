<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api, formatTime } from '../api'
import { money as formatMoney } from '../money'
import PageState from '../components/PageState.vue'
import DatePicker from '../components/DatePicker.vue'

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
const groupSettingsOpen = ref(false)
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

/* 树形表格滚动时，当前可见末级分组的上级行以覆盖层形式吸附显示（不占布局） */
const treeScrollRef = ref<HTMLElement | null>(null)
const stickyTreeRows = ref<any[]>([])
const treeHeaderHeight = ref(0)
const treeStackHeight = ref(0)
const treeTableWidth = ref(0)
const treeColWidths = ref<number[]>([])
/* 分组明细账是否吸顶显示分组（用户偏好，默认开） */
const stickyEnabled = ref(true)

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

/* 切换吸顶显示并保存偏好 */
async function onStickyToggle() {
  if (!stickyEnabled.value) {
    stickyTreeRows.value = []
    treeStackHeight.value = 0
  } else {
    void nextTick().then(() => onTreeScroll())
  }
  try {
    await api<any>('/payroll-reconciliation/group-prefs', {
      method: 'POST', body: JSON.stringify({ sticky: stickyEnabled.value }),
    })
  } catch (e) { error.value = (e as Error).message }
}

function onTreeScroll() {
  const container = treeScrollRef.value
  if (!container || !stickyEnabled.value) { stickyTreeRows.value = []; treeStackHeight.value = 0; return }
  const headerHeight = (container.querySelector('thead th') as HTMLElement | null)?.getBoundingClientRect().height || 0
  const containerRect = container.getBoundingClientRect()
  const viewportTop = container.scrollTop
  const viewportBottom = viewportTop + container.clientHeight
  const metrics = Array.from(container.querySelectorAll<HTMLElement>('tbody.tree-body tr[data-row-id]')).map(row => {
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
  if (!metrics.length) { stickyTreeRows.value = []; treeStackHeight.value = 0; return }
  const byId = new Map(metrics.map(m => [m.id, m]))
  const rootOf = (row: TreeRowMetric): TreeRowMetric => {
    let cur = row
    let guard = 0
    while (cur.depth > 0 && guard++ < 20) {
      const parent = byId.get(cur.parentId)
      if (!parent) break
      cur = parent
    }
    return cur
  }
  /* 吸附链最多 4 层祖先；用固定预算判断当前顶级，避免吸附层高度变化导致锚点来回跳 */
  const maxRowHeight = Math.max(...metrics.map(m => m.height), 32)
  /* 多加半行容差：末级只露出覆盖层底边几像素时，视为已离开当前视口 */
  const anchorThreshold = viewportTop + headerHeight + Math.min(4 * maxRowHeight + maxRowHeight / 2, Math.max(0, container.clientHeight - headerHeight - maxRowHeight / 2))
  const rowsBelow = metrics.filter(m => m.top + m.height > anchorThreshold && m.top < viewportBottom)
  if (!rowsBelow.length) { stickyTreeRows.value = []; treeStackHeight.value = 0; return }
  const activeRow = rowsBelow[0]
  const activeRoot = rootOf(activeRow)
  /* 用于约束吸附区高度的末级行：当前顶级下、仍在视口内的末级 */
  const visibleLeaves = metrics.filter(m => m.leaf && m.top + m.height > viewportTop && m.top < viewportBottom && rootOf(m).id === activeRoot.id)

  /* 吸附链：取吸附区下方第一条行所在的子组；末级从直接父组开始，分组行从自身开始 */
  let chainBottom: TreeRowMetric | undefined = activeRow.leaf ? byId.get(activeRow.parentId) : activeRow
  if (!chainBottom) chainBottom = activeRow
  const overlayHeight = treeStackHeight.value || Math.min(4 * maxRowHeight, Math.max(0, container.clientHeight - headerHeight - maxRowHeight))
  const overlayBottom = viewportTop + headerHeight + overlayHeight
  /* 下一子组尚未完全滚入吸附区时，先保留同层上一条记录；没有上一条则只保留父级链，让该子组自然显示 */
  if (chainBottom && chainBottom.top + chainBottom.height > overlayBottom) {
    const currentBottom = chainBottom
    const idx = metrics.findIndex(m => m.id === currentBottom.id)
    let prevSibling: TreeRowMetric | undefined
    for (let i = idx - 1; i >= 0; i--) {
      const prev = metrics[i]
      if (!prev.leaf && prev.depth === currentBottom.depth && prev.parentId === currentBottom.parentId) {
        prevSibling = prev
        break
      }
    }
    chainBottom = prevSibling || byId.get(currentBottom.parentId)
  }
  const chain: TreeRowMetric[] = []
  let current: TreeRowMetric | undefined = chainBottom
  let guard = 0
  while (current && guard++ < 20) {
    chain.unshift(current)
    current = byId.get(current.parentId)
  }
  if (!chain.length) { stickyTreeRows.value = []; treeStackHeight.value = 0; return }

  /* 只吸附自然位置已滚到槽位以上的行；仍在表格中可见的下一行保持自然显示 */
  const build = (ids: TreeRowMetric[]) => {
    let offset = headerHeight
    const effective: TreeRowMetric[] = []
    const ordered = [...ids].sort((a, b) => a.depth - b.depth || Number(a.id) - Number(b.id))
    for (const m of ordered) {
      if (m.top > viewportTop + offset + 1) continue
      effective.push(m)
      offset += m.height
    }
    return { effective, stickyHeight: offset - headerHeight }
  }
  const built = build(chain)
  const effective = built.effective
  let stickyHeight = built.stickyHeight

  /* 保证吸附区下方至少还有 1 行末级分组可见；优先撤掉根与直接父级之间的中间祖父级，保住直接父级 */
  if (visibleLeaves.length) {
    const leavesBelow = (bottom: number) => visibleLeaves.filter(m => m.top + m.height > bottom + 1 && m.top < viewportBottom).length
    let bottom = viewportTop + headerHeight + stickyHeight
    while (effective.length > 1 && leavesBelow(bottom) < 1 && effective.some(m => m.depth > 0)) {
      let idx = -1
      for (let i = effective.length - 2; i >= 1; i--) {
        if (effective[i].depth > 0) { idx = i; break }
      }
      if (idx < 0) {
        for (let i = effective.length - 1; i >= 0; i--) {
          if (effective[i].depth > 0) { idx = i; break }
        }
      }
      if (idx < 0) break
      effective.splice(idx, 1)
      stickyHeight = effective.reduce((s, m) => s + m.height, 0)
      bottom = viewportTop + headerHeight + stickyHeight
    }
  }

  /* 覆盖层：不占布局，列宽与主表对齐，随横向滚动 */
  const rowDataById = new Map<string, any>(groupRows.value.map(r => [r.rowId, r]))
  stickyTreeRows.value = effective
    .map(m => {
      const row = rowDataById.get(m.id)
      return row ? { ...row, __h: m.height } : null
    })
    .filter((r): r is any => !!r)
  treeHeaderHeight.value = headerHeight
  treeStackHeight.value = stickyHeight
  treeTableWidth.value = (container.querySelector('table.tree-main-table') as HTMLElement | null)?.scrollWidth || container.scrollWidth
  treeColWidths.value = Array.from(container.querySelectorAll('thead th')).map(th => (th as HTMLElement).getBoundingClientRect().width)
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
    stickyEnabled.value = res.sticky !== false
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

async function saveGroupSettings() {
  await saveLevels()
  if (!error.value) groupSettingsOpen.value = false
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
      <div class="page-title"><h2>工作与薪酬对账</h2><p class="sub">同一份计件流水，按账期或任意时间段核对 · 工资可按任意日期发放</p></div>
      <div class="head-actions">
        <input v-model="period" placeholder="账期 YYYY-MM" class="search">
        <DatePicker v-model="startDate" class="search-date" placeholder="起始日期" title="起始日期，与结束日期同时填写时按时间段查询"/>
        <DatePicker v-model="endDate" class="search-date" placeholder="结束日期" title="结束日期，与起始日期同时填写时按时间段查询"/>
        <input v-model="employeeID" placeholder="员工ID（可选）" class="search">
        <select v-model="dimension" class="filter">
          <option v-for="d in dimensions" :key="d.value" :value="d.value">{{ d.label }}</option>
        </select>
        <div class="filter-actions">
          <button type="button" class="button" @click="reloadFromStart">查询</button>
          <button type="button" class="button secondary" :disabled="exporting" @click="exportXlsx">{{ exporting ? '导出中…' : '导出 XLSX（总账+明细账）' }}</button>
        </div>
      </div>
    </header>

    <div v-if="error" class="notice error">{{ error }}</div>
    <PageState :loading="loading"/>

    <template v-if="!loading && data">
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
        <div class="view-tabs-main">
          <button type="button" :class="{ active: activeTab === 'groups' }" @click="activeTab = 'groups'">分组明细账</button>
          <button type="button" :class="{ active: activeTab === 'lines' }" @click="activeTab = 'lines'">计件明细（{{ data.lines_total }}）</button>
        </div>
        <button type="button" class="button secondary group-settings-button" @click="groupSettingsOpen = true">分组设置</button>
      </div>

      <template v-if="activeTab === 'groups'">
        <section class="panel">
          <div class="panel-header">
            <h3>分组明细账</h3>
            <div style="display:flex;align-items:center;gap:14px">
              <label class="muted sticky-toggle"><input type="checkbox" v-model="stickyEnabled" @change="onStickyToggle">吸顶显示分组</label>
            </div>
          </div>
          <div ref="treeScrollRef" class="table-wrap tree-table-wrap" @scroll.passive="onTreeScroll">
            <div
              v-if="stickyEnabled && stickyTreeRows.length"
              class="tree-sticky-overlay"
              :style="{ top: treeHeaderHeight + 'px', height: treeStackHeight + 'px', marginBottom: -treeStackHeight + 'px', width: treeTableWidth + 'px' }"
            >
              <table class="tree-sticky-table" :style="{ width: treeTableWidth + 'px' }">
                <colgroup><col v-for="(w, i) in treeColWidths" :key="i" :style="{ width: w + 'px' }"></colgroup>
                <tbody>
                  <tr v-for="r in stickyTreeRows" :key="r.rowId" :style="{ height: r.__h + 'px' }">
                    <td :style="{ paddingLeft: (12 + r.depth * 30) + 'px' }">
                      <button v-if="r.hasChildren" type="button" class="tree-toggle" @click="toggleGroup(r)">{{ r.isCollapsed ? '▸' : '▾' }}</button>
                      <span v-else class="tree-toggle tree-placeholder"></span>
                      {{ r.label }}
                    </td>
                    <td>{{ r.piecework_qty }}</td><td>{{ r.good_qty }}</td>
                    <td>{{ r.report_date || '—' }}</td><td>{{ r.inspection_date || '—' }}</td>
                    <td>{{ r.unit_price ? money(r.unit_price) : '—' }}</td><td class="money">{{ money(r.amount) }}</td>
                  </tr>
                </tbody>
              </table>
            </div>
            <table class="tree-main-table">
            <thead><tr><th>分组</th><th>计件数</th><th>合格数</th><th>报工日期</th><th>总检日期</th><th>单价</th><th>金额</th></tr></thead>
            <tbody class="tree-body"><tr
              v-for="n in groupRows"
              :key="n.path"
              :data-row-id="n.rowId"
              :data-parent-row-id="n.parentId"
              :data-leaf="n.hasChildren ? '0' : '1'"
              :data-depth="n.depth"
            >
              <td :style="{ paddingLeft: (12 + n.depth * 30) + 'px' }">
                <button v-if="n.hasChildren" type="button" class="tree-toggle" @click="toggleGroup(n)">{{ n.isCollapsed ? '▸' : '▾' }}</button>
                <span v-else class="tree-toggle tree-placeholder"></span>
                {{ n.label }}
              </td>
              <td>{{ n.piecework_qty }}</td><td>{{ n.good_qty }}</td>
              <td>{{ n.report_date || '—' }}</td><td>{{ n.inspection_date || '—' }}</td>
              <td>{{ n.unit_price ? money(n.unit_price) : '—' }}</td><td class="money">{{ money(n.amount) }}</td>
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

    <Teleport to="body">
      <div v-if="groupSettingsOpen" class="modal-backdrop" @click.self="groupSettingsOpen = false">
        <div class="modal group-settings-modal" v-drag-window="{ handle: '.modal-header' }">
          <div class="modal-header">
            <h2>分组设置</h2>
            <button type="button" class="icon-button" aria-label="关闭" @click="groupSettingsOpen = false">✕</button>
          </div>
          <div class="modal-body">
            <p class="group-settings-note">按住拖动调整顺序，保存后按人员生效</p>
            <div v-if="error" class="notice error group-settings-error">{{ error }}</div>
            <div class="level-list modal-level-list">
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
          </div>
          <div class="modal-footer">
            <button type="button" class="button secondary" @click="resetLevels">恢复默认</button>
            <button type="button" class="button" :disabled="savingLevels" @click="saveGroupSettings">{{ savingLevels ? '保存中…' : '保存分组层次' }}</button>
          </div>
        </div>
      </div>
    </Teleport>
  </div>
</template>

<style scoped>
.page { display: flex; flex-direction: column; gap: 16px; }
.page-head { display: flex; flex-direction: column; gap: 14px; }
.page-title h2 { margin: 0 0 6px; font-size: 24px; letter-spacing: -.02em; }
.page-title .sub { margin: 0; color: var(--muted); font-size: 13px; line-height: 1.6; }
.page-head .head-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; padding: 10px 12px; border: 1px solid rgba(227,236,251,.95); border-radius: 14px; background: rgba(255,255,255,.72); box-shadow: 0 6px 20px rgba(23,37,95,.05); }
.page-head .head-actions .search,
.page-head .head-actions .filter { height: 36px; border: 1px solid #d9e2ec; border-radius: 8px; background: #fff; color: var(--ink); padding: 0 10px; font-size: 13px; outline: none; }
.page-head .head-actions .search { flex: 1 1 130px; max-width: 160px; }
.page-head .head-actions .search-date { flex: 1 1 150px; max-width: 170px; min-width: 0; }
.page-head .head-actions .search-date :deep(input) { width: 100%; height: 36px; border: 1px solid #d9e2ec; border-radius: 8px; background: #fff; color: var(--ink); padding: 0 10px; font-size: 13px; outline: none; }
.page-head .head-actions .search-date :deep(input:focus) { border-color: #93c5fd; box-shadow: 0 0 0 3px rgba(37,99,235,.1); }
.page-head .head-actions .filter { flex: 0 0 104px; }
.page-head .head-actions .search:focus,
.page-head .head-actions .filter:focus { border-color: #93c5fd; box-shadow: 0 0 0 3px rgba(37,99,235,.1); }
.page-head .head-actions .filter-actions { display: flex; align-items: center; gap: 10px; margin-left: auto; }
.page-head .head-actions .button { height: 36px; padding: 0 14px; }
.kpi-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 12px; }
.kpi { display: flex; flex-direction: column; gap: 6px; min-width: 0; padding: 13px 15px; border: 1px solid #e3ecfb; border-radius: 12px; background: rgba(255,255,255,.78); box-shadow: 0 6px 18px rgba(23,37,95,.04); }
.kpi span { color: var(--muted); font-size: 12px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.kpi b { color: var(--ink); font-size: 18px; line-height: 1.25; font-variant-numeric: tabular-nums; overflow-wrap: anywhere; }
.kpi b.warn { color: #d92d20; }
.level-list { display: flex; flex-wrap: wrap; gap: 10px; }
.page > .notice { margin-bottom: 0; line-height: 1.7; }
.page .view-tabs { margin: 0; }
.view-tabs { display: flex; align-items: stretch; gap: 8px; margin: 16px 0 12px; border-bottom: 1px solid var(--border, #d9e2ec); }
.view-tabs-main { display: flex; gap: 8px; }
.view-tabs-main button { border: 0; background: transparent; padding: 10px 18px; cursor: pointer; color: #64748b; font-weight: 600; }
.view-tabs-main button.active { color: #1d4ed8; border-bottom: 2px solid #1d4ed8; }
.group-settings-button { margin-left: auto; align-self: center; height: 32px; padding: 0 12px; font-size: 13px; }
.group-settings-modal { width: min(560px, 100%); }
.group-settings-note { margin: 0 0 12px; color: var(--muted); font-size: 13px; line-height: 1.6; }
.group-settings-error { margin-bottom: 12px; }
.modal-level-list { flex-direction: column; flex-wrap: nowrap; padding: 0; }
.modal-level-list .level-chip { width: 100%; padding: 8px 12px; }
.level-chip { display: flex; align-items: center; gap: 6px; border: 1px solid #d9e2ec; border-radius: 6px; padding: 6px 10px; cursor: grab; user-select: none; background: #fff; }
.level-chip:active { cursor: grabbing; }
.level-chip.dragging { opacity: .45; }
.level-chip.drag-over { border-color: #1d4ed8; background: #eff6ff; }
.drag-handle { color: #94a3b8; letter-spacing: -2px; }
.tree-toggle { display: inline-block; width: 18px; border: 0; background: transparent; color: #2563eb; cursor: pointer; font-size: 13px; padding: 0; }
.sticky-toggle { display: flex; align-items: center; gap: 4px; cursor: pointer; font-size: 13px; }
.sticky-toggle input { cursor: pointer; }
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
.tree-table-wrap tbody.tree-body td:first-child,
.tree-table-wrap thead th:first-child { position: sticky; left: 0; }
.tree-table-wrap tbody.tree-body td:first-child { z-index: 3; background: #fff; }
.tree-table-wrap tbody.tree-body tr:hover td:first-child { background: #f9fbff; }
/* 祖先分组吸顶覆盖层：不占布局，列宽与主表对齐，随横向滚动 */
.tree-sticky-overlay { position: sticky; z-index: 5; overflow: hidden; background: #fff; }
.tree-sticky-table { table-layout: fixed; }
.tree-sticky-table td { background: #fff; box-shadow: inset 0 -1px #eef2f7; }
@media (max-width: 960px) {
  .kpi-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 760px) {
  .page-title h2 { font-size: 21px; }
  .page-head .head-actions { padding: 10px; }
  .page-head .head-actions .search,
  .page-head .head-actions .search-date,
  .page-head .head-actions .filter { flex: 1 1 calc(50% - 5px); max-width: none; }
  .page-head .head-actions .filter-actions { flex: 1 1 100%; margin-left: 0; }
  .page-head .head-actions .filter-actions .button { flex: 1 1 0; }
  .level-list { gap: 8px; }
  .group-settings-button { height: 30px; padding: 0 10px; }
  .group-settings-modal .modal-footer .button { flex: 1 1 0; }
}
</style>
