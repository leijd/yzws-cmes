<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, statusText } from '../api'
import { sha256Hex } from '../utils/crypto'
import { groupImportRows } from '../utils/importRows'
import { usePermissions } from '../permissions'
import { boxFromRect, placeFloatingPanel, type Box, type Point } from '../floatingPanel'
import { isBidirectionalSecondary, topoAllEdgeGeometries, type TopoBox } from '../topoEdge'
import { createHistory } from '../history'
import ModalDialog from '../components/ModalDialog.vue'
import PageState from '../components/PageState.vue'
import ProductImage from '../components/ProductImage.vue'
import ImageHoverPreview from '../components/ImageHoverPreview.vue'
import FilterSelect from '../components/FilterSelect.vue'

const processOptions = computed(() => processes.value.map(p => ({ value: p.id, label: `${p.process_code} · ${p.name}` })))
/* 选择工序弹窗：按产品类型 / 款式筛选后的工序列表（服务端过滤），pickerKnown 缓存已见过的工序供确定添加时取数 */
const pickerProcesses = ref<any[]>([])
const pickerKnown = ref<Record<string, any>>({})
const pickerProductId = ref('')
const pickerStyle = ref('')
const pickerFilterLoading = ref(false)
const pickerProductOptions = computed(() => products.value.map(p => ({ value: p.id, label: `${p.name}${p.product_code ? ' · ' + p.product_code : ''}` })))
const pickerStyleOptions = computed(() => {
  const seen = new Set<string>()
  for (const p of products.value) {
    for (const s of String(p.style_no || '').split('、')) {
      const v = s.trim()
      if (v) seen.add(v)
    }
  }
  return [...seen].map(v => ({ value: v, label: v }))
})
const availableProcessOptions = computed(() => {
  const kw = processPickerKeyword.value.trim().toLowerCase()
  return pickerProcesses.value
    .map(p => ({ value: p.id, label: `${p.process_code} · ${p.name}` }))
    .filter(o => !kw || o.label.toLowerCase().includes(kw))
})
async function loadPickerProcesses() {
  pickerFilterLoading.value = true
  try {
    const qs = new URLSearchParams()
    if (pickerProductId.value) qs.set('product_id', pickerProductId.value)
    if (pickerStyle.value) qs.set('style', pickerStyle.value)
    const suffix = qs.toString() ? `?${qs.toString()}` : ''
    const data = await api<{ items: any[] }>(`/process-definitions${suffix}`)
    pickerProcesses.value = data.items || []
    const known = { ...pickerKnown.value }
    for (const p of pickerProcesses.value) known[p.id] = p
    pickerKnown.value = known
  } catch { pickerProcesses.value = processes.value } finally { pickerFilterLoading.value = false }
}
function onPickerFilterChange() { void loadPickerProcesses() }
const orderOptions = computed(() => projects.value.map(p => ({ value: p.id, label: `${p.project_code} · ${p.product_name || p.style_no || '未命名订单'}` })))

const route = useRoute()
/* 基本资料「产品信息」菜单与生产管理「产品工序」共用本页（同 /reports/D06 双入口模式）：tab 由 query 区分并同步 */
const tab = ref<'products' | 'processes' | 'topology'>(route.query.tab === 'processes' ? 'processes' : route.query.tab === 'topology' ? 'topology' : 'products')
const products = ref<any[]>([])
const productKeyword = ref('')
const productFilter = ref('')
const filteredProducts = computed(() => {
  const kw = productFilter.value.trim().toLowerCase()
  if (!kw) return products.value
  return products.value.filter((p: any) =>
    [p.product_code, p.short_code, p.name, p.spec, p.style_no, p.configurer_name]
      .some(v => String(v || '').toLowerCase().includes(kw)))
})
const productPage = ref(1)
const productPageSize = ref(10)
const pagedProducts = computed(() => {
  const start = (productPage.value - 1) * productPageSize.value
  return filteredProducts.value.slice(start, start + productPageSize.value)
})
const productPageCount = computed(() => Math.max(1, Math.ceil(filteredProducts.value.length / productPageSize.value)))
function applyProductSearch() { productFilter.value = productKeyword.value; productPage.value = 1 }
const processes = ref<any[]>([])
const projects = ref<any[]>([])
const loading = ref(false)
const error = ref('')
const notice = ref('')
const showRoute = ref(false)
const saving = ref(false)
const processForm = reactive({ process_code: '', name: '', default_unit_price: '0.00', default_report_ratio: '1', standard_work_seconds: 0 })
const current = ref<any>(null)
const editingProcessRow = ref<string | null>(null)

/* ---- 拓扑编辑状态 ---- */
type TopoNode = { key: string; node_key: string; id: string; process_id: string; _lastPid: string; name: string; code: string; sequence_no: number; unit_price: string; report_ratio: string; department_id: string | null; standard_work_seconds: number; is_critical: boolean; is_required: boolean; remark: string | null; node_x: number; node_y: number }
type TopoEdge = { from: string; to: string }
const nodes = ref<TopoNode[]>([])
const edges = ref<TopoEdge[]>([])
const routeMeta = ref<{ name?: string | null; at?: number | null }>({})
const selectedOrderID = ref('')
const linkSourceKey = ref('')
const selectedNodeKey = ref('')
const selectedEdgeIndex = ref(-1)
const inspectorPos = ref<Point | null>(null)
const inspectorRef = ref<HTMLElement | null>(null)
const inspectorAnchor = ref<Point | null>(null)
const inspectorAvoid = ref<Box | null>(null)
const processPickerOpen = ref(false)
const processPickerKeyword = ref('')
const processPickerSelected = ref<string[]>([])
const pickerNewOpen = ref(false)
const pickerNewForm = reactive({ name: '', process_code: '', default_unit_price: '0.00', default_report_ratio: '1' })
type CtxMenu = { show: boolean; x: number; y: number; type: 'node' | 'edge'; nodeKey: string; edgeIndex: number }
const ctxMenu = ref<CtxMenu>({ show: false, x: 0, y: 0, type: 'node', nodeKey: '', edgeIndex: -1 })
const svgRef = ref<SVGSVGElement | null>(null)
const showTopoTips = ref(true)
const NODE_W = 168
const NODE_H = 72
let keySeq = 0
function newKey() { return `n-${Date.now()}-${++keySeq}` }

/* ---- 撤销/重做 ---- */
type ProdSnapshot = { nodes: TopoNode[]; edges: TopoEdge[] }
const history = createHistory<ProdSnapshot>()
const canUndo = history.canUndo
const canRedo = history.canRedo
function snapshot(): ProdSnapshot { return { nodes: nodes.value, edges: edges.value } }
function applySnapshot(s: ProdSnapshot) {
  nodes.value = s.nodes; edges.value = s.edges
  selectedNodeKey.value = ''; selectedEdgeIndex.value = -1; linkSourceKey.value = ''
  closeInspector(); closeCtxMenu(); refreshBounds()
}
function mutate(fn: () => void) { history.begin(snapshot()); fn(); history.commit(snapshot()) }
function undo() { const s = history.undo(snapshot()); if (s) applySnapshot(s) }
function redo() { const s = history.redo(snapshot()); if (s) applySnapshot(s) }

const { has } = usePermissions()
const router = useRouter()
/* 基本资料「产品信息」入口（/products/B01?tab=products）为纯产品资料视图：无 tab 栏、无工序导入，操作仅 编辑/删除。
 * tab 切换只改本地状态不写 URL，避免从「产品工序」进入时点击 tab 误入产品信息模式 */
const productInfoMode = computed(() => route.query.tab === 'products')
function changeTab(value: typeof tab.value) { tab.value = value }
watch(() => route.query.tab, value => {
  const next = value === 'processes' ? 'processes' : value === 'topology' ? 'topology' : 'products'
  if (next !== tab.value) tab.value = next
})
/* 删除产品：后端校验 PRODUCT_IN_USE（已有生产工单引用返回 409），错误直接展示 */
async function removeProduct(product: any) {
  if (!window.confirm(`确认删除产品「${product.name}」？仅未投入生产的产品可删除。`)) return
  error.value = ''
  try { await api(`/products/${product.id}`, { method: 'DELETE' }); notice.value = `产品「${product.name}」已删除`; await load() } catch (e) { error.value = (e as Error).message }
}
const canProductWrite = computed(() => has('product:write'))
const canProcessWrite = computed(() => has('process:write'))
const canImport = computed(() => has('product:write') || has('settings:write'))
const canDeleteImport = computed(() => has('settings:write'))
const importOpen = ref(false)
const importUploading = ref(false)
const importError = ref('')
const importTemplates = ref<any[]>([])
const importForm = reactive({ template_id: '', format: 'xlsx' })
const historyOpen = ref(false)
const historyLoading = ref(false)
const historyJobs = ref<any[]>([])
const historyDetailOpen = ref(false)
const historyDetailJob = ref<any>(null)
const historyDetailSuccess = ref<any[]>([])
const historyDetailFailed = ref<any[]>([])
const historyDetailGrouped = ref(true)
const groupedHistoryDetailSuccess = computed(() => groupImportRows(historyDetailSuccess.value))

async function openImport() {
  importOpen.value = true; importError.value = ''
  try { importTemplates.value = (await api<{ items: any[] }>('/import-templates')).items } catch { importTemplates.value = [] }
}
function openTemplateManager() {
  importOpen.value = false
  void router.push({ path: '/settings/import-templates', query: { back: 'products' } })
}
async function openHistoryRecords() {
  importOpen.value = false
  historyOpen.value = true
  historyLoading.value = true
  try {
    const result = await api<{ items: any[] }>('/import-jobs')
    historyJobs.value = result.items.filter(item => item.job_type === 'product_process_sheet')
  } catch (e) { importError.value = (e as Error).message; historyJobs.value = [] } finally { historyLoading.value = false }
}
async function showHistoryDetail(job: any) {
  importError.value = ''
  try {
    const result = await api<{ success: any[]; failed: any[] }>(`/import-jobs/${job.id}/details`)
    historyDetailJob.value = job
    historyDetailSuccess.value = result.success || []
    historyDetailFailed.value = result.failed || []
    historyDetailOpen.value = true
  } catch (e) { importError.value = (e as Error).message }
}
async function commitHistoryImport(job: any) {
  const isUpdate = job.status === 'committed' || job.status === 'reverted'
  const message = isUpdate
    ? `该导入已提交过，点击后先清除本次导入创建的产品与产品工序，再按当前文件重新写入。确认更新？`
    : `确认导入？校验通过的产品、工序和产品工序将写入系统。`
  if (!window.confirm(message)) return
  importError.value = ''
  try {
    const result = await api<{ inserted: number; updated: boolean }>(`/import-jobs/${job.id}/commit`, { method: 'POST', body: '{}' })
    notice.value = `${result.updated ? '导入已更新' : '导入完成'}：写入 ${result.inserted} 条产品工序`
    await openHistoryRecords()
    const fresh = historyJobs.value.find(item => item.id === job.id)
    if (fresh) {
      historyDetailJob.value = fresh
      const result2 = await api<{ success: any[]; failed: any[] }>(`/import-jobs/${job.id}/details`)
      historyDetailSuccess.value = result2.success || []
      historyDetailFailed.value = result2.failed || []
    } else {
      historyDetailOpen.value = false
    }
  } catch (e) { importError.value = (e as Error).message }
}
async function deleteHistoryImport(job: any) {
  if (!window.confirm(`确认删除导入 ${job.id}？将同时删除本次导入创建的产品、产品工序记录、拓扑图、工序定义及相关文件，且不可恢复。`)) return
  importError.value = ''
  try {
    const result = await api<{ deleted_products: number; deleted_product_processes: number; deleted_process_definitions: number }>(`/import-jobs/${job.id}`, { method: 'DELETE' })
    notice.value = `已删除导入：产品 ${result.deleted_products} 个、产品工序 ${result.deleted_product_processes} 条、工序定义 ${result.deleted_process_definitions} 个`
    historyJobs.value = historyJobs.value.filter(item => item.id !== job.id)
    if (historyDetailJob.value?.id === job.id) historyDetailOpen.value = false
  } catch (e) { importError.value = (e as Error).message }
}
async function downloadHistoryEvidence(job: any) {
  if (!job.evidence_attachment_id) { importError.value = '该导入任务暂无报告文件'; return }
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
  } catch (e) { importError.value = (e as Error).message }
}
async function uploadProductProcess(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  importUploading.value = true; importError.value = ''
  try {
    const bytes = new Uint8Array(await file.arrayBuffer())
    const sha256 = await sha256Hex(bytes)
    const init = await api<{ attachment_id: string; chunk_size: number }>('/attachments/init', { method: 'POST', body: JSON.stringify({ sha256, size_bytes: file.size, mime_type: file.type || 'application/octet-stream', owner_type: 'import' }) })
    const chunkSize = init.chunk_size || 4 * 1024 * 1024
    let chunkIndex = 0
    for (let offset = 0; offset < file.size; offset += chunkSize) {
      const response = await fetch(`/api/v1/attachments/${init.attachment_id}/chunks/${chunkIndex++}`, { method: 'PUT', headers: { Authorization: `Bearer ${localStorage.getItem('clothp_access_token')}`, 'Content-Type': 'application/octet-stream' }, body: file.slice(offset, offset + chunkSize) })
      if (!response.ok) throw new Error('分片上传失败')
    }
    await api(`/attachments/${init.attachment_id}/complete`, { method: 'POST', body: JSON.stringify({ total_chunks: chunkIndex }) })
    const job = await api<{ id: string }>('/import-jobs', { method: 'POST', body: JSON.stringify({ job_type: 'product_process_sheet', source_attachment_id: init.attachment_id, options: { template_id: importForm.template_id } }) })
    importOpen.value = false
    await router.push({ path: '/import-export/G09', query: { tab: 'import', job_id: job.id, check: '1' } })
  } catch (e) { importError.value = (e as Error).message } finally { importUploading.value = false; if (input) input.value = '' }
}

async function load() {
  loading.value = true; error.value = ''; productPage.value = 1
  try {
    const [productData, processData] = await Promise.all([
      api<{ items: any[] }>('/products'),
      api<{ items: any[] }>('/process-definitions').catch(() => ({ items: [] as any[] })),
    ])
    products.value = productData.items
    processes.value = processData.items
    if (!processData.items.length) notice.value = '当前账号暂无工序库读取权限，工序相关操作不可用。'
  } catch (e) {
    products.value = []; processes.value = []
    error.value = (e as Error).message
  } finally { loading.value = false }
}
function changeProductPage(delta: number) { productPage.value = Math.min(productPageCount.value, Math.max(1, productPage.value + delta)) }
function onProductPageSizeChange() { productPage.value = 1 }
function fmtPrice(v: any) { const n = Number(v); return Number.isFinite(n) ? n.toFixed(2) : '0.00' }
function fmtRatio(v: any) { const n = Number(v); return Number.isFinite(n) ? String(Math.round(n)) : '0' }
function resetProcessForm() {
  Object.assign(processForm, { process_code: '', name: '', default_unit_price: '0.00', default_report_ratio: '1', standard_work_seconds: 0 })
}
async function startCreateProcess() {
  changeTab('processes'); editingProcessRow.value = '__new__'; error.value = ''; resetProcessForm()
  await nextTick()
  const input = document.querySelector('.row-editing input') as HTMLInputElement | null
  input?.scrollIntoView({ block: 'center' }); input?.focus()
}
function startEditProcess(item: any) {
  editingProcessRow.value = item.id; error.value = ''
  Object.assign(processForm, { process_code: item.process_code, name: item.name, default_unit_price: fmtPrice(item.default_unit_price), default_report_ratio: fmtRatio(item.default_report_ratio), standard_work_seconds: item.standard_work_seconds })
}
function cancelProcessRow() { editingProcessRow.value = null; error.value = '' }
async function saveProcess() {
  saving.value = true; error.value = ''
  try {
    const isNew = editingProcessRow.value === '__new__'
    const editing = isNew ? null : processes.value.find(p => p.id === editingProcessRow.value)
    if (editing) await api(`/process-definitions/${editing.id}`, { method: 'PATCH', body: JSON.stringify({ id: editing.id, ...processForm, version: editing.version }) })
    else await api('/process-definitions', { method: 'POST', body: JSON.stringify(processForm) })
    editingProcessRow.value = null; notice.value = isNew ? '工序已新增' : '工序已保存'; await load()
  } catch (e) { error.value = (e as Error).message } finally { saving.value = false }
}
async function deleteProcess(item: any) {
  if (!window.confirm(`确认删除工序 ${item.name}？已用于生产的工序将被拒绝。`)) return
  if (editingProcessRow.value === item.id) cancelProcessRow()
  error.value = ''
  try { await api(`/process-definitions/${item.id}`, { method: 'DELETE' }); notice.value = '工序已删除'; await load() } catch (e) { error.value = (e as Error).message }
}

/* ---- 拓扑：打开 / 载入 ---- */
/* 选订单反查产品：优先外键，其次款号匹配产品编号，最后产品名匹配 */
function resolveProduct(order: any) {
  if (order.product_id) {
    const byID = products.value.find(p => p.id === order.product_id)
    if (byID) return byID
  }
  if (order.style_no) {
    const byCode = products.value.find(p => p.product_code === order.style_no)
    if (byCode) return byCode
  }
  if (order.product_name) {
    const byName = products.value.find(p => p.name === order.product_name)
    if (byName) return byName
  }
  return null
}
async function onOrderChange() {
  error.value = ''; notice.value = ''
  const order = projects.value.find(p => p.id === selectedOrderID.value)
  if (!order) return
  const product = resolveProduct(order)
  if (!product) { error.value = '未找到该订单对应的产品（产品编号/名称均未匹配），请先在【产品资料】建立对应产品。'; return }
  await editRoutes(product)
}
async function editRoutes(product: any) {
  error.value = ''; current.value = product
  linkSourceKey.value = ''; selectedNodeKey.value = ''; selectedEdgeIndex.value = -1; inspectorPos.value = null; ctxMenu.value.show = false
  try {
    const [detail, routeData] = await Promise.all([
      api<any>(`/products/${product.id}`),
      api<{ items: any[]; edges?: any[]; configurer_name?: string | null; configured_at?: number | null }>(`/products/${product.id}/processes`),
    ])
    current.value = detail
    nodes.value = routeData.items.map((it: any) => ({
      key: it.node_key || newKey(), node_key: it.node_key || '', id: it.id || '', process_id: it.process_id, _lastPid: it.process_id, name: it.name, code: it.process_code,
      sequence_no: it.sequence_no, unit_price: it.unit_price, report_ratio: it.report_ratio,
      department_id: it.department_id, standard_work_seconds: it.standard_work_seconds,
      is_critical: !!it.is_critical, is_required: it.is_required !== false, remark: it.remark,
      node_x: it.node_x || 0, node_y: it.node_y || 0,
    }))
    edges.value = (routeData.edges || []).map((e: any) => ({ from: e.from, to: e.to }))
    routeMeta.value = { name: routeData.configurer_name, at: routeData.configured_at }
    if (nodes.value.length && !nodes.value.some(n => n.node_x || n.node_y)) autoLayout(false)
    else refreshBounds()
    showRoute.value = true
    history.reset()
    nextTick(zoomFit)
  } catch (e) { error.value = (e as Error).message }
}

/* ---- 拓扑：节点 / 连线操作 ---- */
function openProcessPicker() {
  if (!canProductWrite.value) { error.value = '当前账号没有工序写入权限，无法添加工序'; return }
  processPickerKeyword.value = ''
  processPickerSelected.value = []
  pickerProductId.value = ''
  pickerStyle.value = ''
  error.value = ''
  processPickerOpen.value = true
  void loadPickerProcesses()
}
async function createProcessFromPicker() {
  if (!canProcessWrite.value) { error.value = '当前账号没有工序写入权限，无法新建工序'; return }
  if (!pickerNewForm.name.trim()) { error.value = '请填写工序名称'; return }
  saving.value = true; error.value = ''
  try {
    const created = await api<{ id: string }>('/process-definitions', {
      method: 'POST',
      body: JSON.stringify({
        name: pickerNewForm.name.trim(),
        process_code: pickerNewForm.process_code.trim(),
        default_unit_price: pickerNewForm.default_unit_price || '0.00',
        default_report_ratio: pickerNewForm.default_report_ratio || '1',
      }),
    })
    await load()
    await loadPickerProcesses()
    if (!processPickerSelected.value.includes(created.id)) processPickerSelected.value.push(created.id)
    pickerNewForm.name = ''; pickerNewForm.process_code = ''
    processPickerKeyword.value = ''
    pickerNewOpen.value = false
    notice.value = '工序已新建并选中，点击“确定添加”即可加入拓扑图'
  } catch (e) { error.value = (e as Error).message } finally { saving.value = false }
}
function toggleProcessPick(id: string, checked: boolean) {
  if (checked && !processPickerSelected.value.includes(id)) processPickerSelected.value.push(id)
  if (!checked) processPickerSelected.value = processPickerSelected.value.filter(v => v !== id)
}
function confirmProcessPicker() {
  const chosen = processPickerSelected.value.map(id => pickerKnown.value[id] || processes.value.find(p => p.id === id)).filter(Boolean)
  if (!chosen.length) { error.value = '请至少选择一个工序'; return }
  mutate(() => {
    const layer = nodes.value.length ? Math.max(...nodes.value.map(n => n.node_y)) + NODE_H + 40 : 40
    chosen.forEach((process, i) => {
      const nodeKey = newKey()
      nodes.value.push({
        key: nodeKey, node_key: nodeKey, id: '', process_id: process.id, _lastPid: process.id, name: process.name, code: process.process_code,
        sequence_no: nodes.value.length + 1, unit_price: process.default_unit_price, report_ratio: process.default_report_ratio,
        department_id: process.default_department_id || null, standard_work_seconds: process.standard_work_seconds,
        is_critical: false, is_required: true, remark: null,
        node_x: 60 + (i % 4) * (NODE_W + 36), node_y: layer + Math.floor(i / 4) * (NODE_H + 30),
      })
    })
    refreshBounds()
  })
  processPickerOpen.value = false
  notice.value = `已添加 ${chosen.length} 道工序到绘图区`
}
function removeNode(key: string) {
  mutate(() => {
    const node = nodes.value.find(n => n.key === key)
    nodes.value = nodes.value.filter(n => n.key !== key)
    if (node) edges.value = edges.value.filter(e => e.from !== node.key && e.to !== node.key)
    if (selectedNodeKey.value === key) selectedNodeKey.value = ''
    refreshBounds()
  })
}
function nodeByProcess(pid: string) { return nodes.value.find(n => n.key === pid) }
function fillDefaults(node: TopoNode, oldProcessID?: string) {
  mutate(() => {
    node._lastPid = oldProcessID || node.process_id
    const process = processes.value.find(p => p.id === node.process_id)
    if (process) { node.name = process.name; node.code = process.process_code; node.unit_price = process.default_unit_price; node.report_ratio = process.default_report_ratio; node.standard_work_seconds = process.standard_work_seconds }
  })
}
function repositionInspector() {
  const panel = inspectorRef.value
  const anchor = inspectorAnchor.value
  if (!panel || !anchor || !inspectorPos.value) return
  const rect = panel.getBoundingClientRect()
  inspectorPos.value = placeFloatingPanel(anchor, { width: rect.width, height: rect.height }, inspectorAvoid.value)
}
function openInspectorAt(anchor: Point, avoid: Box | null) {
  inspectorAnchor.value = anchor
  inspectorAvoid.value = avoid
  inspectorPos.value = { x: anchor.x + 12, y: anchor.y + 12 }
  nextTick(repositionInspector)
}
function onNodeClick(key: string, e: MouseEvent) {
  closeCtxMenu()
  if (e.ctrlKey || e.metaKey) {
    if (!canProductWrite.value) { error.value = '当前账号没有工序写入权限，无法建立连线'; return }
    const toNode = nodes.value.find(n => n.key === key)
    if (!toNode) return
    if (!linkSourceKey.value) { linkSourceKey.value = key; selectedNodeKey.value = key; return }
    if (linkSourceKey.value === key) { linkSourceKey.value = ''; return }
    const fromNode = nodes.value.find(n => n.key === linkSourceKey.value)
    if (!fromNode) { linkSourceKey.value = key; return }
    const exists = edges.value.some(edge => edge.from === fromNode.key && edge.to === toNode.key)
    if (exists) notice.value = '该连线已存在'
    else mutate(() => { edges.value.push({ from: fromNode.key, to: toNode.key }) })
    linkSourceKey.value = ''; selectedNodeKey.value = ''
    return
  }
  selectedNodeKey.value = key
  selectedEdgeIndex.value = -1
  inspectorPos.value = null
  inspectorAnchor.value = null
  inspectorAvoid.value = null
}
function onEdgeClick(index: number, e: MouseEvent) {
  closeCtxMenu(); selectedEdgeIndex.value = index; selectedNodeKey.value = ''
  const target = e.currentTarget as Element | null
  openInspectorAt({ x: e.clientX, y: e.clientY }, boxFromRect(target?.getBoundingClientRect()))
}
function removeEdge(index: number) {
  mutate(() => {
    edges.value.splice(index, 1)
    if (selectedEdgeIndex.value === index) selectedEdgeIndex.value = -1
    else if (selectedEdgeIndex.value > index) selectedEdgeIndex.value--
  })
}
function closeCtxMenu() { ctxMenu.value.show = false }
function openCtxMenu(e: MouseEvent, type: 'node' | 'edge', nodeKey = '', edgeIndex = -1) {
  const target = e.currentTarget as Element | null
  inspectorAnchor.value = { x: e.clientX, y: e.clientY }
  inspectorAvoid.value = boxFromRect(target?.getBoundingClientRect())
  ctxMenu.value = {
    show: true, type, nodeKey, edgeIndex,
    x: Math.min(e.clientX, window.innerWidth - 150),
    y: Math.min(e.clientY, window.innerHeight - 100),
  }
}
function ctxNodeProps() {
  selectedNodeKey.value = ctxMenu.value.nodeKey; selectedEdgeIndex.value = -1
  if (inspectorAnchor.value) openInspectorAt(inspectorAnchor.value, inspectorAvoid.value)
  closeCtxMenu()
}
function ctxNodeDelete() {
  if (!canProductWrite.value) error.value = '当前账号没有工序写入权限，无法删除'
  else removeNode(ctxMenu.value.nodeKey)
  closeCtxMenu()
}
function ctxEdgeProps() {
  selectedEdgeIndex.value = ctxMenu.value.edgeIndex; selectedNodeKey.value = ''
  if (inspectorAnchor.value) openInspectorAt(inspectorAnchor.value, inspectorAvoid.value)
  closeCtxMenu()
}
function closeInspector() { selectedNodeKey.value = ''; selectedEdgeIndex.value = -1; inspectorPos.value = null; inspectorAnchor.value = null; inspectorAvoid.value = null }
function ctxEdgeDelete() {
  if (!canProductWrite.value) error.value = '当前账号没有工序写入权限，无法删除'
  else removeEdge(ctxMenu.value.edgeIndex)
  closeCtxMenu()
}
function isParallel(node: TopoNode) {
  const out = edges.value.filter(e => e.from === node.key).length
  const inc = edges.value.filter(e => e.to === node.key).length
  return out > 1 || inc > 1
}

/* 依据边做分层布局：无前驱的在最左，逐层向右 */
function autoLayout(record = true) {
  const apply = () => {
    const indeg: Record<string, number> = {}
    nodes.value.forEach(n => indeg[n.key] = 0)
    edges.value.forEach(e => { if (indeg[e.to] !== undefined) indeg[e.to]++ })
    const layer: Record<string, number> = {}
    nodes.value.forEach(n => layer[n.key] = 0)
    let queue = nodes.value.filter(n => indeg[n.key] === 0).map(n => n.key)
    let guard = 0
    const order = [...queue]
    while (queue.length && guard++ < 1000) {
      const cur = queue.shift()!
      edges.value.filter(e => e.from === cur).forEach(e => {
        layer[e.to] = Math.max(layer[e.to] || 0, (layer[cur] || 0) + 1)
        indeg[e.to]--
        if (indeg[e.to] === 0) { queue.push(e.to); order.push(e.to) }
      })
    }
    nodes.value.forEach(n => {
      const l = layer[n.key] || 0
      n.node_x = 40 + l * (NODE_W + 90)
    })
    const byLayer: Record<number, TopoNode[]> = {}
    nodes.value.forEach(n => { const l = layer[n.key] || 0; (byLayer[l] ||= []).push(n) })
    Object.values(byLayer).forEach(group => group.forEach((n, i) => { n.node_y = 40 + i * (NODE_H + 30) }))
    refreshBounds()
  }
  if (record) mutate(apply); else apply()
}
const node_x_max = ref(1000)
const node_y_max = ref(500)
const canvas_min_x = ref(0)
const canvas_min_y = ref(0)
const zoom = ref(1)
const ZOOM_MIN = 0.4, ZOOM_MAX = 2
function zoomBy(delta: number) { zoom.value = Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, +(zoom.value + delta).toFixed(2))) }
function onWheel(e: WheelEvent) { zoomBy(e.deltaY < 0 ? 0.1 : -0.1) }
function zoomFit() {
  const wrap = document.querySelector('.topo-canvas-wrap') as HTMLElement | null
  if (!wrap || !nodes.value.length) { zoom.value = 1; return }
  const cw = wrap.clientWidth - 40, ch = wrap.clientHeight - 40
  const z = Math.min(cw / node_x_max.value, ch / node_y_max.value)
  zoom.value = Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, +z.toFixed(2)))
}
/* 根据所有节点位置和完整连线动态计算画布尺寸，保证内容不被裁切、可滚动 */
function refreshBounds() {
  const geoms = edgeGeoms.value
  canvas_min_x.value = Math.round(Math.min(0, ...nodes.value.map(n => n.node_x), ...geoms.map(g => g.minX)) - 40)
  canvas_min_y.value = Math.round(Math.min(0, ...nodes.value.map(n => n.node_y), ...geoms.map(g => g.minY)) - 40)
  node_x_max.value = Math.round(Math.max(NODE_W, ...nodes.value.map(n => n.node_x + NODE_W), ...geoms.map(g => g.maxX)) + 120 - canvas_min_x.value)
  node_y_max.value = Math.round(Math.max(NODE_H, ...nodes.value.map(n => n.node_y + NODE_H), ...geoms.map(g => g.maxY)) + 120 - canvas_min_y.value)
}

/* SVG 拖拽 */
let drag: { key: string; startX: number; startY: number; ox: number; oy: number } | null = null
function onPointerDown(e: PointerEvent, node: TopoNode) {
  if (e.button !== 0 || e.ctrlKey || e.metaKey) return
  history.begin(snapshot())
  drag = { key: node.key, startX: e.clientX, startY: e.clientY, ox: node.node_x, oy: node.node_y }
  ;(e.currentTarget as Element).setPointerCapture?.(e.pointerId)
}
function onPointerMove(e: PointerEvent) {
  if (!drag) return
  const node = nodes.value.find(n => n.key === drag!.key)
  if (!node) return
  const scale = zoom.value || 1
  node.node_x = Math.max(0, drag.ox + (e.clientX - drag.startX) / scale)
  node.node_y = Math.max(0, drag.oy + (e.clientY - drag.startY) / scale)
  refreshBounds()
}
function onPointerUp() { if (drag) history.commit(snapshot()); drag = null }

/* 连线几何：批量计算，baseRoutes 只算一次，避免大图逐边 O(E²) 卡死 */
const edgeGeoms = computed(() => {
  const boxes: TopoBox[] = nodes.value.map(n => ({
    id: n.key, x: n.node_x, y: n.node_y, width: NODE_W, height: NODE_H,
  }))
  const computed = topoAllEdgeGeometries(edges.value, boxes)
  // 批量函数会过滤端点不存在的边，这里按原 edges 顺序回填，保持索引一一对应
  const validIds = edges.value
    .map((e, i) => ({ e, i }))
    .filter(({ e }) => boxes.some(b => b.id === e.from) && boxes.some(b => b.id === e.to))
  const byIndex = new Map<number, (typeof computed)[number]>()
  validIds.forEach(({ i }, k) => byIndex.set(i, computed[k]))
  return edges.value.map((_, i) => byIndex.get(i) || { d: '', angle: '0deg', minX: 0, minY: 0, maxX: 0, maxY: 0 })
})
function edgePathAt(i: number) { return edgeGeoms.value[i]?.d || '' }
function edgeAngleAt(i: number) { return edgeGeoms.value[i]?.angle || '0deg' }
function edgeColor(e: TopoEdge) { return isBidirectionalSecondary(e, edges.value) ? '#f59e0b' : '#2563eb' }

async function saveRoutes() {
  if (!current.value) return
  /* 清理端点已不存在的"幽灵边"（历史数据或多次改工序遗留） */
  const validKeys = new Set(nodes.value.map(n => n.key))
  const before = edges.value.length
  edges.value = edges.value.filter(e => validKeys.has(e.from) && validKeys.has(e.to))
  if (before !== edges.value.length) notice.value = `已自动清理 ${before - edges.value.length} 条无效连线`
  /* DAG 环检测 */
  const indeg: Record<string, number> = {}
  nodes.value.forEach(n => indeg[n.key] = 0)
  edges.value.forEach(e => { if (indeg[e.to] !== undefined) indeg[e.to]++ })
  const q = nodes.value.filter(n => indeg[n.key] === 0).map(n => n.key)
  let seen = 0, guard = 0
  while (q.length && guard++ < 1000) {
    const cur = q.shift()!; seen++
    edges.value.filter(e => e.from === cur).forEach(e => { indeg[e.to]--; if (indeg[e.to] === 0) q.push(e.to) })
  }
  if (seen !== nodes.value.length) { error.value = '工序拓扑存在循环依赖，请检查连线'; return }
  saving.value = true; error.value = ''
  const items = nodes.value.map((n, i) => ({
    id: n.id, node_key: n.node_key || n.key, process_id: n.process_id, sequence_no: i + 1, unit_price: String(n.unit_price),
    report_ratio: String(n.report_ratio), department_id: n.department_id || null,
    standard_work_seconds: Number(n.standard_work_seconds || 0),
    is_parallel: isParallel(n), is_critical: !!n.is_critical, is_required: n.is_required !== false,
    remark: n.remark || null, node_x: Math.round(n.node_x), node_y: Math.round(n.node_y),
  }))
  try {
    await api(`/products/${current.value.id}/processes`, { method: 'PUT', body: JSON.stringify({ version: current.value.version, items, edges: edges.value }) })
    showRoute.value = false; notice.value = '工序拓扑已保存为新版本，历史工单快照不受影响。'; history.reset(); await load()
  } catch (e) { error.value = (e as Error).message } finally { saving.value = false }
}
function onKeydown(e: KeyboardEvent) {
  if (!showRoute.value) return
  const t = e.target as HTMLElement | null
  if (t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT' || t.isContentEditable)) return
  if (!(e.ctrlKey || e.metaKey)) return
  const key = e.key.toLowerCase()
  if (key === 'z') { e.preventDefault(); e.shiftKey ? redo() : undo() }
  else if (key === 'y') { e.preventDefault(); redo() }
}
onMounted(() => {
  load()
  window.addEventListener('resize', repositionInspector)
  window.addEventListener('keydown', onKeydown)
})
onUnmounted(() => {
  window.removeEventListener('resize', repositionInspector)
  window.removeEventListener('keydown', onKeydown)
})
</script>
<template>
  <div class="page-header"><div><h1>{{ productInfoMode ? '产品信息' : '产品与工序' }}</h1><p>{{ productInfoMode ? '维护产品基础资料：名称、款号、图片与售价' : '按产品订单添加工序，以图形配置串行 / 并行 / 汇合拓扑' }}</p></div><div class="header-actions"><button v-if="canProcessWrite && tab === 'processes'" class="button secondary" @click="startCreateProcess">+ 新建工序</button></div></div>
  <div v-if="error" class="notice error">{{ error }}</div><div v-if="notice" class="notice success">{{ notice }}</div>

  <section class="panel"><div v-if="!productInfoMode" class="tabs"><button :class="{ active: tab === 'products' }" @click="changeTab('products')">产品资料</button><button :class="{ active: tab === 'processes' }" @click="changeTab('processes')">工序库</button></div><div class="toolbar"><input v-model="productKeyword" class="search-input" placeholder="搜索款号或产品名称" @keyup.enter="applyProductSearch"><button class="button secondary" @click="applyProductSearch">检索</button><span class="spacer"></span><button v-if="canImport && !productInfoMode" class="button secondary" @click="openImport">导入工序表</button><button class="button secondary" @click="load">刷新</button></div><PageState :loading="loading" />
    <div v-if="!loading && tab === 'products'">
      <div class="table-wrap"><table><thead><tr><th>图片</th><th>产品名称/款号</th><th>工序数</th><th>理论工价</th><th>版本</th><th>状态</th><th>配置人</th><th>操作</th></tr></thead><tbody><tr v-for="product in pagedProducts" :key="product.id"><td><ImageHoverPreview :attachment-id="product.image_attachment_id"><ProductImage :attachment-id="product.image_attachment_id" :width="52" :height="52" /></ImageHoverPreview></td><td><strong>{{ product.name }}</strong><small class="text-muted" style="display:block">{{ product.product_code }}<span v-if="product.short_code"> · {{ product.short_code }}</span>{{ product.style_no ? ` · ${product.style_no}` : '' }}</small></td><td>{{ product.process_count }}</td><td class="money">{{ $money(product.theoretical_price) }}</td><td>v{{ product.version }}</td><td><span class="status" :class="product.status">{{ statusText[product.status] }}</span></td><td :title="product.configured_at ? new Date(product.configured_at/1000).toLocaleString('zh-CN') : ''">{{ product.configurer_name || '—' }}</td><td><template v-if="productInfoMode"><RouterLink class="button link" :to="`/products/${product.id}`">编辑</RouterLink><button v-if="canProductWrite" class="button link text-danger" @click="removeProduct(product)">删除</button></template><template v-else><RouterLink class="button link" :to="`/products/${product.id}`">资料/图片</RouterLink><button v-if="canProductWrite" class="button link" @click="editRoutes(product)">配置工序</button></template></td></tr></tbody></table></div>
      <PageState :empty="!filteredProducts.length" />
      <div v-if="filteredProducts.length" class="table-pager">
        <span class="pager-info">共 {{ filteredProducts.length }} 条 · 第 {{ productPage }} / {{ productPageCount }} 页</span>
        <select v-model.number="productPageSize" class="pager-size" @change="onProductPageSizeChange"><option :value="5">5 条/页</option><option :value="10">10 条/页</option><option :value="20">20 条/页</option><option :value="50">50 条/页</option></select>
        <button class="button secondary" :disabled="productPage <= 1" @click="changeProductPage(-1)">上一页</button>
        <button class="button secondary" :disabled="productPage >= productPageCount" @click="changeProductPage(1)">下一页</button>
      </div>
    </div>
    <div v-if="!loading && tab === 'processes'" class="table-wrap"><table><thead><tr><th>工序编码</th><th>名称</th><th>默认工价</th><th>报工配比</th><th>标准工时(秒)</th><th>状态</th><th>操作</th></tr></thead><tbody>
      <template v-for="process in processes" :key="process.id">
        <tr v-if="editingProcessRow === process.id" class="row-editing">
          <td><input v-model.trim="processForm.process_code" class="cell-input" placeholder="留空自动生成"></td>
          <td><input v-model.trim="processForm.name" class="cell-input" placeholder="工序名称"></td>
          <td><input v-model="processForm.default_unit_price" class="cell-input" inputmode="decimal"></td>
          <td><input v-model="processForm.default_report_ratio" class="cell-input" inputmode="decimal"></td>
          <td><input v-model.number="processForm.standard_work_seconds" class="cell-input" type="number" min="0"></td>
          <td><span class="status active">{{ statusText[process.status] }}</span></td>
          <td class="inline-actions"><button class="button link" :disabled="saving" @click="saveProcess">保存</button><button class="button link" @click="cancelProcessRow">取消</button></td>
        </tr>
        <tr v-else>
          <td>{{ process.process_code }}</td><td>{{ process.name }}</td><td>{{ $money(process.default_unit_price) }}</td><td>{{ fmtRatio(process.default_report_ratio) }}</td><td>{{ process.standard_work_seconds }}</td><td><span class="status active">{{ statusText[process.status] }}</span></td>
          <td><button v-if="canProcessWrite" class="button link" @click="startEditProcess(process)">编辑</button><button v-if="canProcessWrite" class="button link text-danger" @click="deleteProcess(process)">删除</button></td>
        </tr>
      </template>
      <tr v-if="editingProcessRow === '__new__' && canProcessWrite" class="row-editing">
        <td><input v-model.trim="processForm.process_code" class="cell-input" placeholder="留空自动生成"></td>
        <td><input v-model.trim="processForm.name" class="cell-input" placeholder="例如 车耳朵"></td>
        <td><input v-model="processForm.default_unit_price" class="cell-input" inputmode="decimal"></td>
        <td><input v-model="processForm.default_report_ratio" class="cell-input" inputmode="decimal"></td>
        <td><input v-model.number="processForm.standard_work_seconds" class="cell-input" type="number" min="0"></td>
        <td><span class="status">草稿</span></td>
        <td class="inline-actions"><button class="button link" :disabled="saving" @click="saveProcess">保存</button><button class="button link" @click="cancelProcessRow">取消</button></td>
      </tr>
    </tbody></table><PageState :empty="!processes.length && editingProcessRow !== '__new__'" /></div>
  </section>

  <ModalDialog v-if="importOpen" title="导入产品工序表" @close="importOpen = false">
    <div class="form-grid">
      <div class="field"><label>导入模板</label><select v-model="importForm.template_id"><option value="">默认模板</option><option v-for="item in importTemplates" :key="item.id" :value="item.id">{{ item.name }}</option></select></div>
      <div class="field"><label>文件格式</label><select v-model="importForm.format"><option value="xlsx">xlsx</option><option value="xls">xls</option></select></div>
      <div class="field full"><input type="file" accept=".xlsx,.xls" :disabled="importUploading" @change="uploadProductProcess"></div>
      <div class="field full"><span class="text-muted">导入后按工序号自动生成串行 / 并行拓扑边，并可在导入中心查看任务、错误与日志。</span></div>
    </div>
    <div v-if="importError" class="notice error">{{ importError }}</div>
    <div class="modal-actions"><button class="button secondary" @click="openHistoryRecords">历史导入记录</button><button class="button secondary" @click="openTemplateManager">模板管理</button><button class="button secondary" @click="importOpen = false">取消</button></div>
  </ModalDialog>

  <ModalDialog v-if="historyOpen" wide width="92vw" title="历史导入工序记录" @close="historyOpen = false">
    <PageState :loading="historyLoading" />
    <div v-if="!historyLoading" class="table-wrap" style="max-height:60vh;overflow:auto"><table><thead><tr><th>任务ID</th><th>状态</th><th>总行数</th><th>成功行</th><th>失败行</th><th>创建时间</th><th>操作</th></tr></thead><tbody><tr v-for="item in historyJobs" :key="item.id"><td>{{ item.id }}</td><td>{{ statusText[item.status] || item.status }}</td><td>{{ item.total_rows }}</td><td>{{ item.success_rows }}</td><td>{{ item.error_rows }}</td><td>{{ new Date(item.created_at / 1000).toLocaleString('zh-CN') }}</td><td><button class="button link" @click="showHistoryDetail(item)">明细</button><button v-if="item.evidence_attachment_id" class="button link" @click="downloadHistoryEvidence(item)">下载报告</button><button v-if="canDeleteImport" class="button link text-danger" @click="deleteHistoryImport(item)">删除导入</button></td></tr></tbody></table><PageState :empty="!historyJobs.length" /></div>
    <div v-if="importError" class="notice error">{{ importError }}</div>
    <template #footer><button class="button secondary" @click="historyOpen = false">关闭</button></template>
  </ModalDialog>

  <ModalDialog v-if="historyDetailOpen" wide width="92vw" :title="`导入明细 - ${historyDetailJob?.id || ''}`" @close="historyDetailOpen = false">
    <div class="toolbar" style="padding:0;border:0">
      <strong>{{ historyDetailGrouped ? `成功记录（${groupedHistoryDetailSuccess.length} 个款号 / ${historyDetailSuccess.length} 行）` : `成功记录（${historyDetailSuccess.length} 行）` }}</strong>
      <button class="button secondary" style="padding:2px 10px" @click="historyDetailGrouped = !historyDetailGrouped">{{ historyDetailGrouped ? '查看逐行数据' : '查看聚合数据' }}</button>
    </div>
    <div v-if="historyDetailGrouped" class="table-wrap check-preview" style="max-height:32vh;overflow:auto"><table><thead><tr><th>行号</th><th>产品名称</th><th>款号</th><th>款式</th><th>工序号</th><th>工序名称</th><th>工序描述</th></tr></thead><tbody><tr v-for="(row, index) in groupedHistoryDetailSuccess" :key="index"><td>{{ row.row_no }}</td><td>{{ row.product_name }}</td><td>{{ row.product_code }}</td><td>{{ row.style_name }}</td><td>{{ row.sequence_no }}</td><td class="process-cell">{{ row.process_name }}</td><td>{{ row.description }}</td></tr></tbody></table><PageState :empty="!groupedHistoryDetailSuccess.length" /></div>
    <div v-else class="table-wrap check-preview" style="max-height:32vh;overflow:auto"><table><thead><tr><th>行号</th><th>产品名称</th><th>款号</th><th>款式</th><th>工序号</th><th>工序名称</th><th>单价</th><th>工序描述</th></tr></thead><tbody><tr v-for="(row, index) in historyDetailSuccess" :key="index"><td>{{ row.row_no }}</td><td>{{ row.product_name }}</td><td>{{ row.product_code }}</td><td>{{ row.style_name }}</td><td>{{ row.sequence_no }}</td><td>{{ row.process_name }}</td><td>{{ $money(row.unit_price) }}</td><td>{{ row.description }}</td></tr></tbody></table><PageState :empty="!historyDetailSuccess.length" /></div>
    <div class="toolbar" style="padding:0;border:0;margin-top:12px"><strong class="text-danger">失败记录（{{ historyDetailFailed.length }}）</strong></div>
    <div class="table-wrap check-preview" style="max-height:24vh;overflow:auto"><table><thead><tr><th>行号</th><th>字段</th><th>错误</th><th>原值</th></tr></thead><tbody><tr v-for="(row, index) in historyDetailFailed" :key="index"><td>{{ row.row_no }}</td><td>{{ row.field }}</td><td class="text-danger">{{ row.message }}</td><td>{{ row.raw_value }}</td></tr></tbody></table><PageState :empty="!historyDetailFailed.length" /></div>
    <template #footer>
      <button class="button secondary" @click="historyDetailOpen = false">关闭</button>
      <button v-if="canDeleteImport && historyDetailSuccess.length" class="button" @click="commitHistoryImport(historyDetailJob)">{{ historyDetailJob?.status === 'committed' || historyDetailJob?.status === 'reverted' ? '更新导入数据' : '导入' }}</button>
    </template>
  </ModalDialog>

  <ModalDialog v-if="processPickerOpen" wide title="选择工序" @close="processPickerOpen = false">
    <div class="process-picker-toolbar">
      <input v-model.trim="processPickerKeyword" class="search-input" placeholder="检索工序编号或名称">
      <FilterSelect v-model="pickerProductId" :options="pickerProductOptions" placeholder="按产品类型筛选" class="picker-filter" @change="onPickerFilterChange"/>
      <FilterSelect v-model="pickerStyle" :options="pickerStyleOptions" placeholder="按款式筛选" class="picker-filter" @change="onPickerFilterChange"/>
      <span v-if="pickerFilterLoading" class="text-muted">筛选中…</span>
      <span v-else class="text-muted">可多选，可新建工序</span>
      <button v-if="canProcessWrite" class="button secondary" @click="pickerNewOpen = !pickerNewOpen">{{ pickerNewOpen ? '收起新建' : '+ 新建工序' }}</button>
    </div>
    <div v-if="pickerNewOpen" class="picker-new-form">
      <div class="picker-new-row"><label>工序名称<input v-model.trim="pickerNewForm.name" class="cell-input" placeholder="例如 车耳朵"></label><label>编码(可选)<input v-model.trim="pickerNewForm.process_code" class="cell-input" placeholder="留空自动生成"></label></div>
      <div class="picker-new-row"><label>默认工价<input v-model.trim="pickerNewForm.default_unit_price" class="cell-input" placeholder="0.00"></label><label>报工配比<input v-model.trim="pickerNewForm.default_report_ratio" class="cell-input" placeholder="1"></label></div>
      <div v-if="error" class="notice error" style="margin:4px 0">{{ error }}</div>
      <div class="picker-new-actions"><button class="button" :disabled="saving" @click="createProcessFromPicker">创建并选中</button></div>
    </div>
    <div class="process-picker-list">
      <label v-for="p in availableProcessOptions" :key="p.value" class="process-picker-item">
        <input type="checkbox" :checked="processPickerSelected.includes(p.value)" @change="toggleProcessPick(p.value, ($event.target as HTMLInputElement).checked)">
        <span>{{ p.label }}</span>
      </label>
      <div v-if="!availableProcessOptions.length" class="text-muted" style="padding:16px">没有可添加的工序</div>
    </div>
    <template #footer><button class="button secondary" @click="processPickerOpen = false">取消</button><button class="button" @click="confirmProcessPicker">确定添加 ({{ processPickerSelected.length }})</button></template>
  </ModalDialog>

  <ModalDialog v-if="showRoute" wide width="90vw" :title="`工序拓扑图 · ${current?.name || ''}`" @close="showRoute = false">
    <div class="topo-toolbar">
      <button class="button secondary" :disabled="!canProductWrite" @click="openProcessPicker">+ 添加工序</button>
      <button class="button secondary" :disabled="!canProductWrite" @click="autoLayout()">自动布局</button>
      <button class="button secondary small" :disabled="!canUndo" title="撤销（Ctrl/Cmd+Z）" @click="undo">↶ 撤销</button>
      <button class="button secondary small" :disabled="!canRedo" title="重做（Ctrl/Cmd+Shift+Z 或 Ctrl+Y）" @click="redo">↷ 重做</button>
      <span class="topo-zoom">
        <button class="button secondary" @click="zoomBy(-0.1)" title="缩小">−</button>
        <span>{{ Math.round(zoom * 100) }}%</span>
        <button class="button secondary" @click="zoomBy(0.1)" title="放大">＋</button>
        <button class="button secondary" @click="zoomFit" title="适应窗口">适应</button>
      </span>
      <span class="topo-legend"><i class="dot serial"></i>串行 <i class="dot parallel"></i>并行/汇合 <span class="legend-tip">左键选中节点 · 右键节点/连线属性 · Ctrl + 点两个工序建立连线（A→B）· 双向连线橙色区分 · Ctrl+Z 撤销 / Ctrl+Y 重做</span></span>
    </div>
    <div class="topo-tips">
      <button class="topo-tips-head" @click="showTopoTips = !showTopoTips">
        <span class="tips-icon">?</span> 操作提示
        <span class="tips-toggle">{{ showTopoTips ? '收起' : '展开' }}</span>
      </button>
      <div v-if="showTopoTips" class="topo-tips-body">
        <div><b>添加工序</b>：点击「+ 添加工序」打开可检索工序列表，勾选后确定添加到绘图区</div>
        <div><b>建立连线</b>：按住 <kbd>Ctrl</kbd> 依次点击工序 A、B，生成 A→B；再点同一工序可取消起点</div>
        <div><b>移动工序</b>：左键拖拽工序框；<b>节点操作</b>：右键工序框 → 属性 / 删除</div>
        <div><b>连线操作</b>：左键点连线查看属性（不会删除）；右键连线 → 属性 / 删除</div>
        <div><b>布局缩放</b>：「自动布局」分层排列；滚轮或工具栏缩放，「适应」铺满窗口</div>
      </div>
    </div>
    <div v-if="!canProductWrite" class="notice error">当前账号没有「product:write（产品工序写入）」权限，只能查看不能编辑。请联系管理员为你的角色授权后刷新页面。</div>
    <div class="notice">保存后生成产品新版本；工价与配比只影响后续下发。同层多节点为并行，多线汇入为汇合。</div>
    <p class="text-muted" style="margin:8px 0 0">最近配置：{{ routeMeta.name || '—' }}<template v-if="routeMeta.at"> · {{ new Date(routeMeta.at/1000).toLocaleString('zh-CN') }}</template></p>
    <div class="topo-canvas-wrap" @wheel.prevent="onWheel">
      <svg ref="svgRef" class="topo-canvas" :viewBox="`${canvas_min_x} ${canvas_min_y} ${node_x_max} ${node_y_max}`" :width="node_x_max * zoom" :height="node_y_max * zoom"
           @pointermove="onPointerMove" @pointerup="onPointerUp" @pointerleave="onPointerUp">
        <defs>
          <marker v-for="(e, ei) in edges" :key="'marker-'+ei" :id="'arrow-'+ei" markerWidth="10" markerHeight="8" refX="9" refY="4" :orient="edgeAngleAt(ei)"><path d="M0,0 L10,4 L0,8 Z" :fill="edgeColor(e)" /></marker>
        </defs>
        <g v-for="(e, ei) in edges" :key="'e'+ei">
          <path :d="edgePathAt(ei)" class="topo-edge-hit" :class="{ active: selectedEdgeIndex === ei }" @click.stop="onEdgeClick(ei, $event)" @contextmenu.prevent.stop="openCtxMenu($event, 'edge', '', ei)" />
          <path :d="edgePathAt(ei)" class="topo-edge" :style="{ stroke: edgeColor(e) }" :marker-end="'url(#arrow-'+ei+')'" />
        </g>
        <g v-for="n in nodes" :key="n.key" class="topo-node" :class="{ selected: selectedNodeKey === n.key, linking: linkSourceKey === n.key, parallel: isParallel(n) }"
           :transform="`translate(${n.node_x},${n.node_y})`" @pointerdown="onPointerDown($event, n)" @click.stop="onNodeClick(n.key, $event)" @contextmenu.prevent.stop="openCtxMenu($event, 'node', n.key)">
          <rect class="node-box" :width="NODE_W" :height="NODE_H" rx="8" />
          <text class="node-code" x="10" y="18">{{ n.code || '工序' }}</text>
          <text class="node-name" x="10" y="40">{{ n.name }}</text>
          <text class="node-meta" x="10" y="60">{{ $money(n.unit_price) }}</text>
          <circle v-if="isParallel(n)" class="node-flag" :cx="NODE_W-12" cy="12" r="5" />
          <text v-if="n.is_critical" class="node-star" :x="NODE_W-26" y="17">★</text>
        </g>
      </svg>
      <div v-if="!nodes.length" class="topo-empty">暂无工序，点击「+ 添加工序」开始配置；按住 Ctrl 依次点击两个工序建立 A→B 连线，右键可打开操作菜单。</div>
    </div>
    <Teleport to="body">
      <div v-if="inspectorPos && selectedNodeKey" ref="inspectorRef" class="topo-inspector floating" :style="{ left: inspectorPos.x + 'px', top: inspectorPos.y + 'px' }">
        <div class="inspector-title">节点属性<button type="button" class="inspector-close" @click="closeInspector">×</button></div>
        <template v-for="n in nodes.filter(x => x.key === selectedNodeKey)" :key="n.key">
          <div class="inspector-grid">
            <label>工序名称<input :value="n.name" disabled></label>
            <label>工序<FilterSelect v-model="n.process_id" :options="processOptions" @change="fillDefaults(n, n._lastPid)" /></label>
            <label>工价<input v-model="n.unit_price" inputmode="decimal" /></label>
            <label>报工配比<input v-model="n.report_ratio" inputmode="decimal" /></label>
            <label>标准工时(秒)<input v-model.number="n.standard_work_seconds" type="number" min="0" /></label>
            <label class="chk"><input v-model="n.is_critical" type="checkbox"> 关键工序</label>
            <label class="chk"><input v-model="n.is_required" type="checkbox"> 必做</label>
          </div>
          <button class="button link text-danger" :disabled="!canProductWrite" @click="removeNode(n.key); closeInspector()">删除该工序</button>
        </template>
      </div>
      <div v-if="inspectorPos && selectedEdgeIndex >= 0 && edges[selectedEdgeIndex]" ref="inspectorRef" class="topo-inspector floating" :style="{ left: inspectorPos.x + 'px', top: inspectorPos.y + 'px' }">
        <div class="inspector-title">连线属性<button type="button" class="inspector-close" @click="closeInspector">×</button></div>
        <div class="edge-info">
          <span>{{ nodeByProcess(edges[selectedEdgeIndex].from)?.name || edges[selectedEdgeIndex].from }}</span>
          <span class="edge-arrow">→</span>
          <span>{{ nodeByProcess(edges[selectedEdgeIndex].to)?.name || edges[selectedEdgeIndex].to }}</span>
        </div>
        <button v-if="canProductWrite" class="button link text-danger" @click="removeEdge(selectedEdgeIndex); closeInspector()">删除该连线</button>
      </div>
    </Teleport>
    <Teleport to="body">
      <div v-if="ctxMenu.show" class="ctx-overlay" @click="closeCtxMenu" @contextmenu.prevent="closeCtxMenu">
        <div class="ctx-menu" :style="{ left: ctxMenu.x + 'px', top: ctxMenu.y + 'px' }" @click.stop>
          <template v-if="ctxMenu.type === 'node'">
            <button @click="ctxNodeProps">属性</button>
            <button v-if="canProductWrite" class="text-danger" @click="ctxNodeDelete">删除</button>
          </template>
          <template v-else>
            <button @click="ctxEdgeProps">属性</button>
            <button v-if="canProductWrite" class="text-danger" @click="ctxEdgeDelete">删除</button>
          </template>
        </div>
      </div>
    </Teleport>
    <template #footer><span class="text-muted" style="margin-right:auto">共 {{ nodes.length }} 道工序 · {{ edges.length }} 条连线</span><button class="button secondary" @click="showRoute = false">取消</button><button class="button" :disabled="saving || !canProductWrite" @click="saveRoutes">保存拓扑</button></template>
  </ModalDialog>
</template>
<style scoped>
.topo-entry{padding:16px 20px;margin-bottom:16px}
.topo-entry-title{font-weight:700;margin-bottom:10px}
.topo-entry-row{display:flex;gap:14px;align-items:center}
.topo-entry-row .filter-select{min-width:360px}
.row-editing td{background:#f8fbff}
.cell-input{width:100%;min-width:72px;padding:6px 8px}
.inline-actions{white-space:nowrap}
.table-pager{display:flex;gap:10px;align-items:center;justify-content:flex-end;padding:12px 20px;border-top:1px solid var(--border);background:rgba(255,255,255,.6)}
.pager-info{margin-right:auto;color:#667085;font-size:12px}
.pager-size{padding:6px 9px;min-width:auto}
.table-pager .button{padding:6px 12px;min-width:auto}
.topo-toolbar{display:flex;gap:10px;align-items:center;flex-wrap:wrap;margin-bottom:10px}
.topo-toolbar .button.active{outline:2px solid #2563eb}
.topo-zoom{display:flex;gap:6px;align-items:center;margin-left:8px}
.topo-zoom .button{padding:4px 9px;min-width:auto}
.topo-zoom span{min-width:44px;text-align:center;font-size:12px;color:#475467}
.topo-legend{display:flex;gap:6px;align-items:center;color:#667085;font-size:12px;margin-left:auto}
.topo-legend .dot{display:inline-block;width:9px;height:9px;border-radius:50%;margin-left:8px}
.topo-legend .dot.serial{background:#2563eb}
.topo-legend .dot.parallel{background:#f79009}
.topo-legend .legend-tip{margin-left:8px;color:#667085}
.topo-tips{margin-bottom:10px;border:1px solid var(--border);border-radius:8px;background:#f8fbff;overflow:hidden}
.topo-tips-head{display:flex;align-items:center;gap:8px;width:100%;border:0;background:transparent;padding:8px 12px;font-size:12px;font-weight:700;color:#17255f;cursor:pointer;text-align:left}
.tips-icon{display:inline-grid;place-items:center;width:16px;height:16px;border-radius:50%;background:#2563eb;color:#fff;font-size: 12px;flex:none}
.tips-toggle{margin-left:auto;color:#2563eb;font-weight:500}
.topo-tips-body{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:4px 20px;padding:0 12px 10px;font-size:12px;color:#475467;line-height:1.6}
.topo-tips-body b{color:#17255f}
.topo-tips-body kbd{border:1px solid #c7dcff;border-bottom-width:2px;border-radius:4px;padding:0 5px;background:#fff;font-size: 12px;color:#2563eb}
.topo-canvas-wrap{position:relative;overflow:auto;max-height:52vh;border:1px solid var(--border);border-radius:10px;background:
  radial-gradient(circle,#d9e2f0 1px,transparent 1px) 0 0/20px 20px,#fbfdff}
.topo-canvas{display:block}
.topo-empty{position:absolute;inset:0;display:grid;place-items:center;color:#98a2b3;font-size:13px;pointer-events:none;padding:20px;text-align:center}
.topo-edge{fill:none;stroke:#2563eb;stroke-width:2;pointer-events:none}
.topo-edge-hit{fill:none;stroke:transparent;stroke-width:14;cursor:pointer}
.topo-edge-hit.active{stroke:rgba(37,99,235,.2);stroke-width:16}
.topo-node{cursor:grab;user-select:none}
.topo-node:active{cursor:grabbing}
.topo-node .node-box{fill:#fff;stroke:#98a2b3;stroke-width:1.5;filter:drop-shadow(0 2px 4px rgba(16,24,40,.08))}
.topo-node.parallel .node-box{stroke:#f79009;stroke-width:2}
.topo-node.selected .node-box{stroke:#2563eb;stroke-width:2.5}
.topo-node.linking .node-box{stroke:#12b76a;stroke-width:2.5;stroke-dasharray:5 3}
.topo-node .node-code{font-size: 12px;fill:#667085}
.topo-node .node-name{font-size:15px;font-weight:700;fill:#17255f}
.topo-node .node-meta{font-size: 12px;fill:#475467}
.topo-node .node-flag{fill:#f79009}
.topo-node .node-star{fill:#f79009;font-size:13px}
.topo-inspector{margin-top:12px;padding:12px 14px;border:1px solid var(--border);border-radius:10px;background:#fbfdff}
.topo-inspector.floating{position:fixed;z-index:10001;margin-top:0;width:320px;max-width:calc(100vw - 24px);max-height:calc(100vh - 24px);overflow:auto;box-shadow:0 12px 34px rgba(16,24,40,.22)}
.inspector-title{font-weight:700;margin-bottom:8px;display:flex;align-items:center;justify-content:space-between}
.inspector-close{border:0;background:transparent;color:#98a2b3;font-size:18px;line-height:1;cursor:pointer}
.inspector-grid{display:grid;grid-template-columns:1fr 1fr;gap:10px;align-items:end;margin-bottom:8px}
.inspector-grid label{display:flex;flex-direction:column;gap:4px;font-size:12px;color:#475467}
.inspector-grid label.chk{flex-direction:row;align-items:center;gap:6px;align-self:center}
.edge-info{display:flex;align-items:center;gap:12px;margin-bottom:8px;font-size:13px;color:#17255f}
.edge-arrow{color:#2563eb;font-weight:700}
.ctx-overlay{position:fixed;inset:0;z-index:10000}
.ctx-menu{position:fixed;min-width:120px;padding:5px;background:#fff;border:1px solid var(--border);border-radius:8px;box-shadow:0 10px 28px rgba(16,24,40,.2)}
.ctx-menu button{display:block;width:100%;text-align:left;border:0;background:transparent;border-radius:5px;padding:8px 12px;font-size:13px;color:#17255f;cursor:pointer}
.ctx-menu button:hover{background:#f2f4f7}
.ctx-menu button.text-danger{color:#d92d20}
.button.link.text-danger{color:#d92d20}
.process-picker-toolbar{display:flex;align-items:center;gap:12px;flex-wrap:wrap;margin-bottom:12px}
.process-picker-toolbar .search-input{flex:1;min-width:240px}
.process-picker-toolbar .picker-filter{width:200px;min-width:160px}
.picker-new-form{border:1px solid var(--border);border-radius:8px;padding:12px;margin-bottom:12px;background:var(--panel-soft,#f8fafc)}
.picker-new-row{display:flex;gap:12px;flex-wrap:wrap;margin-bottom:8px}
.picker-new-row label{flex:1;min-width:180px;font-size:12px;color:var(--muted);display:flex;flex-direction:column;gap:4px}
.picker-new-actions{display:flex;justify-content:flex-end;margin-top:4px}
.process-picker-list{display:grid;grid-template-columns:repeat(2,1fr);gap:8px 16px;max-height:420px;overflow-y:auto;border:1px solid var(--border);border-radius:8px;padding:10px}
.process-picker-item{display:flex;align-items:center;gap:8px;font-size:13px;cursor:pointer}
.process-picker-item input{width:14px;height:14px;min-width:0}
@media(max-width:900px){.inspector-grid{grid-template-columns:1fr 1fr}.topo-entry-row{flex-direction:column;align-items:stretch}.topo-tips-body{grid-template-columns:1fr}.process-picker-list{grid-template-columns:1fr}}
</style>
