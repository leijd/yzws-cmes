<template>
  <BrandNavBar title="考勤屏" />
  <view class="page">
    <view class="field">
      <text class="field-label">考勤点</text>
      <view class="row gap8">
        <input class="input grow" v-model.trim="point" placeholder="如 厂门口" />
        <text class="mini-btn" @click="manualRefresh">刷新</text>
      </view>
    </view>
    <view class="qr-box">
      <image v-if="qrImage" :src="qrImage" class="qr-img" mode="aspectFit" />
      <view v-else class="empty">二维码生成中…</view>
      <text v-if="expiresAt" class="muted">{{ remainSec }} 秒后失效</text>
    </view>
    <view class="hint">员工用手机「考勤 → 扫码打卡」扫描本二维码完成上下班登记。</view>
  </view>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from "vue";
import { qrSvgDataUri } from "../../utils/qrcode";
import { request } from "../../utils/request";
import { API_BASE_URL } from "../../config";

const point = ref(uni.getStorageSync("clothp_att_point") || "厂门口");
const qrImage = ref("");
const expiresAt = ref(0);
const remainSec = ref(0);
let autoTimer: ReturnType<typeof setInterval> | undefined;
let countTimer: ReturnType<typeof setInterval> | undefined;
let tenantCodeCache = "";

/* 二维码改由 utils/qrcode 以 SVG data URI 生成：纯数据计算，
 * 规避 App 端离屏 canvas 渲染不完整/截获时序问题，且自带静区。 */
function drawQr(text: string): Promise<string> {
  try {
    const uri = qrSvgDataUri(text);
    if (!uri) return Promise.reject(new Error("二维码生成失败"));
    return Promise.resolve(uri);
  } catch (e) {
    return Promise.reject(e);
  }
}

async function refresh() {
  if (!point.value.trim()) { uni.showToast({ title: "请填写考勤点", icon: "none" }); return; }
  try {
    uni.setStorageSync("clothp_att_point", point.value.trim());
    const r = await request<{ ticket: string; expires_at: number }>("/attendance/qr/refresh", {
      method: "POST",
      data: { point: point.value.trim() },
    });
    expiresAt.value = r.expires_at;
    if (!tenantCodeCache) {
      try { tenantCodeCache = (await request<any>("/tenant/profile", { silent: true }))?.code || ""; } catch { tenantCodeCache = ""; }
    }
    const url = tenantCodeCache
      ? `${API_BASE_URL}/s/${encodeURIComponent(tenantCodeCache)}/attendance?ticket=${encodeURIComponent(r.ticket)}`
      : `${API_BASE_URL}/attendance/scan?ticket=${encodeURIComponent(r.ticket)}`;
    qrImage.value = await drawQr(url);
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "刷新失败", icon: "none" });
  }
}
function manualRefresh() { qrImage.value = ""; void refresh(); }

async function ensureActive() {
  if (!point.value.trim()) return;
  try {
    /* 票据仍有效就不刷新：避免自动刷新把员工刚扫的码置为 superseded */
    const r = await request<{ active: boolean }>("/attendance/qr/current?point=" + encodeURIComponent(point.value.trim()), { silent: true });
    if (!r.active) await refresh();
  } catch { /* 静默，下个周期再试 */ }
}

onMounted(() => {
  void refresh();
  /* 每 3 秒检查票据状态：过期或被使用后才刷新，保证 60 秒有效期内码不被自动作废 */
  autoTimer = setInterval(() => void ensureActive(), 3000);
  countTimer = setInterval(() => {
    remainSec.value = Math.max(0, Math.floor((expiresAt.value - Date.now() * 1000) / 1e6));
  }, 500);
});
onBeforeUnmount(() => {
  if (autoTimer) clearInterval(autoTimer);
  if (countTimer) clearInterval(countTimer);
});
</script>

<style scoped>
.page { padding: 24rpx; background: #f5f7fa; min-height: 100vh; box-sizing: border-box; }
.field { margin-bottom: 20rpx; }
.field-label { display: block; font-size: 24rpx; color: #475569; margin-bottom: 8rpx; }
.input { background: #fff; border: 1rpx solid #e2e8f0; border-radius: 12rpx; padding: 14rpx 18rpx; font-size: 27rpx; }
.row { display: flex; align-items: center; }
.gap8 { gap: 16rpx; }
.grow { flex: 1; }
.mini-btn { flex: none; color: #2563eb; font-size: 24rpx; padding: 12rpx 24rpx; border: 1rpx solid #bfdbfe; border-radius: 10rpx; background: #eff6ff; }
.qr-box { background: #fff; border-radius: 16rpx; padding: 32rpx; display: flex; flex-direction: column; align-items: center; gap: 16rpx; }
.qr-img { width: 480rpx; height: 480rpx; }
.empty { color: #94a3b8; padding: 60rpx 0; font-size: 26rpx; }
.muted { color: #718096; font-size: 24rpx; }
.hint { margin-top: 20rpx; color: #718096; font-size: 24rpx; line-height: 1.7; }
</style>
