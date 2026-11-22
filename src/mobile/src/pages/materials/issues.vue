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
            <text class="muted">{{ i.work_order_code }} · {{ i.material_name }} · {{ i.warehouse_name }}</text>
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
        <view class="actions" v-if="i.status === 'posted' && canIssue">
          <button class="btn btn-danger btn-sm" @click="reverse(i)">冲销</button>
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
            <text class="muted">{{ i.work_order_code }} · {{ i.material_name }} · {{ i.warehouse_name }}</text>
          </view>
          <view class="col" style="align-items: flex-end">
            <text class="num" style="font-size: 34rpx">{{ Number(i.qty) }}</text>
            <text class="muted">{{ i.unit }}</text>
          </view>
        </view>
        <view class="row between" style="margin-top: 12rpx">
          <text class="muted">{{ i.purpose || "无用途说明" }} · {{ i.receiver_name || "未指定领料人" }}</text>
          <text class="muted">{{ i.issue_date }}</text>
        </view>
        <view class="actions">
          <button class="btn btn-solid btn-sm" @click="confirmIssue(i)">确认领取</button>
        </view>
      </view>
    </template>

    <view v-if="createSheet" class="sheet-mask" @click="createSheet = false">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 24rpx">新建出库单</view>
        <view class="field">
          <text class="field-label required">出库单号</text>
          <input class="input" v-model.trim="form.issue_no" placeholder="如 MO-0001" />
        </view>
        <view class="field">
          <text class="field-label required">出库日期</text>
          <picker mode="date" :value="form.issue_date" @change="form.issue_date = $event.detail.value">
            <view class="picker-box">{{ form.issue_date || "选择日期" }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label required">工单</text>
          <picker :range="workOrderLabels" :value="woIndex" @change="woIndex = $event.detail.value">
            <view class="picker-box">{{ workOrderLabels[woIndex] || "选择工单" }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label required">仓库</text>
          <picker :range="warehouseNames" :value="warehouseIndex" @change="warehouseIndex = $event.detail.value">
            <view class="picker-box">{{ warehouseNames[warehouseIndex] || "选择仓库" }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label required">物料</text>
          <picker :range="materialNames" :value="materialIndex" @change="materialIndex = $event.detail.value">
            <view class="picker-box">{{ materialNames[materialIndex] || "选择物料" }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label required">出库数量</text>
          <input class="input" v-model="form.qty" type="digit" placeholder="数量" />
        </view>
        <view class="field">
          <text class="field-label">经办人</text>
          <picker :range="employeeNames" :value="operatorIndex" @change="operatorIndex = $event.detail.value">
            <view class="picker-box">{{ employeeNames[operatorIndex] || "可选" }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label">领料人</text>
          <picker :range="employeeNames" :value="receiverIndex" @change="receiverIndex = $event.detail.value">
            <view class="picker-box">{{ employeeNames[receiverIndex] || "可选；指定后需对方确认" }}</view>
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

interface IssueItem {
  id: string; issue_no: string; issue_date: string;
  work_order_code: string; warehouse_name: string; material_name: string;
  unit: string; issue_unit?: string; qty: string; purpose?: string;
  operator_name?: string; receiver_name?: string; status: string; confirm_status?: string; version: number;
}
interface PendingItem {
  id: string; issue_no: string; issue_date: string;
  work_order_code: string; warehouse_name: string; material_name: string;
  unit: string; qty: string; purpose?: string; receiver_name?: string; version: number;
}
interface EmployeeOption { id: string; name: string }

const canIssue = computed(() => auth.hasPerm("inventory:issue"));
const canConfirm = computed(() => auth.hasPerm("inventory:issue_confirm") || auth.hasPerm("inventory:issue"));
const tab = ref<"issue" | "confirm">("issue");
const items = ref<IssueItem[]>([]);
const pending = ref<PendingItem[]>([]);
const loading = ref(false);
const saving = ref(false);
const error = ref("");
const notice = ref("");

const workOrders = ref<{ id: string; work_order_code: string }[]>([]);
const workOrderLabels = computed(() => workOrders.value.map((w) => w.work_order_code));
const woIndex = ref(0);
const warehouses = ref<{ id: string; name: string }[]>([]);
const warehouseNames = computed(() => warehouses.value.map((w) => w.name));
const warehouseIndex = ref(0);
const materials = ref<{ id: string; name: string; unit?: string }[]>([]);
const materialNames = computed(() => materials.value.map((m) => m.name));
const materialIndex = ref(0);
const employees = ref<EmployeeOption[]>([]);
const employeeNames = computed(() => employees.value.map((e) => e.name));
const operatorIndex = ref(0);
const receiverIndex = ref(0);

const createSheet = ref(false);
const formError = ref("");
const form = ref({ issue_no: "", issue_date: "", qty: "", purpose: "", remark: "" });

function issueStatusText(status: string) {
  return { posted: "已出库", pending_confirm: "待领取确认", reversed: "已冲销" }[status] || status || "--";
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
    const [w, wh, m, e] = await Promise.all([
      request<{ items: { id: string; work_order_code: string }[] }>("/work-orders", { silent: true }),
      request<{ items: { id: string; name: string }[] }>("/warehouses", { silent: true }),
      request<{ items: { id: string; name: string; unit?: string }[] }>("/materials", { silent: true }),
      request<{ items: EmployeeOption[] }>("/employees", { silent: true }),
    ]);
    workOrders.value = w.items || [];
    warehouses.value = wh.items || [];
    materials.value = m.items || [];
    employees.value = e.items || [];
  } catch {
    /* 选项加载失败 */
  }
}

function openCreate() {
  form.value = { issue_no: `MO${Date.now()}`, issue_date: new Date().toISOString().slice(0, 10), qty: "", purpose: "", remark: "" };
  woIndex.value = 0;
  warehouseIndex.value = 0;
  materialIndex.value = 0;
  operatorIndex.value = 0;
  receiverIndex.value = 0;
  formError.value = "";
  createSheet.value = true;
}

async function saveCreate() {
  formError.value = "";
  const f = form.value;
  const wo = workOrders.value[woIndex.value];
  const wh = warehouses.value[warehouseIndex.value];
  const m = materials.value[materialIndex.value];
  if (!f.issue_no) { formError.value = "请填写出库单号"; return; }
  if (!wo || !wh || !m) { formError.value = "请选择工单、仓库与物料"; return; }
  if (!Number(f.qty) || Number(f.qty) <= 0) { formError.value = "出库数量必须大于 0"; return; }
  saving.value = true;
  try {
    const res = await request<{ status: string }>("/material-issues", {
      method: "POST",
      data: {
        issue_no: f.issue_no,
        issue_date: f.issue_date,
        work_order_id: wo.id,
        warehouse_id: wh.id,
        material_id: m.id,
        qty: f.qty,
        purpose: f.purpose || undefined,
        operator_employee_id: employees.value[operatorIndex.value]?.id || undefined,
        receiver_employee_id: employees.value[receiverIndex.value]?.id || undefined,
        remark: f.remark || undefined,
      },
      idempotency: true,
    });
    uni.showToast({ title: res.status === "pending_confirm" ? "已开具，待领料人确认" : "出库单已发放", icon: "none" });
    createSheet.value = false;
    load();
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

function reverse(i: IssueItem) {
  uni.showModal({
    title: "冲销出库单",
    editable: true,
    placeholderText: "请填写冲销原因",
    content: "",
    success: async (res) => {
      if (!res.confirm) return;
      const reason = res.content || "";
      if (!reason) {
        uni.showToast({ title: "请填写冲销原因", icon: "none" });
        return;
      }
      try {
        await request(`/material-issues/${i.id}/reverse`, { method: "POST", data: { reason } });
        uni.showToast({ title: "已冲销", icon: "none" });
        load();
      } catch (e) {
        uni.showToast({ title: (e as Error).message || "冲销失败", icon: "none" });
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
</style>
