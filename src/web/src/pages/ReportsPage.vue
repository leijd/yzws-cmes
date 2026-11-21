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
    return [item.employee_name, item.process_name, item.id].some(value => String(value || '').toLowerCase().includes(keyword))
  })
})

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
  error.value = ''
  try { await api(`/report-reviews/${item.id}/approve`, { method: 'POST', body: JSON.stringify({ version: 0, reason: '' }) }); notice.value = '报工已审批，有效产量和计件工资已更新'; await load() } catch (e) { error.value = (e as Error).message }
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

const createTasks = computed<any[]>(() => ctx.value?.tasks || [])
function taskUpstreamLimit(task: any) {
  const remaining = Number(task.remaining_qty || 0)
  return task.has_previous ? Math.max(0, Math.min(remaining, Number(task.available_qty || 0) - Number(task.reported_qty || 0))) : remaining
}
function bundleRemainingFor(task: any) {
  const bundleQty = Number(ctx.value?.current_qty || 0)
  const bundleReported = Number(task?.bundle_reported_qty || 0)
  return Math.max(0, bundleQty - bundleReported)
}
function rowLimit(task: any) {
  return Math.min(taskUpstreamLimit(task), bundleRemainingFor(task))
}
function defaultGoodQty(task: any) {
  const limit = rowLimit(task)
  return limit > 0 ? limit : 0
}
function rowState(task: any) {
  if (!createRows[task.task_id]) {
    createRows[task.task_id] = { good: defaultGoodQty(task), defect: 0, remark: '', saving: false }
  }
  return createRows[task.task_id]
}

function applyContext(res: any) {
  ctx.value = res
  for (const key of Object.keys(createRows)) delete createRows[key]
  createNotice.value = res.tasks?.length ? '' : '该扎没有可操作的工序（工序范围或拓扑限制）'
}

async function resolveCode() {
  if (!code.value.trim()) { createNotice.value = '请输入菲票号 / 扎号 / 扫码链接'; return }
  createLoading.value = true; createNotice.value = ''
  try { applyContext(await api('/scan/resolve', { method: 'POST', body: JSON.stringify({ payload: code.value.trim() }) })) }
  catch (e) { createNotice.value = (e as Error).message }
  finally { createLoading.value = false }
}

async function searchStyles() {
  if (!styleKeyword.value.trim()) { createNotice.value = '请输入款号或产品名称'; return }
  createLoading.value = true; createNotice.value = ''
  try { styles.value = (await api<{ items: any[] }>(`/report-options/styles?keyword=${encodeURIComponent(styleKeyword.value.trim())}`)).items; stylesSearched.value = true }
  catch (e) { createNotice.value = (e as Error).message }
  finally { createLoading.value = false }
}

async function pickStyle(style: any) {
  if (!style.in_production) { createNotice.value = `款号 ${style.product_code}（${style.product_name}）没有生产中的工单，不能报工`; return }
  selectedStyle.value = style; orders.value = []; selectedOrder.value = null; bundles.value = []
  try { orders.value = (await api<{ items: any[] }>(`/report-options/orders?product_id=${style.product_id}`)).items }
  catch (e) { createNotice.value = (e as Error).message; selectedStyle.value = null }
}

async function pickOrder(order: any) {
  selectedOrder.value = order; bundles.value = []
  try { bundles.value = (await api<{ items: any[] }>(`/report-options/bundles?work_order_id=${order.work_order_id}`)).items }
  catch (e) { createNotice.value = (e as Error).message; selectedOrder.value = null }
}

async function pickBundle(bundle: any) {
  createLoading.value = true; createNotice.value = ''
  try { applyContext(await api(`/report-options/bundle-tasks?bundle_id=${bundle.bundle_id}`)) }
  catch (e) { createNotice.value = (e as Error).message }
  finally { createLoading.value = false }
}

async function submitTask(task: any) {
  if (!ctx.value) return
  if (task.in_process_scope === false) { createNotice.value = '该工序不在您的工序范围内'; return }
  if (task.previous_ready === false) { createNotice.value = '前道工序尚未报工，不能报该工序'; return }
  const row = rowState(task)
  const good = Number(row.good || 0)
  const defect = Number(row.defect || 0)
  if (good <= 0 && defect <= 0) { createNotice.value = '请填写报工数量'; return }
  const limit = rowLimit(task)
  if (good + defect > limit) { createNotice.value = `${task.process_name} 最多可报 ${limit} 件（本扎剩余与上游可用取小）`; return }
  row.saving = true; createNotice.value = ''
  try {
    const res = await command<{ review_status?: string; next_steps?: { name: string }[] }>('/work-reports', {
      task_id: task.task_id,
      bundle_id: ctx.value.bundle_id,
      good_qty: good,
      defect_qty: defect,
      report_kind: 'normal',
      occurred_at: Date.now() * 1000,
      remark: row.remark || null,
    })
    const stepNames = (res.next_steps || []).map(s => s.name).filter(Boolean)
    createNotice.value = `${task.process_name} 报工成功${res.review_status === 'pending' ? '，等待审核' : ''}${stepNames.length ? `；流程待办已提醒下一步节点：${stepNames.join('、')}` : ''}`
    task.bundle_reported_qty = Number(task.bundle_reported_qty || 0) + good + defect
    task.reported_qty = Number(task.reported_qty || 0) + good + defect
    row.good = defaultGoodQty(task)
    row.defect = 0
    row.remark = ''
    void load()
  } catch (e) { createNotice.value = (e as Error).message }
  finally { row.saving = false }
}

function resetCreate(clearNotice = true) {
  ctx.value = null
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
  <div class="page-header"><div><h1>报工与审批</h1><p>待审批不计有效工资，纠错保留原始快照和完整原因</p></div><button class="button secondary" @click="load">刷新</button></div>
  <div v-if="error && !current" class="notice error">{{ error }}</div><div v-if="notice" class="notice success">{{ notice }}</div>
  <section class="panel"><div class="tabs"><button :class="{ active: tab === 'pending' }" @click="changeTab('pending')">待审批</button><button :class="{ active: tab === 'all' }" @click="changeTab('all')">全部报工</button><button v-if="canCreate" :class="{ active: tab === 'create' }" @click="changeTab('create')">发起报工</button></div><div v-if="tab !== 'create'" class="report-filter"><input v-model.trim="reportKeyword" placeholder="搜索人员 / 工序 / 报工单号"><select v-model="reportStatus"><option value="">全部状态</option><option value="pending">待审批</option><option value="approved">已通过</option><option value="rejected">已驳回</option><option value="withdrawn">已撤销</option></select><span class="text-muted">共 {{ filteredReports.length }} 条</span></div><PageState :loading="loading" /><div v-if="!loading && tab !== 'create'" class="table-wrap"><table><thead><tr><th>报工时间</th><th>人员/工序</th><th>良品</th><th>不良</th><th>工价</th><th>计件金额</th><th>状态</th><th>操作</th></tr></thead><tbody><tr v-for="item in filteredReports" :key="item.id"><td>{{ formatTime(item.occurred_at) }}</td><td><strong>{{ item.employee_name }}</strong><small class="text-muted" style="display:block">{{ item.process_name }}</small></td><td>{{ item.good_qty }}</td><td :class="{ 'text-danger': item.defect_qty > 0 }">{{ item.defect_qty }}</td><td>{{ item.unit_price }}</td><td class="money">{{ item.piecework_amount || '—' }}<small v-if="item.review_status === 'pending'" class="text-muted" style="display:block">待审批不计工资</small></td><td><span class="status" :class="item.review_status">{{ statusText[item.review_status] }}</span></td><td><template v-if="item.review_status === 'pending'"><button v-if="item.can_review || canApprove" class="button link" @click="approve(item)">通过</button><button v-if="canCreate" class="button link" @click="withdraw(item)">撤销</button><button v-if="canCorrect || item.can_review" class="button link" @click="openCorrect(item)">纠错</button><button v-if="item.can_review || canApprove" class="button link text-danger" @click="reject(item)">驳回</button></template><button v-else-if="item.review_status === 'approved' && item.report_kind !== 'reversal' && canReverse" class="button link text-danger" @click="reverse(item)">冲销</button><EvidenceCapture biz-type="report_review" :biz-id="item.id" label="审单取证" /></td></tr></tbody></table><PageState :empty="!filteredReports.length" /></div>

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
          <div class="field full"><label>款号 / 产品名称</label><input v-model.trim="styleKeyword" placeholder="输入关键字，回车搜索生产中的款号" @keyup.enter="searchStyles"></div>
          <div class="field full"><button class="button secondary" :disabled="createLoading" @click="searchStyles">搜索款号</button></div>
        </div>
        <div v-if="!selectedStyle && styles.length" class="option-list">
          <button v-for="s in styles" :key="s.product_id" class="option-row" :class="{ 'option-disabled': !s.in_production }" @click="pickStyle(s)">
            <span><strong>{{ s.product_code }}</strong> · {{ s.product_name }}<small v-if="!s.in_production" class="text-danger">（无生产中的工单，不能报工）</small></span>
          </button>
        </div>
        <div v-else-if="!selectedStyle && stylesSearched" class="option-list"><div class="text-muted">没有款号或产品名称匹配「{{ styleKeyword }}」。</div></div>
        <div v-if="selectedStyle && !selectedOrder" class="option-list">
          <div class="option-title">选择订单 · {{ selectedStyle.product_code }} {{ selectedStyle.product_name }}</div>
          <button v-for="o in orders" :key="o.work_order_id" class="option-row" @click="pickOrder(o)"><strong>{{ o.label }}</strong><small>工单 {{ o.work_order_code }}</small></button>
          <div v-if="!orders.length" class="text-muted">该款号没有生产中的工单</div>
          <button class="button link" @click="selectedStyle = null">重选款号</button>
        </div>
        <div v-if="selectedOrder" class="option-list">
          <div class="option-title">选择扎号 · {{ selectedOrder.label }}</div>
          <button v-for="b in bundles" :key="b.bundle_id" class="option-row" @click="pickBundle(b)"><strong>扎号 {{ b.bundle_no }}</strong> · {{ b.color || '—' }} / {{ b.size || '—' }} · {{ b.current_qty }} 件<small>{{ b.bed_no ? '床次 ' + b.bed_no + ' · ' : '' }}{{ b.report_count > 0 ? '已报工 ' + b.report_count + ' 条' : '未报工' }}</small></button>
          <div v-if="!bundles.length" class="text-muted">该工单暂无扎号</div>
          <button class="button link" @click="selectedOrder = null">重选订单</button>
        </div>
      </template>
    </div>

    <div v-else class="create-detail">
      <div class="summary-bar">
        <span>工单 <strong>{{ ctx.work_order_code }}</strong></span>
        <span>订单 <strong>{{ ctx.project_code }}</strong></span>
        <span>{{ ctx.product_name }}（{{ ctx.product_code }}）</span>
        <span>扎号 <strong>{{ ctx.bundle_no }}</strong></span>
        <span>{{ ctx.color || '—' }} / {{ ctx.size || '—' }}</span>
        <span>本扎 <strong>{{ ctx.current_qty }}</strong> 件</span>
        <button class="button link" @click="resetCreate()">重新选择</button>
      </div>
      <div class="table-wrap report-table-wrap">
        <table class="report-table">
          <thead><tr><th style="width: 240px">工序</th><th>合格数</th><th>次品数</th><th>备注</th><th style="width: 110px">操作</th></tr></thead>
          <tbody>
            <tr v-for="t in createTasks" :key="t.task_id" :class="{ locked: t.previous_ready === false || t.in_process_scope === false }">
              <td>
                <strong>{{ t.sequence_no }}. {{ t.process_name }}</strong>
                <small class="text-muted" style="display:block">任务已报 {{ t.reported_qty }} / 计划 {{ t.planned_qty }} · 本扎已报 {{ t.bundle_reported_qty }}<template v-if="t.has_previous"> · 上游可用 {{ t.available_qty }}</template></small>
                <small v-if="t.in_process_scope === false" class="text-danger">不在您的工序范围内</small>
                <small v-else-if="t.previous_ready === false" class="text-danger">前道工序尚未报工，暂不可报</small>
              </td>
              <td><input v-model.number="rowState(t).good" type="number" min="0" :disabled="t.previous_ready === false || t.in_process_scope === false || rowState(t).saving"></td>
              <td><input v-model.number="rowState(t).defect" type="number" min="0" :disabled="t.previous_ready === false || t.in_process_scope === false || rowState(t).saving"></td>
              <td><input v-model.trim="rowState(t).remark" :disabled="t.previous_ready === false || t.in_process_scope === false || rowState(t).saving" placeholder="选填"></td>
              <td><button class="button" :disabled="t.previous_ready === false || t.in_process_scope === false || rowState(t).saving || rowLimit(t) <= 0" @click="submitTask(t)">{{ rowState(t).saving ? '提交中…' : '报工' }}</button></td>
            </tr>
          </tbody>
        </table>
        <div v-if="!createTasks.length" class="text-muted">该工单暂无工序任务。</div>
      </div>
      <div class="notice">同一扎可分多次报工；每行合格数默认本扎剩余件数，累计不超过本扎件数。</div>
    </div>
  </div></section>
  <ModalDialog v-if="current" wide title="审批纠错 · 原值 / 新值对照" @close="current = null"><div class="quantity-summary"><span>原良品<strong>{{ current.good_qty }}</strong></span><span>原不良<strong>{{ current.defect_qty }}</strong></span><span>原工价<strong>{{ current.unit_price }}</strong></span><span>新计件预览<strong>{{ (Number(correction.good_qty || 0) * Number(correction.unit_price || 0)).toFixed(6) }}</strong></span></div><div v-if="error" class="notice error">{{ error }}</div><div class="form-grid"><div class="field"><label>新良品数量</label><input v-model.number="correction.good_qty" type="number" min="0"></div><div class="field"><label>新不良数量</label><input v-model.number="correction.defect_qty" type="number" min="0"></div><div class="field"><label>新生效工价</label><input v-model="correction.unit_price" inputmode="decimal"></div><div class="field"><label>实际总工时（秒）</label><input v-model.number="correction.actual_work_seconds" type="number" min="0"></div><div class="field full"><label class="required">纠错原因</label><textarea v-model="correction.reason" rows="3" placeholder="改人、改价、增量必须填写具体原因"></textarea></div></div><div class="notice">仅当前报工的生效快照会改变，不回写产品工序或其他员工报工。</div><template #footer><button class="button secondary" @click="current = null">取消</button><button v-if="canCorrect" class="button" :disabled="saving || !correction.reason" @click="saveCorrection">保存并审批</button></template></ModalDialog>
</template>

<style scoped>
.report-filter { display: flex; gap: 10px; align-items: center; padding: 12px 20px; border-bottom: 1px solid var(--border); flex-wrap: wrap; }
.report-filter input { min-width: 260px; }
.report-filter select { min-width: 120px; }
.create-flow { display: flex; flex-direction: column; gap: 16px; }
.create-entry { max-width: 640px; }
.option-list { display: flex; flex-direction: column; gap: 8px; margin-top: 12px; }
.option-title { font-weight: 600; color: #334155; }
.option-row { display: flex; flex-direction: column; align-items: flex-start; gap: 2px; text-align: left; padding: 10px 14px; border: 1px solid #e2e8f0; border-radius: 8px; background: #fff; cursor: pointer; font-size: 14px; }
.option-row:hover { border-color: #2563eb; background: #eff6ff; }
.option-row small { color: #64748b; }
.option-row.option-disabled { opacity: .55; background: #f8fafc; }
.option-row.option-disabled:hover { border-color: #e2e8f0; background: #f8fafc; }
.summary-bar { display: flex; flex-wrap: wrap; gap: 8px 20px; align-items: center; padding: 10px 14px; background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 8px; font-size: 13px; color: #475569; }
.summary-bar strong { color: #1e293b; }
.report-table-wrap { margin-top: 12px; }
.report-table { width: 100%; border-collapse: collapse; }
.report-table th, .report-table td { border-bottom: 1px solid #e2e8f0; padding: 10px; text-align: left; vertical-align: middle; }
.report-table th { color: #475569; font-weight: 600; background: #f8fafc; }
.report-table td small { display: block; color: #64748b; margin-top: 2px; }
.report-table input { width: 100%; min-width: 90px; }
.report-table tr.locked { opacity: .6; }
.report-table .button { min-width: auto; padding: 6px 12px; }
</style>
