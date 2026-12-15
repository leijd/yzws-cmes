<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { api, statusText } from '../api'
import { usePermissions } from '../permissions'
import ModalDialog from '../components/ModalDialog.vue'
import PageState from '../components/PageState.vue'
import FilterSelect from '../components/FilterSelect.vue'
import EvidenceCapture from '../components/EvidenceCapture.vue'
import BundleEntryPicker from '../components/BundleEntryPicker.vue'
import RelatedOrdersDialog from '../components/RelatedOrdersDialog.vue'
import ReworkReinspectDialog from '../components/ReworkReinspectDialog.vue'

const bundleOptions = computed(() => bundles.value
  .filter(b => Number(b.final_available_qty || 0) > 0 || b.id === inspectionForm.bundle_id)
  .map(b => ({ value: b.id, label: `${b.work_order_code || '工单'} · 扎 ${b.bundle_no} · ${b.color}/${b.size} · 可检 ${Number(b.final_available_qty || 0)}件` })))
const selectedBundleSummary = computed(() => {
  const b = bundles.value.find(x => x.id === inspectionForm.bundle_id)
  if (!b) return { workOrderCode: '', cuttingNo: '', product: '', specColor: '' }
  return {
    workOrderCode: b.work_order_code || '—',
    cuttingNo: b.cutting_no || '—',
    product: [b.style_no || b.product_code, b.product_name].filter(Boolean).join(' · ') || '—',
    specColor: [b.color, b.spec, b.size].filter(Boolean).join(' / ') || '—',
  }
})
const warehouseOptions = computed(() => warehouses.value.map(w => ({ value: w.id, label: w.name })))
const inspectionOptions = computed(() => inspections.value.filter(i => i.status === 'confirmed').map(i => ({ value: i.id, label: `${i.inspection_no} · 合格 ${i.passed_qty}` })))
const shipmentProjectOptions = computed(() => projects.value.map(p => ({ value: p.id, label: p.project_code })))
const inspectionColumnDefs = [
  { key: 'inspection_no', label: '总检单号' },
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
  { key: 'inspector', label: '总检人' },
  { key: 'status', label: '状态' },
] as const
const inspectionColumnStorageKey = 'final-inspection-visible-columns'
const visibleInspectionColumns = reactive<Record<string, boolean>>(Object.fromEntries(inspectionColumnDefs.map(col => [col.key, true])))
try {
  const saved = JSON.parse(localStorage.getItem(inspectionColumnStorageKey) || '{}')
  Object.keys(visibleInspectionColumns).forEach(key => { if (typeof saved[key] === 'boolean') visibleInspectionColumns[key] = saved[key] })
} catch { /* ignore bad saved prefs */ }
watch(visibleInspectionColumns, value => localStorage.setItem(inspectionColumnStorageKey, JSON.stringify(value)), { deep: true })
const inspectionColumnPanel = ref(false)
const relatedDialog = ref<{ inspectionId: string; inspectionNo: string; kind: 'rework' | 'scrap' } | null>(null)
function openRelated(item: any, kind: 'rework' | 'scrap') { relatedDialog.value = { inspectionId: item.id, inspectionNo: item.inspection_no, kind } }
/* 返工复检 / 补件复检：按总检单在操作栏直接完成关联返工单或补做单的复检 */
const reworkStatusText: Record<string, string> = { pending: '待分派', assigned: '返工中', reported: '已报工', completed: '已完成', cancelled: '已取消' }
const reinspectDialog = ref<{ inspectionId: string; inspectionNo: string; kind: 'rework' | 'remake'; orders: any[]; loading: boolean } | null>(null)
const reinspectOrderTarget = ref<any>(null)
const reinspectError = ref('')
const reinspectNotice = ref('')
function reinspectRemaining(o: any) {
  const reported = Number(o.reported_qty || 0)
  const done = Number(o.reinspected_qty || 0)
  /* 自动生成的按件返工/补做单未报工也可直接复检，按单量作为可复检上限 */
  const cap = reported > 0 ? Math.min(reported, Number(o.qty || 0)) : Number(o.qty || 0)
  return Math.max(0, cap - done)
}
function canReinspectOrder(o: any) {
  return canWorkOrderWrite.value && o.status !== 'completed' && o.status !== 'cancelled' && reinspectRemaining(o) > 0
}
async function loadReinspectOrders(target: any) {
  target.loading = true
  try {
    const res = await api<{ items: any[] }>('/rework-orders', {}, { silent: true })
    target.orders = (res.items || []).filter((o: any) => o.inspection_id === target.inspectionId && o.kind === target.kind && o.status !== 'cancelled')
  } catch (e) { reinspectError.value = (e as Error).message; target.orders = [] } finally { target.loading = false }
}
function openReinspectOrders(item: any, kind: 'rework' | 'remake') {
  reinspectError.value = ''; reinspectNotice.value = ''
  reinspectDialog.value = { inspectionId: item.id, inspectionNo: item.inspection_no, kind, orders: [], loading: true }
  void loadReinspectOrders(reinspectDialog.value)
}
function openReinspectOrder(order: any) {
  reinspectError.value = ''
  reinspectOrderTarget.value = order
}
async function onInlineReinspectSaved(payload: { resultText: string; problemRecorded: boolean }) {
  reinspectOrderTarget.value = null
  reinspectNotice.value = payload.problemRecorded
    ? '原工序复检已记录，新工序问题已作为返工单写入原总检单'
    : `复检已记录${payload.resultText ? '：' + payload.resultText : ''}，合格数已生成新的总检记录`
  const d = reinspectDialog.value
  if (d) await loadReinspectOrders(d)
  await load()
}
/* 复检情况：按问题件展示一次或多次复检历史 */
const reinspectHistoryDialog = ref<{ inspectionNo: string; loading: boolean; items: any[]; error: string } | null>(null)
const reinspectHistoryGroups = computed(() => {
  const items = reinspectHistoryDialog.value?.items || []
  const groups = new Map<string, any[]>()
  for (const item of items) {
    const key = item.piece_no || '未登记问题件'
    if (!groups.has(key)) groups.set(key, [])
    groups.get(key)!.push(item)
  }
  return [...groups.entries()].map(([pieceNo, list]) => {
    /* 已复检记录按时间排序，待复检记录排在最后作为重新复检项 */
    const sorted = [...list].sort((a, b) => {
      const pendingDiff = Number(!!a.pending) - Number(!!b.pending)
      if (pendingDiff !== 0) return pendingDiff
      return Number(a.created_at || 0) - Number(b.created_at || 0)
    })
    let round = 0
    const rounds = sorted.map(item => item.pending ? { ...item, round: null } : { ...item, round: ++round })
    return {
      pieceNo,
      rounds,
      completedCount: rounds.filter(r => !r.pending).length,
      pendingCount: rounds.filter(r => r.pending).length,
    }
  })
})
function reinspectHistoryResultText(item: any) {
  if (item.pending) return '待复检'
  if (Number(item.passed_qty || 0) > 0) return '合格'
  if (Number(item.scrapped_qty || 0) > 0) return '报废'
  if (Number(item.rework_qty || 0) > 0) return '继续返工'
  return '—'
}
function reinspectHistoryResultClass(item: any) {
  if (item.pending) return 'pending'
  if (Number(item.passed_qty || 0) > 0) return 'confirmed'
  if (Number(item.scrapped_qty || 0) > 0) return 'cancelled'
  if (Number(item.rework_qty || 0) > 0) return 'pending'
  return ''
}
async function openReinspectHistory(item: any) {
  reinspectHistoryDialog.value = { inspectionNo: item.inspection_no, loading: true, items: [], error: '' }
  try {
    const res = await api<{ items: any[] }>(`/final-inspections/${item.id}/reinspections`, {}, { silent: true })
    if (reinspectHistoryDialog.value) reinspectHistoryDialog.value.items = res.items || []
  } catch (e) {
    if (reinspectHistoryDialog.value) reinspectHistoryDialog.value.error = (e as Error).message
  } finally {
    if (reinspectHistoryDialog.value) reinspectHistoryDialog.value.loading = false
  }
}

const { has } = usePermissions()
const canMasterdataWrite = computed(() => has('masterdata:write'))
const canWorkOrderWrite = computed(() => has('work_order:write'))

const tab = ref('inspections')
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const notice = ref('')
const modal = ref('')
const inspections = ref<any[]>([])
const receipts = ref<any[]>([])
const shipments = ref<any[]>([])
const bundles = ref<any[]>([])
const warehouses = ref<any[]>([])
const projects = ref<any[]>([])
const returns = ref<any[]>([])
const returnTarget = ref<any>(null)
const returnLines = ref<any[]>([])
const inspectionForm = reactive({ inspection_no: '', bundle_id: '', work_order_id: '', inspected_qty: 0, passed_qty: 0, rework_qty: 0, scrapped_qty: 0, rework_employee_id: '', remark: '' })
const inspectionCuttingNo = ref('')
const inspectionActualQty = ref(0)
/* 编辑中的总检单 id；为空表示新增 */
const editingInspectionId = ref('')
/* 编辑时该扎其它总检单已占用的件数（剩余可检 = 实际件数 - 其它单占用） */
const inspectionOtherUsedQty = computed(() => {
  if (!editingInspectionId.value || !inspectionForm.bundle_id) return 0
  return inspections.value
    .filter(i => i.bundle_id === inspectionForm.bundle_id && i.id !== editingInspectionId.value && i.status !== 'reversed')
    .reduce((sum, i) => sum + Number(i.inspected_qty || 0), 0)
})
const inspectionDisplayQty = computed(() => Math.max(0, Number(inspectionActualQty.value || 0) - inspectionOtherUsedQty.value))
const finalDefectRows = ref<any[]>([])
const employees = ref<any[]>([])
const employeeOptions = computed(() => employees.value.map(e => ({ value: e.id, label: `${e.employee_no || ''} ${e.name}`.trim() })))
/* 问题件明细（总检表新设计）：一行一个部位问题，同一问题件号多行为同一件多部位 */
const pieceRows = ref<any[]>([])
const reportedProcesses = ref<any[]>([])
const processOptions = computed(() => reportedProcesses.value.map(p => ({ value: p.process_snapshot_id, label: `${p.sequence_no ? p.sequence_no + '. ' : ''}${p.process_name}` })))
const disposalOptions = [{ value: 'rework', label: '返工' }, { value: 'scrapped', label: '报废' }]
/* 件号归一化：去除所有空格（含全角），避免「问题件 1」与「问题件1」被误判为两件 */
const normPieceNo = (s: any) => String(s || '').trim().replace(/[\s　]+/g, '')
/* 返工件数/报废件数按问题件号去重统计，不按行数相加 */
const reworkPieceCount = computed(() => new Set(pieceRows.value.filter(r => r.disposal !== 'scrapped' && normPieceNo(r.piece_no)).map(r => normPieceNo(r.piece_no))).size)
const scrapPieceCount = computed(() => new Set(pieceRows.value.filter(r => r.disposal === 'scrapped' && normPieceNo(r.piece_no)).map(r => normPieceNo(r.piece_no))).size)
const inspectionPassedQty = computed(() => Math.max(0, Number(inspectionDisplayQty.value || 0) - reworkPieceCount.value - scrapPieceCount.value))
const currentInspector = ref('')
const receiptForm = reactive({ receipt_no: '', inspection_id: '', work_order_id: '', bundle_id: '', warehouse_id: '', qty: 1 })
const shipmentForm = reactive({ shipment_no: '', project_id: '', bundle_id: '', qty: 1 })
const returnForm = reactive({ bundle_id: '', qty: 1, reason: '' })
const returnLineOptions = computed(() => returnLines.value.filter((l:any) => Number(l.returnable_qty) > 0).map((l:any) => ({ value: l.bundle_id, label: `扎 ${l.bundle_no} · ${l.color}/${l.size} · 可退 ${l.returnable_qty}` })))
const returnMax = computed(() => Number(returnLines.value.find((l:any) => l.bundle_id === returnForm.bundle_id)?.returnable_qty || 1))
function blankPieceRow(){
  const used = pieceRows.value.map(r => { const m = /(\d+)\s*$/.exec(normPieceNo(r.piece_no)); return m ? Number(m[1]) : 0 })
  const next = (used.length ? Math.max(...used) : 0) + 1
  return { piece_no: `问题件${next}`, disposal: 'rework', process_snapshot_id: '', reason: '', operator_employee_id: '' }
}
function addPieceRow(){ pieceRows.value.push(blankPieceRow()) }
function removePieceRow(index: number){ pieceRows.value.splice(index, 1) }
/* 选问题工序后按扎号+工序反查该扎该工序报工人，自动带出；查不到留空允许手选 */
async function onPieceProcessChange(row: any){
  row.operator_employee_id = ''
  if (!row.process_snapshot_id || !inspectionForm.bundle_id) return
  try {
    const res = await api<{employee_id:string;employee_name:string}>(`/bundles/${inspectionForm.bundle_id}/process-operator?process_snapshot_id=${row.process_snapshot_id}`, {}, { silent: true })
    if (res.employee_id) row.operator_employee_id = res.employee_id
  } catch { /* 查不到允许手填 */ }
}
function openInspection(){editingInspectionId.value='';Object.assign(inspectionForm,{inspection_no:'',bundle_id:'',work_order_id:'',inspected_qty:0,passed_qty:0,rework_qty:0,scrapped_qty:0,rework_employee_id:'',remark:''});inspectionActualQty.value=0;finalDefectRows.value=[];reportedProcesses.value=[];pieceRows.value=[];inspectionCuttingNo.value='';error.value='';modal.value='inspection'}
/* 编辑待确认的总检单：回显单号/扎/返工责任人/备注/问题件明细；扎与工单可改，保存时后端重新校验口径 */
async function openEditInspection(item: any){
  error.value=''
  editingInspectionId.value=item.id
  Object.assign(inspectionForm,{inspection_no:item.inspection_no||'',bundle_id:item.bundle_id,work_order_id:item.work_order_id,inspected_qty:item.inspected_qty,passed_qty:item.passed_qty,rework_qty:item.rework_qty,scrapped_qty:item.scrapped_qty,rework_employee_id:item.rework_employee_id||'',remark:item.remark||''})
  const b=bundles.value.find(x=>x.id===item.bundle_id)
  inspectionCuttingNo.value=item.cutting_no||b?.cutting_no||''
  pieceRows.value=(item.pieces||[]).map((x:any)=>({piece_no:x.piece_no,disposal:x.disposal||'rework',process_snapshot_id:x.process_snapshot_id||'',reason:x.reason||'',operator_employee_id:x.operator_employee_id||''}))
  modal.value='inspection'
  await loadInspectionActualQty()
}
async function load() {
  loading.value = true; error.value = ''
  try {
    const [i, r, s, b, w, p, ret, me, emp] = await Promise.all([api<{items:any[]}>('/final-inspections'),api<{items:any[]}>('/finished-receipts'),api<{items:any[]}>('/shipments'),api<{items:any[]}>('/bundles'),api<{items:any[]}>('/warehouses'),api<{items:any[]}>('/projects'),api<{items:any[]}>('/shipment-returns'),api<{user?:{employee_name?:string}}>('/me'),api<{items:any[]}>('/employees',{}, {silent:true}).catch(()=>({items:[]}))])
    inspections.value=i.items;receipts.value=r.items;shipments.value=s.items;bundles.value=b.items;warehouses.value=w.items;projects.value=p.items;returns.value=ret.items;currentInspector.value=me.user?.employee_name||'当前登录用户';employees.value=emp.items||[]
  } catch(e){error.value=(e as Error).message} finally{loading.value=false}
}
async function loadFinalDefectRows(){finalDefectRows.value=[];reportedProcesses.value=[];if(!inspectionForm.bundle_id)return;try{const res=await api<{items:any[]}>(`/process-inspections/reported-processes?bundle_id=${inspectionForm.bundle_id}`,{}, {silent:true});reportedProcesses.value=res.items||[]}catch{reportedProcesses.value=[]}}
async function loadInspectionActualQty(){inspectionActualQty.value=0;inspectionForm.inspected_qty=0;if(!inspectionForm.bundle_id)return;void loadFinalDefectRows();try{const res=await api<{actual_qty:number}>(`/bundles/${inspectionForm.bundle_id}/inspection-actual-qty`,{}, {silent:true});inspectionActualQty.value=Number(res.actual_qty||0);inspectionForm.inspected_qty=inspectionActualQty.value}catch{inspectionActualQty.value=0;inspectionForm.inspected_qty=0}}
function selectInspectionBundle(){const b=bundles.value.find(x=>x.id===inspectionForm.bundle_id);if(b){inspectionForm.work_order_id=b.work_order_id;inspectionForm.rework_qty=0;inspectionForm.scrapped_qty=0;inspectionCuttingNo.value=b.cutting_no||'';pieceRows.value=[];void loadInspectionActualQty()}}
/* 扫菲码/裁床单或按款号选扎（与报工同一入口）：带出工单与本扎件数 */
async function onInspectionEntryBundle(b:any){
  if(!b?.bundle_id)return
  if(!bundles.value.find(x=>x.id===b.bundle_id)){bundles.value=[...bundles.value,{id:b.bundle_id,work_order_id:b.work_order_id,work_order_code:b.work_order_code||'',bundle_no:b.bundle_no,color:b.color,size:b.size,current_qty:b.current_qty,bed_no:b.bed_no||'',cutting_no:b.cutting_no||'',style_no:b.style_no||'',product_name:b.product_name||'',spec:'',status:'active',part_text:'',final_available_qty:0}]}
  inspectionForm.bundle_id=b.bundle_id
  inspectionForm.work_order_id=b.work_order_id
  inspectionForm.rework_qty=0
  inspectionForm.scrapped_qty=0
  inspectionCuttingNo.value=b.cutting_no||''
  await loadInspectionActualQty()
  const target=bundles.value.find(x=>x.id===b.bundle_id)
  if(target) target.final_available_qty=inspectionActualQty.value
}
function selectReceiptInspection(){const i=inspections.value.find(x=>x.id===receiptForm.inspection_id);if(i){receiptForm.work_order_id=i.work_order_id;receiptForm.bundle_id=i.bundle_id;receiptForm.qty=i.passed_qty}}
/* 保存校验/后端错误用独立弹出窗口提示，不显示在表单或列表页 */
const errorDialog = ref('')
async function createInspection(){
  if(!inspectionForm.bundle_id||inspectionDisplayQty.value<=0){errorDialog.value='请选择扎，且该扎需有审核后实际件数';return}
  const rows=pieceRows.value.filter(r=>normPieceNo(r.piece_no)||r.process_snapshot_id||String(r.reason||'').trim()||r.operator_employee_id)
  if(rows.some(r=>!normPieceNo(r.piece_no))){errorDialog.value='问题件号必填';return}
  const disposalMap=new Map<string,string>()
  for(const r of rows){
    const no=normPieceNo(r.piece_no)
    const prev=disposalMap.get(no)
    if(prev&&prev!==r.disposal){errorDialog.value=`问题件 ${no} 的处置方式只能取其一（不能既是返工件又是报废件）`;return}
    disposalMap.set(no,r.disposal)
  }
  if(reworkPieceCount.value+scrapPieceCount.value>inspectionDisplayQty.value){errorDialog.value='返工件数+报废件数不能大于实际件数';return}
  saving.value=true;errorDialog.value=''
  try{
    const pieces=rows.map(r=>({piece_no:normPieceNo(r.piece_no),disposal:r.disposal,process_snapshot_id:r.process_snapshot_id||'',reason:String(r.reason||'').trim()||null,operator_employee_id:r.operator_employee_id||null}))
    const payload={...inspectionForm,rework_employee_id:inspectionForm.rework_employee_id||null,inspected_qty:inspectionDisplayQty.value,passed_qty:inspectionPassedQty.value,rework_qty:reworkPieceCount.value,scrapped_qty:scrapPieceCount.value,pieces}
    if(editingInspectionId.value){
      await api(`/final-inspections/${editingInspectionId.value}`,{method:'PATCH',body:JSON.stringify(payload)})
      notice.value='总检单已更新'
    }else{
      await api('/final-inspections',{method:'POST',body:JSON.stringify(payload)})
      notice.value='总检已保存，确认后自动返工给相关责任人'
    }
    modal.value='';editingInspectionId.value='';await load()
  }catch(e){errorDialog.value=(e as Error).message}finally{saving.value=false}
}
async function confirmInspection(item:any){try{await api(`/final-inspections/${item.id}/confirm`,{method:'POST',body:JSON.stringify({version:item.version,remark:''})});notice.value='总检已确认';await load()}catch(e){error.value=(e as Error).message}}
/* 总检状态显示：补充作废相关状态 */
const inspectionStatusText = (s: string) => ({ void_pending: '作废待确认', voided: '已作废' } as Record<string, string>)[s] || statusText[s] || s
/* 作废/确认/取消均使用系统弹窗，不使用浏览器原生 prompt/confirm */
const voidDialog = ref<any>(null)
const voidReason = ref('')
const confirmDialog = ref<{ title: string; text: string; action: () => Promise<void> } | null>(null)
function voidInspection(item:any){ voidDialog.value=item; voidReason.value=''; error.value='' }
async function submitVoid(){
  const item=voidDialog.value
  if(!item||!voidReason.value.trim()) return
  error.value=''
  try{
    const res = await api<{status:string;need?:string;workers?:string[]}>(`/final-inspections/${item.id}/void`,{method:'POST',body:JSON.stringify({reason:voidReason.value.trim()})})
    voidDialog.value=null
    if(res.status==='void_pending') notice.value = res.need==='workers' ? `作废申请已提交，待涉及工人（${(res.workers||[]).length} 人）确认后生效` : '作废申请已提交，待经理/厂长确认后生效'
    else notice.value='总检单已作废'
    await load()
  }catch(e){ voidDialog.value=null; error.value=(e as Error).message }
}
function confirmVoid(item:any){
  confirmDialog.value={ title:'确认作废', text:`确定确认作废总检单 ${item.inspection_no} 吗？全部确认人确认后，该总检单即作废。`, action:async()=>{
    error.value=''
    try{
      const res = await api<{status:string;remaining_confirms:number}>(`/final-inspections/${item.id}/void-confirm`,{method:'POST',body:JSON.stringify({})})
      notice.value = res.status==='voided' ? '总检单已作废' : `已确认，待其余 ${res.remaining_confirms} 人确认`
      await load()
    }catch(e){error.value=(e as Error).message}
  }}
}
function cancelVoid(item:any){
  confirmDialog.value={ title:'取消作废', text:`确定取消总检单 ${item.inspection_no} 的作废申请，恢复为已确认吗？`, action:async()=>{
    error.value=''
    try{await api(`/final-inspections/${item.id}/void-cancel`,{method:'POST',body:JSON.stringify({})});notice.value='已取消作废申请';await load()}catch(e){error.value=(e as Error).message}
  }}
}
async function runConfirmDialog(){ const d=confirmDialog.value; confirmDialog.value=null; if(d) await d.action() }
function voidConfirmText(item:any){
  const pending=(item.void_confirms||[]).filter((c:any)=>c.status==='pending')
  if(!pending.length) return '—'
  return pending.map((c:any)=>c.confirm_type==='manager'?'经理/厂长':(c.employee_name||'工人')).join('、')
}
async function createFinalRemake(item:any){const qtyText=window.prompt(`补做数量（报废 ${item.scrapped_qty}，已生成补做单和已转缺件的部分不可再补）`,String(item.scrapped_qty||0));if(!qtyText)return;const qty=Number(qtyText);if(!qty||qty<=0){error.value='补做数量必须大于零';return}const reason=window.prompt('补做原因','报废重做');if(!reason)return;error.value='';try{const result=await api<{rework_no:string}>('/rework-orders',{method:'POST',body:JSON.stringify({inspection_id:item.id,qty,reason,kind:'remake'})});notice.value=`补做单已创建：${result.rework_no}，请到“返工复检”分派和报工`;await load()}catch(e){error.value=(e as Error).message}}
async function convertFinalShortage(item:any){const qtyText=window.prompt(`转缺件数量（报废 ${item.scrapped_qty}，已生成补做单和已转缺件的部分不可再转）`,String(item.scrapped_qty||0));if(!qtyText)return;const qty=Number(qtyText);if(!qty||qty<=0){error.value='缺件数量必须大于零';return}const reason=window.prompt('缺件原因（必填，如：面料不足无法补做）','');if(!reason||!reason.trim()){error.value='缺件原因必填';return}error.value='';try{await api(`/final-inspections/${item.id}/shortage`,{method:'POST',body:JSON.stringify({qty,reason:reason.trim()})});notice.value=`已转缺件 ${qty} 件，该扎可按缺件继续流转`;await load()}catch(e){error.value=(e as Error).message}}
async function createReceipt(){saving.value=true;error.value='';try{await api('/finished-receipts',{method:'POST',body:JSON.stringify({receipt_no:receiptForm.receipt_no,work_order_id:receiptForm.work_order_id,warehouse_id:receiptForm.warehouse_id,lines:[{bundle_id:receiptForm.bundle_id,inspection_id:receiptForm.inspection_id,qty:Number(receiptForm.qty)}]})});modal.value='';notice.value='入库草稿已创建';await load()}catch(e){error.value=(e as Error).message}finally{saving.value=false}}
async function receiptAction(item:any,action:string){try{await api(`/finished-receipts/${item.id}/${action}`,{method:'POST',body:JSON.stringify({version:item.version,remark:''})});notice.value='入库状态已更新';await load()}catch(e){error.value=(e as Error).message}}
async function createShipment(){const b=bundles.value.find(x=>x.id===shipmentForm.bundle_id);if(!b){error.value='请选择出货扎';return};saving.value=true;error.value='';try{await api('/shipments',{method:'POST',body:JSON.stringify({shipment_no:shipmentForm.shipment_no,project_id:shipmentForm.project_id,lines:[{work_order_id:b.work_order_id,bundle_id:b.id,color:b.color,size:b.size,qty:Number(shipmentForm.qty)}]})});modal.value='';notice.value='出货草稿已创建';await load()}catch(e){error.value=(e as Error).message}finally{saving.value=false}}
async function confirmShipment(item:any){try{await api(`/shipments/${item.id}/confirm`,{method:'POST',body:JSON.stringify({version:item.version})});notice.value='出货已确认，项目未出货数已更新';await load()}catch(e){error.value=(e as Error).message}}
async function createWarehouse(){const code=window.prompt('请输入成品仓编码');if(!code)return;const name=window.prompt('请输入仓库名称');if(!name)return;try{await api('/warehouses',{method:'POST',body:JSON.stringify({code,name,warehouse_type:'finished'})});notice.value='成品仓已创建';await load()}catch(e){error.value=(e as Error).message}}
async function openReturn(item:any){returnTarget.value=item;returnForm.bundle_id='';returnForm.qty=1;returnForm.reason='';returnLines.value=[];error.value='';try{const data=await api<any>(`/shipments/${item.id}`);returnLines.value=data.lines||[];const first=returnLines.value.find((l:any)=>Number(l.returnable_qty)>0);if(first){returnForm.bundle_id=first.bundle_id;returnForm.qty=Number(first.returnable_qty)}modal.value='return'}catch(e){error.value=(e as Error).message}}
async function createReturn(){if(!returnTarget.value||!returnForm.bundle_id||Number(returnForm.qty)<=0||!returnForm.reason.trim()){error.value='扎、退货数量和原因必填';return}saving.value=true;error.value='';try{await api(`/shipments/${returnTarget.value.id}/returns`,{method:'POST',body:JSON.stringify({bundle_id:returnForm.bundle_id,qty:Number(returnForm.qty),reason:returnForm.reason})});modal.value='';returnTarget.value=null;notice.value='退货已提交，成品库存已回补';await load()}catch(e){error.value=(e as Error).message}finally{saving.value=false}}
onMounted(load)
</script>
<template>
<div class="page-header"><div><h1>总检</h1><p>按扎总检与逐工序不合格/报废记录</p></div><div class="header-actions"><button v-if="canWorkOrderWrite" class="button" @click="openInspection()">+ 总检</button></div></div><div v-if="error && !modal" class="notice error">{{error}}</div><div v-if="notice" class="notice success">{{notice}}</div>
<section class="panel"><PageState :loading="loading"/>
<div v-if="!loading&&tab==='inspections'" class="column-picker"><button class="button secondary" @click="inspectionColumnPanel = !inspectionColumnPanel">列显示</button><div v-if="inspectionColumnPanel" class="column-panel"><label v-for="col in inspectionColumnDefs" :key="col.key"><input type="checkbox" v-model="visibleInspectionColumns[col.key]"> {{ col.label }}</label><button class="button link" @click="inspectionColumnPanel = false">完成</button></div></div>
<div v-if="!loading&&tab==='inspections'" class="table-wrap final-list-wrap"><table class="final-list-table"><thead><tr><th v-if="visibleInspectionColumns.inspection_no" class="fixed-col fixed-no">总检单号</th><th v-if="visibleInspectionColumns.cutting" class="cutting-col">裁床单号</th><th v-if="visibleInspectionColumns.product">产品名称/款号</th><th v-if="visibleInspectionColumns.style">款式</th><th v-if="visibleInspectionColumns.color">颜色</th><th v-if="visibleInspectionColumns.size">码数</th><th v-if="visibleInspectionColumns.bundle_no">扎号</th><th v-if="visibleInspectionColumns.inspected_qty">检验数</th><th v-if="visibleInspectionColumns.passed_qty">合格</th><th v-if="visibleInspectionColumns.rework_qty">返工</th><th v-if="visibleInspectionColumns.scrapped_qty">报废</th><th v-if="visibleInspectionColumns.inspector">总检人</th><th v-if="visibleInspectionColumns.status">状态</th><th class="action-col">操作</th></tr></thead><tbody><tr v-for="item in inspections"><td v-if="visibleInspectionColumns.inspection_no" class="fixed-col fixed-no"><strong>{{item.inspection_no}}</strong></td><td v-if="visibleInspectionColumns.cutting" class="cutting-col">{{item.cutting_no||'—'}}</td><td v-if="visibleInspectionColumns.product"><strong>{{item.style_no||item.product_code||'—'}}</strong><small class="text-muted" style="display:block">{{item.product_name||'—'}}</small></td><td v-if="visibleInspectionColumns.style">{{item.style_name||'—'}}</td><td v-if="visibleInspectionColumns.color">{{item.color||'—'}}</td><td v-if="visibleInspectionColumns.size">{{item.size||'—'}}</td><td v-if="visibleInspectionColumns.bundle_no">{{item.bundle_no||'—'}}</td><td v-if="visibleInspectionColumns.inspected_qty">{{item.inspected_qty}}</td><td v-if="visibleInspectionColumns.passed_qty">{{item.passed_qty}}</td><td v-if="visibleInspectionColumns.rework_qty">{{item.rework_qty}}</td><td v-if="visibleInspectionColumns.scrapped_qty">{{item.scrapped_qty}}</td><td v-if="visibleInspectionColumns.inspector">{{item.inspector_name||'—'}}</td><td v-if="visibleInspectionColumns.status"><span class="status" :class="item.status==='voided'?'cancelled':item.status">{{inspectionStatusText(item.status)}}</span><small v-if="item.status==='void_pending'" class="text-muted" style="display:block">待确认：{{voidConfirmText(item)}}</small></td><td class="action-col"><button v-if="canWorkOrderWrite&&(item.status==='pending'||item.status==='confirmed')" class="button link" @click="openEditInspection(item)">编辑</button><button v-if="item.status==='pending'" class="button link" @click="confirmInspection(item)">确认</button><button v-if="canWorkOrderWrite&&(item.status==='pending'||item.status==='confirmed')" class="button link text-danger" @click="voidInspection(item)">作废</button><button v-if="item.status==='void_pending'&&item.can_void_confirm" class="button link" @click="confirmVoid(item)">确认作废</button><button v-if="item.status==='void_pending'" class="button link" @click="cancelVoid(item)">取消作废</button><button class="button link" @click="openRelated(item, 'rework')">返工复检</button><button v-if="item.status==='confirmed'&&item.rework_qty>0" class="button link" @click="openReinspectHistory(item)">复检情况</button><button class="button link" @click="openRelated(item, 'scrap')">报废单</button><button v-if="canWorkOrderWrite&&item.status==='confirmed'&&item.scrapped_qty>0" class="button link" @click="openReinspectOrders(item, 'remake')">补件复检</button><button v-if="canWorkOrderWrite&&item.status==='confirmed'&&item.scrapped_qty>0" class="button link" @click="createFinalRemake(item)">生成补做单</button><button v-if="canWorkOrderWrite&&item.status==='confirmed'&&item.scrapped_qty>0" class="button link text-danger" @click="convertFinalShortage(item)">转缺件</button><EvidenceCapture biz-type="final_inspection" :biz-id="item.id" label="总检取证" /></td></tr></tbody></table><PageState :empty="!inspections.length"/></div>
</section>
<ModalDialog v-if="modal==='inspection'" :title="editingInspectionId ? '编辑总检' : '录入总检'" width="80vw" @close="modal='';editingInspectionId=''"><BundleEntryPicker style="margin-bottom: 14px" @select="onInspectionEntryBundle"/><div class="form-grid"><div class="field"><label>总检单号</label><input v-model.trim="inspectionForm.inspection_no" placeholder="留空自动生成"></div><div class="field"><label class="required">生产扎</label><FilterSelect v-model="inspectionForm.bundle_id" :options="bundleOptions" wide placeholder="选择可总检的扎" @change="selectInspectionBundle"/></div><div class="field"><label>生产工单</label><input class="readonly-input" :value="selectedBundleSummary.workOrderCode" readonly></div><div class="field"><label>裁床单号</label><input class="readonly-input" :value="selectedBundleSummary.cuttingNo" readonly></div><div class="field"><label>产品名称/款号</label><input class="readonly-input" :value="selectedBundleSummary.product" readonly></div><div class="field"><label>颜色/规格/尺码</label><input class="readonly-input" :value="selectedBundleSummary.specColor" readonly></div><div class="field"><label>实际件数（最后工序已审）</label><input class="readonly-input" :value="inspectionDisplayQty" readonly></div><div class="field"><label>合格数（自动计算）</label><input class="readonly-input" :value="inspectionPassedQty" readonly></div><div class="field"><label>返工责任人（返修人）</label><FilterSelect v-model="inspectionForm.rework_employee_id" :options="employeeOptions" placeholder="非必填"/></div><div class="field"><label>总检人</label><input class="readonly-input" :value="currentInspector" readonly></div><div class="field full"><label>备注</label><input v-model.trim="inspectionForm.remark" placeholder="可选"></div></div><div class="field full"><div class="piece-head"><label>问题件登记（合格件不录入，只登记有问题的件）</label><button type="button" class="button secondary small" @click="addPieceRow">+ 添加问题件</button></div><div class="table-wrap"><table class="piece-grid"><thead><tr><th style="width:260px">问题件</th><th style="width:120px">处置方式</th><th style="min-width:200px">问题工序</th><th style="min-width:170px">返工原因</th><th style="min-width:190px">原工序报工人</th><th style="width:64px">操作</th></tr></thead><tbody><tr v-for="(row, index) in pieceRows" :key="index"><td><input v-model.trim="row.piece_no" placeholder="问题件 N"></td><td><select v-model="row.disposal"><option value="rework">返工</option><option value="scrapped">报废</option></select></td><td><FilterSelect v-model="row.process_snapshot_id" :options="processOptions" placeholder="选择工序（报废可空）" @change="onPieceProcessChange(row)"/></td><td><input v-model.trim="row.reason" placeholder="非必填，如 打折/浮线/破洞"></td><td><FilterSelect v-model="row.operator_employee_id" :options="employeeOptions" placeholder="自动带出，可手选"/></td><td><button type="button" class="button link text-danger" @click="removePieceRow(index)">删除</button></td></tr><tr v-if="!pieceRows.length"><td colspan="6" class="text-muted" style="text-align:center;padding:18px">暂无问题件，点击「+ 添加问题件」登记；同一件衣服多个部位返工时，新增多行、填同一个问题件号</td></tr></tbody><tfoot><tr><th>合计</th><th colspan="2">返工件数（按件号去重）{{ reworkPieceCount }}</th><th colspan="2">报废件数（按件号去重）{{ scrapPieceCount }}</th><th></th></tr></tfoot></table></div></div><div class="notice">总检资格只检查最后一道产品工序且审核报工通过；返工件数/报废件数按问题件号去重计（同一件多部位只算一件），合格数 = 实际件数 − 返工件数 − 报废件数；返工件数 + 报废件数 ≤ 实际件数。选问题工序后自动带出该扎该工序的报工人，查不到可手选。</div><template #footer><button class="button secondary" @click="modal='';editingInspectionId=''">取消</button><button class="button" :disabled="saving||inspectionDisplayQty<=0||reworkPieceCount+scrapPieceCount>inspectionDisplayQty" @click="createInspection">{{ editingInspectionId ? '保存修改' : '保存' }}</button></template></ModalDialog>
<RelatedOrdersDialog v-if="relatedDialog" :source-type="'final_inspection'" :inspection-id="relatedDialog.inspectionId" :inspection-no="relatedDialog.inspectionNo" :kind="relatedDialog.kind" @close="relatedDialog=null" @changed="load" />
<ModalDialog v-if="reinspectDialog" :title="`${reinspectDialog.kind === 'rework' ? '返工复检' : '补件复检'} · ${reinspectDialog.inspectionNo}`" width="min(1100px, 94vw)" @close="reinspectDialog=null">
  <div v-if="reinspectError" class="notice error">{{reinspectError}}</div>
  <div v-if="reinspectNotice" class="notice success">{{reinspectNotice}}</div>
  <PageState :loading="reinspectDialog.loading" />
  <div v-if="!reinspectDialog.loading" class="table-wrap">
    <table class="reinspect-list-table">
      <thead><tr><th>{{ reinspectDialog.kind === 'rework' ? '返工单号' : '补件单号' }}</th><th>数量</th><th>已报工</th><th>已复检</th><th>剩余可复检</th><th>返工人</th><th>状态</th><th>原因</th><th class="action-col">操作</th></tr></thead>
      <tbody>
        <tr v-for="o in reinspectDialog.orders" :key="o.id">
          <td><strong>{{o.rework_no}}</strong></td><td>{{o.qty}}</td><td>{{o.reported_qty||0}}</td><td>{{o.reinspected_qty||0}}</td><td>{{reinspectRemaining(o)}}</td>
          <td>{{o.employee_name||'—'}}</td><td><span class="status" :class="o.status">{{reworkStatusText[o.status]||o.status}}</span></td><td>{{o.reason||'—'}}</td>
          <td class="action-col"><button v-if="canReinspectOrder(o)" class="button link" @click="openReinspectOrder(o)">复检</button><span v-else class="text-muted">{{ o.status === 'completed' ? '已完成' : o.status === 'cancelled' ? '已取消' : Number(o.reported_qty||0) <= 0 ? '待报工' : '—' }}</span></td>
        </tr>
        <tr v-if="!reinspectDialog.orders.length"><td colspan="9" class="empty-cell">该总检单暂无关联{{ reinspectDialog.kind === 'rework' ? '返工单' : '补件单' }}</td></tr>
      </tbody>
    </table>
  </div>
  <template #footer><button class="button secondary" @click="reinspectDialog=null">关闭</button></template>
</ModalDialog>
<ReworkReinspectDialog v-if="reinspectOrderTarget" :order="reinspectOrderTarget" source-type="final_inspection" :inspection-id="reinspectDialog?.inspectionId" :inspection="inspections.find(i => i.id === reinspectDialog?.inspectionId)" @close="reinspectOrderTarget = null" @saved="onInlineReinspectSaved" />
<ModalDialog v-if="reinspectHistoryDialog" :title="`复检情况 · ${reinspectHistoryDialog.inspectionNo}`" width="min(1180px, 94vw)" @close="reinspectHistoryDialog=null">
  <div v-if="reinspectHistoryDialog.error" class="notice error">{{ reinspectHistoryDialog.error }}</div>
  <PageState :loading="reinspectHistoryDialog.loading" />
  <template v-if="!reinspectHistoryDialog.loading">
    <div v-if="!reinspectHistoryGroups.length" class="notice" style="margin:0">该总检单暂无复检记录</div>
    <div v-for="group in reinspectHistoryGroups" :key="group.pieceNo" class="history-group">
      <div class="history-group-head">
        <strong>问题件：{{ group.pieceNo }}</strong>
        <span class="text-muted">共复检 {{ group.completedCount }} 次<span v-if="group.pendingCount"> · 待复检 {{ group.pendingCount }} 次</span></span>
      </div>
      <div class="table-wrap">
        <table class="history-table">
          <thead><tr><th>复检次数</th><th>返工单号</th><th>类型</th><th>原工序</th><th>复检结果</th><th>复检数</th><th>合格</th><th>继续返工</th><th>报废</th><th>复检人</th><th>复检时间</th><th>备注</th><th>工序问题</th></tr></thead>
          <tbody>
            <tr v-for="r in group.rounds" :key="r.id" :class="{ 'history-pending': r.pending }">
              <td><strong>{{ r.pending ? '待复检' : '第 ' + r.round + ' 次' }}</strong></td>
              <td><strong>{{ r.rework_no }}</strong></td>
              <td>{{ r.kind === 'remake' ? '补做' : '返工' }}</td>
              <td>{{ [r.process_code, r.process_name].filter(Boolean).join(' · ') || '—' }}</td>
              <td><span class="status" :class="reinspectHistoryResultClass(r)">{{ reinspectHistoryResultText(r) }}</span></td>
              <td>{{ r.pending ? '—' : r.inspected_qty }}</td><td>{{ r.pending ? '—' : r.passed_qty }}</td><td>{{ r.pending ? '—' : r.rework_qty }}</td><td>{{ r.pending ? '—' : r.scrapped_qty }}</td>
              <td>{{ r.pending ? '—' : (r.inspector_name || '—') }}</td>
              <td>{{ r.pending ? '待复检' : (r.created_at ? new Date(Number(r.created_at) / 1000).toLocaleString() : '—') }}</td>
              <td>{{ r.pending ? (r.order_reason ? '新工序问题：' + r.order_reason : '待重新复检') : (r.remark || '—') }}</td>
              <td>
                <template v-if="r.problems && r.problems.length">
                  <div v-for="(p, idx) in r.problems" :key="idx" class="history-problem">
                    {{ [p.process_code, p.process_name].filter(Boolean).join(' · ') || '—' }}<span v-if="p.reason">：{{ p.reason }}</span><span v-if="p.operator_name" class="text-muted">（{{ p.operator_name }}）</span>
                  </div>
                </template>
                <span v-else class="text-muted">{{ r.pending ? '待重新复检' : '—' }}</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </template>
  <template #footer><button class="button secondary" @click="reinspectHistoryDialog=null">关闭</button></template>
</ModalDialog>
<ModalDialog v-if="errorDialog" title="提示" width="min(480px, calc(100vw - 60px))" @close="errorDialog=''"><div class="notice error" style="margin:0">{{errorDialog}}</div><template #footer><button class="button" @click="errorDialog=''">确定</button></template></ModalDialog>
<ModalDialog v-if="voidDialog" title="作废总检单" width="min(520px, calc(100vw - 60px))" @close="voidDialog=null"><p style="margin-top:0">确定作废总检单 <strong>{{voidDialog.inspection_no}}</strong> 吗？</p><div v-if="voidDialog.status==='confirmed'" class="notice">该单已确认：作废申请提交后，有返工/报废的需所有涉及工人确认，无返工/报废的需经理/厂长确认，全部确认后作废生效。</div><div class="field"><label class="required">作废原因</label><input v-model.trim="voidReason" placeholder="请输入作废原因" @keyup.enter="submitVoid"></div><template #footer><button class="button secondary" @click="voidDialog=null">取消</button><button class="button" :disabled="!voidReason.trim()" @click="submitVoid">确认作废</button></template></ModalDialog>
<ModalDialog v-if="confirmDialog" :title="confirmDialog.title" width="min(480px, calc(100vw - 60px))" @close="confirmDialog=null"><p style="margin:0">{{confirmDialog.text}}</p><template #footer><button class="button secondary" @click="confirmDialog=null">取消</button><button class="button" @click="runConfirmDialog">确定</button></template></ModalDialog>
</template>
<style scoped>
.piece-head { display: flex; align-items: center; justify-content: space-between; margin-bottom: 8px; }
.piece-head label { font-weight: 600; }
.piece-grid { width: 100%; border-collapse: collapse; }
.piece-grid th, .piece-grid td { padding: 6px 8px; border-bottom: 1px solid #eef2f7; text-align: left; vertical-align: middle; }
.piece-grid thead th { background: #f8fafc; font-size: 12px; color: #475569; }
.piece-grid tfoot th { background: #f8fafc; font-size: 12px; color: #475569; }
.piece-grid input, .piece-grid select { width: 100%; min-width: 0; }
.column-picker { position: relative; padding: 10px 20px; border-bottom: 1px solid var(--border); display: flex; justify-content: flex-end; }
.column-panel { position: absolute; right: 20px; top: calc(100% + 6px); z-index: 20; display: flex; flex-direction: column; min-width: 200px; padding: 8px 12px; background: #fff; border: 1px solid var(--border); border-radius: 8px; box-shadow: 0 8px 24px rgba(15,23,42,.12); }
.column-panel label { display: flex; align-items: center; gap: 10px; padding: 6px 2px; white-space: nowrap; cursor: pointer; }
.column-panel input[type="checkbox"] { flex: 0 0 16px; width: 16px; min-width: 0; height: 16px; margin: 0; padding: 0; accent-color: var(--primary); cursor: pointer; }
.column-panel .button.link { align-self: flex-end; margin-top: 6px; }
.final-list-wrap { max-width: 100%; overflow: auto; border-top: 1px solid var(--border); }
/* 表格宽度铺满页面，各列按内容自动分配，避免固定宽度造成右侧留白 */
.final-list-table { width: 100%; min-width: 0; table-layout: auto; border-collapse: separate; border-spacing: 0; }
.final-list-table th, .final-list-table td { padding: 10px 12px; vertical-align: middle; background: #fff; border-right: 1px solid #f1f5f9; white-space: normal; word-break: break-word; }
.final-list-table thead th { position: sticky; top: 0; z-index: 5; background: #f8fafc; }
.final-list-table .fixed-col { position: sticky; z-index: 3; }
.final-list-table thead .fixed-col { z-index: 6; }
.final-list-table .fixed-no { left: 0; min-width: 96px; white-space: normal; word-break: break-all; line-height: 1.25; }
.cutting-col { min-width: 130px; white-space: normal; word-break: break-all; line-height: 1.25; }
/* 操作栏固定右侧：横向滚动时始终可见，宽度随按钮内容自适应 */
.action-col { min-width: 240px; white-space: normal; position: sticky; right: 0; z-index: 3; background: #fff; box-shadow: -1px 0 0 var(--border, #dbe4f0), -8px 0 12px -10px rgba(15,42,110,.35); }
.final-list-table thead .action-col { z-index: 7; background: #f8fafc; }
.final-list-table tbody tr:hover .action-col { background: #f8fafc; }
.action-col button { margin: 2px 4px 2px 0; }
.final-list-table tbody tr:hover .fixed-col { background: #f8fafc; }
.empty-cell { text-align: center; color: var(--muted); padding: 18px; }
/* 返工/补件复检列表：操作栏固定右侧 */
.reinspect-list-table { width: 100%; border-collapse: separate; border-spacing: 0; }
.reinspect-list-table th, .reinspect-list-table td { background: #fff; white-space: normal; word-break: break-word; }
.reinspect-list-table thead th { background: #eaf3ff; }
.reinspect-list-table .action-col { position: sticky; right: 0; z-index: 1; min-width: 76px; background: #fff; box-shadow: -1px 0 0 var(--border, #dbe4f0), -8px 0 12px -10px rgba(15,42,110,.3); }
.reinspect-list-table thead .action-col { z-index: 3; background: #eaf3ff; }
.reinspect-list-table tbody tr:hover .action-col { background: #f9fbff; }
.history-group { margin-bottom: 16px; }
.history-group:last-child { margin-bottom: 0; }
.history-group-head { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-bottom: 8px; padding: 8px 12px; border-radius: 8px; background: #f2f8ff; }
.history-group-head strong { color: var(--ink); font-size: 14px; }
.history-table { width: 100%; border-collapse: separate; border-spacing: 0; }
.history-table th, .history-table td { background: #fff; white-space: normal; word-break: break-word; vertical-align: top; }
.history-table thead th { background: #f8fafc; }
.history-problem { line-height: 1.6; }
.history-problem + .history-problem { margin-top: 4px; padding-top: 4px; border-top: 1px dashed #eef2f7; }
.history-pending td { background: #fffbeb; }
.history-pending:hover td { background: #fffbeb !important; }
</style>
