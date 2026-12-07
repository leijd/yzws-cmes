<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../api'
import { usePermissions } from '../permissions'
import { todayISO } from '../date'
import DatePicker from '../components/DatePicker.vue'
import FilterSelect from '../components/FilterSelect.vue'
import ModalDialog from '../components/ModalDialog.vue'
import PageState from '../components/PageState.vue'

/* 物料出库：仓管登记出库单（一单可多物料明细，可指定领料人），领料人（通常线长）确认后扣减库存。
 * 出库单号留空自动生成 CKD-{yyyyMMdd}-{当天流水}；出库单可作废不可删除。 */
const { has } = usePermissions()
const route = useRoute()
const canIssue = computed(() => has('inventory:issue'))
const canConfirm = computed(() => has('inventory:issue_confirm') || has('inventory:issue'))
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const notice = ref('')
const tab = ref<'issue' | 'confirm'>(route.query.tab === 'confirm' || !canIssue.value ? 'confirm' : 'issue')

const workOrders = ref<any[]>([])
const warehouses = ref<any[]>([])
const materials = ref<any[]>([])
const employees = ref<any[]>([])
const stock = ref<any[]>([])
const issues = ref<any[]>([])
const pending = ref<any[]>([])
const issueModal = ref(false)
const expanded = ref<Record<string, boolean>>({})

const statusText: Record<string, string> = { posted: '已出库', pending_confirm: '待领取确认', reversed: '已作废' }
const confirmText: Record<string, string> = { none: '直接发放', pending: '待确认', confirmed: '已确认' }
const form = reactive({ issue_no: '', issue_date: '', work_order_id: '', warehouse_id: '', purpose: '', operator_employee_id: '', receiver_employee_id: '', remark: '', lines: [] as any[] })

const workOrderOptions = computed(() => workOrders.value.map(w => ({ value: w.id, label: `${w.work_order_code} · ${w.product_name || ''}` })))
const warehouseOptions = computed(() => warehouses.value.map(w => ({ value: w.id, label: `${w.code} · ${w.name}` })))
const materialOptions = computed(() => materials.value.map(m => ({ value: m.id, label: `${m.code} · ${m.name}` })))
const employeeOptions = computed(() => employees.value.map(e => ({ value: e.id, label: e.name })))
const materialOf = (id: string) => materials.value.find(m => m.id === id)
function lineStock(line: any) {
  if (!line.material_id || !form.warehouse_id) return '—'
  const row = stock.value.find(r => r.material_id === line.material_id && r.warehouse_id === form.warehouse_id)
  return row ? `${row.qty} ${row.unit || ''}`.trim() : '0'
}

async function load() {
  if (!canIssue.value && !canConfirm.value) return
  if (tab.value === 'issue' && !canIssue.value) tab.value = 'confirm'
  if (tab.value === 'confirm' && !canConfirm.value) tab.value = 'issue'
  loading.value = true; error.value = ''
  try {
    const [wo, wh, m, e, inv] = await Promise.all([
      api<{ items: any[] }>('/work-orders'), api<{ items: any[] }>('/warehouses'),
      api<{ items: any[] }>('/materials'), api<{ items: any[] }>('/employees'),
      api<{ items: any[] }>('/inventory/summary'),
    ])
    workOrders.value = wo.items; warehouses.value = wh.items; materials.value = m.items; employees.value = e.items; stock.value = inv.items
    const tasks: Promise<any>[] = []
    if (canIssue.value) tasks.push(api<{ items: any[] }>('/material-issues').then(r => { issues.value = r.items }))
    if (canConfirm.value) tasks.push(api<{ items: any[] }>('/material-issues/pending-confirm').then(r => { pending.value = r.items }))
    await Promise.all(tasks)
  } catch (e) { error.value = (e as Error).message } finally { loading.value = false }
}

function blankLine() { return { material_id: '', qty: '', remark: '' } }
function openIssue() {
  error.value = ''
  Object.assign(form, { issue_no: '', issue_date: todayISO(), work_order_id: '', warehouse_id: '', purpose: '', operator_employee_id: '', receiver_employee_id: '', remark: '', lines: [blankLine()] })
  issueModal.value = true
}
function addLine() { form.lines.push(blankLine()) }
function removeLine(index: number) {
  form.lines.splice(index, 1)
  if (!form.lines.length) form.lines.push(blankLine())
}

async function createIssue() {
  if (!form.work_order_id || !form.warehouse_id) { error.value = '工单和仓库必填'; return }
  const lines = form.lines.filter(l => l.material_id || String(l.qty).trim())
  if (!lines.length || lines.some(l => !l.material_id || !(Number(l.qty) > 0))) { error.value = '每行都必须选择物料并填写大于 0 的数量'; return }
  saving.value = true; error.value = ''
  try {
    const res = await api<{ status: string; issue_no: string }>('/material-issues', { method: 'POST', body: JSON.stringify({
      issue_no: form.issue_no.trim(), issue_date: form.issue_date, work_order_id: form.work_order_id, warehouse_id: form.warehouse_id,
      lines: lines.map(l => ({ material_id: l.material_id, qty: String(l.qty), remark: l.remark || null })),
      purpose: form.purpose || null, operator_employee_id: form.operator_employee_id || null,
      receiver_employee_id: form.receiver_employee_id || null, remark: form.remark || null,
    }) })
    issueModal.value = false
    notice.value = res.status === 'pending_confirm' ? `出库单 ${res.issue_no} 已开具，已通知领料人确认` : `出库单 ${res.issue_no} 已发放并扣减库存`
    await load()
  } catch (e) { error.value = (e as Error).message } finally { saving.value = false }
}

async function confirmIssue(item: any) {
  error.value = ''
  try {
    await api(`/material-issues/${item.id}/confirm`, { method: 'POST', body: JSON.stringify({ version: item.version, reason: '' }) })
    notice.value = `出库单 ${item.issue_no} 已确认，库存已扣减`
    await load()
    window.dispatchEvent(new CustomEvent('clothp-material-outbound-changed'))
  } catch (e) { error.value = (e as Error).message }
}

/* 出库单可作废不可删除：已出库的作废后库存回补 */
async function voidIssue(item: any) {
  const reason = window.prompt(`请输入作废出库单 ${item.issue_no} 的原因${item.status === 'posted' ? '（作废后库存回补）' : ''}`)
  if (!reason) return
  error.value = ''
  try { await api(`/material-issues/${item.id}/reverse`, { method: 'POST', body: JSON.stringify({ reason }) }); notice.value = '出库单已作废'; await load() } catch (e) { error.value = (e as Error).message }
}

function toggleExpand(id: string) { expanded.value[id] = !expanded.value[id] }
function fmtQty(value: unknown) {
  const n = Number(value)
  if (!Number.isFinite(n)) return String(value ?? '—')
  return String(Number(n.toFixed(4)))
}

onMounted(() => { void load() })
</script>
<template>
  <div class="page-header">
    <div><h1>物料出库</h1><p>仓管登记出库（一单可多物料明细）；领料人确认后才扣减库存；出库单可作废不可删除</p></div>
    <div class="header-actions"><button v-if="canIssue && tab === 'issue'" class="button" @click="openIssue">+ 新增出库单</button><button class="button secondary" @click="load">刷新</button></div>
  </div>
  <div v-if="error" class="notice error">{{ error }}</div>
  <div v-if="notice" class="notice success">{{ notice }}</div>
  <PageState :loading="loading" :error="error" @retry="load" />
  <div v-if="!loading" class="tabs">
    <button v-if="canIssue" :class="{ active: tab === 'issue' }" @click="tab = 'issue'; load()">出库登记</button>
    <button v-if="canConfirm" :class="{ active: tab === 'confirm' }" @click="tab = 'confirm'; load()">领取确认 <span v-if="pending.length" class="tab-badge">{{ pending.length }}</span></button>
  </div>

  <div v-if="tab === 'issue' && !loading" class="table-wrap">
    <table><thead><tr><th></th><th>出库单号</th><th>日期</th><th>工单</th><th>仓库</th><th>物料明细</th><th>数量合计</th><th>领料人</th><th>状态</th><th>操作</th></tr></thead><tbody>
      <template v-for="item in issues" :key="item.id">
        <tr>
          <td><button class="button link" :title="expanded[item.id] ? '收起明细' : '展开明细'" @click="toggleExpand(item.id)">{{ expanded[item.id] ? '▾' : '▸' }}</button></td>
          <td><strong>{{ item.issue_no }}</strong></td><td>{{ item.issue_date }}</td><td>{{ item.work_order_code }}</td><td>{{ item.warehouse_name }}</td>
          <td>{{ item.material_name || '—' }}<small v-if="item.line_count > 1" class="text-muted" style="display:block">共 {{ item.line_count }} 条明细</small></td>
          <td>{{ fmtQty(item.qty) }} {{ item.issue_unit }}</td><td>{{ item.receiver_name || item.operator_name || '—' }}</td>
          <td>{{ statusText[item.status] || item.status }} / {{ confirmText[item.confirm_status] || '—' }}</td>
          <td><button v-if="item.status === 'posted' || item.status === 'pending_confirm'" class="button link text-danger" @click="voidIssue(item)">作废</button><span v-else class="text-muted">—</span></td>
        </tr>
        <tr v-if="expanded[item.id]" class="line-detail-row">
          <td></td>
          <td colspan="9">
            <table class="line-detail-table"><thead><tr><th>物料</th><th>规格</th><th>数量</th><th>单位</th><th>备注</th></tr></thead><tbody>
              <tr v-for="line in item.lines || []" :key="line.id"><td>{{ line.material_code }} · {{ line.material_name }}</td><td>{{ line.specification || '—' }}</td><td>{{ fmtQty(line.qty) }}</td><td>{{ line.unit }}</td><td>{{ line.remark || '—' }}</td></tr>
              <tr v-if="!(item.lines || []).length"><td colspan="5" class="text-muted">无明细记录</td></tr>
            </tbody></table>
          </td>
        </tr>
      </template>
    </tbody></table>
    <PageState :empty="!issues.length" />
  </div>

  <div v-if="tab === 'confirm' && !loading" class="table-wrap">
    <table><thead><tr><th></th><th>出库单号</th><th>日期</th><th>工单</th><th>物料明细</th><th>数量合计</th><th>仓库</th><th>用途</th><th>操作</th></tr></thead><tbody>
      <template v-for="item in pending" :key="item.id">
        <tr>
          <td><button class="button link" :title="expanded[item.id] ? '收起明细' : '展开明细'" @click="toggleExpand(item.id)">{{ expanded[item.id] ? '▾' : '▸' }}</button></td>
          <td><strong>{{ item.issue_no }}</strong></td><td>{{ item.issue_date }}</td><td>{{ item.work_order_code }}</td>
          <td>{{ item.material_name || '—' }}<small v-if="item.line_count > 1" class="text-muted" style="display:block">共 {{ item.line_count }} 条明细</small></td>
          <td>{{ fmtQty(item.qty) }} {{ item.unit }}</td><td>{{ item.warehouse_name }}</td><td>{{ item.purpose || '—' }}</td>
          <td><button class="button" @click="confirmIssue(item)">确认领取</button></td>
        </tr>
        <tr v-if="expanded[item.id]" class="line-detail-row">
          <td></td>
          <td colspan="8">
            <table class="line-detail-table"><thead><tr><th>物料</th><th>规格</th><th>数量</th><th>单位</th><th>备注</th></tr></thead><tbody>
              <tr v-for="line in item.lines || []" :key="line.id"><td>{{ line.material_code }} · {{ line.material_name }}</td><td>{{ line.specification || '—' }}</td><td>{{ fmtQty(line.qty) }}</td><td>{{ line.unit }}</td><td>{{ line.remark || '—' }}</td></tr>
              <tr v-if="!(item.lines || []).length"><td colspan="5" class="text-muted">无明细记录</td></tr>
            </tbody></table>
          </td>
        </tr>
      </template>
    </tbody></table>
    <PageState :empty="!pending.length" />
  </div>

  <ModalDialog v-if="issueModal" title="新增物料出库单" wide width="min(1200px, 96vw)" @close="issueModal = false">
    <div v-if="error" class="notice error">{{ error }}</div>
    <div class="form-grid">
      <div class="field"><label>出库单号</label><input v-model.trim="form.issue_no" placeholder="留空自动生成（CKD-日期-流水）"></div>
      <div class="field"><label>日期</label><DatePicker v-model="form.issue_date"/></div>
      <div class="field"><label class="required">工单</label><FilterSelect v-model="form.work_order_id" :options="workOrderOptions" placeholder="选择工单"/></div>
      <div class="field"><label class="required">仓库</label><FilterSelect v-model="form.warehouse_id" :options="warehouseOptions" placeholder="选择仓库"/></div>
      <div class="field"><label>用途</label><input v-model.trim="form.purpose" placeholder="选填，如 裁剪领料"></div>
      <div class="field"><label>经办人</label><FilterSelect v-model="form.operator_employee_id" :options="employeeOptions" placeholder="选填"/></div>
      <div class="field"><label>领料人</label><FilterSelect v-model="form.receiver_employee_id" :options="employeeOptions" placeholder="选填；填写后需对方确认"/></div>
      <div class="field"><label>备注</label><input v-model.trim="form.remark" placeholder="选填"></div>
    </div>
    <div class="lines-head">
      <h3>出库物料明细</h3>
      <button type="button" class="button secondary small" @click="addLine">+ 添加明细</button>
    </div>
    <div class="table-wrap lines-wrap">
      <table class="lines-table">
        <thead><tr><th style="min-width:260px">物料</th><th>规格</th><th style="width:130px">数量</th><th style="width:80px">单位</th><th style="width:120px">当前库存</th><th>备注</th><th style="width:70px">操作</th></tr></thead>
        <tbody>
          <tr v-for="(line, index) in form.lines" :key="index">
            <td><FilterSelect v-model="line.material_id" :options="materialOptions" placeholder="选择物料"/></td>
            <td><input :value="materialOf(line.material_id)?.specification || '—'" disabled></td>
            <td><input v-model="line.qty" inputmode="decimal" placeholder="0"></td>
            <td><input :value="materialOf(line.material_id)?.unit || '—'" disabled></td>
            <td><input :value="lineStock(line)" disabled></td>
            <td><input v-model.trim="line.remark" placeholder="选填"></td>
            <td><button type="button" class="button link text-danger" @click="removeLine(index)">删除</button></td>
          </tr>
        </tbody>
      </table>
    </div>
    <template #footer><button class="button secondary" @click="issueModal = false">取消</button><button class="button" :disabled="saving || !form.work_order_id || !form.warehouse_id || !form.lines.length" @click="createIssue">确认出库</button></template>
  </ModalDialog>
</template>
<style scoped>
.tabs{display:flex;gap:8px;margin:14px 0}
.tabs button{border:1px solid var(--border);background:#fff;border-radius:8px;padding:6px 14px;cursor:pointer}
.tabs button.active{border-color:#155eef;background:#eff4ff;color:#155eef}
.tab-badge{display:inline-block;margin-left:4px;background:#e5484d;color:#fff;border-radius:10px;padding:0 6px;font-size: 12px}
.form-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:14px}
.form-grid .full{grid-column:1/-1}
.lines-head{display:flex;justify-content:space-between;align-items:center;margin:16px 0 8px}
.lines-head h3{margin:0;font-size:14px}
.lines-wrap{max-height:46vh;overflow:auto;border:1px solid var(--border);border-radius:8px}
.lines-table{width:100%;border-collapse:collapse}
.lines-table th,.lines-table td{padding:6px 8px;border-bottom:1px solid #eef2f7;text-align:left;vertical-align:middle}
.lines-table thead th{position:sticky;top:0;background:#f8fafc;z-index:2;font-size:12px;color:#475569}
.lines-table input{width:100%;min-width:0}
.line-detail-row td{background:#f8fafc;padding:8px 12px}
.line-detail-table{width:100%;border-collapse:collapse;background:#fff;border:1px solid #e2e8f0;border-radius:6px}
.line-detail-table th,.line-detail-table td{padding:6px 10px;border-bottom:1px solid #eef2f7;text-align:left;font-size:12px}
.line-detail-table thead th{background:#f1f5f9;color:#475569}
</style>
