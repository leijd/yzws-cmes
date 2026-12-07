<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, command, formatTime, statusText } from '../api'
import { usePermissions } from '../permissions'
import ModalDialog from '../components/ModalDialog.vue'
import PageState from '../components/PageState.vue'
import EvidenceCapture from '../components/EvidenceCapture.vue'

const { has } = usePermissions()
const route = useRoute()
const router = useRouter()
const canApprove = computed(() => has('review:approve'))
const canCorrect = computed(() => has('review:correct'))
const canReverse = computed(() => has('report:reverse'))
const filteredReports = computed(() => {
  const keyword = reportKeyword.value.trim().toLowerCase()
  return reports.value.filter(item => {
    if (reportStatus.value && item.review_status !== reportStatus.value) return false
    if (!keyword) return true
    return [item.id, item.employee_name, item.process_name, item.cutting_no, item.bundle_no, item.style_no, item.product_code, item.product_name, item.spec, item.color, item.part_name].some(value => String(value || '').toLowerCase().includes(keyword))
  })
})
const reportColumnDefs = [
  { key: 'cutting_no', label: '裁床单号' },
  { key: 'bundle_no', label: '扎号' },
  { key: 'product', label: '款号/产品名称' },
  { key: 'spec_color', label: '规格/颜色' },
  { key: 'unit_price', label: '工价' },
  { key: 'amount', label: '计件金额' },
] as const
const visibleReportColumns = reactive<Record<string, boolean>>(Object.fromEntries(reportColumnDefs.map(col => [col.key, true])))
const reportColumnPanel = ref(false)
const optionalReportColumns = computed(() => reportColumnDefs.filter(col => visibleReportColumns[col.key]))
const tab = ref<'pending' | 'all' | 'create'>(route.query.tab === 'report' ? 'all' : route.query.tab === 'create' ? 'create' : 'pending')
const reports = ref<any[]>([])
const reportKeyword = ref('')
const reportStatus = ref('')
const loading = ref(false)
const error = ref('')
const notice = ref('')
const current = ref<any>(null)
const saving = ref(false)
const correction = reactive({ employee_id: '', good_qty: 0, defect_qty: 0, unit_price: '', actual_work_seconds: null as number | null, reason: '' })
async function load() {
  if (tab.value === 'create') return
  loading.value = true; error.value = ''
  try { reports.value = (await api<{ items: any[] }>(tab.value === 'pending' ? '/report-reviews' : '/work-reports')).items } catch (e) { error.value = (e as Error).message } finally { loading.value = false }
  selectedIds.value = selectedIds.value.filter(id => reports.value.some(item => item.id === id && item.review_status === 'pending'))
}
/* 页头刷新：发起报工 Tab 下重新拉取当前扎的工序上下文，其他 Tab 刷新报工列表 */
async function refreshPage() {
  if (tab.value === 'create') {
    if (!ctx.value) { createNotice.value = '请先解析菲票或选择扎号后再刷新'; return }
    await refreshCreateContext()
    return
  }
  await load()
}
function changeTab(value: typeof tab.value) {
  tab.value = value
  const tabQuery = value === 'all' ? 'report' : value === 'create' ? 'create' : 'review'
  if (route.query.tab !== tabQuery) void router.replace({ path: route.path, query: { ...route.query, tab: tabQuery } })
  load()
}
watch(() => route.query.tab, value => {
  const next = value === 'report' ? 'all' : value === 'create' ? 'create' : 'pending'
  if (next !== tab.value) { tab.value = next; void load() }
})
async function approve(item: any) {
  if (!window.confirm(`确认通过 ${item.employee_name} 的报工（${item.process_name}，良品 ${item.good_qty}）？\n通过后计入有效产量与计件工资，流程流转到下一步节点。`)) return
  error.value = ''
  try { await api(`/report-reviews/${item.id}/approve`, { method: 'POST', body: JSON.stringify({ version: 0, reason: '' }) }); notice.value = '报工已审批，有效产量和计件工资已更新'; await load() } catch (e) { error.value = (e as Error).message }
}
/* ---- 批量审批：多选待审批报工一次通过；可审批口径与单行“通过”按钮一致 ---- */
const selectedIds = ref<string[]>([])
const batchSaving = ref(false)
const reviewableReports = computed(() => filteredReports.value.filter(item => item.review_status === 'pending' && (item.can_review || canApprove.value)))
const allReviewableSelected = computed(() => reviewableReports.value.length > 0 && reviewableReports.value.every(item => selectedIds.value.includes(item.id)))
function toggleSelectAll(checked: boolean) {
  selectedIds.value = checked ? reviewableReports.value.map(item => item.id) : []
}
function toggleSelect(id: string, checked: boolean) {
  if (checked && !selectedIds.value.includes(id)) selectedIds.value.push(id)
  if (!checked) selectedIds.value = selectedIds.value.filter(v => v !== id)
}
async function batchApprove() {
  const ids = selectedIds.value.filter(id => reviewableReports.value.some(item => item.id === id))
  if (!ids.length) { error.value = '请先勾选要批量通过的报工'; return }
  if (!window.confirm(`确认批量通过选中的 ${ids.length} 条报工？\n通过后计入有效产量与计件工资，流程流转到下一步节点。`)) return
  batchSaving.value = true; error.value = ''
  try {
    const res = await api<{ total: number; succeeded: number; failed: number; results: { id: string; ok: boolean; message?: string }[] }>('/report-reviews/batch-approve', { method: 'POST', body: JSON.stringify({ ids }) })
    notice.value = res.failed ? `批量审批完成：成功 ${res.succeeded} 条，失败 ${res.failed} 条（${(res.results || []).filter(r => !r.ok).map(r => r.message).filter(Boolean).slice(0, 3).join('；')}）` : `批量审批完成：${res.succeeded} 条报工已全部通过`
    selectedIds.value = []
    await load()
  } catch (e) { error.value = (e as Error).message } finally { batchSaving.value = false }
}
async function reject(item: any) {
  const reason = window.prompt('请输入驳回原因（驳回将释放任务占用）')
  if (!reason) return
  error.value = ''
  try { await api(`/report-reviews/${item.id}/reject`, { method: 'POST', body: JSON.stringify({ version: 0, reason }) }); notice.value = '报工已驳回，不形成有效产量或工资'; await load() } catch (e) { error.value = (e as Error).message }
}
async function withdraw(item: any) {
  const reason = window.prompt('确认撤销该报工？请输入撤销原因：')
  if (!reason) return
  error.value = ''
  try { await api(`/work-reports/${item.id}/withdraw`, { method: 'POST', body: JSON.stringify({ version: 0, reason }) }); notice.value = '报工已撤销，不形成有效产量或工资'; await load() } catch (e) { error.value = (e as Error).message }
}
function openCorrect(item: any) {
  current.value = item; correction.employee_id = ''; correction.good_qty = item.good_qty; correction.defect_qty = item.defect_qty; correction.unit_price = item.unit_price; correction.actual_work_seconds = null; correction.reason = ''
}
async function saveCorrection() {
  if (!current.value) return
  saving.value = true; error.value = ''
  try { await api(`/report-reviews/${current.value.id}/correct-approve`, { method: 'POST', body: JSON.stringify({ version: 0, good_qty: Number(correction.good_qty), defect_qty: Number(correction.defect_qty), unit_price: correction.unit_price, actual_work_seconds: correction.actual_work_seconds, reason: correction.reason }) }); current.value = null; notice.value = '纠错并审批成功，原值、新值和原因已写入审计'; await load() } catch (e) { error.value = (e as Error).message } finally { saving.value = false }
}
async function reverse(item: any) {
  const reason = window.prompt('已审批报工只能冲销。请输入冲销原因：')
  if (!reason) return
  try { await command(`/work-reports/${item.id}/reverse`, { version: 0, reason }); notice.value = '冲销成功，已追加反向数量与计件流水'; await load() } catch (e) { error.value = (e as Error).message }
}
/* ========== 发起报工（设计 C.5/C.7）：扫菲码 / 按款号两种方式 ========== */
const canCreate = computed(() => has('report:create'))
const entry = ref<'scan' | 'style'>('scan')
const createLoading = ref(false)
const createNotice = ref('')
const code = ref('')
const ctx = ref<any>(null)
const styleKeyword = ref('')
const styles = ref<any[]>([])
const stylesSearched = ref(false)
const selectedStyle = ref<any>(null)
const orders = ref<any[]>([])
const selectedOrder = ref<any>(null)
const bundles = ref<any[]>([])
const createRows = reactive<Record<string, { good: number; defect: number; remark: string; saving: boolean }>>({})
const groupSaving = reactive<Record<string, boolean>>({})
/* 当前扎的上下文来源，供提交成功后/手动刷新时回源重算拓扑与累计数量 */
const createSource = ref<{ kind: 'scan'; payload: string } | { kind: 'bundle'; bundleID: string } | null>(null)

const createRowsList = computed<any[]>(() => {
  const tasks: any[] = ctx.value?.tasks || []
  return tasks.map(task => ({ ...task, row_key: `${task.task_id}:whole` }))
})
const createRowGroups = computed(() => {
  const groups: any[] = []
  let current: any = null
  for (const row of createRowsList.value) {
    if (!current || current.task_id !== row.task_id) {
      current = { task_id: row.task_id, rows: [] }
      groups.push(current)
    }
    current.rows.push(row)
  }
  return groups
})
function taskUpstreamLimit(task: any) {
  const remaining = Number(task.remaining_qty || 0)
  return task.has_previous ? Math.max(0, Math.min(remaining, Number(task.available_qty || 0) - Number(task.reported_qty || 0))) : remaining
}
/* 行上限：上游可用限 与 本扎剩余件数 取小（不按部位拆分） */
function rowLimit(rowData: any) {
  const bundleQty = Number(ctx.value?.current_qty || 0)
  const bundleReported = Number(rowData?.bundle_reported_qty || 0)
  return Math.min(taskUpstreamLimit(rowData), Math.max(0, bundleQty - bundleReported))
}
function defaultGoodQty(rowData: any) {
  const limit = rowLimit(rowData)
  return limit > 0 ? limit : 0
}
function bundleReported(rowData: any) {
  return Number(rowData?.bundle_reported_qty || 0)
}
/* 本扎该工序已报满：显示已报数量、输入灰显、隐藏报工按钮 */
function bundleDone(rowData: any) {
  const reported = bundleReported(rowData)
  if (reported <= 0) return false
  const total = Number(ctx.value?.current_qty || 0)
  return total > 0 ? reported >= total : true
}
function groupDone(group: any) {
  return group.rows.every((r: any) => bundleDone(r))
}
function rowState(row: any) {
  const key = row.row_key || `${row.task_id}:whole`
  if (!createRows[key]) {
    const reported = bundleReported(row)
    createRows[key] = { good: reported > 0 ? reported : defaultGoodQty(row), defect: 0, remark: '', saving: false }
  }
  return createRows[key]
}

function applyContext(res: any) {
  res.parts = []
  ctx.value = res
  for (const key of Object.keys(createRows)) delete createRows[key]
  createNotice.value = res.tasks?.length ? '' : '该扎没有可操作的工序（工序范围或拓扑限制）'
}

async function resolveCode() {
  if (!code.value.trim()) { createNotice.value = '请输入菲票号 / 扎号 / 扫码链接'; return }
  createLoading.value = true; createNotice.value = ''
  const payload = code.value.trim()
  try {
    const res: any = await api('/scan/resolve', { method: 'POST', body: JSON.stringify({ payload }) })
    createSource.value = { kind: 'scan', payload }
    applyContext(res)
  }
  catch (e) { createNotice.value = (e as Error).message }
  finally { createLoading.value = false }
}

async function searchStyles() {
  if (!styleKeyword.value.trim()) { createNotice.value = '请输入款号或款号名称'; return }
  createLoading.value = true; createNotice.value = ''
  try { styles.value = (await api<{ items: any[] }>(`/report-options/styles?keyword=${encodeURIComponent(styleKeyword.value.trim())}`)).items; stylesSearched.value = true }
  catch (e) { createNotice.value = (e as Error).message }
  finally { createLoading.value = false }
}

async function pickStyle(style: any) {
  const styleLabel = style.style_no
  const styleName = style.style_name || style.product_name || ''
  if (!style.in_production) { createNotice.value = `款号 ${styleLabel}${styleName ? `（${styleName}）` : ''}没有生产中的工单，不能报工`; return }
  selectedStyle.value = style; orders.value = []; selectedOrder.value = null; bundles.value = []
  try {
    orders.value = (await api<{ items: any[] }>(`/report-options/orders?style_no=${encodeURIComponent(style.style_no)}`)).items
    /* 只有一个订单时省略选订单步骤，直接进入选扎号 */
    if (orders.value.length === 1) await pickOrder(orders.value[0])
  }
  catch (e) { createNotice.value = (e as Error).message; selectedStyle.value = null }
}

async function pickOrder(order: any) {
  selectedOrder.value = order; bundles.value = []
  try {
    bundles.value = (await api<{ items: any[] }>(`/report-options/bundles?work_order_id=${order.work_order_id}`)).items
  }
  catch (e) { createNotice.value = (e as Error).message; selectedOrder.value = null }
}

async function pickBundle(bundle: any) {
  createLoading.value = true; createNotice.value = ''
  try {
    const res: any = await api(`/report-options/bundle-tasks?bundle_id=${bundle.bundle_id}`)
    createSource.value = { kind: 'bundle', bundleID: bundle.bundle_id }
    applyContext(res)
  }
  catch (e) { createNotice.value = (e as Error).message }
  finally { createLoading.value = false }
}

/* 回源重算：服务端重新计算本扎累计报工量、前道就绪与上游可用量，避免本地增量导致后续工序仍锁定 */
async function refreshCreateContext() {
  const source = createSource.value
  if (!source) return
  createLoading.value = true
  try {
    const res: any = source.kind === 'scan'
      ? await api('/scan/resolve', { method: 'POST', body: JSON.stringify({ payload: source.payload }) })
      : await api(`/report-options/bundle-tasks?bundle_id=${source.bundleID}`)
    applyContext(res)
  }
  catch (e) { createNotice.value = (e as Error).message }
  finally { createLoading.value = false }
}

/* 提交整件报工：成功后刷新任务计数并重置该行输入，返回是否成功 */
async function postRow(rowData: any): Promise<boolean> {
  if (!ctx.value) return false
  const row = rowState(rowData)
  const good = Number(row.good || 0)
  const defect = Number(row.defect || 0)
  row.saving = true
  try {
    await command<{ review_status?: string }>('/work-reports', {
      task_id: rowData.task_id,
      bundle_id: ctx.value.bundle_id,
      good_qty: good,
      defect_qty: defect,
      report_kind: 'normal',
      occurred_at: Date.now() * 1000,
      remark: row.remark || null,
    })
    const task = (ctx.value.tasks || []).find((item: any) => item.task_id === rowData.task_id)
    if (task) {
      task.bundle_reported_qty = Number(task.bundle_reported_qty || 0) + good + defect
      task.reported_qty = Number(task.reported_qty || 0) + good + defect
    }
    row.good = defaultGoodQty(rowData)
    row.defect = 0
    row.remark = ''
    return true
  } catch (e) {
    createNotice.value = (e as Error).message
    return false
  } finally {
    row.saving = false
  }
}

/* 本工序整组快捷操作：合格数全部清 0 / 全部填满（本扎件数-本部位已报，次品归零） */
function fillGroupGood(group: any, mode: 'clear' | 'fill') {
  for (const r of group.rows) {
    if (r.previous_ready === false || r.in_process_scope === false) continue
    const row = rowState(r)
    if (mode === 'clear') {
      row.good = 0
    } else {
      row.good = defaultGoodQty(r)
      row.defect = 0
    }
  }
}

/* 下一节点待办人员（按节点分组）：提交成功后展示"审核报工（张三、李四）" */
async function nextStepSummary(trigger: string): Promise<string> {
  try {
    const res = await api<{ items: { name: string; persons: string[] }[] }>(`/workflow-next-steps?trigger_event=${encodeURIComponent(trigger)}`, {}, { silent: true })
    return (res.items || [])
      .map(group => `${group.name}${group.persons?.length ? `（${group.persons.join('、')}）` : ''}`)
      .join('；')
  } catch { return '' }
}

/* 整组报工：同一工序的所有部位行一次提交（工序与操作合并显示的组按钮） */
function groupAllLocked(group: any) {
  return group.rows.every((x: any) => x.previous_ready === false || x.in_process_scope === false)
}
function groupAnySaving(group: any) {
  return group.rows.some((x: any) => rowState(x).saving)
}
async function submitTaskGroup(group: any) {
  if (!ctx.value || groupSaving[group.task_id]) return
  const rows = group.rows.filter((r: any) => r.previous_ready !== false && r.in_process_scope !== false)
  if (!rows.length) { createNotice.value = '该工序暂不可报（工序范围或拓扑限制）'; return }
  let totalQty = 0
  for (const r of rows) {
    const row = rowState(r)
    const good = Number(row.good || 0)
    const defect = Number(row.defect || 0)
    if (good < 0 || defect < 0) { createNotice.value = `${r.process_name} 数量不能为负数`; return }
    if (good + defect > rowLimit(r)) { createNotice.value = `${r.process_name} 最多可报 ${rowLimit(r)} 件（上游可用与本扎剩余取小）`; return }
    totalQty += good + defect
  }
  if (totalQty <= 0) { createNotice.value = `${rows[0].process_name} 请填写大于 0 的报工数量`; return }
  const submitRows = rows.filter((r: any) => { const row = rowState(r); return Number(row.good || 0) + Number(row.defect || 0) > 0 })
  groupSaving[group.task_id] = true; createNotice.value = ''
  /* 流转到下一步（生成审核待办）：弹窗确认 */
  if (!window.confirm(`确认提交报工？\n工序 ${rows[0].process_name} · 数量 ${totalQty}；提交后将提醒审核报工节点处理。`)) { groupSaving[group.task_id] = false; return }
  const done: string[] = []
  try {
    for (const r of submitRows) {
      if (await postRow(r)) done.push(r.process_name)
    }
    const nextSummary = done.length ? await nextStepSummary('work_report.created') : ''
    if (done.length) await refreshCreateContext()
    if (done.length) createNotice.value = `${rows[0].process_name} 已报工：${done.join('、')}${nextSummary ? `；下一节点待办：${nextSummary}` : ''}`
    void load()
  } finally {
    groupSaving[group.task_id] = false
  }
}

function resetCreate(clearNotice = true) {
  ctx.value = null
  createSource.value = null
  code.value = ''
  selectedStyle.value = null
  orders.value = []
  selectedOrder.value = null
  bundles.value = []
  for (const key of Object.keys(createRows)) delete createRows[key]
  if (clearNotice) createNotice.value = ''
}

onMounted(load)
</script>
<template>
  <div class="page-header"><div><h1>报工与审批</h1><p>待审批不计有效工资，纠错保留原始快照和完整原因</p></div><button class="button secondary" @click="refreshPage">刷新</button></div>
  <div v-if="error && !current" class="notice error">{{ error }}</div><div v-if="notice" class="notice success">{{ notice }}</div>
  <section class="panel">
    <div class="tabs"><button :class="{ active: tab === 'pending' }" @click="changeTab('pending')">待审批</button><button :class="{ active: tab === 'all' }" @click="changeTab('all')">全部报工</button><button v-if="canCreate" :class="{ active: tab === 'create' }" @click="changeTab('create')">发起报工</button></div>
    <div v-if="tab !== 'create'" class="report-filter">
      <input v-model.trim="reportKeyword" placeholder="搜索人员 / 工序 / 报工单号 / 裁床单 / 款号">
      <select v-model="reportStatus"><option value="">全部状态</option><option value="pending">待审批</option><option value="approved">已通过</option><option value="rejected">已驳回</option><option value="withdrawn">已撤销</option></select>
      <span class="text-muted">共 {{ filteredReports.length }} 条</span>
      <template v-if="tab === 'pending'">
        <button class="button" :disabled="batchSaving || !selectedIds.length" @click="batchApprove">{{ batchSaving ? '批量通过中…' : `批量通过${selectedIds.length ? `(${selectedIds.length})` : ''}` }}</button>
        <span v-if="selectedIds.length" class="text-muted">已选 {{ selectedIds.length }} 条</span>
      </template>
      <div class="column-picker">
        <button class="button secondary" @click="reportColumnPanel = !reportColumnPanel">列显示</button>
        <div v-if="reportColumnPanel" class="column-panel">
          <label v-for="col in reportColumnDefs" :key="col.key"><input type="checkbox" v-model="visibleReportColumns[col.key]"> {{ col.label }}</label>
          <button class="button link" @click="reportColumnPanel = false">完成</button>
        </div>
      </div>
    </div>
    <PageState :loading="loading" />
    <div v-if="!loading && tab !== 'create'" class="table-wrap report-list-wrap">
      <table class="report-list-table" :class="{ 'with-check': tab === 'pending' }">
        <thead><tr>
          <th v-if="tab === 'pending'" class="fixed-col fixed-check"><input type="checkbox" :checked="allReviewableSelected" :disabled="!reviewableReports.length" title="全选可审批报工" @change="toggleSelectAll(($event.target as HTMLInputElement).checked)"></th>
          <th class="fixed-col fixed-time">报工时间</th>
          <th class="fixed-col fixed-person">人员/工序</th>
          <th class="fixed-col fixed-good">良品</th>
          <th class="fixed-col fixed-bad">次品</th>
          <th class="fixed-col fixed-status">状态</th>
          <th v-for="col in optionalReportColumns" :key="col.key">{{ col.label }}</th>
          <th class="fixed-col fixed-action">操作</th>
        </tr></thead>
        <tbody>
          <tr v-for="item in filteredReports" :key="item.id">
            <td v-if="tab === 'pending'" class="fixed-col fixed-check"><input v-if="item.review_status === 'pending' && (item.can_review || canApprove)" type="checkbox" :checked="selectedIds.includes(item.id)" @change="toggleSelect(item.id, ($event.target as HTMLInputElement).checked)"></td>
            <td class="fixed-col fixed-time">{{ formatTime(item.occurred_at) }}</td>
            <td class="fixed-col fixed-person"><strong>{{ item.employee_name }}</strong><small class="text-muted" style="display:block">{{ item.process_name }}</small></td>
            <td class="fixed-col fixed-good">{{ item.good_qty }}</td>
            <td class="fixed-col fixed-bad" :class="{ 'text-danger': item.defect_qty > 0 }">{{ item.defect_qty }}</td>
            <td class="fixed-col fixed-status"><span class="status" :class="item.review_status">{{ statusText[item.review_status] }}</span></td>
            <td v-for="col in optionalReportColumns" :key="col.key">
              <template v-if="col.key === 'cutting_no'"><span class="cutting-cell">{{ item.cutting_no || '—' }}</span></template>
              <template v-else-if="col.key === 'bundle_no'">{{ item.bundle_no || '—' }}</template>
              <template v-else-if="col.key === 'product'"><strong>{{ item.style_no || '—' }}</strong><small class="text-muted" style="display:block">{{ item.product_name || '—' }}</small></template>
              <template v-else-if="col.key === 'spec_color'">{{ [item.spec, item.color].filter(Boolean).join(' / ') || '—' }}<small v-if="item.size" class="text-muted" style="display:block">尺码 {{ item.size }}</small></template>
              <template v-else-if="col.key === 'unit_price'">{{ $money(item.unit_price) }}</template>
              <template v-else-if="col.key === 'amount'">{{ $money(item.piecework_amount) }}<small v-if="item.review_status === 'pending'" class="text-muted" style="display:block">预估，审批后生效</small></template>
            </td>
            <td class="fixed-col fixed-action">
              <template v-if="item.review_status === 'pending'">
                <button v-if="item.can_review || canApprove" class="button link" @click="approve(item)">通过</button>
                <button v-if="canCreate" class="button link" @click="withdraw(item)">撤销</button>
                <button v-if="canCorrect || item.can_review" class="button link" @click="openCorrect(item)">纠错</button>
                <button v-if="item.can_review || canApprove" class="button link text-danger" @click="reject(item)">驳回</button>
              </template>
              <button v-else-if="item.review_status === 'approved' && item.report_kind !== 'reversal' && canReverse" class="button link text-danger" @click="reverse(item)">冲销</button>
              <EvidenceCapture biz-type="report_review" :biz-id="item.id" label="审单取证" />
            </td>
          </tr>
        </tbody>
      </table>
      <PageState :empty="!filteredReports.length" />
    </div>

  <!-- 发起报工：扫菲码 / 按款号 → 订单 → 扎号 → 工序 → 提交 -->
  <div v-if="tab === 'create'" class="create-flow">
    <div v-if="createNotice" class="notice success">{{ createNotice }}</div>
    <div v-if="!ctx" class="create-entry">
      <div class="tabs">
        <button :class="{ active: entry === 'scan' }" @click="entry = 'scan'">扫菲码报工</button>
        <button :class="{ active: entry === 'style' }" @click="entry = 'style'">按款号报工</button>
      </div>
      <div v-if="entry === 'scan'" class="form-grid">
        <div class="field full"><label>菲票号 / 扎号 / 扫码链接</label><input v-model.trim="code" placeholder="手动输入或粘贴扫码内容，回车解析" @keyup.enter="resolveCode"></div>
        <div class="field full"><button class="button" :disabled="createLoading" @click="resolveCode">{{ createLoading ? '解析中…' : '解析' }}</button></div>
      </div>
      <template v-else>
        <div v-if="!selectedStyle" class="form-grid">
          <div class="field full"><label>款号 / 款号名称</label><input v-model.trim="styleKeyword" placeholder="输入项目款号或款号名称，回车搜索" @keyup.enter="searchStyles"></div>
          <div class="field full"><button class="button secondary" :disabled="createLoading" @click="searchStyles">搜索款号</button></div>
        </div>
        <div v-if="!selectedStyle && styles.length" class="option-list">
          <button v-for="s in styles" :key="s.style_no" class="option-row" :class="{ 'option-disabled': !s.in_production }" @click="pickStyle(s)">
            <span><strong>{{ s.style_no }}</strong> · {{ s.style_name || s.product_name }}<small v-if="!s.in_production" class="text-danger">（无生产中的工单，不能报工）</small></span>
          </button>
        </div>
        <div v-else-if="!selectedStyle && stylesSearched" class="option-list"><div class="text-muted">没有款号匹配「{{ styleKeyword }}」。</div></div>
        <div v-if="selectedStyle && !selectedOrder" class="option-list">
          <div class="option-title">选择订单 · {{ selectedStyle.style_no }} {{ selectedStyle.style_name || selectedStyle.product_name }}</div>
          <button v-for="o in orders" :key="o.work_order_id" class="option-row" @click="pickOrder(o)"><strong>{{ o.label }}</strong><small>工单 {{ o.work_order_code }}</small></button>
          <div v-if="!orders.length" class="text-muted">该款号没有生产中的工单</div>
          <button class="button link" @click="selectedStyle = null">重选款号</button>
        </div>
        <div v-if="selectedOrder" class="bundle-panel">
          <div class="step-header">
            <div>
              <div class="step-title">选择扎号</div>
              <div class="step-subtitle">选择本扎后直接进入工序报工，无需选择部位</div>
            </div>
            <button class="button link" @click="selectedOrder = null">重选订单</button>
          </div>
          <div v-if="!bundles.length" class="text-muted">该工单暂无扎号</div>
          <div class="bundle-grid">
            <div v-for="b in bundles" :key="b.bundle_id" class="bundle-card">
              <div class="bundle-card-head">
                <strong>扎号 {{ b.bundle_no }}</strong>
                <span class="bundle-badge" :class="{ done: b.report_count > 0 }">{{ b.report_count > 0 ? '已报工' : '未报工' }}</span>
              </div>
              <div class="bundle-meta">{{ b.color || '—' }} / {{ b.size || '—' }} · {{ b.current_qty }} 件<span v-if="b.bed_no"> · 床次 {{ b.bed_no }}</span></div>
              <button class="button bundle-go" @click="pickBundle(b)">按此扎报工</button>
            </div>
          </div>
        </div>
      </template>
    </div>

    <div v-else class="create-detail">
      <div class="summary-bar">
        <span>工单 <strong>{{ ctx.work_order_code }}</strong></span>
        <span>订单 <strong>{{ ctx.project_code }}</strong></span>
        <span v-if="ctx.style_no">款号 <strong>{{ ctx.style_no }}</strong></span>
        <span>{{ ctx.product_name }}</span>
        <span>扎号 <strong>{{ ctx.bundle_no }}</strong></span>
        <span>{{ ctx.color || '—' }} / {{ ctx.size || '—' }}</span>
        <span>本扎 <strong>{{ ctx.current_qty }}</strong> 件</span>
        <button class="button link" @click="resetCreate()">重新选择</button>
      </div>
      <div class="table-wrap report-table-wrap">
        <table class="report-table">
          <thead><tr><th style="width: 240px">工序 / 操作</th><th>合格数</th><th>次品数</th><th>备注</th></tr></thead>
          <tbody>
            <template v-for="group in createRowGroups" :key="group.task_id">
              <tr v-for="(r, rowIndex) in group.rows" :key="r.row_key" :class="{ locked: r.previous_ready === false || r.in_process_scope === false, done: bundleDone(r), 'group-start': rowIndex === 0 }">
                <td v-if="rowIndex === 0" :rowspan="group.rows.length" class="process-cell">
                  <div class="process-sticky">
                    <strong>{{ r.sequence_no }}. {{ r.process_name }}</strong>
                    <small v-if="bundleDone(r)" class="text-success">已报工 {{ bundleReported(r) }} 件</small>
                    <small v-else-if="r.in_process_scope === false" class="text-danger">不在您的工序范围内</small>
                    <small v-else-if="r.previous_ready === false" class="text-danger">前道工序尚未报工，暂不可报</small>
                    <template v-if="!groupDone(group)">
                      <div class="process-tools">
                        <button type="button" class="button tool-btn" @click="fillGroupGood(group, 'clear')">合格数清0</button>
                        <button type="button" class="button tool-btn" @click="fillGroupGood(group, 'fill')">合格数填满</button>
                      </div>
                      <button
                        class="button group-submit"
                        :disabled="groupAllLocked(group) || groupSaving[group.task_id] || groupAnySaving(group)"
                        @click="submitTaskGroup(group)"
                      >{{ groupSaving[group.task_id] ? '提交中…' : '报工' }}</button>
                    </template>
                  </div>
                </td>
                <td>
                  <div class="input-clear">
                    <input v-model.number="rowState(r).good" type="number" min="0" :disabled="bundleDone(r) || r.previous_ready === false || r.in_process_scope === false || rowState(r).saving">
                    <button v-if="!bundleDone(r)" type="button" class="clear-btn" title="清空合格数" @click="rowState(r).good = 0">✕</button>
                  </div>
                </td>
                <td>
                  <div class="input-clear">
                    <input v-model.number="rowState(r).defect" type="number" min="0" :disabled="bundleDone(r) || r.previous_ready === false || r.in_process_scope === false || rowState(r).saving">
                    <button v-if="!bundleDone(r)" type="button" class="clear-btn" title="清空次品数" @click="rowState(r).defect = 0">✕</button>
                  </div>
                </td>
                <td>
                  <div class="input-clear">
                    <input v-model.trim="rowState(r).remark" :disabled="bundleDone(r) || r.previous_ready === false || r.in_process_scope === false || rowState(r).saving" placeholder="选填">
                    <button v-if="!bundleDone(r)" type="button" class="clear-btn" title="清空备注" @click="rowState(r).remark = ''">✕</button>
                  </div>
                </td>
              </tr>
            </template>
          </tbody>
        </table>
        <div v-if="!createRowsList.length" class="text-muted">该工单暂无工序任务。</div>
      </div>
      <div class="notice">同一扎可分多次报工；每行合格数默认本扎剩余件数，累计不超过本扎件数。</div>
    </div>
  </div></section>
  <ModalDialog v-if="current" wide title="审批纠错 · 原值 / 新值对照" @close="current = null"><div class="quantity-summary"><span>原良品<strong>{{ current.good_qty }}</strong></span><span>原不良<strong>{{ current.defect_qty }}</strong></span><span>原工价<strong>{{ $money(current.unit_price) }}</strong></span><span>新计件预览<strong>{{ $money(Number(correction.good_qty || 0) * Number(correction.unit_price || 0)) }}</strong></span></div><div v-if="error" class="notice error">{{ error }}</div><div class="form-grid"><div class="field"><label>新良品数量</label><input v-model.number="correction.good_qty" type="number" min="0"></div><div class="field"><label>新不良数量</label><input v-model.number="correction.defect_qty" type="number" min="0"></div><div class="field"><label>新生效工价</label><input v-model="correction.unit_price" inputmode="decimal"></div><div class="field"><label>实际总工时（秒）</label><input v-model.number="correction.actual_work_seconds" type="number" min="0"></div><div class="field full"><label class="required">纠错原因</label><textarea v-model="correction.reason" rows="3" placeholder="改人、改价、增量必须填写具体原因"></textarea></div></div><div class="notice">仅当前报工的生效快照会改变，不回写产品工序或其他员工报工。</div><template #footer><button class="button secondary" @click="current = null">取消</button><button v-if="canCorrect" class="button" :disabled="saving || !correction.reason" @click="saveCorrection">保存并审批</button></template></ModalDialog>
</template>

<style scoped>
.report-filter { display: flex; gap: 10px; align-items: center; padding: 12px 20px; border-bottom: 1px solid var(--border); flex-wrap: wrap; }
.report-filter input { min-width: 260px; }
.report-filter select { min-width: 120px; }
.create-flow { display: flex; flex-direction: column; gap: 16px; padding-top: 1rem; font-size: 12pt; }
.create-flow input, .create-flow select, .create-flow .button, .create-flow .option-row, .create-flow .field > label, .create-flow .tabs button, .create-flow .text-muted { font-size: 12pt; }
.create-entry { max-width: 640px; }
.option-list { display: flex; flex-direction: column; gap: 8px; margin-top: 12px; }
.option-title { font-weight: 600; color: #334155; }
.option-row { display: flex; flex-direction: column; align-items: flex-start; gap: 2px; text-align: left; padding: 10px 14px; border: 1px solid #e2e8f0; border-radius: 8px; background: #fff; cursor: pointer; font-size: 14px; }
.option-row:hover { border-color: #2563eb; background: #eff6ff; }
.option-row small { color: #64748b; }
.option-row.option-disabled { opacity: .55; background: #f8fafc; }
.option-row.option-disabled:hover { border-color: #e2e8f0; background: #f8fafc; }
.create-entry { max-width: 1260px; margin: 1rem auto 0; }
/* 全局 input 固定 250px，此处放宽到 1.5 倍（375px）且不超过区域宽度 */
.create-entry input { width: 375px; max-width: 100%; }
.create-entry .form-grid .button { width: 375px; max-width: 100%; }
.option-row { flex-direction: row; justify-content: space-between; align-items: center; padding: 12px 16px; border-radius: 10px; box-shadow: 0 1px 2px rgba(15, 23, 42, .04); }
.option-row:hover { transform: translateY(-1px); box-shadow: 0 6px 16px rgba(37, 99, 235, .10); }
.step-header { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px; }
.step-title { font-size: 16px; font-weight: 700; color: #0f172a; }
.step-subtitle { margin-top: 4px; font-size: 12pt; color: #64748b; }
.bundle-panel { margin-top: 14px; padding: 16px; background: linear-gradient(180deg, #f8fbff 0%, #ffffff 100%); border: 1px solid #dbeafe; border-radius: 12px; font-size: 12pt; }
.bundle-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(240px, 1fr)); gap: 12px; margin-top: 14px; }
.bundle-card { display: flex; flex-direction: column; gap: 8px; padding: 14px; background: #fff; border: 1px solid #e2e8f0; border-radius: 12px; box-shadow: 0 2px 8px rgba(15, 23, 42, .04); transition: border-color .15s ease, box-shadow .15s ease, transform .15s ease; }
.bundle-card:hover { border-color: #93c5fd; box-shadow: 0 8px 20px rgba(37, 99, 235, .10); transform: translateY(-1px); }
.bundle-card-head { display: flex; align-items: center; justify-content: space-between; gap: 10px; font-size: 15px; color: #0f172a; }
.bundle-badge { flex-shrink: 0; padding: 2px 8px; border-radius: 999px; background: #e0f2fe; color: #0369a1; font-size: 12pt; }
.bundle-badge.done { background: #dcfce7; color: #166534; }
.bundle-meta { font-size: 12pt; color: #64748b; }
.part-list { display: flex; flex-wrap: wrap; gap: 8px; min-height: 30px; }
.part-tools { display: flex; gap: 8px; }
.mini-link { border: 0; background: transparent; color: #2563eb; font-size: 12pt; padding: 0; cursor: pointer; }
.mini-link:hover { color: #1d4ed8; text-decoration: underline; }
.part-check { display: inline-flex; align-items: center; gap: 6px; padding: 5px 9px; border: 1px solid #e2e8f0; border-radius: 999px; background: #f8fafc; font-size: 12pt; color: #334155; cursor: pointer; }
.part-check.disabled { opacity: .5; cursor: not-allowed; background: #f1f5f9; }
.part-check:hover { border-color: #93c5fd; background: #eff6ff; }
.part-check input[type="checkbox"] { width: 14px; min-width: 14px; height: 14px; margin: 0; padding: 0; box-shadow: none; border-radius: 4px; accent-color: var(--primary); }
.bundle-go { width: 100%; margin-top: 2px; font-size: 12pt; }
.bundle-card-head { font-size: 12pt; }
.part-chip { display: inline-flex; align-items: center; padding: 3px 8px; border-radius: 999px; background: #eff6ff; color: #1d4ed8; font-size: 12px; }
.part-reported { display: inline-block; margin-left: 8px; color: #9ca3af; font-size: 12px; }
.panel-tabs button, .panel .tabs button { font-size: 12pt; }
.summary-bar { display: flex; flex-wrap: wrap; gap: 8px 20px; align-items: center; padding: 10px 14px; background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 8px; font-size: 13px; color: #475569; }
.summary-bar strong { color: #1e293b; }
.summary-bar .part-select { max-width: 260px; padding: 4px 8px; }
.report-table-wrap { margin-top: 12px; overflow: auto; max-height: calc(100vh - 260px); }
.report-table { width: 100%; border-collapse: separate; border-spacing: 0; }
.report-table th, .report-table td { border-bottom: 1px solid #e2e8f0; padding: 10px; text-align: left; vertical-align: middle; background: #fff; }
.report-table thead th { position: sticky; top: 0; z-index: 6; color: #475569; font-weight: 600; background: #f8fafc; }
.report-table td small { display: block; color: #64748b; margin-top: 2px; }
.report-table input { width: 100%; min-width: 90px; }
.report-table tr.locked { opacity: .6; }
.report-table tr.done { opacity: .72; background: #f8fafc; }
.report-table .text-success { color: #16a34a; }
.report-table tr.group-start td { border-top: 2px solid #64748b; }
.report-table .process-cell { position: relative; vertical-align: top; background: transparent; box-shadow: none; padding: 0; border-bottom: 0; }
.report-table .process-sticky { position: sticky; top: 41px; z-index: 4; min-width: 240px; padding: 10px; background: #fff; box-shadow: 1px 0 0 #e2e8f0; }
/* 报工按钮放在 sticky 工序栏内，避免被 sticky 层遮挡 */
.report-table .process-cell .group-submit { width: 100%; margin-top: 6px; padding: 4px 14px; font-size: 12pt; }
.report-table .process-tools { display: flex; flex-direction: column; gap: 4px; margin-top: 6px; }
.report-table .tool-btn { width: 100%; padding: 3px 10px; font-size: 12pt; background: #fff; color: #2563eb; border: 1px solid #93c5fd; box-shadow: none; }
.report-table { font-size: 12pt; }
.report-table input { font-size: 12pt; }
.report-table .part-chip { font-size: 12pt; }
.report-table .part-reported { font-size: 12pt; }
/* 输入框右侧清空图标：合格数/次品数清 0，备注清空 */
.input-clear { position: relative; }
.input-clear input { width: 100%; padding-right: 30px; }
.clear-btn { position: absolute; right: 4px; top: 50%; transform: translateY(-50%); border: 0; background: none; color: #94a3b8; cursor: pointer; font-size: 14px; line-height: 1; padding: 4px 6px; border-radius: 6px; }
.clear-btn:hover { color: #475569; background: #f1f5f9; }
.report-table .button { min-width: auto; padding: 6px 12px; }
.column-picker { position: relative; margin-left: auto; }
.column-panel { position: absolute; right: 0; top: calc(100% + 6px); z-index: 20; display: flex; flex-direction: column; min-width: 200px; padding: 8px 12px; background: #fff; border: 1px solid var(--border); border-radius: 8px; box-shadow: 0 8px 24px rgba(15, 23, 42, .12); }
.column-panel label { display: flex; align-items: center; gap: 10px; padding: 6px 2px; font-size: 12px; white-space: nowrap; cursor: pointer; }
.column-panel input[type="checkbox"] { flex: 0 0 16px; width: 16px; min-width: 0; height: 16px; margin: 0; padding: 0; border: 1px solid #c7dcff; border-radius: 4px; box-shadow: none; accent-color: var(--primary); cursor: pointer; }
.column-panel .button.link { align-self: flex-end; margin-top: 6px; }
.report-list-wrap { max-width: 100%; overflow: auto; border: 1px solid var(--border); border-radius: 8px; }
.report-list-table { width: max-content; min-width: 1500px; border-collapse: separate; border-spacing: 0; }
.report-list-table th, .report-list-table td { padding: 10px 12px; text-align: left; vertical-align: middle; white-space: nowrap; background: #fff; border-bottom: 1px solid #e2e8f0; border-right: 1px solid #f1f5f9; }
.report-list-table thead th { position: sticky; top: 0; z-index: 5; color: #475569; font-weight: 600; background: #f8fafc; }
.report-list-table .fixed-col { position: sticky; z-index: 3; }
.report-list-table thead .fixed-col { z-index: 6; }
.report-list-table .fixed-check { left: 0; width: 40px; min-width: 40px; text-align: center; }
.report-list-table .fixed-check input[type="checkbox"] { width: 15px; min-width: 0; height: 15px; margin: 0; padding: 0; box-shadow: none; accent-color: var(--primary); cursor: pointer; }
.report-list-table .fixed-time { left: 0; width: 150px; min-width: 150px; }
.report-list-table .fixed-person { left: 150px; width: 180px; min-width: 180px; }
.report-list-table .fixed-good { left: 330px; width: 70px; min-width: 70px; }
.report-list-table .fixed-bad { left: 400px; width: 70px; min-width: 70px; }
.report-list-table .fixed-status { left: 470px; width: 90px; min-width: 90px; }
.report-list-table.with-check .fixed-time { left: 40px; }
.report-list-table.with-check .fixed-person { left: 190px; }
.report-list-table.with-check .fixed-good { left: 370px; }
.report-list-table.with-check .fixed-bad { left: 440px; }
.report-list-table.with-check .fixed-status { left: 510px; }
.report-list-table .fixed-action { right: 0; width: 240px; min-width: 240px; border-left: 1px solid #e2e8f0; }
.report-list-table tbody tr:hover .fixed-col { background: #f8fafc; }
.cutting-cell { display: inline-block; width: 150px; max-width: 150px; white-space: normal; word-break: break-all; line-height: 1.4; }
</style>
