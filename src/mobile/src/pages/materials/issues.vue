<template>
  <BrandNavBar title="物料出库" />
  <view class="page">
    <view class="row between" style="margin-bottom: 20rpx">
      <view class="title">物料出库</view>
      <button v-if="canIssue" class="btn btn-solid btn-sm" @click="openCreate">＋ 新建出库单</button>
    </view>

    <view v-if="error" class="error-text">{{ error }}</view>
    <view v-if="notice" class="notice">{{ notice }}</view>

    <view class="chips">
      <view v-if="canIssue" class="chip" :class="{ on: tab === 'issue' }" @click="switchTab('issue')">出库登记</view>
      <view v-if="canConfirm" class="chip" :class="{ on: tab === 'confirm' }" @click="switchTab('confirm')">领取确认<text v-if="pending.length" class="tab-badge">{{ pending.length }}</text></view>
    </view>

    <template v-if="tab === 'issue'">
      <view v-if="loading && !items.length" class="empty">加载中…</view>
      <view v-else-if="!items.length" class="empty">暂无出库单</view>
      <view v-for="i in items" :key="i.id" class="card">
        <view class="row between">
          <view class="col grow">
            <view class="row gap8">
              <text class="title" style="font-size: 28rpx">{{ i.issue_no }}</text>
              <text class="tag" :class="issueStatusCls(i.status)">{{ issueStatusText(i.status) }}</text>
            </view>
            <text class="muted">{{ i.work_order_code }} · {{ i.warehouse_name }}</text>
            <text class="muted">物料 {{ i.material_name || "—" }}<text v-if="Number(i.line_count || 1) > 1"> · 共 {{ i.line_count }} 条明细</text></text>
          </view>
          <view class="col" style="align-items: flex-end">
            <text class="num" style="font-size: 34rpx">{{ Number(i.qty) }}</text>
            <text class="muted">{{ i.issue_unit || i.unit }}</text>
          </view>
        </view>
        <view class="row between" style="margin-top: 12rpx">
          <text class="muted">{{ i.receiver_name || i.operator_name || "未记录" }}</text>
          <text class="muted">{{ confirmText(i) }}</text>
        </view>
        <view class="row between" style="margin-top: 8rpx">
          <text class="muted">{{ i.purpose || "无用途说明" }}</text>
          <text class="muted">{{ i.issue_date }}</text>
        </view>
        <view class="line-detail" v-if="expanded[i.id]">
          <view v-for="(l, li) in i.lines || []" :key="l.id || li" class="line-row">
            <view class="col grow">
              <text class="line-name">{{ l.material_code ? l.material_code + " · " : "" }}{{ l.material_name }}</text>
              <text class="muted">{{ l.specification || "无规格" }}{{ l.remark ? " · " + l.remark : "" }}</text>
            </view>
            <text class="line-qty">{{ Number(l.qty) }} {{ l.unit }}</text>
          </view>
          <text v-if="!(i.lines || []).length" class="muted">无明细记录</text>
        </view>
        <view class="actions">
          <button v-if="(i.lines || []).length" class="btn btn-outline btn-sm" @click="toggleExpand(i.id)">{{ expanded[i.id] ? "收起明细" : "展开明细" }}</button>
          <button v-if="(i.status === 'posted' || i.status === 'pending_confirm') && canIssue" class="btn btn-danger btn-sm" @click="reverse(i)">作废</button>
        </view>
      </view>
    </template>

    <template v-else>
      <view v-if="loading && !pending.length" class="empty">加载中…</view>
      <view v-else-if="!pending.length" class="empty">暂无待领取确认</view>
      <view v-for="i in pending" :key="i.id" class="card">
        <view class="row between">
          <view class="col grow">
            <view class="row gap8">
              <text class="title" style="font-size: 28rpx">{{ i.issue_no }}</text>
              <text class="tag tag-orange">待领取确认</text>
            </view>
            <text class="muted">{{ i.work_order_code }} · {{ i.warehouse_name }}</text>
            <text class="muted">物料 {{ i.material_name || "—" }}<text v-if="Number(i.line_count || 1) > 1"> · 共 {{ i.line_count }} 条明细</text></text>
          </view>
          <view class="col" style="align-items: flex-end">
            <text class="num" style="font-size: 34rpx">{{ Number(i.qty) }}</text>
            <text class="muted">{{ i.unit }}</text>
          </view>
        </view>
        <view class="line-detail" v-if="expanded[i.id]">
          <view v-for="(l, li) in i.lines || []" :key="l.id || li" class="line-row">
            <view class="col grow">
              <text class="line-name">{{ l.material_code ? l.material_code + " · " : "" }}{{ l.material_name }}</text>
              <text class="muted">{{ l.specification || "无规格" }}{{ l.remark ? " · " + l.remark : "" }}</text>
            </view>
            <text class="line-qty">{{ Number(l.qty) }} {{ l.unit }}</text>
          </view>
        </view>
        <view class="row between" style="margin-top: 12rpx">
          <text class="muted">{{ i.purpose || "无用途说明" }} · {{ i.receiver_name || "未指定领料人" }}</text>
          <text class="muted">{{ i.issue_date }}</text>
        </view>
        <view class="actions">
          <button v-if="(i.lines || []).length" class="btn btn-outline btn-sm" @click="toggleExpand(i.id)">{{ expanded[i.id] ? "收起明细" : "展开明细" }}</button>
          <button class="btn btn-solid btn-sm" @click="confirmIssue(i)">确认领取</button>
        </view>
      </view>
    </template>

    <view v-if="createSheet" class="sheet-mask" @click="createSheet = false">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 24rpx">新建出库单</view>
        <view class="field">
          <text class="field-label">出库单号</text>
          <input class="input" v-model.trim="form.issue_no" placeholder="留空自动生成（CKD-日期-流水）" />
        </view>
        <view class="field">
          <text class="field-label required">出库日期</text>
          <picker mode="date" :value="form.issue_date" @change="form.issue_date = $event.detail.value">
            <view class="picker-box">{{ form.issue_date || "选择日期" }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label required">工单</text>
          <picker :range="workOrderLabels" :value="pickerIndex(woIndex)" @change="woIndex = Number($event.detail.value)">
            <view class="picker-box">{{ woIndex >= 0 ? workOrderLabels[woIndex] : "选择工单" }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label required">仓库</text>
          <picker :range="warehouseNames" :value="pickerIndex(warehouseIndex)" @change="warehouseIndex = Number($event.detail.value)">
            <view class="picker-box">{{ warehouseIndex >= 0 ? warehouseNames[warehouseIndex] : "选择仓库" }}</view>
          </picker>
        </view>
        <view class="row between" style="margin: 20rpx 0 12rpx">
          <text class="section-title" style="margin: 0">出库物料明细</text>
          <button class="btn btn-outline btn-sm" @click="addLine">＋ 添加明细</button>
        </view>
        <view v-for="(line, idx) in form.lines" :key="idx" class="line-card">
          <view class="row between" style="margin-bottom: 8rpx">
            <text class="muted">第 {{ idx + 1 }} 行</text>
            <text v-if="form.lines.length > 1" class="remove" @click="removeLine(idx)">删除</text>
          </view>
          <view class="field">
            <text class="field-label required">物料</text>
            <picker :range="materialLabels" :value="pickerIndex(line.materialIndex)" @change="line.materialIndex = Number($event.detail.value)">
              <view class="picker-box">{{ line.materialIndex >= 0 ? materialLabels[line.materialIndex] : "选择物料" }}</view>
            </picker>
          </view>
          <view class="row" style="gap: 16rpx">
            <view class="field grow">
              <text class="field-label required">出库数量</text>
              <input class="input" v-model="line.qty" type="digit" placeholder="数量" />
            </view>
            <view class="field grow">
              <text class="field-label">当前库存</text>
              <view class="picker-box">{{ lineStock(line) }}</view>
            </view>
          </view>
          <view class="field">
            <text class="field-label">行备注</text>
            <input class="input" v-model.trim="line.remark" placeholder="选填" />
          </view>
        </view>
        <view class="field">
          <text class="field-label">经办人</text>
          <picker :range="employeeNames" :value="pickerIndex(operatorIndex)" @change="operatorIndex = Number($event.detail.value)">
            <view class="picker-box">{{ operatorIndex >= 0 ? employeeNames[operatorIndex] : "可选" }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label">领料人</text>
          <picker :range="employeeNames" :value="pickerIndex(receiverIndex)" @change="receiverIndex = Number($event.detail.value)">
            <view class="picker-box">{{ receiverIndex >= 0 ? employeeNames[receiverIndex] : "可选；指定后需对方确认" }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label">用途</text>
          <input class="input" v-model.trim="form.purpose" placeholder="可选" />
        </view>
        <view class="field">
          <text class="field-label">备注</text>
          <input class="input" v-model.trim="form.remark" placeholder="可选" />
        </view>
        <view v-if="formError" class="error-text">{{ formError }}</view>
        <button class="btn btn-solid btn-block" :disabled="saving" @click="saveCreate">{{ saving ? "保存中…" : "保存" }}</button>
      </view>
    </view>
  </view>
</template>

<script setup lang="ts">
import { ref, computed } from "vue";
import { onLoad } from "@dcloudio/uni-app";
import { request } from "../../utils/request";
import { auth } from "../../store/auth";

interface IssueLine {
  id?: string; material_id: string; material_code?: string; material_name: string;
  specification?: string; unit: string; qty: string; remark?: string;
}
interface IssueItem {
  id: string; issue_no: string; issue_date: string;
  work_order_code: string; warehouse_name: string; material_name: string;
  unit: string; issue_unit?: string; qty: string; purpose?: string;
  operator_name?: string; receiver_name?: string; status: string; confirm_status?: string; version: number;
  line_count?: number; lines?: IssueLine[];
}
interface PendingItem {
  id: string; issue_no: string; issue_date: string;
  work_order_code: string; warehouse_name: string; material_name: string;
  unit: string; qty: string; purpose?: string; receiver_name?: string; version: number;
  line_count?: number; lines?: IssueLine[];
}
interface EmployeeOption { id: string; name: string }
interface MaterialOption { id: string; code?: string; name: string; specification?: string; unit?: string }
interface StockRow { material_id: string; warehouse_id: string; qty: string; unit: string }
interface IssueLineForm { materialIndex: number; qty: string; remark: string }

const canIssue = computed(() => auth.hasPerm("inventory:issue"));
const canConfirm = computed(() => auth.hasPerm("inventory:issue_confirm") || auth.hasPerm("inventory:issue"));
const tab = ref<"issue" | "confirm">("issue");
const items = ref<IssueItem[]>([]);
const pending = ref<PendingItem[]>([]);
const loading = ref(false);
const saving = ref(false);
const error = ref("");
const notice = ref("");
/* 展开明细的出库单：id → 是否展开 */
const expanded = ref<Record<string, boolean>>({});

const workOrders = ref<{ id: string; work_order_code: string }[]>([]);
const workOrderLabels = computed(() => workOrders.value.map((w) => w.work_order_code));
const woIndex = ref(-1);
const warehouses = ref<{ id: string; name: string }[]>([]);
const warehouseNames = computed(() => warehouses.value.map((w) => w.name));
const warehouseIndex = ref(-1);
const materials = ref<MaterialOption[]>([]);
const materialLabels = computed(() => materials.value.map((m) => `${m.code ? m.code + " · " : ""}${m.name}`));
const stock = ref<StockRow[]>([]);
const employees = ref<EmployeeOption[]>([]);
const employeeNames = computed(() => employees.value.map((e) => e.name));
const operatorIndex = ref(-1);
const receiverIndex = ref(-1);

const createSheet = ref(false);
const formError = ref("");
const form = ref({ issue_no: "", issue_date: "", purpose: "", remark: "", lines: [] as IssueLineForm[] });

function issueStatusText(status: string) {
  return { posted: "已出库", pending_confirm: "待领取确认", reversed: "已作废" }[status] || status || "--";
}
function issueStatusCls(status: string) {
  return status === "posted" ? "tag-green" : status === "pending_confirm" ? "tag-orange" : "tag-gray";
}
function confirmText(i: IssueItem) {
  return { none: "直接发放", pending: "待确认", confirmed: "已确认" }[i.confirm_status || ""] || i.confirm_status || "--";
}
function switchTab(value: "issue" | "confirm") {
  tab.value = value;
  load();
}
function toggleExpand(id: string) {
  expanded.value[id] = !expanded.value[id];
}
/* picker 的 value 必须是非负下标；-1 表示未选择，显示占位文案 */
function pickerIndex(index: number) {
  return index < 0 ? 0 : index;
}

async function load() {
  if (!canIssue.value && !canConfirm.value) return;
  if (!canIssue.value && canConfirm.value) tab.value = "confirm";
  if (!canConfirm.value && canIssue.value) tab.value = "issue";
  loading.value = true;
  error.value = "";
  try {
    const tasks: Promise<void>[] = [];
    if (canIssue.value) {
      tasks.push(request<{ items: IssueItem[] }>("/material-issues", { silent: true }).then((r) => { items.value = r.items || []; }));
    }
    if (canConfirm.value) {
      tasks.push(request<{ items: PendingItem[] }>("/material-issues/pending-confirm", { silent: true }).then((r) => { pending.value = r.items || []; }));
    }
    await Promise.all(tasks);
  } catch (e) {
    error.value = (e as Error).message || "加载失败";
  } finally {
    loading.value = false;
  }
}

async function loadOptions() {
  try {
    const [w, wh, m, e, inv] = await Promise.all([
      request<{ items: { id: string; work_order_code: string }[] }>("/work-orders", { silent: true }),
      request<{ items: { id: string; name: string }[] }>("/warehouses", { silent: true }),
      request<{ items: MaterialOption[] }>("/materials", { silent: true }),
      request<{ items: EmployeeOption[] }>("/employees", { silent: true }),
      request<{ items: StockRow[] }>("/inventory/summary?inventory_type=material", { silent: true }).catch(() => ({ items: [] as StockRow[] })),
    ]);
    workOrders.value = w.items || [];
    warehouses.value = wh.items || [];
    materials.value = m.items || [];
    employees.value = e.items || [];
    stock.value = inv.items || [];
  } catch {
    /* 选项加载失败 */
  }
}

function blankLine(): IssueLineForm {
  return { materialIndex: -1, qty: "", remark: "" };
}
function addLine() {
  form.value.lines.push(blankLine());
}
function removeLine(index: number) {
  form.value.lines.splice(index, 1);
  if (!form.value.lines.length) form.value.lines.push(blankLine());
}
/* 行物料与当前仓库的实时库存（与网页出库同一口径：按 物料+仓库 汇总） */
function lineStock(line: IssueLineForm) {
  const material = materials.value[line.materialIndex];
  const wh = warehouses.value[warehouseIndex.value];
  if (!material || !wh) return "—";
  const row = stock.value.find((r) => r.material_id === material.id && r.warehouse_id === wh.id);
  return row ? `${Number(row.qty)} ${row.unit || ""}`.trim() : "0";
}

function openCreate() {
  form.value = { issue_no: "", issue_date: new Date().toISOString().slice(0, 10), purpose: "", remark: "", lines: [blankLine()] };
  woIndex.value = -1;
  warehouseIndex.value = -1;
  operatorIndex.value = -1;
  receiverIndex.value = -1;
  formError.value = "";
  createSheet.value = true;
}

async function saveCreate() {
  formError.value = "";
  const f = form.value;
  const wo = workOrders.value[woIndex.value];
  const wh = warehouses.value[warehouseIndex.value];
  if (!wo || !wh) { formError.value = "请选择工单与仓库"; return; }
  const lines = f.lines
    .map((l) => ({ material: materials.value[l.materialIndex], qty: String(l.qty || ""), remark: l.remark }))
    .filter((l) => l.material || l.qty.trim());
  if (!lines.length) { formError.value = "请至少添加一条物料明细"; return; }
  for (const [i, l] of lines.entries()) {
    if (!l.material) { formError.value = `第 ${i + 1} 行请选择物料`; return; }
    if (!(Number(l.qty) > 0)) { formError.value = `第 ${i + 1} 行数量必须大于 0`; return; }
  }
  saving.value = true;
  try {
    const res = await request<{ status: string; issue_no: string; line_count?: number }>("/material-issues", {
      method: "POST",
      data: {
        issue_no: f.issue_no,
        issue_date: f.issue_date,
        work_order_id: wo.id,
        warehouse_id: wh.id,
        lines: lines.map((l) => ({ material_id: l.material!.id, qty: l.qty, remark: l.remark || null })),
        purpose: f.purpose || undefined,
        operator_employee_id: operatorIndex.value >= 0 ? employees.value[operatorIndex.value]?.id : undefined,
        receiver_employee_id: receiverIndex.value >= 0 ? employees.value[receiverIndex.value]?.id : undefined,
        remark: f.remark || undefined,
      },
      idempotency: true,
    });
    notice.value = res.status === "pending_confirm"
      ? `出库单 ${res.issue_no} 已开具，待领料人确认`
      : `出库单 ${res.issue_no} 已发放，库存已扣减`;
    uni.showToast({ title: notice.value, icon: "none" });
    createSheet.value = false;
    await load();
  } catch (e) {
    formError.value = (e as Error).message || "创建失败";
  } finally {
    saving.value = false;
  }
}

async function confirmIssue(i: PendingItem) {
  error.value = "";
  try {
    await request(`/material-issues/${i.id}/confirm`, { method: "POST", data: { version: i.version, reason: "" } });
    uni.showToast({ title: "出库单已确认，库存已扣减", icon: "none" });
    notice.value = `出库单 ${i.issue_no} 已确认领取`;
    load();
  } catch (e) {
    error.value = (e as Error).message || "确认失败";
  }
}

/* 出库单可作废不可删除：已出库的作废后库存回补，待领取确认的直接作废 */
function reverse(i: IssueItem) {
  uni.showModal({
    title: "作废出库单",
    editable: true,
    placeholderText: i.status === "posted" ? "请填写作废原因（已出库的库存将回补）" : "请填写作废原因（待确认单直接作废）",
    content: "",
    success: async (res) => {
      if (!res.confirm) return;
      const reason = (res.content || "").trim();
      if (!reason) {
        uni.showToast({ title: "请填写作废原因", icon: "none" });
        return;
      }
      try {
        await request(`/material-issues/${i.id}/reverse`, { method: "POST", data: { reason } });
        uni.showToast({ title: "已作废", icon: "none" });
        notice.value = `出库单 ${i.issue_no} 已作废`;
        load();
      } catch (e) {
        uni.showToast({ title: (e as Error).message || "作废失败", icon: "none" });
      }
    },
  });
}

onLoad(() => {
  load();
  loadOptions();
});
</script>

<style scoped>
.sheet-mask { position: fixed; inset: 0; background: rgba(15,23,42,0.45); z-index: 50; display: flex; align-items: flex-end; }
.sheet { background: #fff; border-radius: 24rpx 24rpx 0 0; padding: 32rpx; width: 100%; max-height: 86vh; overflow-y: auto; box-sizing: border-box; }
.error-text { color: #d92d20; font-size: 24rpx; margin-top: 12rpx; }
.notice { background: #eff6ff; color: #1d4ed8; border-radius: 12rpx; padding: 16rpx 20rpx; font-size: 24rpx; margin-bottom: 16rpx; }
.chips { display: flex; gap: 16rpx; margin-bottom: 20rpx; }
.chip { padding: 10rpx 24rpx; border-radius: 999rpx; background: #fff; color: #64748b; font-size: 24rpx; }
.chip.on { background: #2563eb; color: #fff; }
.tab-badge { display: inline-flex; margin-left: 8rpx; min-width: 28rpx; height: 28rpx; line-height: 28rpx; padding: 0 6rpx; border-radius: 999rpx; background: #e11d48; color: #fff; font-size: 20rpx; justify-content: center; }
.line-detail { margin-top: 12rpx; background: #f8fafc; border-radius: 12rpx; padding: 12rpx 16rpx; }
.line-card { background: #f8fafc; border-radius: 12rpx; padding: 20rpx; margin-bottom: 16rpx; }
.remove { color: #b91c1c; font-size: 24rpx; }
.line-row { display: flex; align-items: flex-start; justify-content: space-between; gap: 12rpx; padding: 8rpx 0; border-bottom: 1rpx solid #eef2f7; }
.line-row:last-child { border-bottom: none; }
.line-name { font-size: 26rpx; color: #0f172a; }
.line-qty { font-size: 26rpx; color: #0f172a; flex-shrink: 0; }
</style>
