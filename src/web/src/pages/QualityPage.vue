<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { api, statusText } from '../api'
import { usePermissions } from '../permissions'
import ModalDialog from '../components/ModalDialog.vue'
import PageState from '../components/PageState.vue'
import FilterSelect from '../components/FilterSelect.vue'
import EvidenceCapture from '../components/EvidenceCapture.vue'
import BundleEntryPicker from '../components/BundleEntryPicker.vue'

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
  { key: 'inspected_qty', label: '检验数' },
  { key: 'passed_qty', label: '合格' },
  { key: 'rework_qty', label: '返工' },
  { key: 'scrapped_qty', label: '报废' },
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
const inspectionForm = reactive({ inspection_no: '', bundle_id: '', work_order_id: '', inspected_qty: 0, passed_qty: 0, rework_qty: 0, scrapped_qty: 0 })
const inspectionCuttingNo = ref('')
const inspectionActualQty = ref(0)
const finalDefectRows = ref<any[]>([])
const defectTotal = computed(() => finalDefectRows.value.reduce((sum, row) => sum + Number(row.defect_qty || 0), 0))
const scrapTotal = computed(() => finalDefectRows.value.reduce((sum, row) => sum + Number(row.scrapped_qty || 0), 0))
const inspectionPassedQty = computed(() => Math.max(0, Number(inspectionActualQty.value || 0) - defectTotal.value - scrapTotal.value))
const currentInspector = ref('')
const receiptForm = reactive({ receipt_no: '', inspection_id: '', work_order_id: '', bundle_id: '', warehouse_id: '', qty: 1 })
const shipmentForm = reactive({ shipment_no: '', project_id: '', bundle_id: '', qty: 1 })
const returnForm = reactive({ bundle_id: '', qty: 1, reason: '' })
const returnLineOptions = computed(() => returnLines.value.filter((l:any) => Number(l.returnable_qty) > 0).map((l:any) => ({ value: l.bundle_id, label: `扎 ${l.bundle_no} · ${l.color}/${l.size} · 可退 ${l.returnable_qty}` })))
const returnMax = computed(() => Number(returnLines.value.find((l:any) => l.bundle_id === returnForm.bundle_id)?.returnable_qty || 1))
function openInspection(){Object.assign(inspectionForm,{inspection_no:'',bundle_id:'',work_order_id:'',inspected_qty:0,passed_qty:0,rework_qty:0,scrapped_qty:0});inspectionActualQty.value=0;finalDefectRows.value=[];inspectionCuttingNo.value='';error.value='';modal.value='inspection'}
async function load() {
  loading.value = true; error.value = ''
  try {
    const [i, r, s, b, w, p, ret, me] = await Promise.all([api<{items:any[]}>('/final-inspections'),api<{items:any[]}>('/finished-receipts'),api<{items:any[]}>('/shipments'),api<{items:any[]}>('/bundles'),api<{items:any[]}>('/warehouses'),api<{items:any[]}>('/projects'),api<{items:any[]}>('/shipment-returns'),api<{user?:{employee_name?:string}}>('/me')])
    inspections.value=i.items;receipts.value=r.items;shipments.value=s.items;bundles.value=b.items;warehouses.value=w.items;projects.value=p.items;returns.value=ret.items;currentInspector.value=me.user?.employee_name||'当前登录用户'
  } catch(e){error.value=(e as Error).message} finally{loading.value=false}
}
async function loadFinalDefectRows(){finalDefectRows.value=[];if(!inspectionForm.bundle_id)return;try{const res=await api<{items:any[]}>(`/process-inspections/reported-processes?bundle_id=${inspectionForm.bundle_id}`,{}, {silent:true});finalDefectRows.value=(res.items||[]).map(p=>({...p,defect_qty:0,scrapped_qty:0}))}catch{finalDefectRows.value=[]}}
async function loadInspectionActualQty(){inspectionActualQty.value=0;inspectionForm.inspected_qty=0;if(!inspectionForm.bundle_id)return;void loadFinalDefectRows();try{const res=await api<{actual_qty:number}>(`/bundles/${inspectionForm.bundle_id}/inspection-actual-qty`,{}, {silent:true});inspectionActualQty.value=Number(res.actual_qty||0);inspectionForm.inspected_qty=inspectionActualQty.value}catch{inspectionActualQty.value=0;inspectionForm.inspected_qty=0}}
function selectInspectionBundle(){const b=bundles.value.find(x=>x.id===inspectionForm.bundle_id);if(b){inspectionForm.work_order_id=b.work_order_id;inspectionForm.rework_qty=0;inspectionForm.scrapped_qty=0;inspectionCuttingNo.value=b.cutting_no||'';void loadInspectionActualQty()}}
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
async function createInspection(){if(!inspectionForm.bundle_id||inspectionActualQty.value<=0){error.value='请选择扎，且该扎需有审核后实际件数';return}if(defectTotal.value+scrapTotal.value>inspectionActualQty.value){error.value='不合格数+报废数不能大于实际件数';return}saving.value=true;error.value='';try{const defects=finalDefectRows.value.map(r=>({process_snapshot_id:r.process_snapshot_id,defect_qty:Number(r.defect_qty||0),scrapped_qty:Number(r.scrapped_qty||0)})).filter(r=>r.defect_qty>0||r.scrapped_qty>0);await api('/final-inspections',{method:'POST',body:JSON.stringify({...inspectionForm,inspected_qty:inspectionActualQty.value,passed_qty:inspectionPassedQty.value,rework_qty:defectTotal.value,scrapped_qty:scrapTotal.value,defects})});modal.value='';notice.value='总检已保存，确认后自动返工给相关责任人';await load()}catch(e){error.value=(e as Error).message}finally{saving.value=false}}
async function confirmInspection(item:any){try{await api(`/final-inspections/${item.id}/confirm`,{method:'POST',body:JSON.stringify({version:item.version,remark:''})});notice.value='总检已确认';await load()}catch(e){error.value=(e as Error).message}}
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
<div class="page-header"><div><h1>总检</h1><p>按扎总检与逐工序不合格/报废记录</p></div><div class="header-actions"><button v-if="canWorkOrderWrite" class="button" @click="openInspection()">+ 总检</button></div></div><div v-if="error" class="notice error">{{error}}</div><div v-if="notice" class="notice success">{{notice}}</div>
<section class="panel"><PageState :loading="loading"/>
<div v-if="!loading&&tab==='inspections'" class="column-picker"><button class="button secondary" @click="inspectionColumnPanel = !inspectionColumnPanel">列显示</button><div v-if="inspectionColumnPanel" class="column-panel"><label v-for="col in inspectionColumnDefs" :key="col.key"><input type="checkbox" v-model="visibleInspectionColumns[col.key]"> {{ col.label }}</label><button class="button link" @click="inspectionColumnPanel = false">完成</button></div></div>
<div v-if="!loading&&tab==='inspections'" class="table-wrap final-list-wrap"><table class="final-list-table"><thead><tr><th v-if="visibleInspectionColumns.inspection_no" class="fixed-col fixed-no">总检单号</th><th v-if="visibleInspectionColumns.cutting" class="cutting-col">裁床单号</th><th v-if="visibleInspectionColumns.product">产品名称/款号</th><th v-if="visibleInspectionColumns.inspected_qty">检验数</th><th v-if="visibleInspectionColumns.passed_qty">合格</th><th v-if="visibleInspectionColumns.rework_qty">返工</th><th v-if="visibleInspectionColumns.scrapped_qty">报废</th><th v-if="visibleInspectionColumns.status">状态</th><th class="action-col">操作</th></tr></thead><tbody><tr v-for="item in inspections"><td v-if="visibleInspectionColumns.inspection_no" class="fixed-col fixed-no"><strong>{{item.inspection_no}}</strong></td><td v-if="visibleInspectionColumns.cutting" class="cutting-col">{{item.cutting_no||'—'}}</td><td v-if="visibleInspectionColumns.product"><strong>{{item.style_no||item.product_code||'—'}}</strong><small class="text-muted" style="display:block">{{item.product_name||'—'}}</small></td><td v-if="visibleInspectionColumns.inspected_qty">{{item.inspected_qty}}</td><td v-if="visibleInspectionColumns.passed_qty">{{item.passed_qty}}</td><td v-if="visibleInspectionColumns.rework_qty">{{item.rework_qty}}</td><td v-if="visibleInspectionColumns.scrapped_qty">{{item.scrapped_qty}}</td><td v-if="visibleInspectionColumns.status"><span class="status" :class="item.status">{{statusText[item.status]||item.status}}</span></td><td class="action-col"><button v-if="item.status==='pending'" class="button link" @click="confirmInspection(item)">确认</button><button v-if="canWorkOrderWrite&&item.status==='confirmed'&&item.scrapped_qty>0" class="button link" @click="createFinalRemake(item)">生成补做单</button><button v-if="canWorkOrderWrite&&item.status==='confirmed'&&item.scrapped_qty>0" class="button link text-danger" @click="convertFinalShortage(item)">转缺件</button><EvidenceCapture biz-type="final_inspection" :biz-id="item.id" label="总检取证" /></td></tr></tbody></table><PageState :empty="!inspections.length"/></div>
</section>
<ModalDialog v-if="modal==='inspection'" title="录入总检" width="min(1060px, calc(100vw - 80px))" @close="modal=''"><BundleEntryPicker style="margin-bottom: 14px" @select="onInspectionEntryBundle"/><div class="form-grid"><div class="field full"><label class="required">总检单号</label><input v-model.trim="inspectionForm.inspection_no"></div><div class="field full"><label class="required">生产扎</label><FilterSelect v-model="inspectionForm.bundle_id" :options="bundleOptions" wide placeholder="选择可总检的扎" @change="selectInspectionBundle"/></div><div class="field"><label>生产工单</label><input class="readonly-input" :value="selectedBundleSummary.workOrderCode" readonly></div><div class="field"><label>裁床单号</label><input class="readonly-input" :value="selectedBundleSummary.cuttingNo" readonly></div><div class="field full"><label>产品名称/款号</label><input class="readonly-input" :value="selectedBundleSummary.product" readonly></div><div class="field full"><label>颜色/规格/尺码</label><input class="readonly-input" :value="selectedBundleSummary.specColor" readonly></div><div class="field"><label>实际件数（最后工序已审）</label><input class="readonly-input" :value="inspectionActualQty" readonly></div><div class="field"><label>合格数（自动计算）</label><input class="readonly-input" :value="inspectionPassedQty" readonly></div><div class="field full"><label>总检人</label><input class="readonly-input" :value="currentInspector" readonly></div></div><div class="field full"><label>该扎所有工序不合格 / 报废</label><div class="table-wrap"><table class="defect-grid"><thead><tr><th>工序</th><th>已报工件数</th><th>不合格数</th><th>报废数</th></tr></thead><tbody><tr v-for="row in finalDefectRows" :key="row.process_snapshot_id"><td>{{row.sequence_no}}. {{row.process_name}}</td><td>{{row.reported_qty}}</td><td><input v-model.number="row.defect_qty" type="number" min="0" :max="inspectionActualQty"></td><td><input v-model.number="row.scrapped_qty" type="number" min="0" :max="inspectionActualQty"></td></tr></tbody><tfoot><tr><th>合计</th><th>—</th><th>{{defectTotal}}</th><th>{{scrapTotal}}</th></tr></tfoot></table><PageState :empty="!finalDefectRows.length"/></div></div><div class="notice">总检资格只检查最后一道产品工序且审核报工通过；上表可填写该扎所有工序的不合格数和报废数。合格数 = 实际件数 - 不合格合计 - 报废合计。</div><template #footer><button class="button secondary" @click="modal=''">取消</button><button class="button" :disabled="saving||inspectionActualQty<=0||defectTotal+scrapTotal>inspectionActualQty" @click="createInspection">保存</button></template></ModalDialog>
</template>
<style scoped>
.column-picker { position: relative; padding: 10px 20px; border-bottom: 1px solid var(--border); display: flex; justify-content: flex-end; }
.column-panel { position: absolute; right: 20px; top: calc(100% + 6px); z-index: 20; display: flex; flex-direction: column; min-width: 200px; padding: 8px 12px; background: #fff; border: 1px solid var(--border); border-radius: 8px; box-shadow: 0 8px 24px rgba(15,23,42,.12); }
.column-panel label { display: flex; align-items: center; gap: 10px; padding: 6px 2px; white-space: nowrap; cursor: pointer; }
.column-panel input[type="checkbox"] { flex: 0 0 16px; width: 16px; min-width: 0; height: 16px; margin: 0; padding: 0; accent-color: var(--primary); cursor: pointer; }
.column-panel .button.link { align-self: flex-end; margin-top: 6px; }
.final-list-wrap { max-width: 100%; overflow: auto; border-top: 1px solid var(--border); }
.final-list-table { width: max-content; min-width: 1120px; border-collapse: separate; border-spacing: 0; }
.final-list-table th, .final-list-table td { padding: 10px 12px; vertical-align: middle; background: #fff; border-right: 1px solid #f1f5f9; }
.final-list-table thead th { position: sticky; top: 0; z-index: 5; background: #f8fafc; }
.final-list-table .fixed-col { position: sticky; z-index: 3; }
.final-list-table thead .fixed-col { z-index: 6; }
.final-list-table .fixed-no { left: 0; width: 100px; min-width: 100px; max-width: 100px; white-space: normal; word-break: break-all; line-height: 1.25; }
.cutting-col { width: 120px; min-width: 120px; max-width: 120px; white-space: normal; word-break: break-all; line-height: 1.25; }
.action-col { width: 120px; min-width: 120px; max-width: 120px; white-space: normal; }
.action-col button { margin: 2px 4px 2px 0; }
.final-list-table tbody tr:hover .fixed-col { background: #f8fafc; }
</style>
