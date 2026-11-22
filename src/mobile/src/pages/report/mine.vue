<template>
  <BrandNavBar title="我的报工" />
  <view class="page">
    <view class="tabs">
      <view
        v-for="t in tabs"
        :key="t.value"
        class="tab"
        :class="{ active: status === t.value }"
        @click="switchTab(t.value)"
      >
        {{ t.label }}
      </view>
    </view>

    <view class="search-bar">
      <input class="input" v-model.trim="keyword" placeholder="搜索工序 / 工单 / 扎号 / 报工单号" confirm-type="search" />
    </view>

    <view v-if="!loading && !filteredItems.length" class="empty">暂无报工记录</view>

    <view v-for="item in filteredItems" :key="item.id" class="card">
      <view class="row between">
        <text class="process">{{ item.process_name }}</text>
        <text class="status" :class="item.review_status">{{
          reviewStatusText[item.review_status] || item.review_status
        }}</text>
      </view>
      <view v-if="item.work_order_code" class="row">
        <text class="label">工单</text>
        <text class="value">{{ item.work_order_code }}</text>
      </view>
      <view v-if="item.cutting_no" class="row">
        <text class="label">裁床单</text>
        <text class="value">{{ item.cutting_no }}</text>
      </view>
      <view v-if="item.bundle_no" class="row">
        <text class="label">扎号</text>
        <text class="value">{{ item.bundle_no }}</text>
      </view>
      <view v-if="item.product_code || item.product_name" class="row">
        <text class="label">产品</text>
        <text class="value">{{ item.product_code || "—" }} · {{ item.product_name || "—" }}</text>
      </view>
      <view v-if="item.spec || item.color || item.size" class="row">
        <text class="label">规格颜色</text>
        <text class="value">{{ [item.spec, item.color, item.size].filter(Boolean).join(" / ") }}</text>
      </view>
      <view v-if="item.part_name || item.part_code" class="row">
        <text class="label">部位</text>
        <text class="value">{{ item.part_name || item.part_code }}</text>
      </view>
      <view class="row">
        <text class="label">数量</text>
        <text class="value"
          >合格 {{ item.good_qty }} / 次品 {{ item.defect_qty }}</text
        >
      </view>
      <view class="row">
        <text class="label">时间</text>
        <text class="value">{{ formatDateTime(item.occurred_at) }}</text>
      </view>
      <view class="row">
        <text class="label">工价</text>
        <text class="value">{{ fixed2(item.unit_price) }}</text>
      </view>
      <view v-if="item.piecework_amount" class="row">
        <text class="label">计件金额</text>
        <text class="value amount">¥ {{ fixed2(item.piecework_amount) }}</text>
      </view>
      <view v-if="item.review_status === 'pending'" class="actions">
        <button class="btn btn-outline btn-sm" @click="withdraw(item)">撤销</button>
      </view>
    </view>
  </view>
</template>

<script setup lang="ts">
import { computed, ref } from "vue";
import { onShow } from "@dcloudio/uni-app";
import { request } from "../../utils/request";
import { auth } from "../../store/auth";
import { formatDateTime, reviewStatusText } from "../../utils/format";

interface ReportItem {
  id: string;
  process_name: string;
  work_order_code?: string;
  cutting_no?: string;
  bundle_no?: string;
  product_code?: string;
  product_name?: string;
  spec?: string;
  color?: string;
  size?: string;
  part_code?: string;
  part_name?: string;
  unit_price?: string | number;
  good_qty: number;
  defect_qty: number;
  review_status: string;
  occurred_at: number;
  piecework_amount?: string | null;
}

const tabs = [
  { label: "全部", value: "" },
  { label: "待审批", value: "pending" },
  { label: "已通过", value: "approved" },
  { label: "已驳回", value: "rejected" },
  { label: "已撤销", value: "withdrawn" },
];

const status = ref("");
const keyword = ref("");
const items = ref<ReportItem[]>([]);
const filteredItems = computed(() => {
  const value = keyword.value.trim().toLowerCase();
  if (!value) return items.value;
  return items.value.filter((item) =>
    [item.id, item.process_name, item.work_order_code, item.cutting_no, item.bundle_no, item.product_code, item.product_name, item.part_name].some((field) =>
      String(field || "").toLowerCase().includes(value)
    )
  );
});
const loading = ref(false);
function fixed2(value: unknown) {
  const n = Number(value || 0);
  return Number.isFinite(n) ? n.toFixed(2) : "0.00";
}

async function load() {
  if (!auth.user?.employee_id) {
    items.value = [];
    return;
  }
  loading.value = true;
  try {
    const res = await request<{ items: ReportItem[] }>("/work-reports", {
      data: { employee_id: auth.user.employee_id, status: status.value },
      silent: true,
    });
    items.value = res.items || [];
  } catch {
    items.value = [];
  } finally {
    loading.value = false;
  }
}

function switchTab(value: string) {
  status.value = value;
  load();
}

function withdraw(item: ReportItem) {
  uni.showModal({
    title: "撤销报工",
    editable: true,
    placeholderText: "请输入撤销原因（必填）",
    success: async (res) => {
      if (!res.confirm) return;
      const reason = (res.content || "").trim();
      if (!reason) {
        uni.showToast({ title: "撤销原因必填", icon: "none" });
        return;
      }
      try {
        await request(`/work-reports/${item.id}/withdraw`, {
          method: "POST",
          idempotency: true,
          data: { version: 0, reason },
        });
        uni.showToast({ title: "报工已撤销", icon: "success" });
        await load();
      } catch {
        // 错误信息 request 层已 toast
      }
    },
  });
}

onShow(() => {
  if (!auth.user) {
    auth.fetchMe().then(load);
  } else {
    load();
  }
});
</script>

<style scoped>
.page {
  min-height: 100vh;
  background: #f5f7fa;
  padding: 24rpx 32rpx;
  box-sizing: border-box;
}
.tabs {
  display: flex;
  background: #fff;
  border-radius: 12rpx;
  padding: 8rpx;
  margin-bottom: 24rpx;
}
.tab {
  flex: 1;
  text-align: center;
  font-size: 26rpx;
  color: #718096;
  padding: 14rpx 0;
  border-radius: 8rpx;
}
.tab.active {
  background: #2b6cb0;
  color: #fff;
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
.status {
  font-size: 24rpx;
}
.status.pending {
  color: #d69e2e;
}
.status.approved {
  color: #38a169;
}
.status.rejected {
  color: #e53e3e;
}
.status.withdrawn {
  color: #6941c6;
}
.label {
  color: #718096;
  width: 150rpx;
}
.value {
  color: #2d3748;
}
.amount {
  color: #38a169;
  font-weight: 600;
}
</style>
