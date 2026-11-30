<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { sha256Hex } from '../utils/crypto'
import { usePermissions } from '../permissions'
import ModalDialog from '../components/ModalDialog.vue'
import PageState from '../components/PageState.vue'

const { has } = usePermissions()
const route = useRoute()
const router = useRouter()
const canWrite = computed(() => has('settings:write') || has('product:write'))
const items = ref<any[]>([])
const patterns = ref<any[]>([])
const loading = ref(false)
const error = ref('')
const notice = ref('')
const editing = ref<string>('')
const editorOpen = ref(false)

const targetFields = [
  { key: 'query_code', label: '查询码' },
  { key: 'product_code', label: '款号' },
  { key: 'short_code', label: '款号简称' },
  { key: 'style_name', label: '款式' },
  { key: 'customer_code', label: '客户编码' },
  { key: 'customer_name', label: '客户名称' },
  { key: 'sequence_no', label: '工序号' },
  { key: 'process_name', label: '工序名称' },
  { key: 'unit_price', label: '单价' },
  { key: 'description', label: '工序描述' },
]
const aliases: Record<string, string[]> = {
  query_code: ['查询码', 'query_code'], product_code: ['款号', 'product_code', 'style_no'],
  short_code: ['款号简称', 'short_code'], style_name: ['款式', 'style_name'],
  customer_code: ['客户编码', 'customer_code'], customer_name: ['客户名称', 'customer_name'],
  sequence_no: ['工序号', 'sequence_no'], process_name: ['工序名称', 'process_name'],
  unit_price: ['单价', 'unit_price'], description: ['工序描述', 'description', 'work_instruction'],
}

const form = reactive({
  code: '', name: '', job_type: 'product_process_sheet', pattern_code: 'grouped_by_product_code', description: '', sheet_name: '',
  header_row: 1, required_columns: 'sequence_no,process_name',
  required_data_columns: [] as string[],
  file_types: 'xlsx,xls', status: 'active', is_default: false, version: 0,
})
const mapping = reactive<Record<string, string>>({})
const sampleFileName = ref('')
const sampleAttachmentID = ref('')
const sheets = ref<string[]>([])
const previewRows = ref<string[][]>([])
const savedSampleRows = ref<string[][]>([])
const uploading = ref(false)

const currentPattern = computed(() => patterns.value.find(item => item.code === form.pattern_code) || null)

const sourceColumns = computed(() => {
  const previewHeader = previewRows.value[form.header_row - 1] || []
  const savedHeader = savedSampleRows.value[0] || []
  const values = [...previewHeader, ...savedHeader, ...Object.values(mapping)].map(value => String(value || '').trim()).filter(Boolean)
  return [...new Set(values)].map((value, index) => ({ label: value || `第${index + 1}列`, value }))
})
const columnMapping = computed(() => {
  const result: Record<string, string[]> = {}
  for (const field of targetFields) {
    if (mapping[field.key]) result[field.key] = [mapping[field.key]]
  }
  return result
})
const sampleRows = computed(() => {
  if (!previewRows.value.length) return savedSampleRows.value
  return previewRows.value.slice(form.header_row, form.header_row + 5)
})

function splitList(value: string) { return value.split(/[,，\n]/).map(v => v.trim()).filter(Boolean) }
function normalize(value: string) { return value.toLowerCase().replace(/[\s_\-—]/g, '') }
const requiredFields = computed(() => new Set(splitList(form.required_columns)))

async function load() {
  loading.value = true; error.value = ''
  try { items.value = (await api<{ items: any[] }>('/import-templates')).items } catch (e) { error.value = (e as Error).message } finally { loading.value = false }
}
async function loadPatterns() {
  try { patterns.value = (await api<{ items: any[] }>('/import-patterns')).items } catch { patterns.value = [] }
}

function clearPreview() {
  sampleFileName.value = ''; sampleAttachmentID.value = ''; sheets.value = []; previewRows.value = []
}
function clearMapping() {
  for (const field of targetFields) mapping[field.key] = ''
}
function openCreate() {
  reset(); editorOpen.value = true
}
function closeEditor() {
  editorOpen.value = false
}
function reset() {
  editing.value = ''
  Object.assign(form, { code: '', name: '', job_type: 'product_process_sheet', pattern_code: 'grouped_by_product_code', description: '', sheet_name: '', header_row: 1, required_columns: 'sequence_no,process_name', required_data_columns: [], file_types: 'xlsx,xls', status: 'active', is_default: false, version: 0 })
  savedSampleRows.value = []; clearPreview(); clearMapping()
}

function autoMatch() {
  const headers = sourceColumns.value.map(col => col.value)
  for (const field of targetFields) {
    const candidates = aliases[field.key] || []
    let hit = ''
    for (const alias of candidates) {
      hit = headers.find(header => normalize(header) === normalize(alias)) || ''
      if (hit) break
    }
    if (!hit) hit = headers.find(header => candidates.some(alias => normalize(header).includes(normalize(alias)))) || ''
    mapping[field.key] = hit
  }
}

function confirmHeader(index: number) {
  form.header_row = index + 1
  autoMatch()
}

async function previewSample(sheetName = '') {
  if (!sampleAttachmentID.value) return
  const result = await api<{ sheets: string[]; sheet_name: string; rows: string[][] }>('/import-templates/preview', {
    method: 'POST', body: JSON.stringify({ attachment_id: sampleAttachmentID.value, sheet_name: sheetName }),
  })
  sheets.value = result.sheets
  form.sheet_name = result.sheet_name
  previewRows.value = result.rows
  if (form.header_row < 1 || form.header_row > result.rows.length) form.header_row = 1
  autoMatch()
}

async function uploadSample(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  uploading.value = true; error.value = ''
  try {
    const bytes = new Uint8Array(await file.arrayBuffer())
    const sha256 = await sha256Hex(bytes)
    const init = await api<{ attachment_id: string; chunk_size: number }>('/attachments/init', { method: 'POST', body: JSON.stringify({ sha256, size_bytes: file.size, mime_type: file.type || 'application/octet-stream', owner_type: 'import_template_sample' }) })
    const chunkSize = init.chunk_size || 4 * 1024 * 1024
    let chunkIndex = 0
    for (let offset = 0; offset < file.size; offset += chunkSize) {
      const response = await fetch(`/api/v1/attachments/${init.attachment_id}/chunks/${chunkIndex++}`, { method: 'PUT', headers: { Authorization: `Bearer ${localStorage.getItem('clothp_access_token')}`, 'Content-Type': 'application/octet-stream' }, body: file.slice(offset, offset + chunkSize) })
      if (!response.ok) throw new Error('样板文件上传失败')
    }
    await api(`/attachments/${init.attachment_id}/complete`, { method: 'POST', body: JSON.stringify({ total_chunks: chunkIndex }) })
    sampleAttachmentID.value = init.attachment_id
    sampleFileName.value = file.name
    form.sheet_name = ''
    form.header_row = 1
    await previewSample()
  } catch (e) { error.value = (e as Error).message } finally { uploading.value = false; if (input) input.value = '' }
}

function edit(item: any) {
  editing.value = item.id
  Object.assign(form, {
    code: item.code, name: item.name, job_type: item.job_type, pattern_code: item.pattern_code || 'grouped_by_product_code', description: item.description || '',
    sheet_name: item.sheet_name || '', header_row: item.header_row || 1,
    required_columns: (item.required_columns || []).join(','), required_data_columns: item.required_data_columns || [],
    file_types: (item.file_types || []).join(','),
    status: item.status, is_default: !!item.is_default, version: item.version || 1,
  })
  savedSampleRows.value = item.sample_rows || []
  clearPreview()
  clearMapping()
  for (const field of targetFields) mapping[field.key] = (item.column_mapping?.[field.key] || [])[0] || ''
  editorOpen.value = true
}

async function save() {
  error.value = ''; notice.value = ''
  try {
    const payload = { ...form, description: form.description || form.name, required_columns: splitList(form.required_columns), required_data_columns: form.required_data_columns.filter(key => !!columnMapping.value[key]), file_types: splitList(form.file_types), column_mapping: columnMapping.value, sample_rows: sampleRows.value }
    if (editing.value) await api(`/import-templates/${editing.value}`, { method: 'PATCH', body: JSON.stringify(payload) })
    else await api('/import-templates', { method: 'POST', body: JSON.stringify(payload) })
    notice.value = '模板已保存'; editorOpen.value = false; reset(); await load()
  } catch (e) { error.value = (e as Error).message }
}

async function setDefault(item: any) {
  try { await api(`/import-templates/${item.id}/default`, { method: 'POST', body: '{}' }); await load() } catch (e) { error.value = (e as Error).message }
}
async function remove(item: any) {
  if (!window.confirm(`确认删除模板「${item.name}」？`)) return
  try { await api(`/import-templates/${item.id}`, { method: 'DELETE' }); await load() } catch (e) { error.value = (e as Error).message }
}
async function download(item: any, format: 'xlsx' | 'xls') {
  try {
    const response = await fetch(`/api/v1/import-templates/${item.id}/download?format=${format}`, { headers: { Authorization: `Bearer ${localStorage.getItem('clothp_access_token')}` } })
    if (!response.ok) throw new Error('模板下载失败')
    const blob = await response.blob()
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a'); link.href = url; link.download = `${item.code}.${format}`; link.click(); URL.revokeObjectURL(url)
  } catch (e) { error.value = (e as Error).message }
}

onMounted(async () => { await load(); await loadPatterns() })
</script>

<template>
  <div class="page-shell">
    <div class="page-header"><div><h1>工序导入模板配置</h1><p>上传样板文件，确认表头行并配置 Excel 列与目标字段映射</p></div><div class="header-actions"><button v-if="canWrite" class="button primary" @click="openCreate">新建模板</button><button class="button secondary" @click="router.push(route.query.back === 'products' ? '/products/B01' : '/import-export/G09')">{{ route.query.back === 'products' ? '返回产品页' : '返回导入中心' }}</button></div></div>
    <PageState :loading="loading" :error="error" />
    <div v-if="notice" class="notice success">{{ notice }}</div>

    <div class="table-wrap"><table><thead><tr><th>编码</th><th>名称</th><th>输入模式</th><th>工作表</th><th>表头行</th><th>格式</th><th>状态</th><th>默认</th><th>操作</th></tr></thead><tbody><tr v-for="item in items" :key="item.id">
      <td><strong>{{ item.code }}</strong></td><td>{{ item.name }}</td><td>{{ patterns.find(p => p.code === item.pattern_code)?.name || item.pattern_code || '—' }}</td><td>{{ item.sheet_name || '—' }}</td><td>{{ item.header_row }}</td><td>{{ (item.file_types || []).join('/') }}</td><td>{{ item.status }}</td><td>{{ item.is_default ? '是' : '否' }}</td>
      <td class="actions"><button class="button link" @click="download(item, 'xlsx')">下载 xlsx</button><button class="button link" @click="download(item, 'xls')">下载 xls</button><button v-if="canWrite" class="button link" @click="edit(item)">编辑</button><button v-if="canWrite && !item.is_default" class="button link" @click="setDefault(item)">设为默认</button><button v-if="canWrite && !item.is_default" class="button link" @click="remove(item)">删除</button></td>
    </tr></tbody></table><PageState :empty="!items.length" /></div>

    <ModalDialog v-if="editorOpen" wide width="92vw" :title="editing ? '编辑配置' : '新增配置'" @close="closeEditor">
      <div class="form-grid">
        <div class="field"><label>配置名称</label><input v-model.trim="form.name" :disabled="!canWrite"></div>
        <div class="field"><label>模板编码</label><input v-model.trim="form.code" :disabled="!canWrite || !!editing"></div>
        <div class="field"><label>目标类型</label><input value="产品工序表" disabled></div>
        <div class="field"><label>输入文件模式</label><select v-model="form.pattern_code" :disabled="!canWrite"><option v-for="pattern in patterns" :key="pattern.code" :value="pattern.code">{{ pattern.name }}</option></select><span class="text-muted">按文件特性选择，决定分组与继承规则</span></div>
        <div class="field"><label>工作表</label><select v-model="form.sheet_name" :disabled="!canWrite || !sheets.length" @change="previewSample(form.sheet_name)"><option v-for="sheet in sheets" :key="sheet" :value="sheet">{{ sheet }}</option></select><span class="text-muted">指定解析哪个工作表；留空默认第一张</span></div>
        <div class="field"><label>表头行</label><input v-model.number="form.header_row" type="number" min="1" disabled></div>
        <div class="field"><label>状态</label><select v-model="form.status" :disabled="!canWrite"><option value="active">启用</option><option value="disabled">停用</option></select></div>
        <div class="field"><label>允许格式</label><input v-model.trim="form.file_types" :disabled="!canWrite"></div>
        <div class="field full"><label>样本文件（xls/xlsx）</label><input type="file" accept=".xls,.xlsx" :disabled="!canWrite || uploading" @change="uploadSample"><span class="text-muted">{{ sampleFileName || '上传后可预览并选择表头行' }}</span></div>
      </div>

      <section v-if="currentPattern" class="panel" style="margin-top:14px"><div class="panel-body">
        <div class="toolbar" style="padding:0;border:0"><strong>输入文件模式规则</strong><span class="text-muted">{{ currentPattern.description }}</span></div>
        <ol style="margin:0;padding-left:20px;line-height:1.9"><li v-for="(rule, index) in currentPattern.rules" :key="index"><strong>{{ rule.title }}：</strong>{{ rule.detail }}</li></ol>
      </div></section>

      <section v-if="previewRows.length" class="panel" style="margin-top:14px">
        <div class="panel-body"><div class="toolbar" style="padding:0;border:0"><strong>样板数据预览</strong><span class="text-muted">点击任意行确认该行为表头，当前：第 {{ form.header_row }} 行</span></div>
          <div class="table-wrap" style="max-height:240px;overflow:auto"><table><tbody><tr v-for="(row, index) in previewRows" :key="index" :class="{ active: form.header_row === index + 1 }" @click="confirmHeader(index)" style="cursor:pointer"><td style="width:52px">{{ index + 1 }}</td><td v-for="(cell, col) in row" :key="col">{{ cell }}</td></tr></tbody></table></div>
        </div>
      </section>

      <section class="panel" style="margin-top:14px"><div class="panel-body"><div class="toolbar" style="padding:0;border:0"><strong>数据行过滤规则</strong><span class="text-muted">勾选的列必须有数据，否则该行导入时被跳过；未映射的列不参与过滤</span></div>
        <div style="display:flex;flex-wrap:wrap;gap:14px"><label v-for="field in targetFields" :key="field.key" style="display:inline-flex;align-items:center;gap:4px"><input type="checkbox" v-model="form.required_data_columns" :value="field.key" :disabled="!canWrite || !mapping[field.key]"> {{ field.label }}</label></div>
      </div></section>

      <section class="panel" style="margin-top:14px"><div class="panel-body"><div class="toolbar" style="padding:0;border:0"><strong>字段映射</strong><span class="text-muted">左侧为源列名，红色 * 表示必填；右侧为样板文件表头，已自动匹配，可手工调整</span></div>
        <div class="table-wrap"><table><thead><tr><th>源列名</th><th>Excel 表头</th></tr></thead><tbody><tr v-for="field in targetFields" :key="field.key"><td><span v-if="requiredFields.has(field.key)" class="text-danger">*</span>{{ field.label }}</td><td><select v-model="mapping[field.key]" :disabled="!canWrite || !sourceColumns.length"><option value="">&nbsp;</option><option v-for="col in sourceColumns" :key="col.value" :value="col.value">{{ col.label }}</option></select></td></tr></tbody></table></div>
      </div></section>

      <div class="modal-actions"><button v-if="canWrite" class="button primary" @click="save">保存配置</button><button class="button secondary" @click="closeEditor">取消</button></div>
    </ModalDialog>
  </div>
</template>
