<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { usePermissions } from '../permissions'
import ModalDialog from './ModalDialog.vue'
import PageState from './PageState.vue'
import ReworkReinspectDialog from './ReworkReinspectDialog.vue'

const props = defineProps<{
  sourceType: 'final_inspection' | 'process_inspection'
  inspectionId: string
  inspectionNo: string
  kind: 'rework' | 'scrap'
}>()
const emit = defineEmits<{ close: []; changed: [] }>()

const { has } = usePermissions()
const canWrite = computed(() => has('work_order:write'))
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const notice = ref('')
const reworkOrders = ref<any[]>([])
const scrapOrders = ref<any[]>([])
const remakeTarget = ref<any>(null)
const remakeForm = reactive({ qty: 1, reason: '' })

/* 按件返工复检：打开与总检类似的信息窗口，已有信息自动带出 */
const reinspectTarget = ref<any>(null)

const path = computed(() => props.sourceType === 'final_inspection' ? 'final-inspections' : 'process-inspections')
const title = computed(() => props.kind === 'rework' ? '关联返工单' : '关联报废单')
const reworkStatusText: Record<string, string> = { pending: '待分派', assigned: '返工中', reported: '已报工', completed: '已完成', cancelled: '已取消' }
const scrapStatusText: Record<string, string> = { pending: '待处理', remade: '已补做', shortage: '已转缺件', cancelled: '已取消' }

function reinspectedQty(o: any) { return Number(o.reinspected_qty || 0) }
function reinspectResultText(o: any) {
  if (reinspectedQty(o) <= 0) return '—'
  if (Number(o.reinspect_passed_qty || 0) > 0) return '合格'
  if (Number(o.reinspect_scrapped_qty || 0) > 0) return '报废'
  if (Number(o.reinspect_rework_qty || 0) > 0) return '继续返工'
  return '已复检'
}
/* 同件多条返工单共用同一次复检结果展示 */
function pieceResultText(o: any) {
  if (reinspectedQty(o) > 0) return reinspectResultText(o)
  /* 同件旧返工单已完成未单独记录复检时沿用同件复检结果；新一轮待复检单不沿用旧结果 */
  if (o.piece_no && o.status === 'completed') {
    const sibling = reworkOrders.value.find(x => x.piece_no === o.piece_no && reinspectedQty(x) > 0)
    if (sibling) return reinspectResultText(sibling)
  }
  return '—'
}
/* 同一问题件多条返工单只允许首个主单发起复检 */
function canReinspectOrder(o: any, index: number) {
  if (!canWrite.value || o.status === 'completed' || o.status === 'cancelled' || reinspectedQty(o) > 0) return false
  if (!o.piece_no) return true
  return !reworkOrders.value.slice(0, index).some(prev => prev.piece_no === o.piece_no && prev.status !== 'cancelled')
}
function duplicatePieceOrder(o: any, index: number) {
  return !!o.piece_no && reworkOrders.value.slice(0, index).some(prev => prev.piece_no === o.piece_no)
}
function openReinspect(o: any) {
  reinspectTarget.value = o
  error.value = ''; notice.value = ''
}
async function onReinspectSaved(payload: { resultText: string; problemRecorded: boolean }) {
  const target = reinspectTarget.value
  reinspectTarget.value = null
  notice.value = payload.problemRecorded
    ? `原工序复检已记录，新工序问题已生成返工单：${target?.piece_no || target?.rework_no || ''}`
    : `返工复检已保存：${target?.piece_no || target?.rework_no || ''} ${payload.resultText}`
  await load()
  emit('changed')
}

async function load() {
  loading.value = true; error.value = ''
  try {
    const res = await api<{ rework_orders: any[]; scrap_orders: any[] }>(`/${path.value}/${props.inspectionId}/related-orders`, {}, { silent: true })
    reworkOrders.value = res.rework_orders || []
    scrapOrders.value = res.scrap_orders || []
  } catch (e) { error.value = (e as Error).message } finally { loading.value = false }
}
function openRemake(scrap: any) {
  remakeTarget.value = scrap
  remakeForm.qty = Math.max(1, Number(scrap.qty || 0) - Number(scrap.remade_qty || 0))
  remakeForm.reason = scrap.reason || '报废补做'
  error.value = ''; notice.value = ''
}
async function submitRemake() {
  if (!remakeTarget.value) return
  if (!remakeForm.qty || Number(remakeForm.qty) <= 0 || !remakeForm.reason.trim()) { error.value = '补做数量和原因必填'; return }
  saving.value = true; error.value = ''
  try {
    const res = await api<{ rework_no: string }>(`/scrap-orders/${remakeTarget.value.id}/remake`, {
      method: 'POST', body: JSON.stringify({ qty: Number(remakeForm.qty), reason: remakeForm.reason.trim() }),
    })
    notice.value = `补做单已创建：${res.rework_no}`
    remakeTarget.value = null
    await load()
    emit('changed')
  } catch (e) { error.value = (e as Error).message; void load() } finally { saving.value = false }
}
onMounted(load)
</script>

<template>
  <ModalDialog :title="`${title} · ${inspectionNo}`" width="min(1100px, 92vw)" @close="emit('close')">
    <div v-if="error" class="notice error">{{ error }}</div>
    <div v-if="notice" class="notice success">{{ notice }}</div>
    <PageState :loading="loading" />
    <div v-if="!loading && kind === 'rework'" class="table-wrap">
      <table class="related-table"><thead><tr><th>返工单号</th><th>问题件号</th><th>返工工序</th><th>返工数</th><th>已报工</th><th>状态</th><th>返工人</th><th>原因</th><th>创建时间</th><th>复检结果</th><th class="action-col">操作</th></tr></thead><tbody>
        <tr v-for="(item, index) in reworkOrders" :key="item.id">
          <td><strong>{{ item.rework_no }}</strong></td>
          <td>{{ item.piece_no || '—' }}</td>
          <td>{{ [item.process_code, item.process_name].filter(Boolean).join(' · ') || '—' }}</td>
          <td>{{ item.qty }}</td><td>{{ item.reported_qty || 0 }}</td>
          <td><span class="status" :class="item.status">{{ reworkStatusText[item.status] || item.status }}</span></td>
          <td>{{ item.employee_name || '未分派' }}</td><td>{{ item.reason || '—' }}</td>
          <td>{{ item.created_at ? new Date(Number(item.created_at)/1000).toLocaleString() : '—' }}</td>
          <td>{{ pieceResultText(item) }}<span v-if="duplicatePieceOrder(item, index) && reinspectedQty(item) <= 0" class="text-muted">（同件）</span></td>
          <td class="action-col">
            <button v-if="canReinspectOrder(item, index)" type="button" class="button link" @click="openReinspect(item)">复检</button>
            <span v-else class="text-muted">{{ item.status === 'completed' ? '已完成' : item.status === 'cancelled' ? '已取消' : duplicatePieceOrder(item, index) ? '同件' : '—' }}</span>
          </td>
        </tr>
        <tr v-if="!reworkOrders.length"><td colspan="11" class="empty">该检验单暂无关联返工单</td></tr>
      </tbody></table>
    </div>
    <div v-if="!loading && kind === 'scrap'" class="table-wrap">
      <table class="related-table"><thead><tr><th>报废单号</th><th>问题件</th><th>报废数</th><th>工序</th><th>已补做</th><th>状态</th><th>原因</th><th class="action-col">操作</th></tr></thead><tbody>
        <template v-for="item in scrapOrders" :key="item.id">
          <tr><td><strong>{{ item.scrap_no }}</strong></td><td>{{ item.piece_no || '—' }}</td><td>{{ item.qty }}</td><td>{{ [item.process_code, item.process_name].filter(Boolean).join(' · ') || '—' }}</td><td>{{ item.remade_qty || 0 }}</td><td><span class="status" :class="item.status">{{ scrapStatusText[item.status] || item.status }}</span></td><td>{{ item.reason || '—' }}</td><td class="action-col"><button type="button" class="button secondary small" :disabled="item.remade_qty >= item.qty" @click="openRemake(item)">+ 添加补做单</button></td></tr>
          <tr v-if="item.remake_orders && item.remake_orders.length"><td colspan="8" class="remake-list"><b>补做单：</b><span v-for="r in item.remake_orders" :key="r.id" class="remake-chip">{{ r.rework_no }} · {{ r.qty }} 件 · {{ r.status }}</span></td></tr>
        </template>
        <tr v-if="!scrapOrders.length"><td colspan="8" class="empty">该检验单暂无关联报废单</td></tr>
      </tbody></table>
      <div v-if="remakeTarget" class="remake-form">
        <b>为报废单 {{ remakeTarget.scrap_no }} 添加补做单</b>
        <label>补做数量<input v-model.number="remakeForm.qty" type="number" min="1" :max="remakeTarget.qty - (remakeTarget.remade_qty || 0)"></label>
        <label class="grow">补做原因<input v-model.trim="remakeForm.reason" placeholder="如：报废重做"></label>
        <button type="button" class="button secondary" @click="remakeTarget = null">取消</button>
        <button type="button" class="button" :disabled="saving" @click="submitRemake">保存</button>
      </div>
    </div>
    <template #footer><button class="button secondary" @click="emit('close')">关闭</button></template>
  </ModalDialog>

  <!-- 返工复检（按件）：打开与总检类似的信息窗口，已有信息自动带出 -->
  <ReworkReinspectDialog v-if="reinspectTarget" :order="reinspectTarget" :source-type="sourceType" :inspection-id="inspectionId" @close="reinspectTarget = null" @saved="onReinspectSaved" />
</template>

<style scoped>
.empty { text-align: center; color: #8a9099; padding: 18px; }
.remake-list { background: #f8fafc; color: #475569; }
.remake-chip { display: inline-block; margin-right: 12px; padding: 2px 6px; border: 1px solid #dbe4f0; border-radius: 4px; }
.remake-form { display: flex; align-items: flex-end; gap: 10px; flex-wrap: wrap; margin-top: 14px; padding: 12px; border: 1px solid var(--border); border-radius: 8px; background: #fafcff; }
.remake-form label { display: flex; flex-direction: column; gap: 5px; font-size: 12px; color: #4e5562; }
.remake-form label.grow { flex: 1; min-width: 200px; }
.remake-form input { padding: 6px 8px; border: 1px solid #dde3ee; border-radius: 6px; }
/* 操作栏固定右侧，横向滚动时始终可见 */
.related-table { width: 100%; border-collapse: separate; border-spacing: 0; }
.related-table th, .related-table td { background: #fff; white-space: normal; word-break: break-word; }
.related-table thead th { background: #eaf3ff; }
.related-table .action-col { position: sticky; right: 0; z-index: 1; min-width: 76px; background: #fff; box-shadow: -1px 0 0 var(--border, #dbe4f0), -8px 0 12px -10px rgba(15,42,110,.3); }
.related-table thead .action-col { z-index: 3; background: #eaf3ff; }
.related-table tbody tr:hover .action-col { background: #f9fbff; }
</style>
