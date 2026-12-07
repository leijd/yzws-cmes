<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../api'
import { sha256Hex } from '../utils/crypto'
import { groupImportRows } from '../utils/importRows'
import { usePermissions } from '../permissions'
import PageState from '../components/PageState.vue'
import FilterSelect from '../components/FilterSelect.vue'
import ModalDialog from '../components/ModalDialog.vue'

const { has } = usePermissions()
const route = useRoute()
const canWrite = computed(() => has('settings:write'))
const tab = ref<'export' | 'import'>(route.query.tab === 'import' ? 'import' : 'export')
const exports = ref<any[]>([])
const imports = ref<any[]>([])
const importPage = ref(1)
const importPageSize = 10
const pagedImports = computed(() => imports.value.slice((importPage.value - 1) * importPageSize, importPage.value * importPageSize))
const errors = ref<any[]>([])
const logs = ref<any[]>([])
const loading = ref(false)
const saving = ref(false)
const uploading = ref(false)
const error = ref('')
const notice = ref('')
const exportForm = reactive({ job_type: 'employees', period: new Date().toISOString().slice(0, 7), start_date: '', end_date: '', format: 'csv' })
const importForm = reactive({ job_type: 'employees', customer_code: '', customer_name: '', template_id: '', file_format: 'xlsx' })
const templates = ref<any[]>([])
const importAccept = computed(() => importForm.job_type === 'product_process_sheet' ? '.xlsx,.xls' : '.csv,text/csv')
const importJob = ref<any>(null)
const detailOpen = ref(false)
const detailJob = ref<any>(null)
const detailSuccess = ref<any[]>([])
const detailFailed = ref<any[]>([])
const checkOpen = ref(false)
const checkJob = ref<any>(null)
const checkSuccess = ref<any[]>([])
const checkFailed = ref<any[]>([])
const checkGrouped = ref(true)
const resultOpen = ref(false)
const resultReport = ref<any>(null)

const groupedCheckSuccess = computed(() => groupImportRows(checkSuccess.value))

async function load() {
  loading.value = true; error.value = ''
  try {
    const [e, i] = await Promise.all([api<{ items: any[] }>('/export-jobs'), api<{ items: any[] }>('/import-jobs')])
    exports.value = e.items; imports.value = i.items
  } catch (e) { error.value = (e as Error).message } finally { loading.value = false }
}
async function createExport() {
  saving.value = true; error.value = ''
  try {
    let filter: Record<string, string> = {}
    if (exportForm.job_type === 'wages') filter = { period: exportForm.period }
    if (exportForm.job_type === 'wage_reconciliation') {
      filter = exportForm.start_date && exportForm.end_date
        ? { start_date: exportForm.start_date, end_date: exportForm.end_date }
        : { period: exportForm.period }
    }
    await api('/export-jobs', { method: 'POST', body: JSON.stringify({ job_type: exportForm.job_type, format: exportForm.format, filter_snapshot: filter }) })
    notice.value = '导出已生成'; await load()
  } catch (e) { error.value = (e as Error).message } finally { saving.value = false }
}
async function download(item: any) {
  try {
    const response = await fetch(`/api/v1/export-jobs/${item.id}/content`, { headers: { Authorization: `Bearer ${localStorage.getItem('clothp_access_token')}` } })
    if (!response.ok) throw new Error('下载失败')
    const blob = await response.blob()
    const url = URL.createObjectURL(blob)
    const ext = (response.headers.get('content-type') || '').includes('spreadsheetml') ? 'xlsx' : 'csv'
    const link = document.createElement('a')
    link.href = url; link.download = `${item.job_type}-${item.id}.${ext}`; link.click()
    URL.revokeObjectURL(url)
  } catch (e) { error.value = (e as Error).message }
}
async function downloadTemplate() {
  if (importForm.job_type === 'product_process_sheet') {
    const selected = templates.value.find(t => t.id === importForm.template_id)
    const url = importForm.template_id ? `/api/v1/import-templates/${importForm.template_id}/download?format=${importForm.file_format}` : `/api/v1/import-templates/product-process?format=${importForm.file_format}`
    const response = await fetch(url, { headers: { Authorization: `Bearer ${localStorage.getItem('clothp_access_token')}` } })
    if (!response.ok) throw new Error('模板下载失败')
    const blob = await response.blob()
    const objectURL = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = objectURL; link.download = `${selected?.code || 'product-process-template'}.${importForm.file_format}`; link.click()
    URL.revokeObjectURL(objectURL)
    return
  }
  const content = '工号,姓名,岗位,车间,产线,状态\nC001,张三,车工,一车间,1线,active\n'
  const blob = new Blob(['\ufeff' + content], { type: 'text/csv;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url; link.download = 'employees-template.csv'; link.click()
  URL.revokeObjectURL(url)
}
async function uploadImport(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  uploading.value = true; error.value = ''
  try {
    const bytes = new Uint8Array(await file.arrayBuffer())
    const sha256 = await sha256Hex(bytes)
    const init = await api<{ attachment_id: string; chunk_size: number }>('/attachments/init', { method: 'POST', body: JSON.stringify({ sha256, size_bytes: file.size, mime_type: file.type || 'text/csv', owner_type: 'import' }) })
    const chunkSize = init.chunk_size || 4 * 1024 * 1024
    let index = 0
    for (let offset = 0; offset < file.size; offset += chunkSize) {
      const chunk = file.slice(offset, offset + chunkSize)
      const response = await fetch(`/api/v1/attachments/${init.attachment_id}/chunks/${index++}`, { method: 'PUT', headers: { Authorization: `Bearer ${localStorage.getItem('clothp_access_token')}`, 'Content-Type': 'application/octet-stream' }, body: chunk })
      if (!response.ok) throw new Error('分片上传失败')
    }
    await api(`/attachments/${init.attachment_id}/complete`, { method: 'POST', body: JSON.stringify({ total_chunks: index }) })
    const options = importForm.job_type === 'product_process_sheet' ? { customer_code: importForm.customer_code, customer_name: importForm.customer_name, template_id: importForm.template_id } : {}
    const job = await api<{ id: string; total_rows: number; success_rows: number; error_rows: number }>('/import-jobs', { method: 'POST', body: JSON.stringify({ job_type: importForm.job_type, source_attachment_id: init.attachment_id, options }) })
    importJob.value = job
    await load()
    await openCheck(job)
  } catch (e) { error.value = (e as Error).message } finally { uploading.value = false; if (input) input.value = '' }
}
async function showErrors(job: any) {
  try { errors.value = (await api<{ items: any[] }>(`/import-jobs/${job.id}/errors`)).items } catch { errors.value = [] }
}
async function openCheck(job: any) {
  error.value = ''
  try {
    const details = await api<{ success: any[]; failed: any[] }>(`/import-jobs/${job.id}/details`)
    checkJob.value = job
    checkSuccess.value = details.success || []
    checkFailed.value = details.failed || []
    checkOpen.value = true
  } catch (e) { error.value = (e as Error).message }
}
async function confirmImport() {
  if (!checkJob.value) return
  const job = checkJob.value
  try {
    const result = await api<{ inserted: number; updated: boolean }>(`/import-jobs/${job.id}/commit`, { method: 'POST', body: '{}' })
    checkOpen.value = false
    resultReport.value = await api<any>(`/import-jobs/${job.id}/result`)
    resultOpen.value = true
    notice.value = `${result.updated ? '导入已更新' : '导入完成'}：写入 ${result.inserted} 条记录`
    await load()
    importJob.value = imports.value.find(item => item.id === job.id) || job
  } catch (e) { error.value = (e as Error).message }
}
async function showLogs(job: any) {
  try { logs.value = (await api<{ items: any[] }>(`/import-jobs/${job.id}/logs`)).items } catch { logs.value = [] }
}
async function showDetails(job: any) {
  error.value = ''
  try {
    const result = await api<{ success: any[]; failed: any[] }>(`/import-jobs/${job.id}/details`)
    detailJob.value = job
    detailSuccess.value = result.success || []
    detailFailed.value = result.failed || []
    detailOpen.value = true
  } catch (e) { error.value = (e as Error).message }
}
async function downloadEvidence(job: any) {
  if (!job.evidence_attachment_id) { error.value = '该导入任务暂无报告文件'; return }
  try {
    const response = await fetch(`/api/v1/import-jobs/${job.id}/evidence`, { headers: { Authorization: `Bearer ${localStorage.getItem('clothp_access_token')}` } })
    if (!response.ok) throw new Error('下载导入报告失败')
    const blob = await response.blob()
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    const ext = (response.headers.get('content-type') || '').includes('ms-excel') ? 'xls' : 'xlsx'
    link.download = `导入报告-${job.id}.${ext}`
    link.click()
    URL.revokeObjectURL(url)
  } catch (e) { error.value = (e as Error).message }
}
async function commit(job: any) {
  const message = job.job_type === 'product_process_sheet' ? '确认提交导入？校验通过的产品、工序和产品工序将写入系统。' : '确认提交导入？校验通过的员工将写入档案。'
  if (!window.confirm(message)) return
  error.value = ''
  try {
    const result = await api<{ inserted: number }>(`/import-jobs/${job.id}/commit`, { method: 'POST', body: '{}' })
    const insertedText = job.job_type === 'product_process_sheet' ? `写入 ${result.inserted} 道工序` : `新增 ${result.inserted} 名员工`
    notice.value = `导入完成：共 ${job.total_rows || 0} 行，成功 ${job.success_rows || 0} 行，失败 ${job.error_rows || 0} 行（${insertedText}）`
    await load()
    importJob.value = imports.value.find(item => item.id === job.id) || job
    resultReport.value = await api<any>(`/import-jobs/${job.id}/result`)
    resultOpen.value = true
    await showLogs(job)
  } catch (e) { error.value = (e as Error).message }
}
function jobStatusText(status: string) {
  return ({ uploaded: '已上传', validated: '已校验', committed: '已提交', reverted: '已撤销', failed: '失败' } as Record<string, string>)[status] || status
}
async function revertJob(job: any) {
  if (!window.confirm(`确认撤销导入 ${job.id}？将删除本次导入创建的产品与工序路线，工序定义保留供其他产品复用。`)) return
  error.value = ''
  try {
    const result = await api<{ deleted_products: number; deleted_processes: number }>(`/import-jobs/${job.id}/revert`, { method: 'POST', body: '{}' })
    notice.value = `已撤销：删除产品 ${result.deleted_products} 个、产品工序 ${result.deleted_processes} 条`
    await load()
    importJob.value = imports.value.find(item => item.id === job.id) || job
  } catch (e) { error.value = (e as Error).message }
}
async function deleteImport(job: any) {
  if (!window.confirm(`确认删除导入 ${job.id}？将删除该批次导入的产品、工序、产品工序、拓扑图、错误日志及相关文件，且不可恢复。`)) return
  error.value = ''
  try {
    const result = await api<{ deleted_products: number; deleted_product_processes: number; deleted_process_definitions: number; deleted_attachments: number }>(`/import-jobs/${job.id}`, { method: 'DELETE' })
    notice.value = `已删除导入：产品 ${result.deleted_products} 个、产品工序 ${result.deleted_product_processes} 条、工序定义 ${result.deleted_process_definitions} 个、附件 ${result.deleted_attachments} 个`
    await load()
    if (importJob.value?.id === job.id) importJob.value = null
  } catch (e) { error.value = (e as Error).message }
}
function switchTab(value: 'export' | 'import') { tab.value = value }
async function loadTemplates() {
  try { templates.value = (await api<{ items: any[] }>('/import-templates')).items } catch { templates.value = [] }
}
onMounted(async () => {
  await load()
  await loadTemplates()
  if (route.query.job_id) {
    const job = imports.value.find(item => item.id === route.query.job_id)
    if (job) {
      importJob.value = job
      await showErrors(job)
      await showLogs(job)
      if (route.query.check === '1' && job.status !== 'committed' && job.status !== 'reverted') await openCheck(job)
    }
  }
})
</script>

<template>
  <div class="page-header"><div><h1>导入导出中心</h1><p>CSV 导出、员工与产品工序表导入、错误与日志校验</p></div><div class="header-actions"><button class="button secondary" @click="load">刷新</button></div></div>
  <div v-if="error" class="notice error">{{ error }}</div><div v-if="notice" class="notice success">{{ notice }}</div>
  <section class="panel">
    <div class="tabs"><button :class="{ active: tab === 'export' }" @click="switchTab('export')">导出</button><button :class="{ active: tab === 'import' }" @click="switchTab('import')">导入</button></div>
    <PageState :loading="loading" />

    <div v-if="!loading && tab === 'export'" class="panel-body">
      <div class="form-grid">
        <div class="field"><label>导出类型</label><FilterSelect v-model="exportForm.job_type" :options="[{value:'employees',label:'员工档案'},{value:'wages',label:'工资数据'},{value:'wage_reconciliation',label:'工作薪酬对账明细'}]"/></div>
        <div class="field" v-if="exportForm.job_type === 'wages'"><label>工资期间</label><input v-model.trim="exportForm.period" placeholder="YYYY-MM"></div>
        <template v-if="exportForm.job_type === 'wage_reconciliation'">
          <div class="field"><label>账期（不选日期时生效）</label><input v-model.trim="exportForm.period" placeholder="YYYY-MM"></div>
          <div class="field"><label>起始日期</label><input v-model="exportForm.start_date" type="date"></div>
          <div class="field"><label>结束日期</label><input v-model="exportForm.end_date" type="date"></div>
          <div class="field"><label>格式</label><FilterSelect v-model="exportForm.format" :options="[{value:'xlsx',label:'XLSX（总账+明细账）'},{value:'csv',label:'CSV（明细账）'}]"/></div>
        </template>
        <div class="field full"><button v-if="canWrite" class="button" :disabled="saving" @click="createExport">创建导出</button></div>
      </div>
      <div class="table-wrap"><table><thead><tr><th>类型</th><th>状态</th><th>进度</th><th>创建时间</th><th>操作</th></tr></thead><tbody><tr v-for="item in exports" :key="item.id"><td>{{ item.job_type }}</td><td>{{ item.status }}</td><td>{{ item.progress }}%</td><td>{{ new Date(item.created_at / 1000).toLocaleString('zh-CN') }}</td><td><button v-if="item.status === 'succeeded'" class="button link" @click="download(item)">下载 CSV</button></td></tr></tbody></table><PageState :empty="!exports.length"/></div>
    </div>

    <div v-if="!loading && tab === 'import'" class="panel-body">
      <div class="form-grid">
        <div class="field"><label>导入类型</label><FilterSelect v-model="importForm.job_type" :options="[{value:'employees',label:'员工档案 CSV'},{value:'product_process_sheet',label:'产品工序表 XLS/XLSX'}]"/></div>
        <template v-if="importForm.job_type === 'product_process_sheet'">
          <div class="field"><label>导入模板</label><select v-model="importForm.template_id"><option value="">默认模板</option><option v-for="item in templates" :key="item.id" :value="item.id">{{ item.name }}</option></select></div>
          <div class="field"><label>模板格式</label><select v-model="importForm.file_format"><option value="xlsx">xlsx</option><option value="xls">xls</option></select></div>
          <div class="field"><label>客户编码（可选）</label><input v-model.trim="importForm.customer_code" placeholder="留空则不关联客户"></div>
          <div class="field"><label>客户名称（可选）</label><input v-model.trim="importForm.customer_name" placeholder="按已有客户匹配"></div>
        </template>
        <div class="field full"><div class="toolbar" style="padding:0;border:0"><button class="button secondary" @click="downloadTemplate">下载模板</button><button class="button secondary" @click="$router.push('/settings/import-templates')">模板管理</button><input type="file" :accept="importAccept" :disabled="uploading" @change="uploadImport"><span class="text-muted">{{ importForm.job_type === 'product_process_sheet' ? '支持 xls/xlsx；模板列：款号、工序号、工序名称、单价' : '模板列：工号、姓名、岗位、车间、产线、状态' }}</span></div></div>
      </div>
      <div v-if="importJob" class="panel" style="margin-bottom:12px">
        <div class="panel-body"><div class="toolbar" style="padding:0;border:0">
          <strong>导入统计（{{ jobStatusText(importJob.status) }}）</strong>
          <span>总行数（不含表头）：{{ importJob.total_rows || 0 }}</span>
          <span>成功行数：{{ importJob.success_rows || 0 }}</span>
          <span class="text-danger">失败行数：{{ importJob.error_rows || 0 }}</span>
        </div></div>
      </div>
      <div class="table-wrap" style="max-height:calc(100vh - 360px);min-height:240px;overflow:auto"><table><thead><tr><th>类型</th><th>状态</th><th>总行数</th><th>可导入</th><th>错误行</th><th>创建时间</th><th>操作</th></tr></thead><tbody><tr v-for="item in pagedImports" :key="item.id"><td>{{ item.job_type }}</td><td>{{ jobStatusText(item.status) }}</td><td>{{ item.total_rows }}</td><td>{{ item.success_rows }}</td><td>{{ item.error_rows }}</td><td>{{ new Date(item.created_at / 1000).toLocaleString('zh-CN') }}</td><td><button class="button link" @click="openCheck(item)">详细</button><button v-if="item.evidence_attachment_id" class="button link" @click="downloadEvidence(item)">下载导入报告</button><button class="button link" @click="showErrors(item); importJob = item">查看错误</button><button class="button link" @click="showLogs(item); importJob = item">查看日志</button><button v-if="canWrite && item.status === 'committed' && item.job_type === 'product_process_sheet'" class="button link" @click="revertJob(item)">撤销导入</button><button v-if="canWrite && item.status !== 'committed'" class="button link" @click="commit(item)">提交导入</button><button v-if="canWrite" class="button link text-danger" @click="deleteImport(item)">删除导入</button></td></tr></tbody></table><PageState :empty="!imports.length"/></div>
      <div v-if="imports.length > importPageSize" class="toolbar" style="padding:8px 0;border:0;justify-content:flex-end">
        <button class="button secondary" :disabled="importPage <= 1" @click="importPage--">上一页</button>
        <span>第 {{ importPage }} / {{ Math.ceil(imports.length / importPageSize) }} 页（共 {{ imports.length }} 条）</span>
        <button class="button secondary" :disabled="importPage >= Math.ceil(imports.length / importPageSize)" @click="importPage++">下一页</button>
      </div>
      <div v-if="errors.length" class="table-wrap" style="max-height:30vh"><table><thead><tr><th>行号</th><th>字段</th><th>错误</th><th>原值</th></tr></thead><tbody><tr v-for="(item, index) in errors" :key="index"><td>{{ item.row_no }}</td><td>{{ item.field }}</td><td class="text-danger">{{ item.message }}</td><td>{{ item.raw_value }}</td></tr></tbody></table></div>
      <div v-if="logs.length" class="table-wrap" style="max-height:30vh"><table><thead><tr><th>行号</th><th>实体</th><th>动作</th><th>原值</th><th>最终值</th><th>说明</th></tr></thead><tbody><tr v-for="(item, index) in logs" :key="index"><td>{{ item.row_no }}</td><td>{{ item.entity_type }}</td><td>{{ item.action }}</td><td>{{ item.source_value }}</td><td>{{ item.final_value }}</td><td>{{ item.message }}</td></tr></tbody></table></div>
    </div>
  </section>
  <ModalDialog v-if="detailOpen" wide width="92vw" :title="`导入详细 - ${detailJob?.id || ''}`" @close="detailOpen = false">
    <div class="panel" style="margin-bottom:12px"><div class="panel-body"><div class="toolbar" style="padding:0;border:0">
      <strong>{{ jobStatusText(detailJob?.status || '') }}</strong>
      <span>总行数（不含表头）：{{ detailJob?.total_rows || 0 }}</span>
      <span>成功行数：{{ detailJob?.success_rows || 0 }}</span>
      <span class="text-danger">失败行数：{{ detailJob?.error_rows || 0 }}</span>
      <span v-if="detailJob?.reverted_at" class="text-danger">已于 {{ new Date(detailJob.reverted_at / 1000).toLocaleString('zh-CN') }} 撤销</span>
    </div></div></div>
    <div class="toolbar" style="padding:0;border:0"><strong>成功记录（{{ detailSuccess.length }}）</strong></div>
    <div class="table-wrap" style="max-height:240px;overflow:auto"><table>
      <thead><tr>
        <th>行号</th>
        <template v-if="detailJob?.job_type === 'product_process_sheet'"><th>产品名称</th><th>款号</th><th>款式</th><th>工序号</th><th>工序名称</th><th>单价</th><th>客户</th></template>
        <template v-else><th>工号</th><th>姓名</th><th>岗位</th><th>车间</th></template>
      </tr></thead>
      <tbody><tr v-for="row in detailSuccess" :key="row.row_no">
        <td>{{ row.row_no }}</td>
        <template v-if="detailJob?.job_type === 'product_process_sheet'"><td>{{ row.product_name }}</td><td>{{ row.product_code }}</td><td>{{ row.style_name }}</td><td>{{ row.sequence_no }}</td><td>{{ row.process_name }}</td><td>{{ $money(row.unit_price) }}</td><td>{{ row.customer }}</td></template>
        <template v-else><td>{{ row.employee_no }}</td><td>{{ row.name }}</td><td>{{ row.position }}</td><td>{{ row.workshop }}</td></template>
      </tr></tbody>
    </table><PageState :empty="!detailSuccess.length" /></div>
    <div class="toolbar" style="padding:0;border:0;margin-top:12px"><strong class="text-danger">失败记录（{{ detailFailed.length }}）</strong></div>
    <div class="table-wrap" style="max-height:240px;overflow:auto"><table><thead><tr><th>行号</th><th>字段</th><th>错误</th><th>原值</th></tr></thead><tbody><tr v-for="(row, index) in detailFailed" :key="index"><td>{{ row.row_no }}</td><td>{{ row.field }}</td><td class="text-danger">{{ row.message }}</td><td>{{ row.raw_value }}</td></tr></tbody></table><PageState :empty="!detailFailed.length" /></div>
    <div class="notice" style="margin-top:12px">客户未提供或不存在时，系统自动生成“未知客户-编号”；产品款式为空时，优先从款号尾部中文提取，无法提取则生成“未知款式-唯一编号”。</div>
    <div class="modal-actions"><button class="button secondary" @click="detailOpen = false">关闭</button></div>
  </ModalDialog>

  <ModalDialog v-if="checkOpen" wide width="92vw" :title="`导入检验情况 - ${checkJob?.id || ''}`" @close="checkOpen = false">
    <div class="panel"><div class="panel-body"><div class="toolbar" style="padding:0;border:0">
      <strong>检验统计</strong>
      <span>总行数（不含表头）：{{ checkJob?.total_rows || 0 }}</span>
      <span>可导入：{{ checkJob?.success_rows || 0 }}</span>
      <span class="text-danger">失败：{{ checkJob?.error_rows || 0 }}</span>
    </div></div></div>
    <div class="toolbar" style="padding:0;border:0">
      <strong>可导入数据预览（{{ checkGrouped ? `${groupedCheckSuccess.length} 个款号 / ${checkSuccess.length} 行` : `${checkSuccess.length} 行` }}）</strong>
      <button class="button secondary" style="padding:2px 10px" @click="checkGrouped = !checkGrouped">{{ checkGrouped ? '查看逐行数据' : '查看聚合数据' }}</button>
      <span class="text-muted">表头固定，超出区域滚动</span>
    </div>
    <div v-if="checkGrouped" class="table-wrap check-preview" style="max-height:42vh;overflow:auto"><table>
      <thead><tr><th>行号</th><th>产品名称</th><th>款号</th><th>款式</th><th>工序号</th><th>工序名称</th><th>工序描述</th><th>客户</th></tr></thead>
      <tbody><tr v-for="(row, index) in groupedCheckSuccess" :key="index"><td>{{ row.row_no }}</td><td>{{ row.product_name }}</td><td>{{ row.product_code }}</td><td>{{ row.style_name }}</td><td>{{ row.sequence_no }}</td><td class="process-cell">{{ row.process_name }}</td><td>{{ row.description }}</td><td>{{ row.customer }}</td></tr></tbody>
    </table><PageState :empty="!groupedCheckSuccess.length" /></div>
    <div v-else class="table-wrap check-preview" style="max-height:42vh;overflow:auto"><table>
      <thead><tr><th>行号</th><th>产品名称</th><th>款号</th><th>款式</th><th>工序号</th><th>工序名称</th><th>单价</th><th>工序描述</th><th>客户</th></tr></thead>
      <tbody><tr v-for="(row, index) in checkSuccess" :key="index"><td>{{ row.row_no }}</td><td>{{ row.product_name }}</td><td>{{ row.product_code }}</td><td>{{ row.style_name }}</td><td>{{ row.sequence_no }}</td><td>{{ row.process_name }}</td><td>{{ $money(row.unit_price) }}</td><td>{{ row.description }}</td><td>{{ row.customer }}</td></tr></tbody>
    </table><PageState :empty="!checkSuccess.length" /></div>
    <div class="toolbar" style="padding:0;border:0;margin-top:12px"><strong class="text-danger">失败明细（{{ checkFailed.length }}）</strong></div>
    <div class="table-wrap check-preview" style="max-height:24vh;overflow:auto"><table><thead><tr><th>行号</th><th>字段</th><th>错误</th><th>原值</th></tr></thead><tbody><tr v-for="(row, index) in checkFailed" :key="index"><td>{{ row.row_no }}</td><td>{{ row.field }}</td><td class="text-danger">{{ row.message }}</td><td>{{ row.raw_value }}</td></tr></tbody></table><PageState :empty="!checkFailed.length" /></div>
    <div class="notice" style="margin-top:12px"><template v-if="checkJob?.status === 'committed' || checkJob?.status === 'reverted'">该导入已提交过，点击更新会先清除本次导入创建的产品与产品工序，再按当前文件重新写入；存在业务引用时不允许更新。</template><template v-else>确认后仅落地校验通过的数据，失败行不会写入系统。</template></div>
    <div class="modal-actions"><button class="button secondary" @click="checkOpen = false">取消</button><button class="button" :disabled="!checkJob || (checkJob.error_rows > 0 && checkJob.success_rows === 0)" @click="confirmImport">{{ checkJob?.status === 'committed' || checkJob?.status === 'reverted' ? '更新导入数据' : '确认导入' }}</button></div>
  </ModalDialog>

  <ModalDialog v-if="resultOpen && resultReport" wide width="92vw" :title="`导入结果报告 - ${resultReport.id || ''}`" @close="resultOpen = false">
    <div class="panel"><div class="panel-body"><div class="toolbar" style="padding:0;border:0">
      <strong>{{ jobStatusText(resultReport.status) }}</strong>
      <span>数据总行数：{{ resultReport.total_rows || 0 }}</span>
      <span>校验成功行：{{ resultReport.success_rows || 0 }}</span>
      <span class="text-danger">校验失败行：{{ resultReport.error_rows || 0 }}</span>
    </div></div></div>
    <div class="form-grid">
      <div class="field"><label>创建产品</label><input :value="resultReport.products || 0" disabled></div>
      <div class="field"><label>新建工序定义</label><input :value="resultReport.process_created || 0" disabled></div>
      <div class="field"><label>复用工序定义</label><input :value="resultReport.process_reused || 0" disabled></div>
      <div class="field"><label>写入产品工序</label><input :value="resultReport.routes || 0" disabled></div>
    </div>
    <div class="modal-actions"><button class="button" @click="resultOpen = false">完成</button></div>
  </ModalDialog>
</template>
