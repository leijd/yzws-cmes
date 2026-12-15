<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api, statusText } from '../api'
import { usePermissions } from '../permissions'
import ModalDialog from '../components/ModalDialog.vue'
import PageState from '../components/PageState.vue'
import FilterSelect from '../components/FilterSelect.vue'
import EvidenceCapture from '../components/EvidenceCapture.vue'
import BundleEntryPicker from '../components/BundleEntryPicker.vue'
import RelatedOrdersDialog from '../components/RelatedOrdersDialog.vue'

const { has } = usePermissions()
const canWrite = computed(() => has('work_order:write'))
const inspections = ref<any[]>([])
const workOrders = ref<any[]>([])
const bundles = ref<any[]>([])
const employees = ref<any[]>([])
const bundleParts = ref<any[]>([])
const currentUser = ref<{ employee_id?: string; employee_name?: string }>({})
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const notice = ref('')
const modal = ref(false)
const form = reactive({ inspection_no: '', work_order_id: '', process_snapshot_id: '', bundle_id: '', part_text: '', inspected_qty: 1, passed_qty: 1, rework_qty: 0, scrapped_qty: 0, inspector_employee_id: '', remark: '' })
/* 列与总检表格保持一致；巡检工序信息附在「产品名称/款号」列下方 */
const inspectionColumnDefs = [
  { key: 'cutting', label: '裁床单号' },
  { key: 'product', label: '产品名称/款号' },
  { key: 'style', label: '款式' },
  { key: 'color', label: '颜色' },
  { key: 'size', label: '码数' },
  { key: 'bundle_no', label: '扎号' },
  { key: 'inspected_qty', label: '检验数' },
  { key: 'passed_qty', label: '合格' },
  { key: 'rework_qty', label: '返工' },
  { key: 'scrapped_qty', label: '报废' },
  { key: 'inspector', label: '巡检人' },
  { key: 'status', label: '状态' },
] as const
const inspectionColumnStorageKey = 'process-inspection-visible-columns'
const visibleInspectionColumns = reactive<Record<string, boolean>>(Object.fromEntries(inspectionColumnDefs.map(col => [col.key, true])))
try {
  const saved = JSON.parse(localStorage.getItem(inspectionColumnStorageKey) || '{}')
  Object.keys(visibleInspectionColumns).forEach(key => { if (typeof saved[key] === 'boolean') visibleInspectionColumns[key] = saved[key] })
} catch { /* ignore bad saved prefs */ }
watch(visibleInspectionColumns, value => localStorage.setItem(inspectionColumnStorageKey, JSON.stringify(value)), { deep: true })
const inspectionColumnPanel = ref(false)
const relatedDialog = ref<{ inspectionId: string; inspectionNo: string; kind: 'rework' | 'scrap' } | null>(null)
function openRelated(item: any, kind: 'rework' | 'scrap') { relatedDialog.value = { inspectionId: item.id, inspectionNo: item.inspection_no, kind } }

const workOrderOptions = computed(() => workOrders.value.map(w => ({ value: w.id, label: `${w.work_order_code} · ${w.product_name}` })))
const employeeOptions = computed(() => employees.value.map(e => ({ value: e.id, label: `${e.employee_no || ''} ${e.name}`.trim() })))
/* 工序选项：仅所选扎已报工的工序（含报工总数，作为巡检数上限） */
const reportedTasks = ref<any[]>([])
const processOptions = computed(() => reportedTasks.value.map(t => ({ value: t.process_snapshot_id, label: `${t.process_name} · 已报工 ${t.reported_qty}` })))
const actualQty = ref(0)
/* 问题件登记：与总检表单一致；件数按问题件号去重统计，未登记时沿用手工填写数 */
const pieceRows = ref<any[]>([])
const normPieceNo = (s: any) => String(s || '').trim().replace(/[\s　]+/g, '')
const reworkPieceCount = computed(() => new Set(pieceRows.value.filter(r => r.disposal !== 'scrapped' && normPieceNo(r.piece_no)).map(r => normPieceNo(r.piece_no))).size)
const scrapPieceCount = computed(() => new Set(pieceRows.value.filter(r => r.disposal === 'scrapped' && normPieceNo(r.piece_no)).map(r => normPieceNo(r.piece_no))).size)
const effectiveReworkQty = computed(() => pieceRows.value.length ? reworkPieceCount.value : Number(form.rework_qty || 0))
const effectiveScrappedQty = computed(() => pieceRows.value.length ? scrapPieceCount.value : Number(form.scrapped_qty || 0))
const passedQty = computed(() => Math.max(0, Number(actualQty.value || 0) - effectiveReworkQty.value - effectiveScrappedQty.value))
const bundleOptions = computed(() => bundles.value.filter(b => !form.work_order_id || b.work_order_id === form.work_order_id).map(b => ({ value: b.id, label: `扎 ${b.bundle_no} · ${b.color}/${b.size} · ${b.current_qty}件` })))
const statusTextMap: Record<string, string> = { pending: '待确认', confirmed: '已确认' }
const selectedBundle = computed(() => bundles.value.find(b => b.id === form.bundle_id) || null)
const selectedBundleSummary = computed(() => {
  const b = selectedBundle.value
  if (!b) return { cuttingNo: '', product: '', specColor: '' }
  return {
    cuttingNo: b.cutting_no || '—',
    product: [b.style_no, b.product_name].filter(Boolean).join(' · ') || '—',
    specColor: [b.color, b.spec, b.size].filter(Boolean).join(' / ') || '—',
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
  reportedTasks.value = []
  form.process_snapshot_id = ''
  pieceRows.value = []
  if (!form.work_order_id) { form.bundle_id = ''; bundleParts.value = []; return }
  const bundle = bundles.value.find(b => b.work_order_id === form.work_order_id)
  if (bundle) { form.bundle_id = bundle.id; setBundleQty(bundle); void loadBundleParts(bundle.id); void loadReportedProcesses(bundle.id); void loadQualitySplit(bundle.id) } else { form.bundle_id = ''; bundleParts.value = []; qualitySplit.value = null }
}

/* 该扎已报工的工序（巡检工序选项与巡检数上限的数据来源） */
async function loadReportedProcesses(bundleID: string) {
  reportedTasks.value = []
  form.process_snapshot_id = ''
  if (!bundleID) return
  try {
    const res = await api<{ items: any[] }>(`/process-inspections/reported-processes?bundle_id=${encodeURIComponent(bundleID)}`, {}, { silent: true })
    reportedTasks.value = res.items || []
    if (reportedTasks.value.length === 1) {
      form.process_snapshot_id = reportedTasks.value[0].process_snapshot_id
      void loadInspectionActualQty()
    }
  } catch { reportedTasks.value = [] }
}

/* 该扎该工序审核后实际件数：合格=实际-不合格-报废 */
async function loadInspectionActualQty() {
  actualQty.value = 0
  form.inspected_qty = 0
  if (!form.bundle_id) return
  try {
    const query = `?include_pending=1${form.process_snapshot_id ? `&process_snapshot_id=${encodeURIComponent(form.process_snapshot_id)}` : ''}`
    const res = await api<{ actual_qty: number }>(`/bundles/${form.bundle_id}/inspection-actual-qty${query}`, {}, { silent: true })
    actualQty.value = Number(res.actual_qty || 0)
    form.inspected_qty = actualQty.value
  } catch {
    actualQty.value = 0
    form.inspected_qty = 0
  }
}

function setBundleQty(bundle: any) {
  actualQty.value = 0
  form.inspected_qty = 0; form.passed_qty = 0; form.rework_qty = 0; form.scrapped_qty = 0
  form.part_text = ''
  void loadInspectionActualQty()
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
  pieceRows.value = []
  const bundle = bundles.value.find(x => x.id === form.bundle_id)
  if (bundle) { form.work_order_id = bundle.work_order_id; setBundleQty(bundle) }
  void loadBundleParts(form.bundle_id)
  void loadReportedProcesses(form.bundle_id)
  void loadQualitySplit(form.bundle_id)
}

function onProcessChange() { void loadInspectionActualQty() }

/* 问题件明细：一行一个部位问题，同一问题件号多行为同一件多部位 */
function blankPieceRow() {
  const used = pieceRows.value.map(r => { const m = /(\d+)\s*$/.exec(normPieceNo(r.piece_no)); return m ? Number(m[1]) : 0 })
  const next = (used.length ? Math.max(...used) : 0) + 1
  return { piece_no: `问题件${next}`, disposal: 'rework', process_snapshot_id: form.process_snapshot_id, reason: '', operator_employee_id: '' }
}
function addPieceRow() { pieceRows.value.push(blankPieceRow()) }
function removePieceRow(index: number) { pieceRows.value.splice(index, 1) }
/* 选问题工序后按扎号+工序反查报工人，自动带出；查不到留空允许手选 */
async function onPieceProcessChange(row: any) {
  row.operator_employee_id = ''
  if (!row.process_snapshot_id || !form.bundle_id) return
  try {
    const res = await api<{ employee_id: string; employee_name: string }>(`/bundles/${form.bundle_id}/process-operator?process_snapshot_id=${row.process_snapshot_id}`, {}, { silent: true })
    if (res.employee_id) row.operator_employee_id = res.employee_id
  } catch { /* 查不到允许手填 */ }
}

/* 扫菲码/裁床单或按款号选扎：与报工同一入口，选中后自动带出工单、扎、数量与部位 */
async function onEntryBundle(b: any) {
  if (!b?.bundle_id || !b?.work_order_id) return
  let target = bundles.value.find(x => x.id === b.bundle_id)
  if (!target) {
    target = { id: b.bundle_id, work_order_id: b.work_order_id, bundle_no: b.bundle_no, color: b.color, size: b.size, current_qty: b.current_qty, cutting_no: b.cutting_no || '', product_code: b.product_code || '', product_name: b.product_name || '', spec: '', bed_no: b.bed_no || '', part_text: '' }
    bundles.value = [...bundles.value, target]
  }
  form.work_order_id = b.work_order_id
  form.bundle_id = b.bundle_id
  pieceRows.value = []
  setBundleQty(target)
  await loadBundleParts(b.bundle_id)
  if (b.part_name && partOptions.value.includes(b.part_name)) form.part_text = b.part_name
  void loadReportedProcesses(b.bundle_id)
  void loadQualitySplit(b.bundle_id)
}

function openCreate() {
  Object.assign(form, { inspection_no: '', work_order_id: '', process_snapshot_id: '', bundle_id: '', part_text: '', inspected_qty: 0, passed_qty: 0, rework_qty: 0, scrapped_qty: 0, inspector_employee_id: currentUser.value.employee_id || '', remark: '' })
  actualQty.value = 0; reportedTasks.value = []; bundleParts.value = []; pieceRows.value = []; qualitySplit.value = null; error.value = ''; modal.value = true
}

async function createInspection() {
  if (!form.work_order_id || !form.process_snapshot_id || !form.bundle_id || actualQty.value <= 0) { error.value = '请选择工单、工序和扎，且该扎该工序需有审核后实际件数'; return }
  const rows = pieceRows.value.filter(r => normPieceNo(r.piece_no) || r.process_snapshot_id || String(r.reason || '').trim() || r.operator_employee_id)
  if (rows.some(r => !normPieceNo(r.piece_no))) { error.value = '问题件号必填'; return }
  const disposalMap = new Map<string, string>()
  for (const r of rows) {
    const no = normPieceNo(r.piece_no)
    const prev = disposalMap.get(no)
    if (prev && prev !== r.disposal) { error.value = `问题件 ${no} 的处置方式只能取其一（不能既是返工件又是报废件）`; return }
    disposalMap.set(no, r.disposal)
  }
  if (effectiveReworkQty.value + effectiveScrappedQty.value > actualQty.value) { error.value = `返工件数+报废件数不能大于实际件数 ${actualQty.value}`; return }
  saving.value = true; error.value = ''
  try {
    const pieces = rows.map(r => ({ piece_no: normPieceNo(r.piece_no), disposal: r.disposal, process_snapshot_id: r.process_snapshot_id || '', reason: String(r.reason || '').trim() || null, operator_employee_id: r.operator_employee_id || null }))
    await api('/process-inspections', { method: 'POST', body: JSON.stringify({ ...form, inspected_qty: actualQty.value, passed_qty: passedQty.value, rework_qty: effectiveReworkQty.value, scrapped_qty: effectiveScrappedQty.value, pieces }) })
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

/* 报废补做：生成补做单（kind=remake） */
async function createRemake(item: any) {
  const qtyText = window.prompt(`补做数量（报废 ${item.scrapped_qty}，已生成补做单和已转缺件的部分不可再补）`, String(item.scrapped_qty || 0))
  if (!qtyText) return
  const qty = Number(qtyText)
  if (!qty || qty <= 0) { error.value = '补做数量必须大于零'; return }
  const reason = window.prompt('补做原因', '报废重做')
  if (!reason) return
  error.value = ''
  try {
    const result = await api<{ rework_no: string }>(`/process-inspections/${item.id}/rework`, { method: 'POST', body: JSON.stringify({ qty, reason, kind: 'remake' }) })
    notice.value = `补做单已创建：${result.rework_no}，请到“返工复检”分派和报工`; await load()
  } catch (e) { error.value = (e as Error).message }
}

/* 报废补不了：主管级转缺件，扎继续流转 */
async function convertToShortage(item: any) {
  const qtyText = window.prompt(`转缺件数量（报废 ${item.scrapped_qty}，已生成补做单和已转缺件的部分不可再转）`, String(item.scrapped_qty || 0))
  if (!qtyText) return
  const qty = Number(qtyText)
  if (!qty || qty <= 0) { error.value = '缺件数量必须大于零'; return }
  const reason = window.prompt('缺件原因（必填，如：面料不足无法补做）', '')
  if (!reason || !reason.trim()) { error.value = '缺件原因必填'; return }
  error.value = ''
  try {
    await api(`/process-inspections/${item.id}/shortage`, { method: 'POST', body: JSON.stringify({ qty, reason: reason.trim() }) })
    notice.value = `已转缺件 ${qty} 件，该扎可按缺件继续流转`; await load()
  } catch (e) { error.value = (e as Error).message }
}

/* 该扎质量分量构成（合格在流/返工中/补做中/缺件/报废） */
const qualitySplit = ref<any>(null)
const qualitySplitText = computed(() => {
  const s = qualitySplit.value
  if (!s) return ''
  const parts: string[] = []
  if (Number(s.rework) > 0) parts.push(`返工中 ${s.rework}`)
  if (Number(s.remake) > 0) parts.push(`补做中 ${s.remake}`)
  if (Number(s.shortage) > 0) parts.push(`缺件 ${s.shortage}`)
  if (Number(s.scrapped) > 0) parts.push(`报废待处理 ${s.scrapped}`)
  return parts.length ? parts.join(' · ') : ''
})
async function loadQualitySplit(bundleID: string) {
  qualitySplit.value = null
  if (!bundleID) return
  try {
    qualitySplit.value = await api<any>(`/bundles/${bundleID}/quality-split`, {}, { silent: true })
  } catch { qualitySplit.value = null }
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
          <th v-if="visibleInspectionColumns.cutting" class="cutting-col">裁床单号</th>
          <th v-if="visibleInspectionColumns.product">产品名称/款号</th>
          <th v-if="visibleInspectionColumns.style">款式</th>
          <th v-if="visibleInspectionColumns.color">颜色</th>
          <th v-if="visibleInspectionColumns.size">码数</th>
          <th v-if="visibleInspectionColumns.bundle_no">扎号</th>
          <th v-if="visibleInspectionColumns.inspected_qty">检验数</th>
          <th v-if="visibleInspectionColumns.passed_qty">合格</th>
          <th v-if="visibleInspectionColumns.rework_qty">返工</th>
          <th v-if="visibleInspectionColumns.scrapped_qty">报废</th>
          <th v-if="visibleInspectionColumns.inspector">巡检人</th>
          <th v-if="visibleInspectionColumns.status">状态</th>
          <th class="fixed-col fixed-action">操作</th>
        </tr></thead>
        <tbody>
          <tr v-for="item in inspections" :key="item.id">
            <td class="fixed-col fixed-no"><strong>{{ item.inspection_no }}</strong></td>
            <td v-if="visibleInspectionColumns.cutting" class="cutting-col">{{ item.cutting_no || '—' }}</td>
            <td v-if="visibleInspectionColumns.product"><strong>{{ item.style_no || item.product_code || '—' }}</strong><small class="text-muted" style="display:block">{{ item.product_name || '—' }}</small><small class="text-muted" style="display:block">{{ item.process_code }} · {{ item.process_name }}</small></td>
            <td v-if="visibleInspectionColumns.style">{{ item.style_name || '—' }}</td>
            <td v-if="visibleInspectionColumns.color">{{ item.color || '—' }}</td>
            <td v-if="visibleInspectionColumns.size">{{ item.size || '—' }}</td>
            <td v-if="visibleInspectionColumns.bundle_no">{{ item.bundle_no || '—' }}</td>
            <td v-if="visibleInspectionColumns.inspected_qty">{{ item.inspected_qty }}</td>
            <td v-if="visibleInspectionColumns.passed_qty">{{ item.passed_qty }}</td>
            <td v-if="visibleInspectionColumns.rework_qty" :class="{ 'text-danger': item.rework_qty > 0 }">{{ item.rework_qty }}</td>
            <td v-if="visibleInspectionColumns.scrapped_qty">{{ item.scrapped_qty }}</td>
            <td v-if="visibleInspectionColumns.inspector">{{ item.inspector_name || '未记录' }}</td>
            <td v-if="visibleInspectionColumns.status"><span class="status" :class="item.status">{{ statusTextMap[item.status] || statusText[item.status] || item.status }}</span></td>
            <td class="fixed-col fixed-action"><button v-if="canWrite && item.status === 'pending'" class="button link" @click="confirmInspection(item)">确认</button><button class="button link" @click="openRelated(item, 'rework')">返工单</button><button class="button link" @click="openRelated(item, 'scrap')">报废单</button><button v-if="canWrite && item.status === 'confirmed' && item.scrapped_qty > 0" class="button link" @click="createRemake(item)">生成补做单</button><button v-if="canWrite && item.status === 'confirmed' && item.scrapped_qty > 0" class="button link text-danger" @click="convertToShortage(item)">转缺件</button><EvidenceCapture biz-type="line_inspection" :biz-id="item.id" label="线检取证" /></td>
          </tr>
        </tbody>
      </table>
      <PageState :empty="!inspections.length" />
    </div>
  </section>

  <RelatedOrdersDialog v-if="relatedDialog" :source-type="'process_inspection'" :inspection-id="relatedDialog.inspectionId" :inspection-no="relatedDialog.inspectionNo" :kind="relatedDialog.kind" @close="relatedDialog=null" @changed="load" />

  <ModalDialog v-if="modal" title="新增过程巡检" :width="modalWidth" bodyClass="inspection-modal" @close="modal = false">
    <div v-if="error" class="notice error">{{ error }}</div>
    <BundleEntryPicker style="margin-bottom: 14px" @select="onEntryBundle" />
    <div class="form-grid">
      <div class="field"><label>巡检单号</label><input v-model.trim="form.inspection_no" placeholder="留空自动生成"></div>
      <div class="field"><label class="required">生产扎</label><FilterSelect v-model="form.bundle_id" :options="bundleOptions" wide placeholder="选择可巡检的扎" @change="onBundleChange" /></div>
      <div class="field"><label class="required">工序</label><FilterSelect v-model="form.process_snapshot_id" :options="processOptions" wide placeholder="选择工序（仅含该扎已报工的工序）" @change="onProcessChange" /><small v-if="form.bundle_id && !reportedTasks.length" class="text-danger">该扎还没有报工记录，不能巡检</small></div>
      <div class="field"><label>生产工单</label><input class="readonly-input" :value="selectedBundle?.work_order_code || workOrders.find(w => w.id === form.work_order_id)?.work_order_code || '—'" readonly></div>
      <div class="field"><label>裁床单号</label><input class="readonly-input" :value="selectedBundleSummary.cuttingNo" readonly></div>
      <div class="field"><label>产品名称/款号</label><input class="readonly-input" :value="selectedBundleSummary.product" readonly></div>
      <div class="field"><label>颜色/规格/尺码</label><input class="readonly-input" :value="selectedBundleSummary.specColor" readonly></div>
      <div class="field"><label class="required">实际件数（该工序已审）</label><input class="readonly-input" :value="actualQty" readonly></div>
      <div class="field"><label>合格数（自动计算）</label><input class="readonly-input" :value="passedQty" readonly></div>
      <div class="field"><label>不合格数</label><input v-model.number="form.rework_qty" type="number" min="0" :max="actualQty" :disabled="pieceRows.length > 0"></div>
      <div class="field"><label>报废数</label><input v-model.number="form.scrapped_qty" type="number" min="0" :max="actualQty" :disabled="pieceRows.length > 0"></div>
      <div class="field"><label>巡检人</label><input class="readonly-input" :value="currentUser.employee_name || '当前登录用户'" readonly></div>
      <div class="field full"><label>备注</label><input v-model.trim="form.remark"></div>
    </div>
    <div class="field full">
      <div class="piece-head"><label>问题件登记（合格件不录入，只登记有问题的件；登记后按件号去重自动计算返工/报废数）</label><button type="button" class="button secondary small" @click="addPieceRow">+ 添加问题件</button></div>
      <div class="table-wrap"><table class="piece-grid"><thead><tr><th style="width:260px">问题件</th><th style="width:120px">处置方式</th><th style="min-width:200px">问题工序</th><th style="min-width:170px">返工原因</th><th style="min-width:190px">原工序报工人</th><th style="width:64px">操作</th></tr></thead><tbody>
        <tr v-for="(row, index) in pieceRows" :key="index"><td><input v-model.trim="row.piece_no" placeholder="问题件 N"></td><td><select v-model="row.disposal"><option value="rework">返工</option><option value="scrapped">报废</option></select></td><td><FilterSelect v-model="row.process_snapshot_id" :options="processOptions" placeholder="选择工序（报废可空）" @change="onPieceProcessChange(row)" /></td><td><input v-model.trim="row.reason" placeholder="非必填，如：打折/浮线/破洞"></td><td><FilterSelect v-model="row.operator_employee_id" :options="employeeOptions" placeholder="自动带出，可手选" /></td><td><button type="button" class="button link text-danger" @click="removePieceRow(index)">删除</button></td></tr>
        <tr v-if="!pieceRows.length"><td colspan="6" class="text-muted" style="text-align:center;padding:18px">暂无问题件，点击「+ 添加问题件」登记；同一件衣服多个部位返工时，新增多行、填同一个问题件号</td></tr>
      </tbody><tfoot><tr><th>合计</th><th colspan="2">返工件数（按件号去重）{{ reworkPieceCount }}</th><th colspan="2">报废件数（按件号去重）{{ scrapPieceCount }}</th><th></th></tr></tfoot></table></div>
    </div>
    <div v-if="qualitySplitText" class="notice">该扎质量分量：{{ qualitySplitText }}</div>
    <div class="notice">实际件数为该扎该工序审核后件数；合格数 = 实际件数 - 返工件数 - 报废件数；确认后不合格品自动返工给相关车工。</div>
    <template #footer><button class="button secondary" @click="modal = false">取消</button><button class="button" :disabled="saving || actualQty <= 0 || effectiveReworkQty + effectiveScrappedQty > actualQty || !form.process_snapshot_id" @click="createInspection">保存</button></template>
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
.inspection-list-table { width: max-content; min-width: 1660px; border-collapse: separate; border-spacing: 0; }
.inspection-list-table th, .inspection-list-table td { padding: 10px 12px; text-align: left; vertical-align: middle; white-space: nowrap; background: #fff; border-bottom: 1px solid #e2e8f0; border-right: 1px solid #f1f5f9; }
.inspection-list-table thead th { position: sticky; top: 0; z-index: 5; color: #475569; font-weight: 600; background: #f8fafc; }
.inspection-list-table .fixed-col { position: sticky; z-index: 3; }
.inspection-list-table thead .fixed-col { z-index: 6; }
.inspection-list-table .fixed-no { left: 0; width: 170px; min-width: 170px; }
.inspection-list-table .cutting-col { width: 120px; min-width: 120px; max-width: 120px; white-space: normal; word-break: break-all; line-height: 1.25; }
.inspection-list-table .fixed-action { right: 0; width: 200px; min-width: 200px; max-width: 200px; white-space: normal; border-left: 1px solid #e2e8f0; }
.inspection-list-table .fixed-action button { margin: 2px 4px 2px 0; }
.inspection-list-table tbody tr:hover .fixed-col { background: #f8fafc; }
.readonly-input { background: #f8fafc; color: #475569; }
/* 页面与弹窗字体最小 12pt */
.page-header, .page-header button,
.panel, .panel button, .panel input, .panel select, .panel th, .panel td, .panel label,
.inspection-modal, .inspection-modal button, .inspection-modal input, .inspection-modal select, .inspection-modal label, .inspection-modal small { font-size: 12pt; }
.inspection-modal .form-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
.inspection-modal .form-field-wide { grid-column: 1 / -1; }
/* 表单项占满剩余宽度 */
.inspection-modal .field > input { display: block; width: 100%; box-sizing: border-box; }
.form-grid :deep(.filter-select) { display: block; width: 100%; }
.form-grid :deep(.filter-select) > input { width: 100%; min-width: 0; box-sizing: border-box; }
.piece-head { display: flex; align-items: center; justify-content: space-between; margin-bottom: 8px; }
.piece-head label { font-weight: 600; }
.piece-grid { width: 100%; border-collapse: collapse; }
.piece-grid th, .piece-grid td { padding: 6px 8px; border-bottom: 1px solid #eef2f7; text-align: left; vertical-align: middle; }
.piece-grid thead th, .piece-grid tfoot th { background: #f8fafc; font-size: 12px; color: #475569; }
.piece-grid input, .piece-grid select { width: 100%; min-width: 0; }
</style>
