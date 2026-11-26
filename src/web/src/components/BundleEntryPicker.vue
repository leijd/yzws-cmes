<script setup lang="ts">
import { ref } from 'vue'
import { api } from '../api'
import ModalDialog from './ModalDialog.vue'

/* 扎号入口选择器（线检/总检共用，与报工同一口径）：
   点击按钮弹出对话框，在对话框内按两种步骤选择扎：
   方式一 扫菲码/裁床单二维码 → 解析出扎；
   方式二 输入款号/产品名称 → 选 {订单号}.{产品名称} → 选扎号。
   选中后 emit('select', bundle) 并关闭对话框。 */

const props = withDefaults(defineProps<{ label?: string }>(), { label: '扫菲码 / 按款号选扎' })
const emit = defineEmits<{ (e: 'select', bundle: any): void }>()

const open = ref(false)
const mode = ref<'scan' | 'style'>('scan')
const loading = ref(false)
const message = ref('')
const messageKind = ref<'error' | 'success'>('error')
const code = ref('')
const keyword = ref('')
const styles = ref<any[]>([])
const searched = ref(false)
const selectedStyle = ref<any>(null)
const orders = ref<any[]>([])
const selectedOrder = ref<any>(null)
const bundles = ref<any[]>([])

function fail(text: string) { message.value = text; messageKind.value = 'error' }
function ok(text: string) { message.value = text; messageKind.value = 'success' }
function resetSteps() {
  selectedStyle.value = null; selectedOrder.value = null
  orders.value = []; bundles.value = []; styles.value = []; searched.value = false
  message.value = ''
}
function openPicker() {
  resetSteps(); mode.value = 'scan'; open.value = true
}
function choose(bundle: any, text: string) {
  emit('select', bundle)
  ok(text)
  open.value = false
}

async function resolveCode() {
  if (!code.value.trim()) { fail('请输入菲票号 / 扎号 / 裁床单二维码内容'); return }
  loading.value = true; message.value = ''
  try {
    const res: any = await api('/scan/resolve', { method: 'POST', body: JSON.stringify({ payload: code.value.trim() }) })
    choose({
      bundle_id: res.bundle_id, work_order_id: res.work_order_id, work_order_code: res.work_order_code || '',
      bundle_no: res.bundle_no, color: res.color, size: res.size, current_qty: res.current_qty,
      bed_no: res.bed_no || '', cutting_no: res.cutting_no || '',
      style_no: res.style_no || '', product_name: res.product_name || '',
      part_name: res.part_name || '',
    }, `已识别：扎 ${res.bundle_no} · ${res.color || '—'}/${res.size || '—'} · ${res.current_qty} 件`)
  } catch (e) { fail((e as Error).message) } finally { loading.value = false }
}

async function searchStyles() {
  if (!keyword.value.trim()) { fail('请输入款号或款号名称'); return }
  loading.value = true; message.value = ''
  selectedStyle.value = null; selectedOrder.value = null; orders.value = []; bundles.value = []
  try {
    styles.value = (await api<{ items: any[] }>(`/report-options/styles?keyword=${encodeURIComponent(keyword.value.trim())}`)).items
    searched.value = true
  } catch (e) { fail((e as Error).message) } finally { loading.value = false }
}

async function pickStyle(style: any) {
  const styleName = style.style_name || style.product_name || ''
  if (!style.in_production) { fail(`款号 ${style.style_no}${styleName ? `（${styleName}）` : ''}没有生产中的工单`); return }
  selectedStyle.value = style; orders.value = []; selectedOrder.value = null; bundles.value = []
  try {
    orders.value = (await api<{ items: any[] }>(`/report-options/orders?style_no=${encodeURIComponent(style.style_no)}`)).items
    if (orders.value.length === 1) await pickOrder(orders.value[0])
  } catch (e) { fail((e as Error).message); selectedStyle.value = null }
}

async function pickOrder(order: any) {
  selectedOrder.value = order; bundles.value = []
  try {
    bundles.value = (await api<{ items: any[] }>(`/report-options/bundles?work_order_id=${order.work_order_id}`)).items
  } catch (e) { fail((e as Error).message); selectedOrder.value = null }
}

function pickBundle(bundle: any) {
  choose({
    bundle_id: bundle.bundle_id, work_order_id: selectedOrder.value?.work_order_id || '', work_order_code: selectedOrder.value?.work_order_code || '',
    bundle_no: bundle.bundle_no, color: bundle.color, size: bundle.size, current_qty: bundle.current_qty,
    bed_no: bundle.bed_no || '', cutting_no: '',
    style_no: selectedStyle.value?.style_no || '', product_name: selectedStyle.value?.product_name || '',
    part_name: '',
  }, `已选择：扎 ${bundle.bundle_no} · ${bundle.color || '—'}/${bundle.size || '—'} · ${bundle.current_qty} 件`)
}
</script>

<template>
  <button type="button" class="button secondary entry-trigger" @click="openPicker">{{ props.label }}</button>
  <ModalDialog v-if="open" title="选择扎号" width="min(1000px, calc(100vw - 80px))" bodyClass="bundle-entry-modal" @close="open = false">
    <div class="bundle-entry-content">
      <div class="tabs">
        <button type="button" :class="{ active: mode === 'scan' }" @click="mode = 'scan'; resetSteps()">扫菲码 / 裁床单</button>
        <button type="button" :class="{ active: mode === 'style' }" @click="mode = 'style'; resetSteps()">按款号选择</button>
      </div>
      <div v-if="message" class="notice" :class="messageKind">{{ message }}</div>
      <div v-if="mode === 'scan'" class="scan-row">
        <input v-model.trim="code" placeholder="菲票号 / 扎号 / 裁床单二维码内容，回车解析" @keyup.enter="resolveCode">
        <button type="button" class="button" :disabled="loading" @click="resolveCode">{{ loading ? '解析中…' : '解析' }}</button>
      </div>
      <template v-else>
        <div class="scan-row">
          <input v-model.trim="keyword" placeholder="输入项目款号或款号名称，回车搜索" @keyup.enter="searchStyles">
          <button type="button" class="button secondary" :disabled="loading" @click="searchStyles">搜索款号</button>
        </div>
        <div v-if="!selectedStyle && styles.length" class="option-list">
          <button v-for="s in styles" :key="s.style_no" type="button" class="option-row" :class="{ 'option-disabled': !s.in_production }" @click="pickStyle(s)">
            <span><strong>{{ s.style_no }}</strong> · {{ s.style_name || s.product_name }}<small v-if="!s.in_production" class="text-danger">（无生产中的工单）</small></span>
          </button>
        </div>
        <div v-else-if="!selectedStyle && searched" class="option-list"><div class="text-muted">没有款号匹配「{{ keyword }}」。</div></div>
        <div v-if="selectedStyle && !selectedOrder" class="option-list">
          <div class="option-title">选择订单 · {{ selectedStyle.style_no }} {{ selectedStyle.style_name || selectedStyle.product_name }}</div>
          <button v-for="o in orders" :key="o.work_order_id" type="button" class="option-row" @click="pickOrder(o)"><strong>{{ o.label }}</strong><small>工单 {{ o.work_order_code }}</small></button>
          <div v-if="!orders.length" class="text-muted">该款号没有生产中的工单</div>
          <button type="button" class="button link" @click="selectedStyle = null">重选款号</button>
        </div>
        <div v-if="selectedOrder" class="option-list">
          <div class="option-title">选择扎号 · {{ selectedOrder.label }}</div>
          <button v-for="b in bundles" :key="b.bundle_id" type="button" class="option-row" @click="pickBundle(b)">
            <span><strong>扎 {{ b.bundle_no }}</strong> · {{ b.color || '—' }}/{{ b.size || '—' }} · {{ b.current_qty }} 件<span v-if="b.bed_no"> · 床次 {{ b.bed_no }}</span></span>
          </button>
          <div v-if="!bundles.length" class="text-muted">该工单暂无扎号</div>
          <button type="button" class="button link" @click="selectedOrder = null">重选订单</button>
        </div>
      </template>
    </div>
  </ModalDialog>
</template>

<style scoped>
.entry-trigger { align-self: flex-start; }
.bundle-entry-content { display: flex; flex-direction: column; gap: 10px; }
.bundle-entry-content .tabs { display: flex; gap: 8px; }
.bundle-entry-content .tabs button { padding: 6px 14px; border: 1px solid var(--border); border-radius: 8px; background: #fff; cursor: pointer; font-size: inherit; }
.bundle-entry-content .tabs button.active { color: #fff; background: var(--primary); border-color: var(--primary); }
.scan-row { display: flex; gap: 8px; }
.scan-row input { flex: 1; min-width: 0; }
.option-list { display: flex; flex-direction: column; gap: 6px; max-height: 260px; overflow: auto; }
.option-title { font-weight: 600; color: #475569; }
.option-row { display: flex; justify-content: space-between; align-items: center; gap: 8px; padding: 8px 12px; border: 1px solid var(--border); border-radius: 8px; background: #fff; text-align: left; cursor: pointer; font-size: inherit; }
.option-row:hover { border-color: var(--primary); }
.option-row small { color: #64748b; margin-left: 8px; }
.option-disabled { opacity: .55; }
</style>
