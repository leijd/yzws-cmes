<template>
  <BrandNavBar title="裁床" />
  <view class="page">
    <view class="search-row">
      <input v-model.trim="keyword" class="input" placeholder="搜索裁床单号，回车查询" confirm-type="search" @confirm="load" />
      <button class="btn btn-solid btn-sm" @click="load">查询</button>
      <button v-if="canWrite" class="btn btn-outline btn-sm" @click="formOpen = true">＋ 新建</button>
    </view>

    <scroll-view scroll-x class="chips">
      <view v-for="s in statusOptions" :key="s.value" class="chip" :class="{ on: status === s.value }" @click="switchStatus(s.value)">{{ s.label }}</view>
    </scroll-view>

    <view v-if="loading && !items.length" class="empty">加载中…</view>
    <view v-else-if="!items.length" class="empty">暂无裁床单</view>

    <view v-for="item in items" :key="item.id" class="card">
      <view class="row between" @click="openDetail(item)">
        <view class="col grow">
          <view class="row gap8">
            <text class="title" style="font-size: 28rpx">{{ item.cutting_no }}</text>
            <text class="tag" :class="statusTagClass(item.status)">{{ statusLabel(item.status) }}</text>
          </view>
          <text class="muted">{{ item.customer_name || "—" }} · {{ item.style_no || "—" }} · {{ item.color || "—" }}</text>
          <text class="muted" v-if="item.project_code">订单 {{ item.project_code }}</text>
        </view>
        <text class="muted">›</text>
      </view>
      <view class="row between" style="margin-top: 14rpx">
        <text class="muted">{{ item.piece_qty }} 件 · {{ item.bed_count }} 床</text>
        <text class="muted">{{ formatDate(item.cutting_date) }}</text>
      </view>
      <view v-if="canWrite" class="card-actions">
        <text class="mini-link" @click="editSheet(item)">编辑</text>
        <text v-if="item.status !== 'published'" class="mini-link danger" @click="removeSheet(item)">删除</text>
      </view>
    </view>

    <CuttingSheetForm :open="formOpen" :sheet-id="editingId || undefined" @close="closeForm" @saved="onSaved" />
  </view>
</template>

<script setup lang="ts">
import { ref, computed } from "vue";
import { onLoad } from "@dcloudio/uni-app";
import { request } from "../../utils/request";
import { auth } from "../../store/auth";
import CuttingSheetForm from "../../components/CuttingSheetForm/CuttingSheetForm.vue";

interface CuttingSheet {
  id: string; cutting_no: string; status: string; customer_name: string;
  style_no: string; color: string; piece_qty: number; bed_count: number;
  cutting_date: number; project_code: string; remark: string;
}

const items = ref<CuttingSheet[]>([]);
const keyword = ref("");
const status = ref("");
const loading = ref(false);
const formOpen = ref(false);
const editingId = ref("");
const canWrite = computed(() => auth.hasPerm("cutting:write"));

const statusOptions = [
  { value: "", label: "全部" },
  { value: "draft", label: "草稿" },
  { value: "saved", label: "已保存" },
  { value: "published", label: "已发布" },
];

function statusLabel(s: string) {
  return { draft: "草稿", saved: "已保存", published: "已发布", locked: "已锁定" }[s] || s || "—";
}
function statusTagClass(s: string) {
  return s === "published" ? "tag-green" : s === "saved" ? "tag-blue" : "tag-orange";
}
function formatDate(micros: number) {
  if (!micros) return "—";
  const d = new Date(Math.floor(micros / 1000));
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

function switchStatus(value: string) {
  status.value = value;
  void load();
}

async function load() {
  loading.value = true;
  try {
    const query = new URLSearchParams();
    if (keyword.value) query.set("keyword", keyword.value);
    if (status.value) query.set("status", status.value);
    const res = await request<{ items: CuttingSheet[] }>(`/cutting-sheets?${query.toString()}`, { silent: true });
    items.value = res.items || [];
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "加载失败", icon: "none" });
  } finally {
    loading.value = false;
  }
}

function openDetail(item: CuttingSheet) {
  uni.navigateTo({ url: `/pages/cutting/detail?id=${item.id}` });
}

function closeForm() {
  formOpen.value = false;
  editingId.value = "";
}

function onSaved(id: string) {
  const wasEdit = !!editingId.value;
  closeForm();
  void load();
  if (!wasEdit && id) uni.navigateTo({ url: `/pages/cutting/detail?id=${id}` });
}

function editSheet(item: CuttingSheet) {
  editingId.value = item.id;
  formOpen.value = true;
}

async function removeSheet(item: CuttingSheet) {
  /* 删除需两次确认（流转安全要求） */
  const first = await new Promise<boolean>((resolve) => {
    uni.showModal({
      title: "删除裁床单",
      content: `确认删除 ${item.cutting_no}？其床次行与扎号明细将一并删除。`,
      success: (r) => resolve(!!r.confirm),
    });
  });
  if (!first) return;
  const second = await new Promise<boolean>((resolve) => {
    uni.showModal({
      title: "再次确认",
      content: "删除后不可恢复，且会移除相关草稿与明细记录。确定继续删除？",
      confirmText: "确定删除",
      confirmColor: "#d92d20",
      success: (r) => resolve(!!r.confirm),
    });
  });
  if (!second) return;
  try {
    await request(`/cutting-sheets/${item.id}`, { method: "DELETE" });
    uni.showToast({ title: "已删除", icon: "success" });
    void load();
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "删除失败", icon: "none" });
  }
}

onLoad(() => void load());
</script>

<style scoped>
.page { padding: 24rpx; background: #f5f7fa; min-height: 100vh; box-sizing: border-box; }
.search-row { display: flex; gap: 16rpx; align-items: center; margin-bottom: 16rpx; }
.search-row .input { flex: 1; }
.chips { white-space: nowrap; margin-bottom: 16rpx; }
.chip { display: inline-block; padding: 10rpx 24rpx; margin-right: 12rpx; border-radius: 999rpx; background: #fff; border: 1rpx solid #e2e8f0; font-size: 26rpx; color: #475569; }
.chip.on { background: #2b6cb0; border-color: #2b6cb0; color: #fff; }
.card { background: #fff; border-radius: 16rpx; padding: 24rpx; margin-bottom: 20rpx; }
.row { display: flex; align-items: center; }
.between { justify-content: space-between; }
.col { display: flex; flex-direction: column; }
.grow { flex: 1; }
.gap8 { gap: 12rpx; }
.title { font-size: 30rpx; font-weight: 600; color: #1e293b; }
.muted { color: #718096; font-size: 24rpx; margin-top: 6rpx; }
.empty { text-align: center; color: #94a3b8; padding: 80rpx 0; font-size: 26rpx; }
.tag { font-size: 20rpx; padding: 2rpx 12rpx; border-radius: 999rpx; }
.card-actions { display: flex; gap: 32rpx; margin-top: 16rpx; padding-top: 14rpx; border-top: 1rpx solid #f1f5f9; }
.mini-link { color: #2b6cb0; font-size: 26rpx; }
.mini-link.danger { color: #d92d20; }
.tag-green { background: #dcfce7; color: #166534; }
.tag-blue { background: #dbeafe; color: #1d4ed8; }
.tag-orange { background: #fef3c7; color: #b45309; }
</style>
