<template>
  <BrandNavBar title="审核报工" />
  <view class="page">
    <view class="search-bar">
      <input class="input" v-model.trim="keyword" placeholder="搜索员工 / 工序 / 扎号 / 产品 / 报工单号" confirm-type="search" />
    </view>

    <view v-if="!loading && !filteredItems.length" class="empty">没有待审批的报工</view>

    <view v-if="reviewableItems.length" class="batch-bar">
      <view class="batch-left" @click="toggleSelectAll">
        <view class="checkbox" :class="{ on: allSelected }">{{ allSelected ? "✓" : "" }}</view>
        <text class="batch-text">全选（可审批 {{ reviewableItems.length }} 条）</text>
      </view>
      <text v-if="selectedIds.length" class="batch-text">已选 {{ selectedIds.length }} 条</text>
    </view>

    <view v-for="item in filteredItems" :key="item.id" class="card" @click="item.can_review && toggleSelect(item.id)">
      <view class="row between">
        <view class="row" style="align-items: center; gap: 14rpx">
          <view v-if="item.can_review" class="checkbox" :class="{ on: selectedIds.includes(item.id) }" @click.stop="toggleSelect(item.id)">{{ selectedIds.includes(item.id) ? "✓" : "" }}</view>
          <text class="process">{{ item.process_name }}</text>
        </view>
        <text class="qty">合格 {{ item.good_qty }} / 次品 {{ item.defect_qty }}</text>
      </view>
      <view class="row">
        <text class="label">员工</text>
        <text class="value">{{ item.employee_name }}</text>
      </view>
      <view v-if="item.cutting_no" class="row">
        <text class="label">裁床单</text>
        <text class="value">{{ item.cutting_no }}</text>
      </view>
      <view v-if="item.bundle_no" class="row">
        <text class="label">扎号</text>
        <text class="value">{{ item.bundle_no }}</text>
      </view>
      <view v-if="item.style_no || item.product_name" class="row">
        <text class="label">款号/产品</text>
        <text class="value">{{ item.style_no || "—" }} · {{ item.product_name || "—" }}</text>
      </view>
      <view v-if="item.spec || item.color || item.size" class="row">
        <text class="label">规格颜色</text>
        <text class="value">{{ [item.spec, item.color, item.size].filter(Boolean).join(" / ") }}</text>
      </view>
      <view class="row">
        <text class="label">时间</text>
        <text class="value">{{ formatDateTime(item.occurred_at) }}</text>
      </view>
      <view class="row">
        <text class="label">工价</text>
        <text class="value">{{ $money(item.unit_price) }}</text>
      </view>
      <view v-if="item.piecework_amount" class="row">
        <text class="label">计件金额</text>
        <text class="value amount">{{ $money(item.piecework_amount) }}</text>
      </view>
      <view v-if="item.can_review" class="actions">
        <button class="reject" size="mini" @click="reject(item.id)">驳回</button>
        <button class="approve" size="mini" @click="approve(item.id)">通过</button>
      </view>
      <view v-else class="hint">仅该员工所属产线的线长可审批此报工</view>
    </view>

    <view v-if="selectedIds.length" class="batch-footer">
      <button class="approve batch-btn" :disabled="batchSaving" @click="batchApprove">{{ batchSaving ? "批量通过中…" : `批量通过（${selectedIds.length}）` }}</button>
    </view>
  </view>
</template>

<script setup lang="ts">
import { computed, ref } from "vue";
import { onShow } from "@dcloudio/uni-app";
import { request } from "../../utils/request";
import { formatDateTime } from "../../utils/format";

interface ReportItem {
  id: string;
  process_name: string;
  employee_name: string;
  cutting_no?: string;
  bundle_no?: string;
  product_code?: string;
  product_name?: string;
  style_no?: string;
  spec?: string;
  color?: string;
  size?: string;
  part_code?: string;
  part_name?: string;
  unit_price?: string | number;
  good_qty: number;
  defect_qty: number;
  occurred_at: number;
  piecework_amount?: string | null;
  can_review?: boolean;
}

const items = ref<ReportItem[]>([]);
const keyword = ref("");
const filteredItems = computed(() => {
  const value = keyword.value.trim().toLowerCase();
  if (!value) return items.value;
  return items.value.filter((item) =>
    [item.id, item.employee_name, item.process_name, item.cutting_no, item.bundle_no, item.style_no, item.product_name].some((field) =>
      String(field || "").toLowerCase().includes(value)
    )
  );
});
const loading = ref(false);
/* ===== 批量审核：多选可审批报工一次通过（与网页版批量审批同一接口） ===== */
const selectedIds = ref<string[]>([]);
const batchSaving = ref(false);
const reviewableItems = computed(() => items.value.filter((item) => item.can_review));
const allSelected = computed(() => reviewableItems.value.length > 0 && reviewableItems.value.every((item) => selectedIds.value.includes(item.id)));
function toggleSelect(id: string) {
  const index = selectedIds.value.indexOf(id);
  if (index >= 0) selectedIds.value.splice(index, 1);
  else selectedIds.value.push(id);
}
function toggleSelectAll() {
  selectedIds.value = allSelected.value ? [] : reviewableItems.value.map((item) => item.id);
}
async function batchApprove() {
  const ids = selectedIds.value.filter((id) => reviewableItems.value.some((item) => item.id === id));
  if (!ids.length) return;
  const confirm = await new Promise<boolean>((resolve) => {
    uni.showModal({
      title: "批量通过报工",
      content: `确认批量通过选中的 ${ids.length} 条报工？通过后计入有效产量与计件工资。`,
      success: (res) => resolve(!!res.confirm),
      fail: () => resolve(false),
    });
  });
  if (!confirm) return;
  batchSaving.value = true;
  try {
    const res = await request<{ total: number; succeeded: number; failed: number }>("/report-reviews/batch-approve", {
      method: "POST",
      idempotency: true,
      data: { ids },
    });
    uni.showToast({
      title: res.failed ? `成功${res.succeeded}条 失败${res.failed}条` : `已通过${res.succeeded}条`,
      icon: "none",
    });
    selectedIds.value = [];
    load();
  } catch {
    // 错误已 toast
  } finally {
    batchSaving.value = false;
  }
}

async function load() {
  loading.value = true;
  try {
    const res = await request<{ items: ReportItem[] }>("/report-reviews", {
      silent: true,
    });
    items.value = res.items || [];
    selectedIds.value = selectedIds.value.filter((id) => items.value.some((item) => item.id === id && item.can_review));
  } catch {
    items.value = [];
  } finally {
    loading.value = false;
  }
}

async function approve(id: string) {
  try {
    await request(`/report-reviews/${id}/approve`, {
      method: "POST",
      idempotency: true,
      data: {},
    });
    uni.showToast({ title: "已通过", icon: "success" });
    load();
  } catch {
    // 错误已 toast
  }
}

function reject(id: string) {
  uni.showModal({
    title: "驳回报工",
    editable: true,
    placeholderText: "请输入驳回原因（必填）",
    success: async (res) => {
      if (!res.confirm) return;
      const reason = (res.content || "").trim();
      if (!reason) {
        uni.showToast({ title: "驳回原因必填", icon: "none" });
        return;
      }
      try {
        await request(`/report-reviews/${id}/reject`, {
          method: "POST",
          idempotency: true,
          data: { reason },
        });
        uni.showToast({ title: "已驳回", icon: "success" });
        load();
      } catch {
        // 错误已 toast
      }
    },
  });
}

onShow(() => {
  load();
});
</script>

<style scoped>
.page {
  min-height: 100vh;
  background: #f5f7fa;
  padding: 24rpx 32rpx;
  box-sizing: border-box;
}
.empty {
  text-align: center;
  color: #a0aec0;
  font-size: 28rpx;
  padding: 120rpx 0;
}
.card {
  background: #fff;
  border-radius: 16rpx;
  padding: 24rpx 32rpx;
  margin-bottom: 20rpx;
}
.row {
  display: flex;
  padding: 6rpx 0;
  font-size: 26rpx;
}
.between {
  justify-content: space-between;
  border-bottom: 1px solid #edf2f7;
  padding-bottom: 12rpx;
  margin-bottom: 10rpx;
}
.process {
  font-size: 30rpx;
  font-weight: 600;
  color: #2d3748;
}
.qty {
  font-size: 26rpx;
  color: #718096;
}
.label {
  color: #718096;
  width: 150rpx;
}
.value {
  color: #2d3748;
}
.amount {
  color: #15803d;
  font-weight: 600;
}
.actions {
  display: flex;
  justify-content: flex-end;
  gap: 20rpx;
  margin-top: 16rpx;
}
/* 与系统配色方案一致：主操作蓝底白字，次操作白底蓝字描边 */
.approve {
  background: #2563eb;
  color: #fff;
  border: none;
}
.approve::after {
  border: none;
}
.reject {
  background: #fff;
  color: #1d4ed8;
  border: 1px solid #2563eb;
}
.hint {
  margin-top: 16rpx;
  font-size: 22rpx;
  color: #c05621;
  text-align: right;
}
.checkbox {
  width: 36rpx;
  height: 36rpx;
  border: 2rpx solid #cbd5e0;
  border-radius: 8rpx;
  background: #fff;
  color: #fff;
  font-size: 26rpx;
  line-height: 36rpx;
  text-align: center;
  flex-shrink: 0;
}
.checkbox.on {
  background: #2563eb;
  border-color: #2563eb;
}
.batch-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 12rpx 8rpx 20rpx;
}
.batch-left {
  display: flex;
  align-items: center;
  gap: 14rpx;
}
.batch-text {
  font-size: 24rpx;
  color: #718096;
}
.batch-footer {
  position: sticky;
  bottom: 0;
  padding: 16rpx 0 24rpx;
  background: linear-gradient(180deg, rgba(245, 247, 250, 0) 0%, #f5f7fa 30%);
}
.batch-btn {
  width: 100%;
}
</style>
