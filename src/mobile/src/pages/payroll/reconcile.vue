<template>
  <BrandNavBar title="工资对账" />
  <view class="page">
    <!-- 查询条件：账期或任意日期区间 + 维度 + 员工 -->
    <view class="card">
      <view class="chips" style="margin-bottom: 16rpx">
        <view class="chip" :class="{ on: mode === 'period' }" @click="switchMode('period')">按账期</view>
        <view class="chip" :class="{ on: mode === 'range' }" @click="switchMode('range')">按日期区间</view>
      </view>
      <view class="row gap8" style="margin-bottom: 16rpx">
        <view class="grow" v-if="mode === 'period'">
          <picker mode="date" fields="month" :value="period" @change="period = $event.detail.value">
            <view class="picker-box">账期 {{ period }}</view>
          </picker>
        </view>
        <template v-else>
          <view class="grow">
            <picker mode="date" :value="startDate" @change="startDate = $event.detail.value">
              <view class="picker-box">{{ startDate || "开始日期" }}</view>
            </picker>
          </view>
          <view class="grow">
            <picker mode="date" :value="endDate" @change="endDate = $event.detail.value">
              <view class="picker-box">{{ endDate || "结束日期" }}</view>
            </picker>
          </view>
        </template>
      </view>
      <view class="row gap8" style="margin-bottom: 20rpx">
        <view class="grow">
          <picker :range="dimensionLabels" :value="dimensionIndex" @change="dimensionIndex = Number($event.detail.value)">
            <view class="picker-box">{{ dimensionLabels[dimensionIndex] }}</view>
          </picker>
        </view>
        <view class="grow">
          <picker :range="employeeLabels" :value="employeeIndex" @change="employeeIndex = Number($event.detail.value)">
            <view class="picker-box">{{ employeeLabels[employeeIndex] }}</view>
          </picker>
        </view>
      </view>
      <button class="btn btn-solid btn-block" :disabled="loading" @click="query">{{ loading ? "查询中…" : "查询" }}</button>
    </view>

    <view v-if="error" class="error-text">{{ error }}</view>

    <template v-if="data">
      <!-- 勾稽 KPI -->
      <view class="kpi-grid">
        <view class="kpi">
          <text class="kpi-label">计件流水合计</text>
          <text class="kpi-value">{{ $money(data.summary.piecework_amount) }}</text>
        </view>
        <view class="kpi">
          <text class="kpi-label">工资单计件项</text>
          <text class="kpi-value">{{ $money(data.summary.sheet_piecework_amount) }}</text>
        </view>
        <view class="kpi">
          <text class="kpi-label">差额</text>
          <text class="kpi-value" :class="{ warn: Number(data.summary.difference) !== 0 }">{{ $money(data.summary.difference) }}</text>
        </view>
        <view class="kpi">
          <text class="kpi-label">应发</text>
          <text class="kpi-value">{{ $money(data.summary.gross_amount) }}</text>
        </view>
        <view class="kpi">
          <text class="kpi-label">实发</text>
          <text class="kpi-value">{{ $money(data.summary.net_amount) }}</text>
        </view>
        <view class="kpi">
          <text class="kpi-label">{{ data.mode.range ? "区间发放" : "已发 / 有效付款" }}</text>
          <text class="kpi-value">{{ $money(data.summary.paid_amount) }} / {{ $money(data.summary.effective_paid_amount) }}</text>
        </view>
        <view class="kpi">
          <text class="kpi-label">{{ data.mode.range ? "累计未发" : "未发" }}</text>
          <text class="kpi-value" :class="{ warn: Number(data.summary.outstanding_amount) > 0 }">{{ $money(data.summary.outstanding_amount) }}</text>
        </view>
        <view class="kpi">
          <text class="kpi-label">付款冲正</text>
          <text class="kpi-value">{{ $money(data.summary.payment_reversal_amount) }}</text>
        </view>
        <template v-if="data.mode.range">
          <view class="kpi">
            <text class="kpi-label">累计计件</text>
            <text class="kpi-value">{{ $money(data.summary.cumulative_earned_amount) }}</text>
          </view>
          <view class="kpi">
            <text class="kpi-label">累计付款</text>
            <text class="kpi-value">{{ $money(data.summary.cumulative_paid_amount) }}</text>
          </view>
        </template>
      </view>

      <view class="card" @click="showFormula = !showFormula">
        <view class="row between">
          <text class="muted">勾稽口径</text>
          <text class="muted">{{ showFormula ? "收起 ▲" : "展开 ▼" }}</text>
        </view>
        <view v-if="showFormula" class="col" style="margin-top: 12rpx; gap: 8rpx">
          <text class="muted">{{ data.summary.formula.piecework }}</text>
          <text class="muted">{{ data.summary.formula.gross_amount }}</text>
          <text class="muted">{{ data.summary.formula.net_amount }}</text>
          <text class="muted">{{ data.summary.formula.outstanding }}</text>
        </view>
      </view>

      <view class="chips">
        <view class="chip" :class="{ on: activeTab === 'tree' }" @click="activeTab = 'tree'">分组明细账</view>
        <view class="chip" :class="{ on: activeTab === 'lines' }" @click="activeTab = 'lines'">计件明细 {{ data.lines_total }}</view>
        <view class="chip" :class="{ on: activeTab === 'groups' }" @click="activeTab = 'groups'">维度汇总</view>
      </view>

      <!-- 分组明细账：员工 → 产品 → 订单 → 裁床/扎 → 工序（顺序可在分组设置里调整） -->
      <template v-if="activeTab === 'tree'">
        <view class="row between" style="margin-bottom: 12rpx">
          <text class="muted" style="flex: 1; margin-right: 12rpx">层次：{{ levelPathText }}</text>
          <button class="link-btn" @click="openGroupSheet">⚙ 分组设置</button>
        </view>
        <view v-if="!treeRows.length" class="empty">该条件下没有计件流水</view>
        <view v-for="n in treeRows" :key="n.path" class="card tree-row" :style="{ marginLeft: n.depth * 18 + 'rpx' }">
          <view class="row between" @click="n.hasChildren ? toggleGroup(n.path) : undefined">
            <view class="col grow">
              <view class="row gap8">
                <text v-if="n.hasChildren" class="tree-toggle">{{ n.isCollapsed ? "▸" : "▾" }}</text>
                <text class="title" style="font-size: 26rpx">{{ n.label || "未归属" }}</text>
                <text class="tag tag-gray">{{ levelText(n) }}</text>
              </view>
              <text class="muted">
                计件 {{ n.piecework_qty }} · 合格 {{ n.good_qty }}<text v-if="n.report_date"> · 报工 {{ n.report_date }}</text><text v-if="n.inspection_date"> · 总检 {{ n.inspection_date }}</text><text v-if="n.unit_price"> · 单价 {{ $money(n.unit_price) }}</text>
              </text>
            </view>
            <text class="amount" style="font-size: 28rpx">{{ $money(n.amount) }}</text>
          </view>
        </view>
      </template>

      <!-- 计件明细（分页） -->
      <template v-else-if="activeTab === 'lines'">
        <view v-if="!data.lines.length" class="empty">当前页没有计件明细</view>
        <view v-for="l in data.lines" :key="l.entry_id" class="card">
          <view class="row between">
            <text class="name">{{ l.employee_name }}</text>
            <text class="tag" :class="settlementCls(l.settlement_status)">{{ l.settlement_status }}</text>
          </view>
          <text class="muted">{{ l.process_name || "—" }} · {{ l.product_name || l.product_code || "—" }}{{ l.order_no ? " · " + l.order_no : "" }}</text>
          <text class="muted">{{ l.cutting_no || "未归属" }}/{{ l.bed_no || "—" }} · 扎 {{ l.bundle_no || "—" }} · {{ l.occurred_at ? fmtDate(l.occurred_at) : "—" }}</text>
          <view class="row between" style="margin-top: 8rpx">
            <text class="muted">{{ entryKindText(l.entry_kind) }} · 计件 {{ l.piecework_qty }} · 完成 {{ l.completed_qty }}</text>
            <text class="amount">{{ $money(l.amount) }}</text>
          </view>
          <text class="muted">单价 {{ $money(l.unit_price) }}<text v-if="Number(l.coefficient) !== 1"> · 系数 {{ l.coefficient }}</text> · 账期 {{ l.payroll_period }}</text>
        </view>
        <view class="pager">
          <button class="btn btn-outline btn-sm" :disabled="data.page <= 1 || paging" @click="goPage(data.page - 1)">上一页</button>
          <text class="muted">{{ data.page }} / {{ totalPages }} 页 · 共 {{ data.lines_total }} 条</text>
          <button class="btn btn-outline btn-sm" :disabled="data.page >= totalPages || paging" @click="goPage(data.page + 1)">下一页</button>
        </view>
      </template>

      <!-- 维度汇总：按账期/款号/订单/工单/裁床单分组 -->
      <template v-else>
        <view v-if="!data.groups.length" class="empty">该条件下没有分组数据</view>
        <view v-for="g in data.groups" :key="g.key" class="card">
          <view class="row between">
            <text class="title" style="font-size: 28rpx">{{ g.label || "未归属" }}</text>
            <text class="amount">{{ $money(g.amount) }}</text>
          </view>
          <text class="muted">{{ g.employee_count }} 人 · 计件 {{ g.piecework_qty }} · 完成 {{ g.completed_qty }} · 合格 {{ g.good_qty }} · 次品 {{ g.defect_qty }}</text>
        </view>
      </template>
    </template>

    <view v-else-if="!loading && !error" class="empty">选择条件后点击查询</view>

    <!-- 分组设置：调整分组明细账的层次顺序 -->
    <view v-if="groupSheet" class="sheet-mask" @click="closeGroupSheet">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 16rpx">分组设置</view>
        <text class="muted" style="display: block; margin-bottom: 20rpx">调整分组层次顺序（建议保持由粗到细：员工 → 产品 → 订单 → 裁床/扎 → 工序），保存后按新顺序展示分组明细账。</text>
        <view v-for="(lv, i) in levels" :key="lv" class="level-row">
          <text class="level-index">{{ i + 1 }}</text>
          <view class="col grow">
            <text class="level-name">{{ levelLabels[lv] || levelShort[lv] || lv }}</text>
            <text class="muted">{{ levelShort[lv] || lv }}</text>
          </view>
          <button class="btn btn-outline btn-sm" :disabled="i === 0" @click="moveLevel(i, -1)">上移</button>
          <button class="btn btn-outline btn-sm" :disabled="i === levels.length - 1" @click="moveLevel(i, 1)">下移</button>
        </view>
        <view v-if="groupError" class="error-text">{{ groupError }}</view>
        <view class="row gap8" style="margin-top: 16rpx">
          <button class="btn btn-outline grow" :disabled="savingLevels" @click="resetLevels">恢复默认</button>
          <button class="btn btn-solid grow" :disabled="savingLevels" @click="saveLevels">{{ savingLevels ? "保存中…" : "保存" }}</button>
        </view>
      </view>
    </view>
  </view>
</template>

<script setup lang="ts">
import { computed, ref } from "vue";
import { onLoad } from "@dcloudio/uni-app";
import { request } from "../../utils/request";
import { fmtDate } from "../../utils/format";

interface ReconcileSummary {
  piecework_amount: string; sheet_piecework_amount: string; difference: string;
  gross_amount: string; net_amount: string; sheet_paid_amount: string; paid_amount: string;
  effective_paid_amount: string; outstanding_amount: string; payment_reversal_amount: string;
  cumulative_earned_amount?: string; cumulative_paid_amount?: string;
  formula: Record<string, string>;
}
interface ReconcileGroup {
  key: string; label: string; employee_count: number;
  piecework_qty: number; completed_qty: number; good_qty: number; defect_qty: number; amount: string;
}
interface ReconcileNode {
  key: string; label: string; level: string; level_label: string;
  piecework_qty: number; good_qty: number; amount: string;
  report_date?: string; inspection_date?: string; unit_price?: string;
  children?: ReconcileNode[];
}
interface ReconcileLine {
  entry_id: string; report_id: string; entry_kind: string; settlement_status: string;
  employee_id: string; employee_name: string; process_name: string;
  completed_qty: number; good_qty: number; defect_qty: number;
  piecework_qty: number; unit_price: string; coefficient: string; amount: string;
  occurred_at: number; reviewed_at: number; payroll_period: string; created_at: number;
  product_code: string; product_name: string; order_no: string;
  bundle_no: string; bed_no: string; cutting_no: string; inspection_date: number;
  sheet_id: string; sheet_status: string;
}
interface ReconcileResponse {
  mode: { range: boolean; period: string; start_date: string; end_date: string };
  dimension: string; employee_id: string; levels: string[];
  tree: ReconcileNode[]; summary: ReconcileSummary; groups: ReconcileGroup[];
  lines_total: number; page: number; page_size: number; lines: ReconcileLine[];
}

const dimensions = [
  { value: "month", label: "按账期" },
  { value: "product", label: "按款号" },
  { value: "project", label: "按订单/项目" },
  { value: "work_order", label: "按工单" },
  { value: "cutting_bed", label: "按裁床单/床次" },
];
const dimensionLabels = dimensions.map((d) => d.label);
const dimensionIndex = ref(0);

const mode = ref<"period" | "range">("period");
const period = ref(currentMonth());
const startDate = ref("");
const endDate = ref("");

const employees = ref<{ id: string; name: string }[]>([]);
const employeeLabels = computed(() => ["全部员工", ...employees.value.map((e) => e.name)]);
const employeeIndex = ref(0);

const data = ref<ReconcileResponse | null>(null);
const page = ref(1);
const loading = ref(false);
const paging = ref(false);
const error = ref("");
const activeTab = ref<"tree" | "lines" | "groups">("tree");
const showFormula = ref(false);
const collapsed = ref<Record<string, boolean>>({});

/* 分组层次顺序：与网页同一份用户偏好（/payroll-reconciliation/group-prefs） */
const DEFAULT_LEVELS = ["employee", "product", "order", "cutting_bundle", "process"];
/* 分组层次简称（后端完整标签过长，手机端只显示层次名） */
const levelShort: Record<string, string> = { employee: "员工", product: "产品", order: "订单", cutting_bundle: "裁床/扎", process: "工序" };
const levels = ref<string[]>([...DEFAULT_LEVELS]);
const levelLabels = ref<Record<string, string>>({});
const availableLevels = ref<string[]>([]);
const groupSheet = ref(false);
const savedLevels = ref<string[]>([]);
const savingLevels = ref(false);
const groupError = ref("");
const levelPathText = computed(() => levels.value.map((lv) => levelShort[lv] || levelLabels.value[lv] || lv).join(" › "));

const totalPages = computed(() => Math.max(1, Math.ceil(Number(data.value?.lines_total || 0) / Number(data.value?.page_size || 50))));

/* 分组树拍平：折叠状态按节点路径保存（同层同名节点用父路径区分） */
const treeRows = computed(() => {
  const out: (ReconcileNode & { path: string; depth: number; hasChildren: boolean; isCollapsed: boolean })[] = [];
  const walk = (nodes: ReconcileNode[], parentPath: string, depth: number) => {
    for (const node of nodes || []) {
      const path = parentPath ? `${parentPath}\u0000${node.key}` : String(node.key);
      const hasChildren = !!(node.children && node.children.length);
      const isCollapsed = !!collapsed.value[path];
      out.push({ ...node, path, depth, hasChildren, isCollapsed });
      if (hasChildren && !isCollapsed) walk(node.children || [], path, depth + 1);
    }
  };
  walk(data.value?.tree || [], "", 0);
  return out;
});

function currentMonth(): string {
  const d = new Date();
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}`;
}
function today(): string {
  const d = new Date();
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

function switchMode(value: "period" | "range") {
  mode.value = value;
  /* 切到区间模式时给默认区间（本月 1 日至今天），避免空日期退回账期口径 */
  if (value === "range" && (!startDate.value || !endDate.value)) {
    startDate.value = `${period.value}-01`;
    endDate.value = today();
  }
}

function toggleGroup(path: string) {
  collapsed.value[path] = !collapsed.value[path];
}

function settlementCls(status: string) {
  if (status === "已付") return "tag-green";
  if (status === "部分支付") return "tag-orange";
  if (status === "冲红") return "tag-red";
  if (status === "已入单") return "tag-blue";
  return "tag-gray";
}
/* 分组层次简称（后端完整标签过长，手机端只显示层次名） */
function levelText(node: ReconcileNode) {
  return levelShort[node.level] || node.level_label;
}
function entryKindText(kind: string) {
  if (kind === "confirmed") return "确认计件";
  if (kind === "reversal") return "冲销";
  return kind || "—";
}

/* 查询参数：区间模式下必须同时有起止日期，否则回退到账期 */
function filterParams(): Record<string, string> {
  const params: Record<string, string> = { dimension: dimensions[dimensionIndex.value].value };
  if (mode.value === "range" && startDate.value && endDate.value) {
    params.start_date = startDate.value;
    params.end_date = endDate.value;
  } else {
    params.period = period.value;
  }
  const employee = employees.value[employeeIndex.value - 1];
  if (employee) params.employee_id = employee.id;
  if (levels.value.length) params.group_levels = levels.value.join(",");
  return params;
}

async function load(quiet = false) {
  if (quiet) paging.value = true; else loading.value = true;
  error.value = "";
  try {
    const res = await request<ReconcileResponse>("/payroll-reconciliation", {
      data: { ...filterParams(), page: String(page.value), page_size: "50" },
      silent: true,
    });
    data.value = res;
    page.value = Number(res.page || 1);
    if (!quiet) collapsed.value = {};
  } catch (e) {
    error.value = (e as Error).message || "查询失败";
    if (!quiet) data.value = null;
  } finally {
    loading.value = false;
    paging.value = false;
  }
}

function query() {
  page.value = 1;
  void load();
}
function goPage(target: number) {
  if (!data.value) return;
  page.value = Math.min(Math.max(1, target), totalPages.value);
  void load(true);
}

async function loadEmployees() {
  try {
    const res = await request<{ items: { id: string; name: string }[] }>("/employees", { silent: true });
    employees.value = res.items || [];
  } catch {
    employees.value = [];
  }
}

/* 读取本用户的分组层次偏好（与网页共用），失败时沿用默认顺序 */
async function loadPrefs() {
  try {
    const res = await request<{ levels: string[]; available: string[]; labels: Record<string, string> }>(
      "/payroll-reconciliation/group-prefs",
      { silent: true }
    );
    if (res.levels?.length) levels.value = res.levels;
    availableLevels.value = res.available || [];
    levelLabels.value = res.labels || {};
  } catch {
    /* 用默认层次 */
  }
}
function openGroupSheet() {
  groupError.value = "";
  savedLevels.value = [...levels.value];
  groupSheet.value = true;
}
/* 遮罩关闭视为取消：丢弃未保存的排序改动 */
function closeGroupSheet() {
  if (savedLevels.value.length) levels.value = [...savedLevels.value];
  groupSheet.value = false;
}
function moveLevel(index: number, delta: number) {
  const target = index + delta;
  if (index < 0 || target < 0 || target >= levels.value.length) return;
  const next = [...levels.value];
  const [item] = next.splice(index, 1);
  next.splice(target, 0, item);
  levels.value = next;
}
async function saveLevels() {
  savingLevels.value = true;
  groupError.value = "";
  try {
    const res = await request<{ levels: string[] }>("/payroll-reconciliation/group-prefs", {
      method: "POST",
      data: { levels: levels.value },
      silent: true,
      idempotency: true,
    });
    if (res.levels?.length) levels.value = res.levels;
    groupSheet.value = false;
    page.value = 1;
    await load();
  } catch (e) {
    groupError.value = (e as Error).message || "保存失败";
  } finally {
    savingLevels.value = false;
  }
}
function resetLevels() {
  levels.value = availableLevels.value.length ? [...availableLevels.value] : [...DEFAULT_LEVELS];
  void saveLevels();
}

onLoad(async () => {
  void loadEmployees();
  await loadPrefs();
  void load();
});
</script>

<style scoped>
.page {
  min-height: 100vh;
  background: #f5f7fa;
  padding: 24rpx 32rpx;
  box-sizing: border-box;
}
.chips {
  display: flex;
  flex-wrap: wrap;
  gap: 12rpx;
  margin-bottom: 20rpx;
}
.chip {
  font-size: 26rpx;
  color: #64748b;
  background: #fff;
  border: 1px solid #e2e8f0;
  border-radius: 999rpx;
  padding: 10rpx 24rpx;
}
.chip.on {
  background: #2563eb;
  color: #fff;
  border-color: #2563eb;
}
.card {
  background: #fff;
  border-radius: 16rpx;
  padding: 24rpx 28rpx;
  margin-bottom: 20rpx;
}
.row {
  display: flex;
  align-items: center;
  font-size: 26rpx;
}
.gap8 {
  gap: 16rpx;
}
.between {
  justify-content: space-between;
}
.col {
  display: flex;
  flex-direction: column;
}
.grow {
  flex: 1;
}
.picker-box {
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  border-radius: 12rpx;
  padding: 18rpx 20rpx;
  font-size: 26rpx;
  color: #2d3748;
}
.btn {
  border-radius: 12rpx;
  font-size: 26rpx;
}
.btn-block {
  width: 100%;
  margin-top: 4rpx;
}
.btn-sm {
  padding: 10rpx 24rpx;
}
.btn-solid {
  background: #2563eb;
  color: #fff;
}
.btn-outline {
  background: #fff;
  color: #2563eb;
  border: 1px solid #bfdbfe;
}
/* 无边框文字按钮：分组设置 */
.link-btn {
  display: flex;
  align-items: center;
  justify-content: center;
  height: auto;
  min-height: 0;
  margin: 0;
  padding: 0 8rpx;
  line-height: 1.2;
  font-size: 26rpx;
  color: #2563eb;
  background: transparent;
  border: none;
}
.link-btn::after {
  border: none;
}
.kpi-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16rpx;
  margin-bottom: 20rpx;
}
.kpi {
  background: #fff;
  border-radius: 16rpx;
  padding: 20rpx 24rpx;
  display: flex;
  flex-direction: column;
  gap: 8rpx;
}
.kpi-label {
  font-size: 22rpx;
  color: #718096;
}
.kpi-value {
  font-size: 30rpx;
  font-weight: 700;
  color: #1d4ed8;
}
.kpi-value.warn {
  color: #c2410c;
}
.empty {
  text-align: center;
  color: #a0aec0;
  font-size: 28rpx;
  padding: 120rpx 0;
}
.error-text {
  color: #d92d20;
  font-size: 26rpx;
  margin-bottom: 16rpx;
}
.name {
  font-size: 30rpx;
  font-weight: 600;
  color: #2d3748;
}
.title {
  font-weight: 600;
  color: #2d3748;
}
.muted {
  font-size: 24rpx;
  color: #718096;
  line-height: 1.6;
}
.amount {
  font-size: 30rpx;
  font-weight: 700;
  color: #1d4ed8;
  flex-shrink: 0;
}
.tree-row {
  padding: 18rpx 24rpx;
}
.tree-toggle {
  width: 32rpx;
  color: #2563eb;
  font-size: 24rpx;
}
.tag {
  font-size: 22rpx;
  border-radius: 999rpx;
  padding: 4rpx 14rpx;
}
.tag-gray {
  background: #f1f5f9;
  color: #64748b;
}
.tag-green {
  background: #dcfce7;
  color: #15803d;
}
.tag-orange {
  background: #ffedd5;
  color: #c2410c;
}
.tag-red {
  background: #fee2e2;
  color: #b91c1c;
}
.tag-blue {
  background: #dbeafe;
  color: #1d4ed8;
}
.pager {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16rpx;
  padding: 8rpx 0 40rpx;
}
.sheet-mask {
  position: fixed;
  inset: 0;
  background: rgba(15, 23, 42, 0.45);
  z-index: 50;
  display: flex;
  align-items: flex-end;
}
.sheet {
  background: #fff;
  border-radius: 24rpx 24rpx 0 0;
  padding: 32rpx;
  width: 100%;
  max-height: 86vh;
  overflow-y: auto;
  box-sizing: border-box;
}
.level-row {
  display: flex;
  align-items: center;
  gap: 16rpx;
  padding: 20rpx;
  background: #f8fafc;
  border-radius: 12rpx;
  margin-bottom: 12rpx;
}
.level-index {
  width: 40rpx;
  text-align: center;
  font-size: 26rpx;
  font-weight: 700;
  color: #2563eb;
}
.level-name {
  font-size: 27rpx;
  color: #2d3748;
}
</style>
