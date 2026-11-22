<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { api, statusText } from '../api'
import { usePermissions } from '../permissions'
import ModalDialog from '../components/ModalDialog.vue'
import PageState from '../components/PageState.vue'
import FilterSelect from '../components/FilterSelect.vue'
import EvidenceCapture from '../components/EvidenceCapture.vue'

const { has } = usePermissions()
const canWrite = computed(() => has('work_order:write'))
const inspections = ref<any[]>([])
const workOrders = ref<any[]>([])
const bundles = ref<any[]>([])
const employees = ref<any[]>([])
const tasks = ref<any[]>([])
const bundleParts = ref<any[]>([])
const currentUser = ref<{ employee_id?: string; employee_name?: string }>({})
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const notice = ref('')
const modal = ref(false)
const form = reactive({ inspection_no: '', work_order_id: '', process_snapshot_id: '', bundle_id: '', part_text: '', inspected_qty: 1, passed_qty: 1, rework_qty: 0, scrapped_qty: 0, inspector_employee_id: '', remark: '' })
const inspectionColumnDefs = [
  { key: 'cutting_no', label: '裁床单号' },
  { key: 'product', label: '款号/产品名称' },
  { key: 'spec_color', label: '规格/颜色' },
  { key: 'part', label: '部位' },
  { key: 'bundle', label: '扎' },
  { key: 'process', label: '工序' },
  { key: 'qtys', label: '巡检数/合格/返工/报废' },
  { key: 'inspector', label: '巡检人' },
  { key: 'status', label: '状态' },
] as const
const visibleInspectionColumns = reactive<Record<string, boolean>>(Object.fromEntries(inspectionColumnDefs.map(col => [col.key, true])))
const inspectionColumnPanel = ref(false)
const optionalInspectionColumns = computed(() => inspectionColumnDefs.filter(col => visibleInspectionColumns[col.key]))

const workOrderOptions = computed(() => workOrders.value.map(w => ({ value: w.id, label: `${w.work_order_code} · ${w.product_name}` })))
const processOptions = computed(() => tasks.value.map(t => ({ value: t.process_snapshot_id, label: `${t.process_code} · ${t.process_name}` })))
const bundleOptions = computed(() => bundles.value.filter(b => !form.work_order_id || b.work_order_id === form.work_order_id).map(b => ({ value: b.id, label: `扎 ${b.bundle_no} · ${b.color}/${b.size} · ${b.current_qty}件` })))
const employeeOptions = computed(() => employees.value.map(e => ({ value: e.id, label: e.name })))
const total = computed(() => Number(form.passed_qty || 0) + Number(form.rework_qty || 0) + Number(form.scrapped_qty || 0))
const statusTextMap: Record<string, string> = { pending: '待确认', confirmed: '已确认' }
const selectedBundle = computed(() => bundles.value.find(b => b.id === form.bundle_id) || null)
const selectedBundleSummary = computed(() => {
  const b = selectedBundle.value
  if (!b) return { cuttingNo: '', product: '', specColor: '' }
  return {
    cuttingNo: b.cutting_no || '—',
    product: [b.product_code, b.product_name].filter(Boolean).join(' · ') || '—',
    specColor: [b.spec, b.color, b.size].filter(Boolean).join(' / ') || '—',
  }
})
const partOptions = computed(() => bundleParts.value.map(part => part.part_name || part.part_code).filter(Boolean))
const modalWidth = `min(1320px, calc(100vw - ${window.innerWidth < 760 ? 28 : 224 + 56}px))`

async function load() {
  loading.value = true; error.value = ''
  try {
    const [pi, wo, b, e, me] = await Promise.all([
      api<{ items: any[] }>('/process-inspections'),
      api<{ items: any[] }>('/work-orders'),
      api<{ items: any[] }>('/bundles'),
      api<{ items: any[] }>('/employees'),
      api<{ user?: { employee_id?: string; employee_name?: string } }>('/me'),
    ])
    inspections.value = pi.items; workOrders.value = wo.items; bundles.value = b.items; employees.value = e.items
    currentUser.value = me.user || {}
  } catch (e) { error.value = (e as Error).message } finally { loading.value = false }
}

async function loadTasks() {
  tasks.value = []
  form.process_snapshot_id = ''
  if (!form.work_order_id) return
  try {
    const data = await api<{ items: any[] }>('/production-tasks?work_order_id=' + form.work_order_id)
    tasks.value = data.items.filter(t => !t.parent_task_id)
    if (tasks.value.length) form.process_snapshot_id = tasks.value[0].process_snapshot_id
    const bundle = bundles.value.find(b => b.work_order_id === form.work_order_id)
    if (bundle) { form.bundle_id = bundle.id; setBundleQty(bundle); void loadBundleParts(bundle.id) } else { form.bundle_id = ''; bundleParts.value = [] }
  } catch (e) { error.value = (e as Error).message }
}

function setBundleQty(bundle: any) {
  const qty = Number(bundle.current_qty || 1)
  form.inspected_qty = qty; form.passed_qty = qty; form.rework_qty = 0; form.scrapped_qty = 0
  form.part_text = ''
}

async function loadBundleParts(bundleID: string) {
  bundleParts.value = []
  form.part_text = ''
  if (!bundleID) return
  try {
    const res = await api<{ items: any[] }>(`/bundles/${bundleID}/parts`, {}, { silent: true })
    bundleParts.value = res.items || []
    if (partOptions.value.length === 1) form.part_text = partOptions.value[0]
  } catch {
    bundleParts.value = []
  }
}

function onBundleChange(bundleID: any) {
  form.bundle_id = String(bundleID || '')
  const bundle = bundles.value.find(x => x.id === form.bundle_id)
  if (bundle) setBundleQty(bundle)
  void loadBundleParts(form.bundle_id)
}

function openCreate() {
  Object.assign(form, { inspection_no: '', work_order_id: '', process_snapshot_id: '', bundle_id: '', part_text: '', inspected_qty: 1, passed_qty: 1, rework_qty: 0, scrapped_qty: 0, inspector_employee_id: currentUser.value.employee_id || '', remark: '' })
  tasks.value = []; bundleParts.value = []; error.value = ''; modal.value = true
}

async function createInspection() {
  if (!form.work_order_id || !form.process_snapshot_id || !form.bundle_id || !form.part_text || Number(form.inspected_qty) !== total.value) { error.value = '请选择工单、工序、扎、部位，且巡检数=合格+返工+报废'; return }
  saving.value = true; error.value = ''
  try {
    await api('/process-inspections', { method: 'POST', body: JSON.stringify({ ...form, inspected_qty: Number(form.inspected_qty), passed_qty: Number(form.passed_qty), rework_qty: Number(form.rework_qty), scrapped_qty: Number(form.scrapped_qty) }) })
    modal.value = false; notice.value = '过程巡检已保存，请确认后生效'; await load()
  } catch (e) { error.value = (e as Error).message } finally { saving.value = false }
}

async function confirmInspection(item: any) {
  error.value = ''
  try { await api(`/process-inspections/${item.id}/confirm`, { method: 'POST', body: JSON.stringify({ version: item.version }) }); notice.value = '过程巡检已确认'; await load() } catch (e) { error.value = (e as Error).message }
}

async function createRework(item: any) {
  const qtyText = window.prompt(`返工数量（可返工 ${item.rework_qty}）`, String(item.rework_qty || 0))
  if (!qtyText) return
  const qty = Number(qtyText)
  if (!qty || qty <= 0) { error.value = '返工数量必须大于零'; return }
  const reason = window.prompt('返工原因', '巡检发现尺寸偏差')
  if (!reason) return
  error.value = ''
  try {
    const result = await api<{ rework_no: string }>(`/process-inspections/${item.id}/rework`, { method: 'POST', body: JSON.stringify({ qty, reason }) })
    notice.value = `返工单已创建：${result.rework_no}，请到“返工复检”分派和报工`; await load()
  } catch (e) { error.value = (e as Error).message }
}

onMounted(load)
</script>

<template>
  <div class="page-header"><div><h1>过程巡检</h1><p>按工单工序和扎记录巡检结果，不合格可生成返工单</p></div><div class="header-actions"><button class="button secondary" @click="load">刷新</button><button v-if="canWrite" class="button" @click="openCreate">+ 巡检单</button></div></div>
  <div v-if="error" class="notice error">{{ error }}</div><div v-if="notice" class="notice success">{{ notice }}</div>
  <section class="panel">
    <PageState :loading="loading" />
    <div v-if="!loading" class="inspection-filter">
      <span class="text-muted">共 {{ inspections.length }} 条</span>
      <div class="column-picker">
        <button class="button secondary" @click="inspectionColumnPanel = !inspectionColumnPanel">列显示</button>
        <div v-if="inspectionColumnPanel" class="column-panel">
          <label v-for="col in inspectionColumnDefs" :key="col.key"><input type="checkbox" v-model="visibleInspectionColumns[col.key]"> {{ col.label }}</label>
          <button class="button link" @click="inspectionColumnPanel = false">完成</button>
        </div>
      </div>
    </div>
    <div v-if="!loading" class="table-wrap inspection-list-wrap">
      <table class="inspection-list-table">
        <thead><tr>
          <th class="fixed-col fixed-no">巡检单号</th>
          <th class="fixed-col fixed-wo">工单</th>
          <th v-for="col in optionalInspectionColumns" :key="col.key">{{ col.label }}</th>
          <th class="fixed-col fixed-action">操作</th>
        </tr></thead>
        <tbody>
          <tr v-for="item in inspections" :key="item.id">
            <td class="fixed-col fixed-no"><strong>{{ item.inspection_no }}</strong></td>
            <td class="fixed-col fixed-wo">{{ item.work_order_code }}</td>
            <td v-for="col in optionalInspectionColumns" :key="col.key">
              <template v-if="col.key === 'cutting_no'">{{ item.cutting_no || '—' }}</template>
              <template v-else-if="col.key === 'product'"><strong>{{ item.product_code || '—' }}</strong><small class="text-muted" style="display:block">{{ item.product_name || '—' }}</small></template>
              <template v-else-if="col.key === 'spec_color'">{{ [item.spec, item.color, item.size].filter(Boolean).join(' / ') || '—' }}</template>
              <template v-else-if="col.key === 'part'">{{ item.inspection_part || item.part_text || '—' }}</template>
              <template v-else-if="col.key === 'bundle'">{{ item.bundle_no }}<small class="text-muted" style="display:block">{{ item.color }} / {{ item.size }}</small></template>
              <template v-else-if="col.key === 'process'">{{ item.process_code }} · {{ item.process_name }}</template>
              <template v-else-if="col.key === 'qtys'">巡检 {{ item.inspected_qty }} · 合格 {{ item.passed_qty }} · 返工 <span :class="{ 'text-danger': item.rework_qty > 0 }">{{ item.rework_qty }}</span> · 报废 {{ item.scrapped_qty }}</template>
              <template v-else-if="col.key === 'inspector'">{{ item.inspector_name || '未记录' }}</template>
              <template v-else-if="col.key === 'status'"><span class="status" :class="item.status">{{ statusTextMap[item.status] || statusText[item.status] || item.status }}</span></template>
            </td>
            <td class="fixed-col fixed-action"><button v-if="canWrite && item.status === 'pending'" class="button link" @click="confirmInspection(item)">确认</button><button v-if="canWrite && item.status === 'confirmed' && item.rework_qty > 0" class="button link text-danger" @click="createRework(item)">生成返工单</button><EvidenceCapture biz-type="line_inspection" :biz-id="item.id" label="线检取证" /></td>
          </tr>
        </tbody>
      </table>
      <PageState :empty="!inspections.length" />
    </div>
  </section>

  <ModalDialog v-if="modal" title="新增过程巡检" :width="modalWidth" bodyClass="inspection-modal" @close="modal = false">
    <div v-if="error" class="notice error">{{ error }}</div>
    <div class="form-grid">
      <div class="field"><label>巡检单号</label><input v-model.trim="form.inspection_no" placeholder="留空自动生成"></div>
      <div class="field"><label class="required">生产工单</label><FilterSelect v-model="form.work_order_id" :options="workOrderOptions" placeholder="选择工单" @change="loadTasks" /></div>
      <div class="field"><label class="required">工序</label><FilterSelect v-model="form.process_snapshot_id" :options="processOptions" placeholder="选择工序" /></div>
      <div class="field"><label class="required">扎</label><FilterSelect v-model="form.bundle_id" :options="bundleOptions" placeholder="选择扎" @change="onBundleChange" /></div>
      <div class="field"><label>裁床单号</label><input class="readonly-input" :value="selectedBundleSummary.cuttingNo" readonly></div>
      <div class="field"><label>款号/产品名称</label><input class="readonly-input" :value="selectedBundleSummary.product" readonly></div>
      <div class="field"><label>规格/颜色</label><input class="readonly-input" :value="selectedBundleSummary.specColor" readonly></div>
      <div class="field form-field-wide"><label class="required">部位</label><FilterSelect v-model="form.part_text" :options="partOptions.map(value => ({ value, label: value }))" placeholder="请选择部位" wide wrap :panel-width="540" /></div>
      <div class="field"><label class="required">巡检数</label><input v-model.number="form.inspected_qty" type="number" min="1"></div>
      <div class="field"><label>合格</label><input v-model.number="form.passed_qty" type="number" min="0"></div>
      <div class="field"><label>返工</label><input v-model.number="form.rework_qty" type="number" min="0"></div>
      <div class="field"><label>报废</label><input v-model.number="form.scrapped_qty" type="number" min="0"></div>
      <div class="field"><label>巡检人</label><FilterSelect v-model="form.inspector_employee_id" :options="employeeOptions" :placeholder="`默认 ${currentUser.employee_name || '当前用户'}`" /></div>
      <div class="field full"><label>备注</label><input v-model.trim="form.remark"></div>
    </div>
    <div class="notice">巡检合计：{{ total }} / 巡检数 {{ form.inspected_qty }}；返工数大于 0 时，确认后可生成返工单。</div>
    <template #footer><button class="button secondary" @click="modal = false">取消</button><button class="button" :disabled="saving || Number(form.inspected_qty) !== total || !form.part_text" @click="createInspection">保存</button></template>
  </ModalDialog>
</template>

<style scoped>
.inspection-filter { display: flex; align-items: center; justify-content: flex-end; gap: 12px; padding: 12px 20px; border-bottom: 1px solid var(--border); }
.inspection-filter .text-muted { margin-right: auto; }
.column-picker { position: relative; }
.column-panel { position: absolute; right: 0; top: calc(100% + 6px); z-index: 20; display: flex; flex-direction: column; min-width: 200px; padding: 8px 12px; background: #fff; border: 1px solid var(--border); border-radius: 8px; box-shadow: 0 8px 24px rgba(15, 23, 42, .12); }
.column-panel label { display: flex; align-items: center; gap: 10px; padding: 6px 2px; font-size: 12px; white-space: nowrap; cursor: pointer; }
.column-panel input[type="checkbox"] { flex: 0 0 16px; width: 16px; min-width: 0; height: 16px; margin: 0; padding: 0; border: 1px solid #c7dcff; border-radius: 4px; box-shadow: none; accent-color: var(--primary); cursor: pointer; }
.column-panel .button.link { align-self: flex-end; margin-top: 6px; }
.inspection-list-wrap { max-width: 100%; overflow: auto; border-top: 1px solid var(--border); }
.inspection-list-table { width: max-content; min-width: 1500px; border-collapse: separate; border-spacing: 0; }
.inspection-list-table th, .inspection-list-table td { padding: 10px 12px; text-align: left; vertical-align: middle; white-space: nowrap; background: #fff; border-bottom: 1px solid #e2e8f0; border-right: 1px solid #f1f5f9; }
.inspection-list-table thead th { position: sticky; top: 0; z-index: 5; color: #475569; font-weight: 600; background: #f8fafc; }
.inspection-list-table .fixed-col { position: sticky; z-index: 3; }
.inspection-list-table thead .fixed-col { z-index: 6; }
.inspection-list-table .fixed-no { left: 0; width: 170px; min-width: 170px; }
.inspection-list-table .fixed-wo { left: 170px; width: 150px; min-width: 150px; }
.inspection-list-table .fixed-action { right: 0; width: 220px; min-width: 220px; border-left: 1px solid #e2e8f0; }
.inspection-list-table tbody tr:hover .fixed-col { background: #f8fafc; }
.readonly-input { background: #f8fafc; color: #475569; }
.inspection-modal { font-size: 12pt; }
.inspection-modal .form-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
.inspection-modal .form-field-wide { grid-column: 1 / -1; }
.inspection-modal .field > input,
.inspection-modal .field > .filter-select { width: 100%; }
.inspection-modal .field > .filter-select > input { width: 100%; min-width: 0; }
</style>
