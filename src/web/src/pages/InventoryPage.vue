<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { formatMicros } from '../date'
import PageState from '../components/PageState.vue'
import DatePicker from '../components/DatePicker.vue'
import FilterSelect from '../components/FilterSelect.vue'
import ModalDialog from '../components/ModalDialog.vue'

/* 库存台账：成品库存 / 物料库存 / 成品出入库台账 / 物料出入库台账。
 * 库存按流水实时汇总；台账支持仓库、关键字、日期范围查询与分页。 */
type TabKey = 'finished-stock' | 'material-stock' | 'finished-ledger' | 'material-ledger'
const tab = ref<TabKey>('finished-stock')
const tabs: { key: TabKey; label: string }[] = [
  { key: 'finished-stock', label: '成品库存' },
  { key: 'material-stock', label: '物料库存' },
  { key: 'finished-ledger', label: '成品出入库台账' },
  { key: 'material-ledger', label: '物料出入库台账' },
]
const loading = ref(false)
const error = ref('')
const warehouses = ref<any[]>([])
const warehouseOptions = computed(() => warehouses.value.map(w => ({ value: w.id, label: `${w.code} · ${w.name}` })))

/* ---- 库存汇总 ---- */
const stockItems = ref<any[]>([])
const stockKeyword = ref('')
const stockWarehouse = ref('')
const showZero = ref(false)
const filteredStock = computed(() => stockItems.value.filter(item => {
  if (!showZero.value && Number(item.qty) === 0) return false
  if (stockWarehouse.value && item.warehouse_id !== stockWarehouse.value) return false
  const kw = stockKeyword.value.trim().toLowerCase()
  if (!kw) return true
  const text = [item.material_code, item.material_name, item.specification, item.bundle_no, item.style_no, item.product_name, item.color, item.size].filter(Boolean).join(' ').toLowerCase()
  return text.includes(kw)
}))
const stockTotal = computed(() => filteredStock.value.reduce((sum, item) => sum + Number(item.qty || 0), 0))
/* 数量显示：小数<0.009 只留整数；小数>0.99999 整数+1；其余保留原有小数 */
function formatQty(value: any) {
  const n = Number(value || 0)
  if (!Number.isFinite(n)) return '0'
  const abs = Math.abs(n)
  const intPart = Math.floor(abs)
  const fraction = abs - intPart
  if (fraction < 0.009 || fraction > 0.99999) {
    const rounded = fraction > 0.99999 ? intPart + 1 : intPart
    return String(n < 0 && rounded > 0 ? -rounded : rounded)
  }
  return String(Number(n.toFixed(6)))
}

/* ---- 台账 ---- */
const ledgerItems = ref<any[]>([])
const ledgerQuery = reactive({ keyword: '', warehouse_id: '', date_from: '', date_to: '' })
const ledgerPage = ref(1)
const ledgerHasMore = ref(false)
const detailOpen = ref(false)
const detailLoading = ref(false)
const detailData = ref<any>(null)
const isLedger = computed(() => tab.value === 'finished-ledger' || tab.value === 'material-ledger')
const isFinished = computed(() => tab.value.startsWith('finished'))

function toMicros(date: string, endOfDay: boolean) {
  if (!date) return 0
  const d = new Date(`${date}T${endOfDay ? '23:59:59' : '00:00:00'}`)
  return Number.isNaN(d.getTime()) ? 0 : d.getTime() * 1000
}

async function load() {
  loading.value = true; error.value = ''
  try {
    if (isLedger.value) {
      const qs = new URLSearchParams({ inventory_type: isFinished.value ? 'finished' : 'material', page: String(ledgerPage.value), page_size: '50' })
      if (ledgerQuery.keyword.trim()) qs.set('keyword', ledgerQuery.keyword.trim())
      if (ledgerQuery.warehouse_id) qs.set('warehouse_id', ledgerQuery.warehouse_id)
      const from = toMicros(ledgerQuery.date_from, false); if (from) qs.set('date_from', String(from))
      const to = toMicros(ledgerQuery.date_to, true); if (to) qs.set('date_to', String(to))
      const res = await api<{ items: any[]; has_more: boolean }>(`/inventory/ledger?${qs.toString()}`)
      ledgerItems.value = res.items || []; ledgerHasMore.value = !!res.has_more
    } else {
      const res = await api<{ items: any[] }>(`/inventory/summary?inventory_type=${isFinished.value ? 'finished' : 'material'}`)
      stockItems.value = res.items || []
    }
  } catch (e) { error.value = (e as Error).message } finally { loading.value = false }
}
function switchTab(key: TabKey) { tab.value = key; ledgerPage.value = 1; void load() }
function searchLedger() { ledgerPage.value = 1; void load() }
function changePage(delta: number) { ledgerPage.value = Math.max(1, ledgerPage.value + delta); void load() }
async function openDetail(item: any) {
  detailOpen.value = true; detailData.value = null; detailLoading.value = true; error.value = ''
  try {
    detailData.value = await api(`/inventory/ledger/${item.id}/detail`)
  } catch (e) { error.value = (e as Error).message } finally { detailLoading.value = false }
}
function isTimeLabel(label: string) { return label.includes('日期') || label.includes('时间') }
const detailStatusText: Record<string, string> = {
  draft: '草稿', submitted: '待审核', approved: '已入库', confirmed: '已确认', pending: '待处理',
  pending_release: '待下发', in_production: '生产中', completed: '已完成', cancelled: '已取消',
  voided: '已作废', reversed: '已冲销', posted: '已生效',
}
function displayDetailField(field: any) {
  if (isTimeLabel(field.label)) return formatMicros(field.value)
  if (field.label === '状态') return detailStatusText[String(field.value)] || field.value || '—'
  return field.value ?? '—'
}

onMounted(async () => {
  try { warehouses.value = (await api<{ items: any[] }>('/warehouses', {}, { silent: true })).items || [] } catch { warehouses.value = [] }
  await load()
})
</script>

<template>
  <div class="page-header">
    <div><h1>库存台账</h1><p>成品/物料库存实时汇总与出入库流水台账查询</p></div>
    <div class="header-actions"><button class="button secondary" @click="load">刷新</button></div>
  </div>
  <div v-if="error" class="notice error">{{ error }}</div>
  <section class="panel">
    <div class="tabs">
      <button v-for="t in tabs" :key="t.key" :class="{ active: tab === t.key }" @click="switchTab(t.key)">{{ t.label }}</button>
    </div>

    <!-- 库存汇总 -->
    <template v-if="!isLedger">
      <div class="toolbar">
        <input v-model.trim="stockKeyword" class="search-input" :placeholder="isFinished ? '搜索扎号/款号/品名/颜色/码数' : '搜索物料编码/名称/规格'">
        <FilterSelect v-model="stockWarehouse" :options="warehouseOptions" placeholder="全部仓库" style="width:200px"/>
        <label class="zero-toggle"><input type="checkbox" v-model="showZero"> 显示零库存</label>
        <span class="spacer"></span>
        <span class="text-muted">共 {{ filteredStock.length }} 项 · 合计 {{ stockTotal }}</span>
      </div>
      <PageState :loading="loading"/>
      <div v-if="!loading" class="table-wrap">
        <table>
          <thead><tr v-if="isFinished"><th>扎号</th><th>品名</th><th>款号</th><th>颜色</th><th>码数</th><th>仓库</th><th>库存数量</th></tr>
            <tr v-else><th>物料编码</th><th>物料名称</th><th>规格</th><th>单位</th><th>仓库</th><th>库存数量</th><th>安全库存</th><th>预警状态</th></tr></thead>
          <tbody>
            <tr v-for="(item, i) in filteredStock" :key="i">
              <template v-if="isFinished">
                <td><b>{{ item.bundle_no || '—' }}</b></td><td>{{ item.product_name || '—' }}</td><td>{{ item.style_no || '—' }}</td>
                <td>{{ item.color || '—' }}</td><td>{{ item.size || '—' }}</td><td>{{ item.warehouse_name || '—' }}</td><td><b>{{ formatQty(item.qty) }}</b></td>
              </template>
              <template v-else>
                <td><b>{{ item.material_code }}</b></td><td>{{ item.material_name }}</td><td>{{ item.specification || '—' }}</td><td>{{ item.unit }}</td>
                <td>{{ item.warehouse_name }}</td><td><b>{{ formatQty(item.qty) }}</b></td><td>{{ formatQty(item.safety_stock) }}</td>
                <td><span class="status" :class="item.alert_status">{{ ({ normal: '正常', low: '低于安全库存', out_of_stock: '缺料' } as Record<string, string>)[item.alert_status] || item.alert_status }}</span></td>
              </template>
            </tr>
            <tr v-if="!filteredStock.length"><td :colspan="isFinished ? 7 : 8" class="empty">暂无库存记录</td></tr>
          </tbody>
        </table>
      </div>
    </template>

    <!-- 出入库台账 -->
    <template v-else>
      <div class="toolbar">
        <input v-model.trim="ledgerQuery.keyword" class="search-input" :placeholder="isFinished ? '搜索单号/扎号/款号' : '搜索单号/物料'" @keyup.enter="searchLedger">
        <FilterSelect v-model="ledgerQuery.warehouse_id" :options="warehouseOptions" placeholder="全部仓库" style="width:180px"/>
        <DatePicker v-model="ledgerQuery.date_from" placeholder="开始日期"/>
        <DatePicker v-model="ledgerQuery.date_to" placeholder="结束日期"/>
        <button class="button" @click="searchLedger">查询</button>
        <span class="spacer"></span>
        <button class="button secondary" :disabled="ledgerPage <= 1" @click="changePage(-1)">上一页</button>
        <span class="text-muted">第 {{ ledgerPage }} 页</span>
        <button class="button secondary" :disabled="!ledgerHasMore" @click="changePage(1)">下一页</button>
      </div>
      <PageState :loading="loading"/>
      <div v-if="!loading" class="table-wrap">
        <table>
          <thead><tr><th>时间</th><th>单号</th><th>业务类型</th><th v-if="isFinished">扎号</th><th v-if="isFinished">品名/款号</th><th v-if="isFinished">颜色/码数</th><th v-if="!isFinished">物料编码</th><th v-if="!isFinished">物料名称</th><th v-if="!isFinished">规格</th><th>仓库</th><th>数量</th><th v-if="!isFinished">单位</th><th v-if="isFinished">操作</th></tr></thead>
          <tbody>
            <tr v-for="item in ledgerItems" :key="item.id">
              <td>{{ formatMicros(item.occurred_at) }}</td>
              <td><b>{{ item.doc_no || '—' }}</b></td>
              <td><span class="status" :class="Number(item.qty) >= 0 ? 'active' : 'cancelled'">{{ item.biz_type }}</span></td>
              <td v-if="isFinished">{{ item.bundle_no || '—' }}</td>
              <td v-if="isFinished">{{ item.product_name || '—' }}<small v-if="item.style_no" class="text-muted" style="display:block">{{ item.style_no }}</small></td>
              <td v-if="isFinished">{{ item.color || '—' }}/{{ item.size || '—' }}</td>
              <td v-if="!isFinished">{{ item.material_code || '—' }}</td>
              <td v-if="!isFinished">{{ item.material_name || '—' }}</td>
              <td v-if="!isFinished">{{ item.specification || '—' }}</td>
              <td>{{ item.warehouse_name || '—' }}</td>
              <td><b :class="Number(item.qty) >= 0 ? 'qty-in' : 'qty-out'">{{ Number(item.qty) >= 0 ? '+' : '' }}{{ formatQty(item.qty) }}</b></td>
              <td v-if="!isFinished">{{ item.unit || '—' }}</td>
              <td v-if="isFinished"><button class="button link" @click="openDetail(item)">详细</button></td>
            </tr>
            <tr v-if="!ledgerItems.length"><td colspan="12" class="empty">暂无台账记录</td></tr>
          </tbody>
        </table>
      </div>
    </template>
  </section>

  <ModalDialog v-if="detailOpen" title="台账详情" width="80vw" height="80vh" @close="detailOpen = false">
    <p v-if="error" class="notice error">{{ error }}</p>
    <PageState :loading="detailLoading"/>
    <template v-if="detailData && !detailLoading">
      <h4>{{ detailData.document.type }}信息</h4>
      <div class="detail-grid">
        <div v-for="f in detailData.document.fields" :key="f.label"><span>{{ f.label }}</span>{{ displayDetailField(f) }}</div>
      </div>
      <div v-if="detailData.document.lines && detailData.document.lines.length" class="table-wrap detail-lines">
        <table>
          <thead><tr><th>裁床单号</th><th>扎号</th><th>品名/款号</th><th>款式</th><th>总检单号</th><th>颜色</th><th>尺码</th><th>数量</th><th>可入余额</th></tr></thead>
          <tbody>
            <tr v-for="(l, i) in detailData.document.lines" :key="i">
              <td>{{ l.cutting_no || '—' }}</td><td>{{ l.bundle_no || '—' }}</td>
              <td>{{ l.product_name || '—' }} {{ l.style_no ? `/ ${l.style_no}` : '' }}</td><td>{{ l.style_name || '—' }}</td>
              <td>{{ l.inspection_no || '—' }}</td><td>{{ l.color || '—' }}</td><td>{{ l.size || '—' }}</td>
              <td>{{ formatQty(l.qty) }}</td><td>{{ l.available_snapshot === undefined ? '—' : formatQty(l.available_snapshot) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
    <template #footer><button class="button secondary" @click="detailOpen = false">关闭</button></template>
  </ModalDialog>
</template>

<style scoped>
.toolbar { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; padding: 14px 20px; border-bottom: 1px solid var(--border); }
.toolbar .spacer { flex: 1; }
.zero-toggle { display: flex; align-items: center; gap: 6px; font-size: 13px; color: var(--muted); white-space: nowrap; }
.zero-toggle input[type="checkbox"] { width: 15px; min-width: 0; height: 15px; margin: 0; accent-color: var(--primary); }
.qty-in { color: #15803d; }
.qty-out { color: #b91c1c; }
.empty { text-align: center; color: var(--muted); padding: 20px; }
.detail-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 10px 16px; font-size: 13px; }
.detail-grid span { display: block; color: var(--muted); font-size: 12px; margin-bottom: 3px; }
.detail-lines { margin-top: 12px; }
.detail-lines table { width: 100%; border-collapse: collapse; }
.detail-lines th, .detail-lines td { padding: 6px 8px; border-bottom: 1px solid var(--border); text-align: left; font-size: 12px; }
</style>
