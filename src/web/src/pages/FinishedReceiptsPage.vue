<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { usePermissions } from '../permissions'
import { formatMicros } from '../date'
import ModalDialog from '../components/ModalDialog.vue'
import PageState from '../components/PageState.vue'
import ThreeStateTabs from '../components/ThreeStateTabs.vue'
import SceneBadge from '../components/SceneBadge.vue'
import EvidenceCapture from '../components/EvidenceCapture.vue'
import BundleEntryPicker from '../components/BundleEntryPicker.vue'
import DatePicker from '../components/DatePicker.vue'

/* 生产管理 · 成品入库（设计 6.12.2）：复用既有 /finished-receipts 接口，三态操作面 + 取证入口。 */
const { has } = usePermissions()
const canWrite = computed(() => has('work_order:write'))
const state = ref('running')
const items = ref<any[]>([])
const workOrders = ref<any[]>([])
const warehouses = ref<any[]>([])
const receivableWorkOrders = ref<any[]>([])
const selectedReceivableWorkOrderId = ref('')
const receivablePickerLoading = ref(false)
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const notice = ref('')
const modal = ref('')
const form = reactive({ receipt_no: '', work_order_id: '', warehouse_id: '', lines: [] as any[] })
const filtered = computed(() => items.value.filter(r => {
  if (state.value === 'new') return r.status === 'draft'
  if (state.value === 'history') return r.status === 'approved' || r.status === 'voided' || r.status === 'reversed'
  return r.status !== 'approved' && r.status !== 'voided' && r.status !== 'reversed'
}))
const stateCounts = computed(() => ({
  new: items.value.filter(r => r.status === 'draft').length,
  running: items.value.filter(r => r.status !== 'approved' && r.status !== 'voided' && r.status !== 'reversed').length,
  history: items.value.filter(r => r.status === 'approved' || r.status === 'voided' || r.status === 'reversed').length,
}))
const statusText: Record<string, string> = { draft: '草稿', submitted: '待审核', approved: '已入库', reversed: '已冲销', voided: '已作废' }

/* 可入库工单：总检已确认且合格数尚未入完的扎号，供新建/编辑入库单勾选 */
const selectedReceivableWorkOrder = computed(() => receivableWorkOrders.value.find(w => w.work_order_id === selectedReceivableWorkOrderId.value))
function isReceivableBundleSelected(bundleId: string) { return form.lines.some(l => l.bundle_id === bundleId) }
function lineFromReceivableBundle(b: any) {
  return {
    bundle_id: b.bundle_id, bundle_no: b.bundle_no,
    inspection_id: b.inspection_id, inspection_no: b.inspection_no,
    product_name: b.product_name || '', style_no: b.style_no || '',
    color: b.color || '', size: b.size || '',
    qty: Number(b.available_qty), available: Number(b.available_qty),
  }
}
function toggleReceivableBundle(b: any) {
  form.work_order_id = selectedReceivableWorkOrder.value?.work_order_id || b.work_order_id || form.work_order_id
  const index = form.lines.findIndex(l => l.bundle_id === b.bundle_id)
  if (index >= 0) form.lines.splice(index, 1)
  else form.lines.push(lineFromReceivableBundle(b))
}
function selectAllReceivableBundles() {
  const list = selectedReceivableWorkOrder.value?.bundles || []
  if (!list.length) return
  form.work_order_id = selectedReceivableWorkOrder.value.work_order_id
  const selected = new Set(form.lines.map(l => l.bundle_id))
  list.forEach((b: any) => { if (!selected.has(b.bundle_id)) form.lines.push(lineFromReceivableBundle(b)) })
}
function clearSelectedReceivableBundles() {
  const ids = new Set((selectedReceivableWorkOrder.value?.bundles || []).map((b: any) => b.bundle_id))
  form.lines = form.lines.filter(l => !ids.has(l.bundle_id))
}
async function loadReceivableWorkOrders(excludeReceiptId = '') {
  receivablePickerLoading.value = true
  try {
    const qs = excludeReceiptId ? `?exclude_receipt_id=${encodeURIComponent(excludeReceiptId)}` : ''
    const res = await api<{ items: any[] }>(`/finished-receipts/available-work-orders${qs}`, {}, { silent: true })
    receivableWorkOrders.value = res.items || []
    if (form.work_order_id && !selectedReceivableWorkOrderId.value) selectedReceivableWorkOrderId.value = form.work_order_id
  } catch (e) { error.value = (e as Error).message } finally { receivablePickerLoading.value = false }
}
function onReceivableWorkOrderChange() {
  form.work_order_id = selectedReceivableWorkOrder.value?.work_order_id || ''
  form.lines = []
}

/* 历史产品入库单查询：关键字（单号/工单/款号/品名）+ 创建日期范围 */
const query = reactive({ keyword: '', date_from: '', date_to: '' })
function toMicros(date: string, endOfDay: boolean) {
  if (!date) return 0
  const d = new Date(`${date}T${endOfDay ? '23:59:59' : '00:00:00'}`)
  return Number.isNaN(d.getTime()) ? 0 : d.getTime() * 1000
}
async function load() {
  loading.value = true; error.value = ''
  try {
    const qs = new URLSearchParams()
    if (query.keyword.trim()) qs.set('keyword', query.keyword.trim())
    const from = toMicros(query.date_from, false); if (from) qs.set('date_from', String(from))
    const to = toMicros(query.date_to, true); if (to) qs.set('date_to', String(to))
    const suffix = qs.toString() ? `?${qs.toString()}` : ''
    const [r, w, wh] = await Promise.all([
      api<{ items: any[] }>(`/finished-receipts${suffix}`, {}, { silent: true }),
      api<{ items: any[]; next_cursor?: string }>('/work-orders', {}, { silent: true }),
      api<{ items: any[] }>('/warehouses', {}, { silent: true }),
    ])
    items.value = r.items || []; workOrders.value = w.items || []; warehouses.value = wh.items || []
  } catch (e) { error.value = (e as Error).message } finally { loading.value = false }
}
/* 编辑中的入库单 id；为空表示新建（仅草稿可编辑） */
const editingId = ref('')
async function openCreate() {
  editingId.value = ''
  Object.assign(form, { receipt_no: '', work_order_id: '', warehouse_id: '', lines: [] })
  selectedReceivableWorkOrderId.value = ''
  error.value = ''; modal.value = 'create'
  await loadReceivableWorkOrders()
}
/* 编辑草稿入库单：回显仓库与明细行（含扎号/总检单号/品名款号/可入余额） */
async function openEdit(row: any) {
  error.value = ''
  try {
    const data = await api<{ header: any; lines: any[] }>(`/finished-receipts/${row.id}`)
    const h = data.header || {}
    editingId.value = row.id
    selectedReceivableWorkOrderId.value = ''
    Object.assign(form, {
      receipt_no: h.receipt_no || '', work_order_id: h.work_order_id || '', warehouse_id: h.warehouse_id || '',
      lines: (data.lines || []).map(l => ({
        bundle_id: l.bundle_id, bundle_no: l.bundle_no, inspection_id: l.inspection_id, inspection_no: l.inspection_no,
        product_name: l.product_name || '', style_no: l.style_no || '', color: l.color || '', size: l.size || '',
        qty: Number(l.qty), available: Number(l.available_qty),
      })),
    })
    await loadReceivableWorkOrders(row.id)
    modal.value = 'create'
  } catch (e) { error.value = (e as Error).message }
}
/* 扫菲码 / 按款号选扎：带出扎信息与可入库总检单，件数默认=总检合格件数-该扎已入库数 */
async function onEntryBundle(b: any) {
  if (!b?.bundle_id) return
  error.value = ''
  if (form.lines.some(l => l.bundle_id === b.bundle_id)) { error.value = `扎 ${b.bundle_no} 已在明细中，请直接修改件数`; return }
  if (form.work_order_id && b.work_order_id && form.work_order_id !== b.work_order_id) { error.value = '同一张入库单的明细必须属于同一工单'; return }
  try {
    const res = await api<{ items: any[] }>(`/bundles/${b.bundle_id}/receivable-inspections`, {}, { silent: true })
    const inspections = (res.items || []).filter(i => Number(i.available_qty) > 0)
    if (!inspections.length) { error.value = `扎 ${b.bundle_no} 没有可入库的已确认总检单（需先总检确认且合格数未入完）`; return }
    const insp = inspections[0]
    if (!form.work_order_id) form.work_order_id = insp.work_order_id || b.work_order_id || ''
    form.lines.push({
      bundle_id: b.bundle_id, bundle_no: b.bundle_no,
      inspection_id: insp.id, inspection_no: insp.inspection_no,
      product_name: b.product_name || '', style_no: b.style_no || '',
      color: b.color || '', size: b.size || '',
      qty: Number(insp.available_qty), available: Number(insp.available_qty),
    })
  } catch (e) { error.value = (e as Error).message }
}
function removeLine(index: number) { form.lines.splice(index, 1) }
const totalQty = computed(() => form.lines.reduce((sum, l) => sum + Number(l.qty || 0), 0))
async function create() {
  if (!form.work_order_id || !form.warehouse_id) { error.value = '工单和仓库必填'; return }
  if (!form.lines.length) { error.value = '请至少添加一行入库明细（扫菲码 / 按款号选扎）'; return }
  if (form.lines.some(l => !l.inspection_id || Number(l.qty) <= 0)) { error.value = '每行都必须有总检单且件数大于 0'; return }
  if (form.lines.some(l => Number(l.qty) > Number(l.available))) { error.value = '件数不能超过总检合格可用余额'; return }
  saving.value = true; error.value = ''
  try {
    const payload = {
      receipt_no: form.receipt_no.trim(), work_order_id: form.work_order_id, warehouse_id: form.warehouse_id,
      lines: form.lines.map(l => ({ bundle_id: l.bundle_id, inspection_id: l.inspection_id, qty: Number(l.qty) })),
    }
    if (editingId.value) {
      await api(`/finished-receipts/${editingId.value}`, { method: 'PATCH', body: JSON.stringify(payload) })
      notice.value = '入库单已更新'
    } else {
      const res = await api<{ receipt_no?: string }>('/finished-receipts', { method: 'POST', body: JSON.stringify(payload) })
      notice.value = `成品入库单已创建${res.receipt_no ? `（单号 ${res.receipt_no}）` : ''}`
    }
    modal.value = ''; editingId.value = ''; await load()
  } catch (e) { error.value = (e as Error).message } finally { saving.value = false }
}
async function approve(row: any) {
  saving.value = true; error.value = ''
  try {
    await api(`/finished-receipts/${row.id}/approve`, { method: 'POST', body: JSON.stringify({ version: row.version }) })
    notice.value = '成品入库已审核'; await load()
  } catch (e) { error.value = (e as Error).message } finally { saving.value = false }
}
/* 入库单可作废不可删除：作废保留单据与审计，已入库的回补库存 */
async function voidReceipt(row: any) {
  const reason = window.prompt(`确认作废入库单 ${row.receipt_no || row.id}？\n已入库的库存将回补。请输入作废原因：`)
  if (!reason) return
  saving.value = true; error.value = ''
  try {
    await api(`/finished-receipts/${row.id}/void`, { method: 'POST', body: JSON.stringify({ version: row.version, reason }) })
    notice.value = '入库单已作废'; await load()
  } catch (e) { error.value = (e as Error).message } finally { saving.value = false }
}
onMounted(load)
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div><h2>成品入库</h2><p class="sub">总检通过后成品入库；本厂与外协回货合格品统一入库</p></div>
      <div class="head-actions">
        <ThreeStateTabs v-model="state" :counts="stateCounts" />
        <button v-if="canWrite" type="button" class="btn-primary" @click="openCreate">＋ 新建入库单</button>
      </div>
    </header>
    <p v-if="error" class="alert-error">{{ error }}</p>
    <p v-if="notice" class="alert-ok">{{ notice }}</p>
    <div class="query-bar">
      <input v-model.trim="query.keyword" placeholder="搜索单号/工单/款号/品名" @keyup.enter="load">
      <DatePicker v-model="query.date_from" placeholder="开始日期"/>
      <DatePicker v-model="query.date_to" placeholder="结束日期"/>
      <button type="button" class="btn-outline" @click="load">查询</button>
    </div>
    <PageState :loading="loading" />
    <div v-if="!loading" class="table-wrap">
      <table>
        <thead><tr><th>入库单号</th><th>工单</th><th>产品名称/款号</th><th>款式</th><th>仓库</th><th>数量</th><th>状态</th><th>创建时间</th><th>操作</th></tr></thead>
        <tbody>
          <tr v-for="r in filtered" :key="r.id">
            <td><b>{{ r.receipt_no || r.id }}</b></td>
            <td>{{ r.work_order_code || r.work_order_id || '—' }}</td>
            <td>{{ r.product_name || '—' }}<small v-if="r.style_no" class="text-muted" style="display:block">{{ r.style_no }}</small></td>
            <td>{{ r.style_name || '—' }}</td>
            <td>{{ r.warehouse_name || r.warehouse_id || '—' }}</td>
            <td>{{ r.qty ?? '—' }}</td>
            <td><span class="status" :class="r.status">{{ statusText[r.status] || r.status }}</span></td>
            <td>{{ r.created_at ? formatMicros(r.created_at) : '—' }}</td>
            <td class="ops">
              <button v-if="canWrite && r.status === 'draft'" type="button" class="btn-mini" :disabled="saving" @click="openEdit(r)">编辑</button>
              <button v-if="canWrite && r.status !== 'approved' && r.status !== 'voided' && r.status !== 'reversed'" type="button" class="btn-mini" :disabled="saving" @click="approve(r)">审核入库</button>
              <button v-if="canWrite && r.status !== 'voided' && r.status !== 'reversed'" type="button" class="btn-mini danger" :disabled="saving" @click="voidReceipt(r)">作废</button>
              <EvidenceCapture biz-type="finished_receipt" :biz-id="r.id" label="入库取证" />
            </td>
          </tr>
          <tr v-if="!filtered.length"><td colspan="9" class="empty">当前状态下暂无入库单</td></tr>
        </tbody>
      </table>
    </div>

    <ModalDialog v-if="modal === 'create'" :title="editingId ? '编辑成品入库单' : '新建成品入库单'" width="min(1100px, 92vw)" @close="modal = ''; editingId = ''">
      <p v-if="error" class="alert-error">{{ error }}</p>
      <div class="form-grid">
        <label>入库单号<input v-model="form.receipt_no" placeholder="留空自动生成（RKD-日期-流水）" :disabled="!!editingId"></label>
        <label>仓库*<select v-model="form.warehouse_id"><option value="">请选择</option>
          <option v-for="w in warehouses" :key="w.id" :value="w.id">{{ w.code }} · {{ w.name }}</option></select></label>
        <label>工单<input :value="workOrders.find(w => w.id === form.work_order_id)?.work_order_code || form.work_order_id || '选扎后自动带出'" readonly></label>
      </div>
      <div class="picker-bar">
        <label>选择可以入库的工单
          <select v-model="selectedReceivableWorkOrderId" :disabled="receivablePickerLoading" @change="onReceivableWorkOrderChange">
            <option value="">请选择工单</option>
            <option v-for="w in receivableWorkOrders" :key="w.work_order_id" :value="w.work_order_id">
              {{ w.work_order_code }} · {{ w.product_name || w.style_no || '—' }} · 可入 {{ w.total_available_qty }}
            </option>
          </select>
        </label>
        <button type="button" class="btn-outline" :disabled="receivablePickerLoading" @click="loadReceivableWorkOrders(editingId)">{{ receivablePickerLoading ? '加载中…' : '刷新可入库工单' }}</button>
      </div>
      <p v-if="!receivablePickerLoading && !receivableWorkOrders.length" class="hint">当前没有总检通过但尚未成品入库的裁床单和扎号。</p>
      <div v-if="selectedReceivableWorkOrder" class="receivable-picker">
        <div class="workorder-info">
          <div><span>工单</span><b>{{ selectedReceivableWorkOrder.work_order_code }}</b></div>
          <div><span>产品名称 / 款号</span><b>{{ selectedReceivableWorkOrder.product_name || '—' }} / {{ selectedReceivableWorkOrder.style_no || '—' }}</b></div>
          <div><span>款式</span><b>{{ selectedReceivableWorkOrder.style_name || '—' }}</b></div>
          <div><span>可入库扎号</span><b>{{ selectedReceivableWorkOrder.bundles.length }} 个 / {{ selectedReceivableWorkOrder.total_available_qty }} 件</b></div>
        </div>
        <div class="receivable-picker-head">
          <b>可入库裁床单与扎号</b>
          <button type="button" class="btn-mini" @click="selectAllReceivableBundles">全选</button>
          <button type="button" class="btn-mini" @click="clearSelectedReceivableBundles">清空勾选</button>
        </div>
        <div class="table-wrap">
          <table class="picker-table">
            <thead><tr><th style="width:46px">勾选</th><th>裁床单号</th><th>扎号</th><th>颜色</th><th>尺码</th><th>合格数量</th><th>可入余额</th><th>总检单号</th></tr></thead>
            <tbody>
              <tr v-for="b in selectedReceivableWorkOrder.bundles" :key="b.bundle_id">
                <td><input type="checkbox" :checked="isReceivableBundleSelected(b.bundle_id)" @change="toggleReceivableBundle(b)"></td>
                <td>{{ b.cutting_no || '—' }}</td>
                <td><b>{{ b.bundle_no }}</b></td>
                <td>{{ b.color || '—' }}</td><td>{{ b.size || '—' }}</td>
                <td>{{ b.passed_qty }}</td><td>{{ b.available_qty }}</td>
                <td>{{ b.inspection_no || '—' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
      <div class="lines-head">
        <h4>入库明细（扫菲码 / 按款号选扎，件数默认为总检合格件数）</h4>
        <BundleEntryPicker label="＋ 扫菲码 / 按款号选扎" @select="onEntryBundle" />
      </div>
      <div class="table-wrap">
        <table class="lines-table">
          <thead><tr><th>扎号</th><th>品名</th><th>款号</th><th>颜色</th><th>码数</th><th>总检单号</th><th style="width:110px">件数</th><th>可入余额</th><th style="width:64px">操作</th></tr></thead>
          <tbody>
            <tr v-for="(l, i) in form.lines" :key="l.bundle_id">
              <td><b>{{ l.bundle_no }}</b></td>
              <td>{{ l.product_name || '—' }}</td>
              <td>{{ l.style_no || '—' }}</td>
              <td>{{ l.color || '—' }}</td>
              <td>{{ l.size || '—' }}</td>
              <td>{{ l.inspection_no || '—' }}</td>
              <td><input v-model.number="l.qty" type="number" min="1" :max="l.available"></td>
              <td>{{ l.available }}</td>
              <td><button type="button" class="btn-mini danger" @click="removeLine(i)">删除</button></td>
            </tr>
            <tr v-if="!form.lines.length"><td colspan="9" class="empty">暂无明细，可勾选上方工单扎号，或点击「扫菲码 / 按款号选扎」添加；件数取该扎已确认总检单的合格件数（扣除已入库）</td></tr>
          </tbody>
          <tfoot v-if="form.lines.length"><tr><td colspan="6">合计</td><td><b>{{ totalQty }}</b></td><td colspan="2"></td></tr></tfoot>
        </table>
      </div>
      <template #footer>
        <button type="button" class="btn-outline" @click="modal = ''; editingId = ''">取消</button>
        <button type="button" class="btn-primary" :disabled="saving || !form.work_order_id || !form.warehouse_id || !form.lines.length" @click="create">{{ editingId ? '保存修改' : '创建' }}</button>
      </template>
    </ModalDialog>
  </div>
</template>

<style scoped>
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; flex-wrap: wrap; margin-bottom: 14px; }
h2 { margin: 0; font-size: 18px; font-weight: 600; }
h4 { font-size: 13px; margin: 14px 0 8px; }
.sub { margin: 4px 0 0; color: #8A9099; font-size: 12px; }
.head-actions { display: flex; gap: 10px; align-items: center; }
.btn-primary { padding: 7px 14px; border: 0; border-radius: 7px; background: linear-gradient(135deg,#2F6BFF,#5B8BFF); color: #fff; font-size: 13px; cursor: pointer; }
.btn-primary:disabled { opacity: .55; }
.btn-outline { padding: 6px 12px; border: 1px solid #DDE3EE; border-radius: 7px; background: #fff; font-size: 12px; cursor: pointer; }
.btn-mini { padding: 3px 8px; margin-right: 4px; border: 1px solid #E5E8EF; border-radius: 6px; background: #fff; font-size: 12px; cursor: pointer; }
.btn-mini.danger { color: #DC2626; }
.query-bar { display: flex; gap: 8px; align-items: center; flex-wrap: wrap; margin-bottom: 12px; }
.query-bar input { padding: 6px 8px; border: 1px solid #DDE3EE; border-radius: 6px; font-size: 12px; min-width: 180px; }
.alert-error { color: #DC2626; background: #FEF2F2; border: 1px solid #FECACA; padding: 8px 12px; border-radius: 7px; font-size: 12px; }
.alert-ok { color: #16A34A; background: #F0FDF4; border: 1px solid #BBF7D0; padding: 8px 12px; border-radius: 7px; font-size: 12px; }
.status { padding: 2px 8px; border-radius: 9px; font-size: 12px; background: #F1F3F7; }
.status.approved { background: #DCFCE7; color: #16A34A; }
.empty { text-align: center; color: #8A9099; padding: 20px; }
.form-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.form-grid label { display: flex; flex-direction: column; gap: 5px; font-size: 12px; color: #4E5562; }
.form-grid input, .form-grid select { padding: 6px 8px; border: 1px solid #DDE3EE; border-radius: 6px; font-size: 12px; }
.picker-bar { display: flex; align-items: flex-end; gap: 10px; margin: 14px 0 8px; flex-wrap: wrap; }
.picker-bar label { display: flex; flex-direction: column; gap: 5px; font-size: 12px; color: #4E5562; flex: 1; min-width: 260px; }
.picker-bar select { padding: 6px 8px; border: 1px solid #DDE3EE; border-radius: 6px; font-size: 12px; }
.hint { color: #8A9099; font-size: 12px; margin: 6px 0; }
.receivable-picker { border: 1px solid #E5EAF2; border-radius: 8px; padding: 10px; margin-bottom: 12px; background: #FAFCFF; }
.workorder-info { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 8px 16px; font-size: 12px; padding-bottom: 10px; border-bottom: 1px dashed #E5EAF2; margin-bottom: 10px; }
.workorder-info span { display: block; color: #8A9099; margin-bottom: 3px; }
.receivable-picker-head { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; font-size: 12px; margin-bottom: 8px; }
.receivable-picker-head span { color: #8A9099; }
.picker-table { width: 100%; border-collapse: collapse; }
.picker-table th, .picker-table td { padding: 5px 8px; border-bottom: 1px solid #eef2f7; text-align: left; font-size: 12px; }
.picker-table thead th { background: #f8fafc; color: #475569; }
.lines-head { display: flex; justify-content: space-between; align-items: center; margin: 14px 0 8px; }
.lines-head h4 { margin: 0; }
.lines-table { width: 100%; border-collapse: collapse; }
.lines-table th, .lines-table td { padding: 6px 8px; border-bottom: 1px solid #eef2f7; text-align: left; font-size: 12px; }
.lines-table thead th { background: #f8fafc; color: #475569; }
.lines-table tfoot td { background: #f8fafc; }
.lines-table input { width: 100%; min-width: 0; padding: 5px 7px; border: 1px solid #DDE3EE; border-radius: 6px; font-size: 12px; }
</style>
