<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import ModalDialog from './ModalDialog.vue'
import PageState from './PageState.vue'
import FilterSelect from './FilterSelect.vue'

/**
 * 返工/补件复检窗口：沿用「录入总检」的双列信息 + 问题件明细布局，
 * 自动带出返工单关联的扎、工单、裁床、产品、颜色/尺码、问题件、工序、返工人等已有信息。
 * 按件复检：一件只复检一次，结果三选一（合格 / 继续返工 / 报废）。
 */
const props = defineProps<{
  order: any
  sourceType?: 'final_inspection' | 'process_inspection'
  inspectionId?: string
  inspection?: any
}>()
const emit = defineEmits<{ close: []; saved: [payload: { resultText: string; problemRecorded: boolean }] }>()

const loading = ref(false)
const saving = ref(false)
const error = ref('')
const remark = ref('')
const result = ref<'passed' | 'rework' | 'scrapped'>('passed')
const localInspection = ref<any>(null)
const inspectorName = ref('当前登录用户')
const employees = ref<any[]>([])
const reportedProcesses = ref<any[]>([])
/* 工序问题行：同一问题件可登记多个工序问题，问题件号固定为当前问题件 */
const problemRows = ref<any[]>([])

const source = computed(() => props.sourceType || props.order?.source_type || 'final_inspection')
const sourceId = computed(() => props.inspectionId || props.order?.inspection_id || '')
const qty = computed(() => Math.max(1, Number(props.order?.qty || 1)))
const passedQty = computed(() => result.value === 'passed' ? qty.value : 0)
const reworkQty = computed(() => result.value === 'rework' ? qty.value : 0)
const scrappedQty = computed(() => result.value === 'scrapped' ? qty.value : 0)
const resultText = computed(() => result.value === 'passed' ? '合格' : result.value === 'rework' ? '继续返工' : '报废')
const inspection = computed(() => props.inspection || localInspection.value || {})
const bundleId = computed(() => inspection.value.bundle_id || props.order?.bundle_id || '')
const basePieceNo = computed(() => props.order?.piece_no || piece.value?.piece_no || '')
const employeeOptions = computed(() => employees.value.map((e: any) => ({ value: e.id, label: `${e.employee_no || e.code || ''} ${e.name || ''}`.trim() })))
const processOptions = computed(() => reportedProcesses.value.map((p: any) => ({ value: p.process_snapshot_id, label: `${p.sequence_no ? p.sequence_no + '. ' : ''}${p.process_name || p.process_code || ''}` })))

const piece = computed(() => {
  const o = props.order || {}
  const pieces: any[] = inspection.value.pieces || []
  return pieces.find((p: any) => o.piece_no && p.piece_no === o.piece_no)
    || pieces.find((p: any) => p.disposal !== 'scrapped' && p.reason && p.reason === o.reason)
    || pieces.find((p: any) => p.disposal !== 'scrapped')
    || null
})

const info = computed(() => {
  const o = props.order || {}
  const ins = inspection.value || {}
  const p = piece.value || {}
  const styleNo = ins.style_no || o.style_no || ins.product_code || o.product_code || ''
  const productName = ins.product_name || o.product_name || ''
  return {
    reworkNo: o.rework_no || '—',
    inspectionNo: ins.inspection_no || o.inspection_no || '—',
    workOrderCode: ins.work_order_code || o.work_order_code || '—',
    cuttingNo: ins.cutting_no || o.cutting_no || '—',
    productText: [styleNo, productName].filter(Boolean).join(' · ') || '—',
    specColor: [ins.color || o.color, ins.spec, ins.size || o.size].filter(Boolean).join(' / ') || '—',
    bundleNo: ins.bundle_no || o.bundle_no || '—',
    pieceNo: o.piece_no || p.piece_no || '—',
    processText: [o.process_code || p.process_code, o.process_name || p.process_name].filter(Boolean).join(' · ') || '—',
    reason: o.reason || p.reason || '—',
    operatorName: p.operator_name || '—',
    workerName: o.employee_name || '—',
  }
})

function initProblemRows() {
  const o = props.order || {}
  const p = piece.value || {}
  /* 返工单上的工序/原因/返工人为当前最新问题（复检发现其他工序问题时原返工单已更新），优先取返工单字段 */
  let snapshotID = o.process_snapshot_id || p.process_snapshot_id || ''
  if (!snapshotID) {
    const code = o.process_code || p.process_code || ''
    const hit = code ? reportedProcesses.value.find((x: any) => x.process_code === code) : null
    if (hit) snapshotID = hit.process_snapshot_id
  }
  const reason = o.reason || p.reason || ''
  const operatorID = o.employee_id || p.operator_employee_id || ''
  problemRows.value = [{ piece_no: basePieceNo.value || '', process_snapshot_id: snapshotID, reason, operator_employee_id: operatorID, existing: true }]
}
function addProblemRow() {
  problemRows.value.push({ piece_no: basePieceNo.value || '', process_snapshot_id: '', reason: '', operator_employee_id: '', existing: false })
}
function removeProblemRow(index: number) { problemRows.value.splice(index, 1) }
async function onProblemProcessChange(row: any) {
  row.operator_employee_id = ''
  if (!row.process_snapshot_id || !bundleId.value) return
  try {
    const res = await api<{ employee_id: string }>(`/bundles/${encodeURIComponent(bundleId.value)}/process-operator?process_snapshot_id=${encodeURIComponent(row.process_snapshot_id)}`, {}, { silent: true })
    if (res.employee_id) row.operator_employee_id = res.employee_id
  } catch { /* 查不到允许手选 */ }
}

async function loadContext() {
  loading.value = true
  try {
    const jobs: Promise<unknown>[] = []
    jobs.push(api<{ user?: { employee_name?: string; login_name?: string } }>('/me', {}, { silent: true })
      .then(res => { inspectorName.value = res.user?.employee_name || res.user?.login_name || inspectorName.value })
      .catch(() => { /* 保持默认 */ }))
    if (!props.inspection && sourceId.value) {
      jobs.push((async () => {
        try {
          const path = source.value === 'process_inspection' ? '/process-inspections' : '/final-inspections'
          const res = await api<{ items: any[] }>(path, {}, { silent: true })
          localInspection.value = (res.items || []).find(item => item.id === sourceId.value) || null
        } catch { localInspection.value = null }
      })())
    }
    await Promise.all(jobs)
    const bid = bundleId.value
    const [procRes, empRes] = await Promise.all([
      bid ? api<{ items: any[] }>(`/process-inspections/reported-processes?bundle_id=${encodeURIComponent(bid)}`, {}, { silent: true }).catch(() => ({ items: [] })) : Promise.resolve({ items: [] }),
      api<{ items: any[] }>('/employees', {}, { silent: true }).catch(() => ({ items: [] })),
    ])
    reportedProcesses.value = procRes.items || []
    employees.value = empRes.items || []
    initProblemRows()
  } finally {
    loading.value = false
  }
}

async function submit() {
  const order = props.order
  if (!order?.id) return
  /* 新增的工序问题行必须选择工序；原返工单已有行无工序快照时不阻塞正常复检 */
  const activeProblems = problemRows.value.filter(r => r.process_snapshot_id || !r.existing)
  if (activeProblems.some(r => !r.process_snapshot_id)) {
    error.value = '工序问题必须选择问题工序'
    return
  }
  saving.value = true
  error.value = ''
  try {
    const res = await api<{ problem_recorded?: boolean }>(`/rework-orders/${order.id}/reinspections`, {
      method: 'POST',
      body: JSON.stringify({
        inspected_qty: qty.value,
        passed_qty: passedQty.value,
        rework_qty: reworkQty.value,
        scrapped_qty: scrappedQty.value,
        remark: remark.value,
        piece_reinspect: true,
        problems: activeProblems.map(r => ({
          piece_no: basePieceNo.value || '',
          process_snapshot_id: r.process_snapshot_id || '',
          reason: String(r.reason || '').trim(),
          operator_employee_id: r.operator_employee_id || '',
          existing: !!r.existing,
        })),
      }),
    })
    if (res?.problem_recorded) emit('saved', { resultText: `原工序复检${resultText.value}，新工序问题已生成返工单`, problemRecorded: true })
    else emit('saved', { resultText: resultText.value, problemRecorded: false })
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    saving.value = false
  }
}

onMounted(loadContext)
</script>

<template>
  <ModalDialog :title="order?.kind === 'remake' ? '补件复检' : '返工复检'" width="80vw" @close="emit('close')">
    <PageState :loading="loading" />
    <div v-if="error" class="notice error">{{ error }}</div>
    <div class="form-grid">
      <div class="field"><label>{{ order?.kind === 'remake' ? '补件单号' : '返工单号' }}</label><input class="readonly-input" :value="info.reworkNo" readonly></div>
      <div class="field"><label>来源检验单</label><input class="readonly-input" :value="info.inspectionNo" readonly></div>
      <div class="field"><label>生产扎</label><input class="readonly-input" :value="info.bundleNo" readonly></div>
      <div class="field"><label>生产工单</label><input class="readonly-input" :value="info.workOrderCode" readonly></div>
      <div class="field"><label>裁床单号</label><input class="readonly-input" :value="info.cuttingNo" readonly></div>
      <div class="field"><label>产品名称/款号</label><input class="readonly-input" :value="info.productText" readonly></div>
      <div class="field"><label>颜色/规格/尺码</label><input class="readonly-input" :value="info.specColor" readonly></div>
      <div class="field"><label>复检数量</label><input class="readonly-input" :value="qty" readonly></div>
      <div class="field"><label class="required">复检结果</label>
        <select v-model="result">
          <option value="passed">合格</option>
          <option value="rework">继续返工</option>
          <option value="scrapped">报废</option>
        </select>
      </div>
      <div class="field"><label>合格数（自动计算）</label><input class="readonly-input" :value="passedQty" readonly></div>
      <div class="field"><label>返工责任人（返修人）</label><input class="readonly-input" :value="info.workerName" readonly></div>
      <div class="field"><label>复检人</label><input class="readonly-input" :value="inspectorName" readonly></div>
      <div class="field full"><label>备注</label><input v-model.trim="remark" placeholder="可选"></div>
    </div>
    <div class="field full piece-block">
      <div class="piece-head">
        <label>工序问题登记（只能登记当前问题件，可添加多个工序问题）</label>
        <button type="button" class="button secondary small" @click="addProblemRow">+ 添加工序问题</button>
      </div>
      <div class="table-wrap">
        <table class="piece-grid">
          <thead><tr><th style="width:180px">问题件</th><th style="min-width:200px">问题工序</th><th style="min-width:190px">返工原因</th><th style="min-width:190px">原工序报工人</th><th style="width:64px">操作</th></tr></thead>
          <tbody>
            <tr v-for="(row, index) in problemRows" :key="index">
              <td><input class="readonly-input" :value="basePieceNo || '—'" readonly></td>
              <td><FilterSelect v-model="row.process_snapshot_id" :options="processOptions" wide placeholder="选择该件问题工序" @change="onProblemProcessChange(row)" /></td>
              <td><input v-model.trim="row.reason" placeholder="如 打折/浮线/破洞"></td>
              <td><FilterSelect v-model="row.operator_employee_id" :options="employeeOptions" placeholder="自动带出，可手选" /></td>
              <td><button type="button" class="button link text-danger" @click="removeProblemRow(index)">删除</button></td>
            </tr>
            <tr v-if="!problemRows.length"><td colspan="5" class="text-muted" style="text-align:center;padding:18px">暂无工序问题，点击「+ 添加工序问题」添加；问题件只能为当前问题件</td></tr>
          </tbody>
          <tfoot>
            <tr>
              <th>合计</th>
              <th colspan="2">复检 {{ qty }} 件 · 合格 {{ passedQty }} 件</th>
              <th colspan="2">{{ resultText }} {{ qty }} 件 · 工序问题 {{ problemRows.length }} 项</th>
            </tr>
          </tfoot>
        </table>
      </div>
    </div>
    <div class="notice">复检数量 = 合格 + 继续返工 + 报废；合格数量会生成新的总检记录（原总检不覆盖），并按可入余额参与成品入库；如该件又出现其他工序问题，可点击「+ 添加工序问题」增加多行（问题件只能为当前问题件），保存后原工序复检结果照常记录，新工序问题会作为新的返工单写入原总检单，不新建总检单，并等待重新复检。</div>
    <template #footer>
      <button class="button secondary" @click="emit('close')">取消</button>
      <button class="button" :disabled="saving || loading" @click="submit">{{ saving ? '保存中…' : '保存复检' }}</button>
    </template>
  </ModalDialog>
</template>

<style scoped>
.readonly-input { background: #f8fafc; color: #475569; }
.piece-block { margin-top: 16px; }
.piece-head { display: flex; align-items: center; justify-content: space-between; margin-bottom: 8px; }
.piece-head label { font-weight: 600; }
.piece-grid { width: 100%; border-collapse: collapse; }
.piece-grid th, .piece-grid td { padding: 6px 8px; border-bottom: 1px solid #eef2f7; text-align: left; vertical-align: middle; }
.piece-grid thead th { background: #f8fafc; font-size: 12px; color: #475569; }
.piece-grid tfoot th { background: #f8fafc; font-size: 12px; color: #475569; }
.piece-grid input, .piece-grid select { width: 100%; min-width: 0; }
</style>
