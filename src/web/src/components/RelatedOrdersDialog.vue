<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import ModalDialog from './ModalDialog.vue'
import PageState from './PageState.vue'

const props = defineProps<{
  sourceType: 'final_inspection' | 'process_inspection'
  inspectionId: string
  inspectionNo: string
  kind: 'rework' | 'scrap'
}>()
const emit = defineEmits<{ close: [] }>()

const loading = ref(false)
const saving = ref(false)
const error = ref('')
const notice = ref('')
const reworkOrders = ref<any[]>([])
const scrapOrders = ref<any[]>([])
const remakeTarget = ref<any>(null)
const remakeForm = reactive({ qty: 1, reason: '' })

const path = computed(() => props.sourceType === 'final_inspection' ? 'final-inspections' : 'process-inspections')
const title = computed(() => props.kind === 'rework' ? '关联返工单' : '关联报废单')
const reworkStatusText: Record<string, string> = { pending: '待分派', assigned: '返工中', reported: '已报工', completed: '已完成', cancelled: '已取消' }
const scrapStatusText: Record<string, string> = { pending: '待处理', remade: '已补做', shortage: '已转缺件', cancelled: '已取消' }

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
      <table><thead><tr><th>返工单号</th><th>返工数</th><th>已报工</th><th>状态</th><th>返工人</th><th>原因</th><th>创建时间</th></tr></thead><tbody>
        <tr v-for="item in reworkOrders" :key="item.id"><td><strong>{{ item.rework_no }}</strong></td><td>{{ item.qty }}</td><td>{{ item.reported_qty || 0 }}</td><td><span class="status" :class="item.status">{{ reworkStatusText[item.status] || item.status }}</span></td><td>{{ item.employee_name || '未分派' }}</td><td>{{ item.reason || '—' }}</td><td>{{ item.created_at ? new Date(Number(item.created_at)/1000).toLocaleString() : '—' }}</td></tr>
        <tr v-if="!reworkOrders.length"><td colspan="7" class="empty">该检验单暂无关联返工单</td></tr>
      </tbody></table>
    </div>
    <div v-if="!loading && kind === 'scrap'" class="table-wrap">
      <table><thead><tr><th>报废单号</th><th>问题件</th><th>报废数</th><th>工序</th><th>已补做</th><th>状态</th><th>原因</th><th>操作</th></tr></thead><tbody>
        <template v-for="item in scrapOrders" :key="item.id">
          <tr><td><strong>{{ item.scrap_no }}</strong></td><td>{{ item.piece_no || '—' }}</td><td>{{ item.qty }}</td><td>{{ [item.process_code, item.process_name].filter(Boolean).join(' · ') || '—' }}</td><td>{{ item.remade_qty || 0 }}</td><td><span class="status" :class="item.status">{{ scrapStatusText[item.status] || item.status }}</span></td><td>{{ item.reason || '—' }}</td><td><button type="button" class="button secondary small" :disabled="item.remade_qty >= item.qty" @click="openRemake(item)">+ 添加补做单</button></td></tr>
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
</template>

<style scoped>
.empty { text-align: center; color: #8a9099; padding: 18px; }
.remake-list { background: #f8fafc; color: #475569; }
.remake-chip { display: inline-block; margin-right: 12px; padding: 2px 6px; border: 1px solid #dbe4f0; border-radius: 4px; }
.remake-form { display: flex; align-items: flex-end; gap: 10px; flex-wrap: wrap; margin-top: 14px; padding: 12px; border: 1px solid var(--border); border-radius: 8px; background: #fafcff; }
.remake-form label { display: flex; flex-direction: column; gap: 5px; font-size: 12px; color: #4e5562; }
.remake-form label.grow { flex: 1; min-width: 200px; }
.remake-form input { padding: 6px 8px; border: 1px solid #dde3ee; border-radius: 6px; }
</style>
