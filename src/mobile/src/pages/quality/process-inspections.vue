<template>
  <BrandNavBar title="线检" />
  <view class="page">
    <view class="row between" style="margin-bottom: 20rpx">
      <view class="title">线检</view>
      <button class="btn btn-solid btn-sm" @click="openCreate">＋ 新建巡检</button>
    </view>

    <view v-if="loading && !items.length" class="empty">加载中…</view>
    <view v-else-if="!items.length" class="empty">暂无巡检记录</view>

    <view v-for="pi in items" :key="pi.id" class="card">
      <view class="row between">
        <view class="col grow">
          <view class="row gap8">
            <text class="title" style="font-size: 28rpx">{{ pi.inspection_no }}</text>
            <text class="tag" :class="pi.status === 'confirmed' ? 'tag-green' : 'tag-orange'">{{ pi.status === "confirmed" ? "已确认" : "待确认" }}</text>
          </view>
          <text class="muted">{{ pi.work_order_code }} · {{ pi.process_name }} · {{ pi.bundle_no }} 扎 · {{ pi.color }} {{ pi.size }}</text>
          <text class="muted" style="margin-top: 4rpx">{{ pi.cutting_no || "—" }} · {{ pi.style_no || "—" }} · 部位 {{ pi.inspection_part || pi.part_text || "—" }}</text>
        </view>
      </view>
      <view class="row between" style="margin-top: 14rpx">
        <text class="muted">检 {{ pi.inspected_qty }} · 合格 {{ pi.passed_qty }} · 返工 {{ pi.rework_qty }} · 报废 {{ pi.scrapped_qty }}</text>
        <text class="muted">{{ pi.inspector_name || "未记录" }}</text>
      </view>
      <view class="actions">
        <button v-if="pi.status === 'pending'" class="btn btn-solid btn-sm" @click="confirm(pi)">确认</button>
      </view>
    </view>

    <!-- 新建巡检 -->
    <view v-if="sheet" class="sheet-mask" @click="sheet = false">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 24rpx">新建线检</view>
        <view class="field">
          <text class="field-label">巡检单号（留空自动生成）</text>
          <input class="input" v-model.trim="form.inspection_no" placeholder="可选" />
        </view>
        <view class="field">
          <view class="row between gap8">
            <text class="field-label">裁床单号（可扫码）</text>
            <button class="btn btn-outline btn-sm" @click="scanCutting">扫码</button>
          </view>
          <input class="input" v-model.trim="scanCodeText" placeholder="扫码或输入裁床单/菲票码" @confirm="applyCuttingScan(scanCodeText)" />
        </view>
        <view class="field">
          <text class="field-label required">工单</text>
          <picker :range="workOrderLabels" :value="woIndex" @change="onWoChange">
            <view class="picker-box">{{ workOrderLabels[woIndex] || "选择工单" }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label required">工序</text>
          <picker :range="processLabels" :value="processIndex" @change="processIndex = $event.detail.value">
            <view class="picker-box">{{ processLabels[processIndex] || "选择工序" }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label required">扎</text>
          <picker :range="bundleLabels" :value="bundleIndex" @change="onBundleChange">
            <view class="picker-box">{{ bundleLabels[bundleIndex] || "选择扎" }}</view>
          </picker>
        </view>
        <view class="summary-card" v-if="selectedBundle">
          <view class="summary-row"><text>裁床单号</text><text>{{ selectedBundle.cutting_no || "—" }}</text></view>
          <view class="summary-row"><text>款号/产品</text><text>{{ selectedBundle.style_no || "—" }} · {{ selectedBundle.product_name || "—" }}</text></view>
          <view class="summary-row"><text>规格/颜色</text><text>{{ selectedBundle.spec || "—" }} / {{ selectedBundle.color || "—" }} / {{ selectedBundle.size || "—" }}</text></view>
          <view class="summary-row"><text>部位</text><text>{{ selectedBundle.part_text || "—" }}</text></view>
        </view>
        <view class="row gap8">
          <view class="field grow">
            <text class="field-label required">实际件数（审核后）</text>
            <input class="input" :value="actualQty" disabled />
          </view>
          <view class="field grow">
            <text class="field-label required">合格数（自动计算）</text>
            <input class="input" :value="passedQty" disabled />
          </view>
        </view>
        <view class="row gap8">
          <view class="field grow">
            <text class="field-label">不合格数</text>
            <input class="input" v-model="form.rework_qty" type="number" />
          </view>
          <view class="field grow">
            <text class="field-label">报废数</text>
            <input class="input" v-model="form.scrapped_qty" type="number" />
          </view>
        </view>
        <view class="field">
          <text class="field-label">巡检人</text>
          <input class="input" :value="currentUser.employee_name || '当前登录用户'" disabled />
        </view>
        <view class="field">
          <text class="field-label">备注</text>
          <input class="input" v-model.trim="form.remark" placeholder="可选" />
        </view>
        <view v-if="error" class="error-text">{{ error }}</view>
        <button class="btn btn-solid btn-block" :disabled="saving" @click="save">{{ saving ? "保存中…" : "保存" }}</button>
      </view>
    </view>

    <!-- 创建返工单 -->
    <view v-if="reworkSheet" class="sheet-mask" @click="reworkSheet = false">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 24rpx">创建返工单</view>
        <view class="field">
          <text class="field-label">返工单号（留空自动生成）</text>
          <input class="input" v-model.trim="reworkForm.rework_no" placeholder="可选" />
        </view>
        <view class="field">
          <text class="field-label required">返工数量（不超过 {{ reworkTarget?.rework_qty || 0 }}）</text>
          <input class="input" v-model="reworkForm.qty" type="number" />
        </view>
        <view class="field">
          <text class="field-label required">返工原因</text>
          <input class="input" v-model.trim="reworkForm.reason" placeholder="如 线迹不良" />
        </view>
        <view v-if="reworkError" class="error-text">{{ reworkError }}</view>
        <button class="btn btn-solid btn-block" :disabled="saving" @click="saveRework">{{ saving ? "创建中…" : "创建返工单" }}</button>
      </view>
    </view>
  </view>
</template>

<script setup lang="ts">
import { ref, computed, watch } from "vue";
import { onLoad, onShow } from "@dcloudio/uni-app";
import { request } from "../../utils/request";

interface ProcessInspection {
  id: string; inspection_no: string; work_order_id: string; work_order_code: string;
  process_snapshot_id: string; process_code: string; process_name: string;
  bundle_id: string; bundle_no: string; color: string; size: string;
  cutting_no?: string; style_no?: string; product_name?: string; spec?: string; part_text?: string;
  inspected_qty: number; passed_qty: number; rework_qty: number; scrapped_qty: number;
  inspector_name?: string; status: string; remark?: string; version: number;
  inspection_part?: string;
}
interface WorkOrderOption { id: string; work_order_code: string }
interface ProcessOption { process_snapshot_id: string; process_name: string; process_code: string }
interface BundleOption {
  id: string; work_order_id: string; bundle_no: string; color: string; size: string; current_qty: number;
  cutting_no?: string; style_no?: string; product_name?: string; spec?: string; part_text?: string;
}
interface EmployeeOption { id: string; code?: string; name: string; employee_id?: string; employee_name?: string }
interface MeUser { employee_id?: string; employee_name?: string }

const items = ref<ProcessInspection[]>([]);
const loading = ref(false);
const saving = ref(false);
const error = ref("");
const sheet = ref(false);
const scanCodeText = ref("");
const workOrders = ref<WorkOrderOption[]>([]);
const processes = ref<ProcessOption[]>([]);
const bundles = ref<BundleOption[]>([]);
const employees = ref<EmployeeOption[]>([]);
const currentUser = ref<MeUser>({});
const woIndex = ref(0);
const processIndex = ref(0);
const bundleIndex = ref(0);
const employeeIndex = ref(0);
const bundleParts = ref<{ part_name?: string; part_code?: string }[]>([]);
const partIndex = ref(0);
const workOrderLabels = computed(() => workOrders.value.map((w) => w.work_order_code));
const processLabels = computed(() => processes.value.map((p) => `${p.process_code} ${p.process_name}`));
const filteredBundles = computed(() => bundles.value.filter((b) => b.work_order_id === workOrders.value[woIndex.value]?.id));
const bundleLabels = computed(() => filteredBundles.value.map((b) => `${b.bundle_no} 扎 · ${b.color} ${b.size}`));
const employeeLabels = computed(() => employees.value.map((e) => e.name));
const partLabels = computed(() => bundleParts.value.map((p) => p.part_name || p.part_code || "整件").filter(Boolean));
const selectedPart = computed(() => partLabels.value[partIndex.value] || "");
const selectedBundle = computed(() => filteredBundles.value[bundleIndex.value] || filteredBundles.value[0] || null);
const selectedEmployee = computed(() => employees.value[employeeIndex.value] || null);

/* 选定扎后加载部位清单（与网页端一致，/bundles/{id}/parts）；部位为必填 */
async function loadBundleParts(bundleID: string) {
  bundleParts.value = [];
  partIndex.value = 0;
  if (!bundleID) return;
  try {
    const res = await request<{ items: { part_name?: string; part_code?: string }[] }>(`/bundles/${bundleID}/parts`, { silent: true });
    bundleParts.value = res.items || [];
  } catch {
    bundleParts.value = [];
  }
}
watch(selectedBundle, (bundle) => {
  if (bundle) void loadBundleParts(bundle.id);
  else { bundleParts.value = []; partIndex.value = 0; }
});

const form = ref({ inspection_no: "", inspected_qty: "", passed_qty: "", rework_qty: "0", scrapped_qty: "0", remark: "" });
const actualQty = ref(0);
const passedQty = computed(() => Math.max(0, Number(actualQty.value || 0) - Number(form.value.rework_qty || 0) - Number(form.value.scrapped_qty || 0)));

const reworkSheet = ref(false);
const reworkTarget = ref<ProcessInspection | null>(null);
const reworkError = ref("");
const reworkForm = ref({ rework_no: "", qty: "", reason: "" });

async function load() {
  loading.value = true;
  try {
    const res = await request<{ items: ProcessInspection[] }>("/process-inspections", { silent: true });
    items.value = res.items || [];
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "加载失败", icon: "none" });
  } finally {
    loading.value = false;
  }
}

function onWoChange(e: { detail: { value: number } }) {
  woIndex.value = e.detail.value;
  processIndex.value = 0;
  bundleIndex.value = 0;
  syncBundleQty(selectedBundle.value);
  loadProcesses();
}

function onBundleChange(e: { detail: { value: number } }) {
  bundleIndex.value = e.detail.value;
  syncBundleQty(selectedBundle.value);
}

async function loadInspectionActualQty() {
  actualQty.value = 0;
  form.value.inspected_qty = "";
  const bundle = selectedBundle.value;
  if (!bundle) return;
  const proc = processes.value[processIndex.value];
  const query = `?include_pending=1${proc?.process_snapshot_id ? `&process_snapshot_id=${encodeURIComponent(proc.process_snapshot_id)}` : ""}`;
  try {
    const res = await request<{ actual_qty: number }>(`/bundles/${bundle.id}/inspection-actual-qty${query}`, { silent: true });
    actualQty.value = Number(res.actual_qty || 0);
    form.value.inspected_qty = String(actualQty.value);
  } catch {
    actualQty.value = 0;
    form.value.inspected_qty = "";
  }
}
function syncBundleQty(bundle: BundleOption | null) {
  if (!bundle) { actualQty.value = 0; form.value.inspected_qty = ""; form.value.passed_qty = ""; return; }
  form.value.inspected_qty = "";
  form.value.passed_qty = "";
  form.value.rework_qty = "0";
  form.value.scrapped_qty = "0";
  void loadInspectionActualQty();
}
watch(processIndex, () => void loadInspectionActualQty());

function setCurrentEmployeeIndex() {
  const index = employees.value.findIndex((item) => item.id === currentUser.value.employee_id);
  employeeIndex.value = index >= 0 ? index : 0;
}

function parseCuttingScan(text: string) {
  const parts = text.trim().split("|").map((part) => part.trim());
  if (parts.length < 2) return { cuttingNo: parts[0] || "", bundleNo: "" };
  return { cuttingNo: parts[0], bundleNo: parts[2] || "" };
}

function applyCuttingScan(text: string) {
  const parsed = parseCuttingScan(text);
  if (!parsed.cuttingNo) { uni.showToast({ title: "未识别到裁床单号", icon: "none" }); return; }
  const bundle = bundles.value.find((b) => b.cutting_no === parsed.cuttingNo && (!parsed.bundleNo || b.bundle_no === parsed.bundleNo))
    || bundles.value.find((b) => b.cutting_no === parsed.cuttingNo);
  if (!bundle) { uni.showToast({ title: "未找到对应裁床单/扎", icon: "none" }); return; }
  const woIndexValue = workOrders.value.findIndex((w) => w.id === bundle.work_order_id);
  if (woIndexValue < 0) { uni.showToast({ title: "该扎未找到对应工单", icon: "none" }); return; }
  woIndex.value = woIndexValue;
  loadProcesses();
  const list = bundles.value.filter((b) => b.work_order_id === bundle.work_order_id);
  bundleIndex.value = Math.max(0, list.findIndex((b) => b.id === bundle.id));
  syncBundleQty(bundle);
  uni.showToast({ title: "已选择裁床单扎", icon: "success" });
}

function scanCutting() {
  // #ifdef APP-PLUS
  uni.navigateTo({ url: "/pages/report/scan-camera" });
  // #endif
  // #ifndef APP-PLUS
  uni.scanCode({
    onlyFromCamera: true,
    success: (res) => {
      scanCodeText.value = res.result || "";
      applyCuttingScan(res.result || "");
    },
    fail: () => {},
  });
  // #endif
}

/* App 端走原生扫码页（2 秒聚焦），结果经本地存储回传 */
const SCAN_RESULT_KEY = "clothp_report_scan_result";
onShow(() => {
  const code = uni.getStorageSync(SCAN_RESULT_KEY);
  if (code) {
    uni.removeStorageSync(SCAN_RESULT_KEY);
    scanCodeText.value = String(code);
    applyCuttingScan(String(code));
  }
});

async function loadProcesses() {
  const wo = workOrders.value[woIndex.value];
  if (!wo) { processes.value = []; return; }
  try {
    /* 工序选项取自任务接口（返回 process_snapshot_id 供创建巡检） */
    const res = await request<{ items: { process_snapshot_id: string; process_code: string; process_name: string }[] }>(
      `/production-tasks?work_order_id=${wo.id}`, { silent: true }
    );
    processes.value = (res.items || []).map((p) => ({ process_snapshot_id: p.process_snapshot_id, process_code: p.process_code, process_name: p.process_name }));
  } catch {
    processes.value = [];
  }
}

function openCreate() {
  form.value = { inspection_no: "", inspected_qty: "", passed_qty: "", rework_qty: "0", scrapped_qty: "0", remark: "" };
  actualQty.value = 0;
  scanCodeText.value = "";
  woIndex.value = 0;
  processIndex.value = 0;
  bundleIndex.value = 0;
  setCurrentEmployeeIndex();
  error.value = "";
  loadProcesses();
  sheet.value = true;
}

async function save() {
  error.value = "";
  const wo = workOrders.value[woIndex.value];
  const proc = processes.value[processIndex.value];
  const bundle = selectedBundle.value;
  if (!wo || !proc || !bundle) { error.value = "请选择工单、工序与扎"; return; }
  const rework = Number(form.value.rework_qty || 0);
  const scrapped = Number(form.value.scrapped_qty || 0);
  if (actualQty.value <= 0) { error.value = "该扎该工序没有审核后实际件数"; return; }
  if (rework + scrapped > actualQty.value) { error.value = "不合格数+报废数不能大于实际件数"; return; }
  saving.value = true;
  try {
    await request("/process-inspections", {
      method: "POST",
      data: {
        inspection_no: form.value.inspection_no || undefined,
        work_order_id: wo.id,
        process_snapshot_id: proc.process_snapshot_id,
        bundle_id: bundle.id,
        inspected_qty: actualQty.value,
        passed_qty: passedQty.value,
        rework_qty: rework,
        scrapped_qty: scrapped,
        remark: form.value.remark || undefined,
      },
      idempotency: true,
    });
    uni.showToast({ title: "巡检已创建", icon: "none" });
    sheet.value = false;
    load();
  } catch (e) {
    error.value = (e as Error).message || "创建失败";
  } finally {
    saving.value = false;
  }
}

async function confirm(pi: ProcessInspection) {
  /* 流转到下一步（巡检生效并可生成返工）：弹窗确认 */
  const ok = await new Promise<boolean>((resolve) => {
    uni.showModal({
      title: "确认巡检",
      content: `确认巡检 ${pi.inspection_no}？\n检 ${pi.inspected_qty} · 合格 ${pi.passed_qty} · 返工 ${pi.rework_qty} · 报废 ${pi.scrapped_qty}；确认后生效。`,
      success: (r) => resolve(!!r.confirm),
    });
  });
  if (!ok) return;
  try {
    await request(`/process-inspections/${pi.id}/confirm`, { method: "POST", data: { version: pi.version } });
    uni.showToast({ title: "已确认", icon: "none" });
    load();
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "确认失败", icon: "none" });
  }
}

function openRework(pi: ProcessInspection) {
  reworkTarget.value = pi;
  reworkForm.value = { rework_no: "", qty: String(pi.rework_qty), reason: "" };
  reworkError.value = "";
  reworkSheet.value = true;
}

async function saveRework() {
  reworkError.value = "";
  const pi = reworkTarget.value;
  if (!pi) return;
  const qty = Number(reworkForm.value.qty);
  if (!qty || qty <= 0) { reworkError.value = "请填写返工数量"; return; }
  if (qty > pi.rework_qty) { reworkError.value = `返工数量不能超过巡检返工数 ${pi.rework_qty}`; return; }
  if (!reworkForm.value.reason) { reworkError.value = "请填写返工原因"; return; }
  saving.value = true;
  try {
    await request(`/process-inspections/${pi.id}/rework`, {
      method: "POST",
      data: {
        rework_no: reworkForm.value.rework_no || undefined,
        qty,
        reason: reworkForm.value.reason,
      },
      idempotency: true,
    });
    uni.showToast({ title: "返工单已创建", icon: "none" });
    reworkSheet.value = false;
  } catch (e) {
    reworkError.value = (e as Error).message || "创建失败";
  } finally {
    saving.value = false;
  }
}

onLoad(() => {
  load();
  Promise.all([
    request<{ items: WorkOrderOption[] }>("/work-orders", { silent: true }).then((r) => (workOrders.value = r.items || [])),
    request<{ items: BundleOption[] }>("/bundles", { silent: true }).then((r) => (bundles.value = r.items || [])),
    request<{ items: EmployeeOption[] }>("/employees", { silent: true }).then((r) => (employees.value = r.items || [])),
    request<{ user?: MeUser }>("/me", { silent: true }).then((r) => (currentUser.value = r.user || {})),
  ]).then(() => setCurrentEmployeeIndex()).catch(() => {});
});
</script>

<style scoped>
.sheet-mask { position: fixed; inset: 0; background: rgba(15,23,42,0.45); z-index: 50; display: flex; align-items: flex-end; }
.sheet { background: #fff; border-radius: 24rpx 24rpx 0 0; padding: 32rpx; width: 100%; max-height: 86vh; overflow-y: auto; box-sizing: border-box; }
.error-text { color: #d92d20; font-size: 24rpx; margin-top: 12rpx; }
.summary-card { padding: 16rpx 20rpx; border: 1rpx solid #e2e8f0; border-radius: 12rpx; background: #f8fafc; margin-top: -8rpx; }
.summary-row { display: flex; justify-content: space-between; gap: 20rpx; padding: 8rpx 0; font-size: 24rpx; color: #475569; }
.summary-row text:last-child { text-align: right; word-break: break-all; }
</style>
