<template>
  <BrandNavBar title="报工" />
  <view class="page">
    <!-- 报工方式：扫码 / 选款号 -->
    <view v-if="!ticket" class="tabs entry-tabs">
      <view class="tab" :class="{ active: entryMode === 'scan' }" @click="entryMode = 'scan'">扫码报工</view>
      <view class="tab" :class="{ active: entryMode === 'style' }" @click="entryMode = 'style'">选款报工</view>
    </view>

    <!-- 方式一：扫码 -->
    <view v-if="!ticket && entryMode === 'scan'" class="scan-area">
      <button class="scan-btn" @click="scanCode">扫 码 派 工 / 报 工</button>
      <view class="manual">
        <input
          v-model.trim="manualCode"
          placeholder="手动输入菲票号 / 扎号 / 扫码链接"
          confirm-type="done"
          @confirm="resolve(manualCode)"
        />
        <button size="mini" @click="resolve(manualCode)">确定</button>
      </view>
      <view class="hint">二维码内容也可以是 /s/租户/菲票码 形式的链接</view>
      <!-- #ifdef APP-PLUS -->
      <view class="hint test-link" @click="goScanTest">扫码异常？点这里测试多种扫码方案 ›</view>
      <!-- #endif -->
    </view>

    <!-- 方式二：选款号 → 订单 → 扎号 -->
    <view v-if="!ticket && entryMode === 'style'" class="card">
      <text class="card-title">输入款号</text>
      <view class="manual">
        <input v-model.trim="styleKeyword" placeholder="款号 / 产品名称" confirm-type="search" @confirm="searchStyles" />
        <button size="mini" :disabled="optionsLoading" @click="searchStyles">搜索</button>
      </view>
      <view v-for="s in styles" :key="s.product_id" class="option" @click="selectStyle(s)">
        <text>{{ s.product_code }} · {{ s.product_name }}</text>
      </view>
      <view v-if="styleSearched && !styles.length" class="hint">没有款号或产品名称匹配「{{ styleKeyword }}」</view>
    </view>

    <!-- 选款号第二步：选择订单（{订单号}.{产品名称}） -->
    <view v-if="!ticket && selectedStyle" class="card">
      <text class="card-title">选择订单 · {{ selectedStyle.product_code }} {{ selectedStyle.product_name }}</text>
      <view v-for="o in orders" :key="o.work_order_id" class="option" @click="selectOrder(o)">
        <text>{{ o.label }}</text>
        <text class="option-sub">工单 {{ o.work_order_code }}</text>
      </view>
      <view v-if="orderLoaded && !orders.length" class="hint">该款号没有生产中的工单</view>
      <button class="reset small" @click="backToStyles">重选款号</button>
    </view>

    <!-- 选款号第三步：选择扎号与部位 -->
    <view v-if="!ticket && selectedOrder" class="card">
      <text class="card-title">选择扎号与部位 · {{ selectedOrder.label }}</text>
      <text class="hint" style="margin-top: 8rpx">默认全不选；点选本扎要报工的部位后进入报工。</text>
      <view v-for="b in bundles" :key="b.bundle_id" class="bundle-card">
        <view class="row between">
          <text class="bundle-title">扎号 {{ b.bundle_no }}</text>
          <text class="bundle-badge" :class="{ done: b.report_count > 0 }">{{ b.report_count > 0 ? "已报工" : "未报工" }}</text>
        </view>
        <text class="muted">{{ b.color || "—" }} / {{ b.size || "—" }} · {{ b.current_qty }} 件{{ b.bed_no ? " · 床次 " + b.bed_no : "" }}</text>
        <view class="part-tools">
          <text class="mini-link" @click="setAllBundleParts(b, true)">全选</text>
          <text class="mini-link" @click="setAllBundleParts(b, false)">全不选</text>
        </view>
        <view class="part-list">
          <view
            v-for="part in bundlePartsForSelect(b)"
            :key="bundlePartKey(part)"
            class="part-row"
            :class="{ active: (bundlePartSelections[b.bundle_id] || []).includes(bundlePartKey(part)), disabled: partDisabled(b, part) }"
            @click="onPartRowTap(b, part)"
          >
            <text class="part-row-name">{{ part.part_name || part.part_code || "整件" }}</text>
            <text class="part-row-qty">{{ part.part_qty || b.current_qty }} 件</text>
            <text v-if="partReportedCount(b, part) > 0" class="part-reported">已报{{ partReportedCount(b, part) }}</text>
          </view>
        </view>
        <button class="btn btn-solid btn-block" :disabled="!(bundlePartSelections[b.bundle_id] || []).length" @click="selectBundle(b)">按勾选部位报工</button>
      </view>
      <view v-if="bundleLoaded && !bundles.length" class="hint">该工单暂无扎号</view>
      <button class="reset small" @click="backToOrders">重选订单</button>
    </view>

    <!-- 第二步：确认扎信息 -->
    <view v-if="ticket" class="card">
      <view class="row between">
        <text class="wo">{{ ticket.work_order_code }}</text>
        <text class="mode">{{ ticket.report_mode === 'P' ? '按件' : '按扎' }}</text>
      </view>
      <view class="row">
        <text class="label">项目号</text>
        <text class="value">{{ ticket.project_code || "—" }}</text>
      </view>
      <view class="row">
        <text class="label">品牌</text>
        <text class="value">{{ ticket.customer_name || "—" }}</text>
      </view>
      <view class="row">
        <text class="label">款式</text>
        <text class="value">{{ ticket.product_name }}（{{ ticket.product_code }}）</text>
      </view>
      <view class="row">
        <text class="label">扎号</text>
        <text class="value">{{ ticket.bundle_no }}</text>
      </view>
      <view v-if="parts.length" class="row">
        <text class="label">部位</text>
        <text class="value">{{ parts.map((part) => part.part_name || part.part_code || "整件").join("、") }}</text>
      </view>
      <view class="row">
        <text class="label">颜色/尺码</text>
        <text class="value">{{ ticket.color || "—" }} / {{ ticket.size || "—" }}</text>
      </view>
      <view class="row">
        <text class="label">本扎数量</text>
        <text class="value">{{ ticket.current_qty }} 件</text>
      </view>
      <view class="row">
        <text class="label">裁床人</text>
        <text class="value">{{ ticket.cutter_name || "—" }}</text>
      </view>
      <view class="row">
        <text class="label">床次</text>
        <text class="value">{{ ticket.bed_no || "—" }}</text>
      </view>
      <button class="reset small" @click="entryMode === 'style' ? reset() : rescan()">{{ entryMode === "style" ? "重新报工" : "重新扫码" }}</button>
    </view>

    <!-- 第三步：报工清单 / 派工 -->
    <view v-if="ticket" class="card">
      <view v-if="canDispatch" class="tabs">
        <view class="tab" :class="{ active: mode === 'report' }" @click="mode = 'report'">报工清单</view>
        <view class="tab" :class="{ active: mode === 'dispatch' }" @click="mode = 'dispatch'">派工</view>
      </view>

      <block v-if="mode === 'report'">
        <view class="row between" style="margin-bottom: 16rpx">
          <text class="card-title" style="margin-bottom: 0">工序报工清单</text>
          <text class="muted">每行单独提交</text>
        </view>
        <view v-if="reportNotice" class="notice">{{ reportNotice }}</view>
        <view class="report-head">
          <text>工序</text><text>部位</text><text>合格数</text><text>次品数</text><text>备注</text><text>操作</text>
        </view>
        <view
          v-for="r in reportRowsList"
          :key="r.row_key"
          class="report-row"
          :class="{ locked: r.previous_ready === false || r.in_process_scope === false }"
        >
          <view class="report-process">
            <view class="row between" style="width: 100%">
              <text class="process-name">{{ r.sequence_no }}. {{ r.process_name }}</text>
              <view v-if="isFirstRowOfTask(r)" class="task-tools">
                <text class="tool-link" @click="fillTaskGood(r.task_id, 'clear')">合格数清0</text>
                <text class="tool-link" @click="fillTaskGood(r.task_id, 'fill')">合格数填满</text>
              </view>
            </view>
            <text class="process-sub">
              任务已报 {{ r.reported_qty }} / 计划 {{ r.planned_qty }} · 本扎已报 <text class="bundle-reported-num">{{ reportBundleQty(r) }}</text><template v-if="r.has_previous"> · 上游可用 {{ r.available_qty }}</template>
            </text>
            <text v-if="r.in_process_scope === false" class="process-lock">不在您的工序范围内</text>
            <text v-else-if="r.previous_ready === false" class="process-lock">前道工序尚未报工，暂不可报</text>
          </view>
          <view class="report-field">
            <text class="field-cap">部位</text>
            <view class="row gap8" style="flex-wrap: wrap">
              <text class="part-chip">{{ r.part?.part_name || r.part?.part_code || "整件" }}</text>
              <text v-if="partReportedQty(r) > 0" class="part-reported">已报{{ partReportedQty(r) }}</text>
            </view>
          </view>
          <view class="report-field">
            <text class="field-cap">合格数</text>
            <view class="input-wrap">
              <input v-model.number="rowState(r).good" type="number" min="0" :disabled="rowDisabled(r)" />
              <text class="clear-icon" @click="rowState(r).good = 0">✕</text>
            </view>
          </view>
          <view class="report-field">
            <text class="field-cap">次品数</text>
            <view class="input-wrap">
              <input v-model.number="rowState(r).defect" type="number" min="0" :disabled="rowDisabled(r)" />
              <text class="clear-icon" @click="rowState(r).defect = 0">✕</text>
            </view>
          </view>
          <view class="report-field remark">
            <text class="field-cap">备注</text>
            <view class="input-wrap">
              <input v-model.trim="rowState(r).remark" placeholder="选填" :disabled="rowDisabled(r)" />
              <text class="clear-icon" @click="rowState(r).remark = ''">✕</text>
            </view>
          </view>
          <view class="report-field action">
            <text class="field-cap">操作</text>
            <button
              class="btn btn-solid btn-sm"
              :disabled="rowDisabled(r) || rowState(r).saving || rowLimit(r) <= 0"
              @click="submitReport(r)"
            >{{ rowState(r).saving ? "提交中" : "报工" }}</button>
          </view>
        </view>
        <view v-if="!reportRowsList.length" class="empty">该工单暂无工序任务。</view>
        <view class="hint">同一扎可分多次报工；合格数默认按本扎剩余件数，累计不超过该扎件数。</view>
      </block>

      <block v-else>
        <text class="card-title">选择派工工序</text>
        <view
          v-for="p in tasks"
          :key="p.task_id"
          class="process"
          :class="{ active: selectedTaskId === p.task_id, locked: !p.previous_ready || p.in_process_scope === false }"
          @click="selectTask(p)"
        >
          <view class="process-main">
            <text>{{ p.sequence_no }}. {{ p.process_name }}</text>
            <text class="process-sub">已报 {{ p.reported_qty }} / 计划 {{ p.planned_qty }}<template v-if="p.has_previous"> · 上游可用 {{ p.available_qty }}</template></text>
            <text v-if="p.in_process_scope === false" class="process-lock">不在您的工序范围内</text>
            <text v-else-if="!p.previous_ready" class="process-lock">前道工序尚未报工，暂不可报</text>
          </view>
          <text v-if="selectedTaskId === p.task_id" class="check">✓</text>
        </view>
        <view v-if="!tasks.length" class="hint">该工单暂无工序任务。</view>

        <view v-if="selectedTask" class="dispatch-form">
          <text class="card-title">派工 · {{ selectedTask.process_name }}</text>
          <view class="qty-row">
            <text class="label">派工员工</text>
            <picker class="picker" :range="employees" range-key="name" @change="onEmployeeChange">
              <view class="picker-value">{{ selectedEmployeeName || "请选择员工" }}</view>
            </picker>
          </view>
          <view class="qty-row">
            <text class="label">派工数量</text>
            <input v-model.number="dispatchQty" type="number" placeholder="0" />
          </view>
          <view class="hint">本扎本工序可派 {{ assignableQty }} 件；派工数量不能超过扎件数。</view>
          <button class="submit" :disabled="submitting || !ticket?.can_assign" @click="submitDispatch">
            {{ submitting ? "提交中…" : "确认派工" }}
          </button>
          <button class="reset" @click="rescan">重新扫码</button>
        </view>
      </block>
    </view>

  </view>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from "vue";
import { onShow } from "@dcloudio/uni-app";
import { request } from "../../utils/request";

interface ScanTask {
  task_id: string;
  version: number;
  sequence_no: number;
  process_code: string;
  process_name: string;
  planned_qty: number;
  reported_qty: number;
  remaining_qty: number;
  assigned_qty: number;
  available_qty?: number;
  previous_ready?: boolean;
  has_previous?: boolean;
  in_process_scope?: boolean;
  bundle_reported_qty?: number;
  part_reported?: Record<string, number>;
}

interface ScanEmployee {
  id: string;
  employee_no: string;
  name: string;
}

interface ScanPart {
  bundle_part_id: string;
  part_code: string;
  part_name: string;
  part_qty: number;
  ticket_id: string;
  public_code: string;
  ticket_status?: string;
  print_status?: string;
}

interface BundleOption {
  bundle_id: string;
  bundle_no: string;
  color: string;
  size: string;
  current_qty: number;
  bed_no: string;
  report_count: number;
  parts?: ScanPart[];
}

interface TicketInfo {
  ticket_id: string;
  bundle_id: string;
  work_order_code: string;
  project_code: string;
  customer_name: string;
  product_code: string;
  product_name: string;
  bundle_no: string;
  part_code: string;
  part_name: string;
  color: string;
  size: string;
  current_qty: number;
  cutter_name: string;
  bed_no: string;
  report_mode: string;
  bundle_part_id?: string;
  public_code?: string;
  parts?: ScanPart[];
  tasks: ScanTask[];
  employees?: ScanEmployee[];
  can_assign?: boolean;
  can_report?: boolean;
}

const ticket = ref<TicketInfo | null>(null);
const tasks = computed(() => ticket.value?.tasks || []);
const employees = computed(() => ticket.value?.employees || []);
const selectedTaskId = ref("");
const selectedEmployeeId = ref("");
const mode = ref<"report" | "dispatch">("report");
const dispatchQty = ref<number | null>(null);
const manualCode = ref("");
const submitting = ref(false);
const reportNotice = ref("");
const createRows = reactive<Record<string, { good: number; defect: number; remark: string; saving: boolean }>>({});
const bundlePartSelections = reactive<Record<string, string[]>>({});
const pendingSelectedPartIDs = ref<string[]>([]);

/* 选款报工（方式二）状态 */
const entryMode = ref<"scan" | "style">("scan");
const styleKeyword = ref("");
const styles = ref<{ product_id: string; product_code: string; product_name: string }[]>([]);
const styleSearched = ref(false);
const selectedStyle = ref<{ product_id: string; product_code: string; product_name: string } | null>(null);
const orders = ref<{ work_order_id: string; work_order_code: string; project_id: string; project_code: string; product_name: string; label: string }[]>([]);
const orderLoaded = ref(false);
const selectedOrder = ref<{ work_order_id: string; work_order_code: string; label: string } | null>(null);
const bundles = ref<BundleOption[]>([]);
const bundleLoaded = ref(false);
const optionsLoading = ref(false);

const selectedTask = computed(
  () => tasks.value.find((task) => task.task_id === selectedTaskId.value) || null
);
const parts = computed(() => ticket.value?.parts || []);
const reportRowsList = computed(() => {
  const selectedParts = parts.value.length
    ? parts.value
    : [{ bundle_part_id: "", part_code: "whole", part_name: "整件", part_qty: ticket.value?.current_qty || 0, ticket_id: ticket.value?.ticket_id || "", public_code: ticket.value?.public_code || "" }];
  return tasks.value.flatMap((task) =>
    selectedParts.map((part) => ({ ...task, part, row_key: `${task.task_id}:${part.bundle_part_id || part.ticket_id || part.part_code || "whole"}` }))
  );
});
function bundlePartKey(part: ScanPart) {
  return part.bundle_part_id || part.ticket_id || part.part_code || "whole";
}
function bundlePartsForSelect(bundle: BundleOption): ScanPart[] {
  return bundle.parts?.length
    ? bundle.parts
    : [{ bundle_part_id: "", part_code: "whole", part_name: "整件", part_qty: bundle.current_qty, ticket_id: "", public_code: "" }];
}
function toggleBundlePart(bundle: BundleOption, part: ScanPart, checked: boolean) {
  const current = new Set(bundlePartSelections[bundle.bundle_id] || []);
  const key = bundlePartKey(part);
  if (checked) current.add(key); else current.delete(key);
  bundlePartSelections[bundle.bundle_id] = [...current];
}
/* 部位在本扎的已报量（整件回退取扎的 reported_qty）；达到本扎件数即不可再报 */
function partReportedCount(bundle: BundleOption, part: ScanPart): number {
  if (part && (part as any).reported !== undefined) return Number((part as any).reported || 0);
  return Number((bundle as any).reported_qty || 0);
}
function partDisabled(bundle: BundleOption, part: ScanPart): boolean {
  return partReportedCount(bundle, part) >= Number(bundle?.current_qty || 0);
}
function onPartRowTap(bundle: BundleOption, part: ScanPart) {
  if (partDisabled(bundle, part)) {
    uni.showToast({ title: "该部位已报满本扎件数，不能再报工", icon: "none" });
    return;
  }
  const key = bundlePartKey(part);
  const selected = (bundlePartSelections[bundle.bundle_id] || []).includes(key);
  toggleBundlePart(bundle, part, !selected);
}
function setAllBundleParts(bundle: BundleOption, checked: boolean) {
  /* 全选只勾选可报工部位；已报满本扎件数的部位置灰不可选 */
  bundlePartSelections[bundle.bundle_id] = checked ? bundlePartsForSelect(bundle).filter((p) => !partDisabled(bundle, p)).map(bundlePartKey) : [];
}
function taskUpstreamLimit(task: ScanTask): number {
  const remaining = Number(task.remaining_qty || 0);
  return task.has_previous
    ? Math.max(0, Math.min(remaining, Number(task.available_qty || 0) - Number(task.reported_qty || 0)))
    : remaining;
}
function reportBundleQty(task: ScanTask): number {
  return Number(task.bundle_reported_qty || 0);
}
/* 本工序本部位的已报量（后端 part_reported 按 bundle_part_id 分组，整件为 ""） */
function partReportedQty(row: any): number {
  const key = row?.part?.bundle_part_id || "";
  return Number((row?.part_reported as Record<string, number> | undefined)?.[key] || 0);
}
/* 行上限：上游可用限 与 本扎件数-该部位已报 取小（每个部位累计报工不得超过本扎件数） */
function rowLimit(row: any): number {
  const bundleQty = Number(ticket.value?.current_qty || 0);
  return Math.min(taskUpstreamLimit(row), Math.max(0, bundleQty - partReportedQty(row)));
}
function defaultGoodQty(row: any): number {
  const limit = rowLimit(row);
  return limit > 0 ? limit : 0;
}
function rowState(row: any) {
  const key = row.row_key || `${row.task_id}:whole`;
  if (!createRows[key]) {
    createRows[key] = { good: defaultGoodQty(row), defect: 0, remark: "", saving: false };
  }
  return createRows[key];
}
/* 与网页端一致：本工序整组快捷操作（在每组第一行显示"合格数清0 / 合格数填满"） */
function isFirstRowOfTask(row: any): boolean {
  const list = reportRowsList.value;
  const idx = list.findIndex((item) => item.row_key === row.row_key);
  return idx >= 0 && (idx === 0 || list[idx - 1].task_id !== row.task_id);
}
function fillTaskGood(taskId: string, mode: "clear" | "fill") {
  for (const r of reportRowsList.value) {
    if (r.task_id !== taskId) continue;
    if (r.previous_ready === false || r.in_process_scope === false) continue;
    const row = rowState(r);
    if (mode === "clear") {
      row.good = 0;
    } else {
      row.good = defaultGoodQty(r);
      row.defect = 0;
    }
  }
}
function rowDisabled(row: any): boolean {
  return row.previous_ready === false || row.in_process_scope === false || ticket.value?.can_report === false;
}
const selectedEmployeeName = computed(
  () => employees.value.find((item) => item.id === selectedEmployeeId.value)?.name || ""
);
const supportsDispatch = computed(() => ticket.value?.report_mode === "A");
const canDispatch = computed(() => supportsDispatch.value && !!ticket.value?.can_assign);
const assignableQty = computed(() => {
  if (!ticket.value || !selectedTask.value) return 0;
  return Math.max(
    0,
    Math.min(
      selectedTask.value.remaining_qty,
      ticket.value.current_qty - selectedTask.value.assigned_qty
    )
  );
});

/* App 端扫码改为独立 nvue 页面（pages/report/scan-camera），
 * 使用原生 <barcode> 组件（与 uni.scanCode 同引擎），支持 2 秒聚焦与多码点选；
 * 结果经本地存储回传（nvue 与 vue 页面 JS 上下文不同，storage 最稳）。 */
const REPORT_SCAN_RESULT_KEY = "clothp_report_scan_result";

function openScanCamera() {
  uni.navigateTo({ url: "/pages/report/scan-camera" });
}

function goScanTest() {
  uni.navigateTo({ url: "/pages/report/scan-test" });
}

function scanCode() {
  // #ifdef H5
  uni.showToast({ title: "H5 请用下方手动输入", icon: "none" });
  // #endif
  // #ifdef APP-PLUS
  openScanCamera();
  // #endif
  // #ifndef H5 || APP-PLUS
  uni.scanCode({
    success: (res) => resolve(res.result),
    fail: () => {},
  });
  // #endif
}

/* 重新扫码：清空当前扎上下文后直接重开扫码窗口，不再退回入口页手动点按钮 */
function rescan() {
  reset();
  // #ifdef APP-PLUS
  openScanCamera();
  // #endif
}

/* 从扫码页返回：有结果则取出并解析（无结果即用户取消，不动当前页面状态） */
onShow(() => {
  const code = uni.getStorageSync(REPORT_SCAN_RESULT_KEY);
  if (code) {
    uni.removeStorageSync(REPORT_SCAN_RESULT_KEY);
    void resolve(String(code));
  }
});

async function resolve(payload: string) {
  if (!payload) {
    uni.showToast({ title: "请输入扫码内容", icon: "none" });
    return;
  }
  try {
    const res = await request<TicketInfo>("/scan/resolve", {
      method: "POST",
      data: { payload },
    });
    applyTicket(res);
    manualCode.value = "";
  } catch {
    // 错误信息 request 层已 toast
  }
}

/* applyTicket 扫码解析与选款报工共用的扎上下文初始化 */
function applyTicket(res: TicketInfo) {
  const nextParts = res.parts || [];
  if (!pendingSelectedPartIDs.value.length) {
    const matchedPart = nextParts.find((part) => part.ticket_id === res.ticket_id);
    res.parts = matchedPart ? [matchedPart] : nextParts;
  }
  ticket.value = res;
  pendingSelectedPartIDs.value = [];
  selectedTaskId.value = "";
  selectedEmployeeId.value = "";
  mode.value = res.can_report || res.report_mode !== "A" || !res.can_assign ? "report" : "dispatch";
  dispatchQty.value = null;
  reportNotice.value = res.tasks?.length ? "" : "该扎没有可操作的工序（工序范围或拓扑限制）";
  for (const key of Object.keys(createRows)) delete createRows[key];
  const ready = (res.tasks || []).find((task: ScanTask) => task.previous_ready !== false && task.in_process_scope !== false);
  if (ready) {
    selectedTaskId.value = ready.task_id;
    dispatchQty.value = assignableQty.value > 0 ? assignableQty.value : null;
  }
}

/* 选款报工：款号 → 订单 → 扎号 → 工序 */
async function searchStyles() {
  if (!styleKeyword.value) {
    uni.showToast({ title: "请输入款号或产品名称", icon: "none" });
    return;
  }
  optionsLoading.value = true;
  try {
    const res = await request<{ items: { product_id: string; product_code: string; product_name: string }[] }>(
      `/report-options/styles?keyword=${encodeURIComponent(styleKeyword.value)}`
    );
    styles.value = res.items || [];
    styleSearched.value = true;
  } catch {
    // 错误信息 request 层已 toast
  } finally {
    optionsLoading.value = false;
  }
}

async function selectStyle(style: { product_id: string; product_code: string; product_name: string }) {
  selectedStyle.value = style;
  orders.value = [];
  orderLoaded.value = false;
  try {
    const res = await request<{ items: any[] }>(`/report-options/orders?product_id=${style.product_id}`);
    orders.value = res.items || [];
    orderLoaded.value = true;
    /* 只有一个订单时省略选订单步骤，直接进入选扎号 */
    if (orders.value.length === 1) await selectOrder(orders.value[0]);
  } catch {
    selectedStyle.value = null;
  } finally {
    orderLoaded.value = true;
  }
}

async function selectOrder(order: any) {
  selectedOrder.value = order;
  bundles.value = [];
  bundleLoaded.value = false;
  try {
    const res = await request<{ items: BundleOption[] }>(`/report-options/bundles?work_order_id=${order.work_order_id}`);
    bundles.value = res.items || [];
    bundles.value.forEach((bundle) => { bundlePartSelections[bundle.bundle_id] = []; });
  } catch {
    selectedOrder.value = null;
  } finally {
    bundleLoaded.value = true;
  }
}

async function selectBundle(bundle: BundleOption) {
  const selectedKeys = bundlePartSelections[bundle.bundle_id] || [];
  if (!selectedKeys.length) {
    uni.showToast({ title: `请先勾选扎号 ${bundle.bundle_no} 的部位`, icon: "none" });
    return;
  }
  pendingSelectedPartIDs.value = selectedKeys;
  try {
    const res = await request<TicketInfo>(`/report-options/bundle-tasks?bundle_id=${bundle.bundle_id}`);
    const allParts = res.parts || [];
    let selectedParts = allParts.filter((part) => selectedKeys.includes(bundlePartKey(part)));
    if (!selectedParts.length && allParts.length) selectedParts = [allParts[0]];
    res.parts = selectedParts;
    applyTicket(res);
  } catch {
    // 错误信息 request 层已 toast
  }
}

function backToStyles() {
  selectedStyle.value = null;
  orders.value = [];
}

function backToOrders() {
  selectedOrder.value = null;
  bundles.value = [];
}

function selectTask(task: any) {
  if (task?.in_process_scope === false) {
    uni.showToast({ title: "该工序不在您的工序范围内", icon: "none" });
    return;
  }
  if (!task?.previous_ready) {
    uni.showToast({ title: "前道工序尚未报工，不能选择该工序", icon: "none" });
    return;
  }
  selectedTaskId.value = task.task_id;
  dispatchQty.value = assignableQty.value > 0 ? assignableQty.value : null;
}

function onEmployeeChange(event: { detail: { value: number | string } }) {
  const index = Number(event.detail.value);
  selectedEmployeeId.value = employees.value[index]?.id || "";
}

async function submitReport(rowData: any) {
  if (!ticket.value) return;
  if (rowData.in_process_scope === false) {
    uni.showToast({ title: "该工序不在您的工序范围内", icon: "none" });
    return;
  }
  if (rowData.previous_ready === false) {
    uni.showToast({ title: "前道工序尚未报工，不能报该工序", icon: "none" });
    return;
  }
  if (ticket.value.can_report === false) {
    uni.showToast({ title: "当前账号无报工权限", icon: "none" });
    return;
  }
  const row = rowState(rowData);
  const good = Number(row.good || 0);
  const defect = Number(row.defect || 0);
  if (good <= 0 && defect <= 0) {
    uni.showToast({ title: "请填写报工数量", icon: "none" });
    return;
  }
  const limit = rowLimit(rowData);
  if (good + defect > limit) {
    uni.showToast({ title: `${rowData.process_name} / ${rowData.part?.part_name || "整件"} 最多可报 ${limit} 件（本扎剩余与上游可用取小）`, icon: "none" });
    return;
  }
  /* 流转到下一步（生成审核待办）：弹窗确认 */
  const confirmRes = await new Promise<boolean>((resolve) => {
    uni.showModal({
      title: "提交报工",
      content: `确认提交 ${rowData.process_name} / ${rowData.part?.part_name || "整件"} 报工？\n合格 ${good} 件${defect > 0 ? `，次品 ${defect} 件` : ""}；提交后将提醒审核报工节点处理。`,
      success: (r) => resolve(!!r.confirm),
    });
  });
  if (!confirmRes) return;
  row.saving = true;
  reportNotice.value = "";
  try {
    const res = await request<{ next_steps?: { name: string; menu_path?: string }[]; review_status?: string }>("/work-reports", {
      method: "POST",
      idempotency: true,
      data: {
        task_id: rowData.task_id,
        bundle_id: ticket.value.bundle_id,
        bundle_part_id: rowData.part?.bundle_part_id || undefined,
        ticket_id: rowData.part?.ticket_id || undefined,
        good_qty: good,
        defect_qty: defect,
        report_kind: "normal",
        occurred_at: Date.now() * 1000,
        remark: row.remark || null,
      },
    });
    const task = tasks.value.find((item) => item.task_id === rowData.task_id);
    if (task) {
      task.bundle_reported_qty = reportBundleQty(task) + good + defect;
      task.reported_qty = Number(task.reported_qty || 0) + good + defect;
      const partKey = rowData.part?.bundle_part_id || "";
      if (!task.part_reported) task.part_reported = {};
      task.part_reported[partKey] = Number((task.part_reported as Record<string, number>)[partKey] || 0) + good + defect;
    }
    row.good = defaultGoodQty(rowData);
    row.defect = 0;
    row.remark = "";
    /* 下一节点待办人员（按节点分组）：报工成功后展示"审核报工（张三、李四）" */
    let nextSummary = "";
    try {
      const groups = await request<{ items: { name: string; persons: string[] }[] }>(
        "/workflow-next-steps?trigger_event=work_report.created",
        { silent: true }
      );
      nextSummary = (groups.items || [])
        .map((g) => `${g.name}${g.persons?.length ? `（${g.persons.join("、")}）` : ""}`)
        .join("；");
    } catch {
      nextSummary = (res?.next_steps || []).map((step) => step.name).filter(Boolean).join("、");
    }
    reportNotice.value = `${rowData.process_name} / ${rowData.part?.part_name || "整件"} 报工成功${res?.review_status === "pending" ? "，等待审核" : ""}${nextSummary ? `；下一节点待办：${nextSummary}` : ""}`;
    uni.showToast({ title: `${rowData.process_name} 报工成功`, icon: "success" });
  } catch {
    // 失败保留输入，便于修改后重试
  } finally {
    row.saving = false;
  }
}

async function submitDispatch() {
  if (!canDispatch.value) {
    uni.showToast({ title: "当前账号无派工权限或工单不支持扎级派工", icon: "none" });
    return;
  }
  if (!selectedTask.value) return;
  if (!selectedEmployeeId.value) {
    uni.showToast({ title: "请选择派工员工", icon: "none" });
    return;
  }
  const qty = Number(dispatchQty.value || 0);
  if (qty <= 0) {
    uni.showToast({ title: "请填写派工数量", icon: "none" });
    return;
  }
  if (qty > assignableQty.value) {
    uni.showToast({ title: `派工数量不能超过 ${assignableQty.value}`, icon: "none" });
    return;
  }
  submitting.value = true;
  try {
    await request(`/production-tasks/${selectedTask.value.task_id}/bundle-assignments`, {
      method: "POST",
      data: {
        version: selectedTask.value.version,
        items: [
          {
            bundle_id: ticket.value!.bundle_id,
            employee_id: selectedEmployeeId.value,
            planned_qty: qty,
          },
        ],
      },
    });
    uni.showToast({ title: "派工成功", icon: "success" });
    await resolve(ticket.value!.ticket_id);
  } catch {
    // 错误信息 request 层已 toast
  } finally {
    submitting.value = false;
  }
}

function reset() {
  ticket.value = null;
  selectedTaskId.value = "";
  selectedEmployeeId.value = "";
  dispatchQty.value = null;
  manualCode.value = "";
  reportNotice.value = "";
  pendingSelectedPartIDs.value = [];
  for (const key of Object.keys(createRows)) delete createRows[key];
  for (const key of Object.keys(bundlePartSelections)) delete bundlePartSelections[key];
  selectedStyle.value = null;
  orders.value = [];
  selectedOrder.value = null;
  bundles.value = [];
}
</script>

<style scoped>
.page {
  min-height: 100vh;
  background: #f5f7fa;
  padding: 32rpx;
  box-sizing: border-box;
}
.scan-area {
  padding: 80rpx 0;
}
.entry-tabs {
  margin-bottom: 24rpx;
}
.option {
  display: flex;
  flex-direction: column;
  padding: 22rpx 24rpx;
  border: 1px solid #e2e8f0;
  border-radius: 12rpx;
  margin-bottom: 16rpx;
  font-size: 28rpx;
  color: #2d3748;
}
.option:active {
  border-color: #2b6cb0;
  background: #ebf4ff;
}
.option-sub {
  color: #718096;
  font-size: 22rpx;
  margin-top: 4rpx;
}
.bundle-card {
  padding: 20rpx;
  margin-top: 16rpx;
  border: 1px solid #e2e8f0;
  border-radius: 16rpx;
  background: #fff;
  box-shadow: 0 4rpx 16rpx rgba(15, 23, 42, .04);
}
.bundle-title { font-size: 30rpx; font-weight: 600; color: #1e293b; }
.bundle-badge { padding: 4rpx 12rpx; border-radius: 999rpx; background: #e0f2fe; color: #0369a1; font-size: 22rpx; }
.bundle-badge.done { background: #dcfce7; color: #166534; }
.part-tools { display: flex; gap: 20rpx; margin-top: 12rpx; }
.mini-link { color: #2563eb; font-size: 24rpx; }
.part-list { display: flex; flex-direction: column; gap: 12rpx; margin-top: 10rpx; }
.part-row { display: flex; justify-content: space-between; align-items: center; padding: 18rpx 24rpx; border: 1rpx solid #e2e8f0; border-radius: 12rpx; background: #fff; }
.part-row.active { border-color: #2b6cb0; background: #ebf4ff; }
.part-row.disabled { opacity: .5; background: #f1f5f9; }
.part-row-name { font-size: 28rpx; color: #2d3748; }
.part-row.active .part-row-name { color: #2b6cb0; font-weight: 600; }
.part-row-qty { font-size: 24rpx; color: #718096; }
.scan-btn {
  background: #16a34a;
  color: #fff;
  font-size: 36rpx;
  border-radius: 16rpx;
  padding: 24rpx 0;
}
.manual {
  display: flex;
  gap: 16rpx;
  margin-top: 32rpx;
  align-items: center;
}
.manual input {
  flex: 1;
  background: #fff;
  border-radius: 12rpx;
  padding: 16rpx 24rpx;
}
.hint {
  color: #718096;
  font-size: 24rpx;
  line-height: 1.6;
  margin-top: 20rpx;
}
.test-link {
  color: #16a34a;
}
.hint.warn { color: #c05621; }
.card {
  background: #fff;
  border-radius: 16rpx;
  padding: 28rpx 32rpx;
  margin-bottom: 24rpx;
}
.card-title {
  font-size: 28rpx;
  font-weight: 600;
  color: #2d3748;
  display: block;
  margin-bottom: 16rpx;
}
.row {
  display: flex;
  padding: 10rpx 0;
  font-size: 28rpx;
}
.between {
  justify-content: space-between;
  border-bottom: 1px solid #edf2f7;
  padding-bottom: 16rpx;
  margin-bottom: 8rpx;
}
.wo {
  font-size: 32rpx;
  font-weight: 700;
  color: #2b6cb0;
}
.mode {
  font-size: 24rpx;
  color: #718096;
  border: 1px solid #cbd5e0;
  border-radius: 8rpx;
  padding: 2rpx 12rpx;
}
.label {
  color: #718096;
  width: 160rpx;
}
.value {
  color: #2d3748;
  flex: 1;
}
.tabs {
  display: flex;
  gap: 12rpx;
  background: #f2f4f7;
  border-radius: 12rpx;
  padding: 6rpx;
  margin-bottom: 24rpx;
}
.tab {
  flex: 1;
  text-align: center;
  padding: 14rpx 0;
  border-radius: 10rpx;
  color: #475467;
  font-size: 28rpx;
}
.tab.active {
  background: #fff;
  color: #2b6cb0;
  font-weight: 600;
}
.process {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 22rpx 24rpx;
  border: 1px solid #e2e8f0;
  border-radius: 12rpx;
  margin-bottom: 16rpx;
  font-size: 28rpx;
  color: #2d3748;
}
.process.active {
  border-color: #2b6cb0;
  background: #ebf4ff;
}
.process.locked { opacity: 0.55; }
.process-lock { color: #c05621; font-size: 22rpx; margin-top: 4rpx; }
.process-main {
  display: flex;
  flex-direction: column;
}
.process-sub {
  color: #718096;
  font-size: 22rpx;
  margin-top: 4rpx;
}
.process-sub .bundle-reported-num { color: #2b6cb0; font-weight: 700; }
.task-tools { display: flex; gap: 20rpx; }
.tool-link { color: #2b6cb0; font-size: 22rpx; padding: 4rpx 10rpx; border: 1rpx solid #bfdbfe; border-radius: 8rpx; background: #eff6ff; }
.input-wrap { position: relative; }
.input-wrap input { padding-right: 44rpx; }
.clear-icon { position: absolute; right: 6rpx; top: 50%; transform: translateY(-50%); color: #94a3b8; font-size: 24rpx; padding: 2rpx 10rpx; }
.check {
  color: #2b6cb0;
  font-weight: 700;
}
.qty-row {
  display: flex;
  align-items: center;
  margin-bottom: 20rpx;
}
.qty-row input {
  flex: 1;
  border: 1px solid #e2e8f0;
  border-radius: 12rpx;
  padding: 14rpx 24rpx;
  text-align: right;
}
.picker {
  flex: 1;
}
.picker-value {
  border: 1px solid #e2e8f0;
  border-radius: 12rpx;
  padding: 14rpx 24rpx;
  color: #2d3748;
}
.submit {
  background: #2b6cb0;
  color: #fff;
  border-radius: 12rpx;
  margin-top: 12rpx;
}
.submit[disabled] {
  opacity: 0.6;
}
.reset {
  background: #fff;
  color: #718096;
  border-radius: 12rpx;
  margin-top: 16rpx;
  font-size: 28rpx;
}
.reset.small {
  margin-top: 20rpx;
  font-size: 24rpx;
  padding: 8rpx 0;
}
.notice {
  background: #eff6ff;
  color: #1d4ed8;
  border-radius: 12rpx;
  padding: 16rpx 20rpx;
  font-size: 24rpx;
  line-height: 1.5;
  margin-bottom: 16rpx;
}
.report-head {
  display: grid;
  grid-template-columns: 0.8fr 0.9fr 0.9fr 1.2fr 0.8fr;
  gap: 12rpx;
  padding: 0 4rpx 12rpx;
  font-size: 22rpx;
  color: #94a3b8;
}
.report-head text:first-child { display: none; }
.report-row {
  display: grid;
  grid-template-columns: 0.8fr 0.9fr 0.9fr 1.2fr 0.8fr;
  gap: 16rpx 12rpx;
  padding: 20rpx;
  margin-bottom: 16rpx;
  border: 1px solid #e2e8f0;
  border-radius: 14rpx;
  background: #fff;
}
.report-row.locked { opacity: 0.6; }
.report-process {
  grid-column: 1 / -1;
  display: flex;
  flex-direction: column;
}
.process-name {
  font-size: 28rpx;
  font-weight: 600;
  color: #2d3748;
}
.report-field {
  display: flex;
  flex-direction: column;
  gap: 8rpx;
  min-width: 0;
}
.field-cap {
  font-size: 22rpx;
  color: #94a3b8;
}
.part-chip { display: inline-flex; align-items: center; min-height: 64rpx; padding: 8rpx 14rpx; border-radius: 999rpx; background: #eff6ff; color: #1d4ed8; font-size: 24rpx; box-sizing: border-box; }
.part-reported { color: #9ca3af; font-size: 24rpx; }
.report-field input {
  width: 100%;
  box-sizing: border-box;
  border: 1px solid #e2e8f0;
  border-radius: 10rpx;
  padding: 12rpx 14rpx;
  font-size: 26rpx;
  min-height: 64rpx;
  background: #fff;
}
.report-field.action button {
  width: 100%;
  height: 64rpx;
  line-height: 64rpx;
  font-size: 24rpx;
  padding: 0;
  margin: 0;
  border-radius: 10rpx;
}
.dispatch-form {
  margin-top: 24rpx;
  padding-top: 24rpx;
  border-top: 1px solid #edf2f7;
}
</style>
