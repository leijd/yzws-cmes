<template>
  <BrandNavBar title="考勤" />
  <view class="page">
    <view class="tabs">
      <view class="tab" :class="{ active: tab === 'scan' }" @click="tab = 'scan'">扫码打卡</view>
      <view class="tab" :class="{ active: tab === 'mine' }" @click="switchMine">我的考勤</view>
    </view>

    <!-- 打卡 -->
    <view v-if="tab === 'scan'" class="card">
      <view class="field">
        <text class="field-label">考勤类型</text>
        <view class="att-types">
          <view class="att-type" :class="{ on: attType === 'in' }" @click="attType = 'in'">上班</view>
          <view class="att-type" :class="{ on: attType === 'out' }" @click="attType = 'out'">下班</view>
        </view>
      </view>
      <button class="btn btn-solid btn-block btn-lg" :disabled="scanning" @click="scan">{{ scanning ? "处理中…" : "扫 码 打 卡" }}</button>
      <view class="field" style="margin-top: 20rpx">
        <text class="field-label">二维码失效时手动输入票据</text>
        <view class="row gap8">
          <input class="input grow" v-model.trim="manualTicket" placeholder="粘贴票据内容" />
          <text class="mini-btn" @click="submit(manualTicket)">打卡</text>
        </view>
      </view>
      <view v-if="notice" class="notice">{{ notice }}</view>
    </view>

    <!-- 我的考勤 -->
    <view v-else class="card">
      <view v-if="loading" class="empty">加载中…</view>
      <view v-else-if="!myRecords.length" class="empty">暂无考勤记录</view>
      <view v-for="r in myRecords" :key="r.id" class="rec-row">
        <text class="tag" :class="r.att_type === 'in' ? 'tag-green' : 'tag-blue'">{{ r.att_type === "in" ? "上班" : "下班" }}</text>
        <view class="grow">
          <text class="rec-time">{{ formatTime(r.att_at) }}</text>
          <text class="muted">考勤点 {{ r.att_point || "—" }}</text>
        </view>
      </view>
    </view>
  </view>
</template>

<script setup lang="ts">
import { ref } from "vue";
import { onShow } from "@dcloudio/uni-app";
import { request } from "../../utils/request";

/* App 端走原生扫码页（2 秒聚焦），结果经本地存储回传 */
const SCAN_RESULT_KEY = "clothp_report_scan_result";

const tab = ref<"scan" | "mine">("scan");
const attType = ref<"in" | "out">("in");
const manualTicket = ref("");
const scanning = ref(false);
const notice = ref("");
const myRecords = ref<any[]>([]);
const loading = ref(false);

/* 票据解析：兼容整段 URL（?ticket=xxx）与纯票据文本 */
function parseTicket(raw: string): string {
  const text = (raw || "").trim();
  if (!text) return "";
  const m = text.match(/[?&]ticket=([^&\s]+)/);
  return decodeURIComponent(m ? m[1] : text);
}

function formatTime(micros: number) {
  if (!micros) return "—";
  const d = new Date(Math.floor(micros / 1000));
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}

async function submit(raw: string) {
  const ticket = parseTicket(raw);
  if (!ticket) { uni.showToast({ title: "请先扫码或输入票据", icon: "none" }); return; }
  scanning.value = true;
  notice.value = "";
  try {
    const res = await request<{ att_type: string; att_at: number; point: string }>("/attendance/scan", {
      method: "POST",
      data: { ticket, att_type: attType.value, device_info: "mobile-app" },
    });
    notice.value = `${res.att_type === "in" ? "上班" : "下班"}打卡成功 · ${formatTime(res.att_at)} · ${res.point || ""}`;
    uni.showToast({ title: "打卡成功", icon: "success" });
    manualTicket.value = "";
  } catch (e) {
    notice.value = (e as Error).message || "打卡失败";
  } finally {
    scanning.value = false;
  }
}

function scan() {
  // #ifdef H5
  uni.showToast({ title: "H5 请用下方手动输入", icon: "none" });
  // #endif
  // #ifdef APP-PLUS
  uni.navigateTo({ url: "/pages/report/scan-camera" });
  // #endif
  // #ifndef H5 || APP-PLUS
  uni.scanCode({
    success: (res) => submit(res.result || ""),
    fail: () => {},
  });
  // #endif
}

/* 从扫码页返回：取结果直接打卡 */
onShow(() => {
  const code = uni.getStorageSync(SCAN_RESULT_KEY);
  if (code) {
    uni.removeStorageSync(SCAN_RESULT_KEY);
    void submit(String(code));
  }
});

async function switchMine() {
  tab.value = "mine";
  loading.value = true;
  try {
    const res = await request<{ items: any[] }>("/attendance/my", { silent: true });
    myRecords.value = res.items || [];
  } catch { myRecords.value = []; }
  finally { loading.value = false; }
}
</script>

<style scoped>
.page { padding: 24rpx; background: #f5f7fa; min-height: 100vh; box-sizing: border-box; }
.tabs { display: flex; gap: 12rpx; background: #eef2f7; border-radius: 12rpx; padding: 6rpx; margin-bottom: 20rpx; }
.tab { flex: 1; text-align: center; padding: 14rpx 0; border-radius: 10rpx; color: #475569; font-size: 28rpx; }
.tab.active { background: #fff; color: #2563eb; font-weight: 600; }
.card { background: #fff; border-radius: 16rpx; padding: 24rpx; }
.field { margin-bottom: 16rpx; }
.field-label { display: block; font-size: 24rpx; color: #475569; margin-bottom: 8rpx; }
.input { background: #f8fafc; border: 1rpx solid #e2e8f0; border-radius: 12rpx; padding: 14rpx 18rpx; font-size: 27rpx; }
.att-types { display: flex; gap: 16rpx; }
.att-type { flex: 1; text-align: center; padding: 20rpx 0; border: 1rpx solid #e2e8f0; border-radius: 12rpx; font-size: 30rpx; color: #475569; background: #f8fafc; }
.att-type.on { border-color: #2563eb; background: #ebf4ff; color: #2563eb; font-weight: 600; }
.btn { border-radius: 12rpx; padding: 16rpx 0; font-size: 29rpx; margin-top: 12rpx; }
.btn-solid { background: #2563eb; color: #fff; }
.btn-block { width: 100%; }
.btn-lg { padding: 24rpx 0; font-size: 32rpx; }
.row { display: flex; align-items: center; }
.gap8 { gap: 16rpx; }
.grow { flex: 1; }
.mini-btn { flex: none; color: #2563eb; font-size: 24rpx; padding: 12rpx 24rpx; border: 1rpx solid #bfdbfe; border-radius: 10rpx; background: #eff6ff; }
.notice { margin-top: 16rpx; padding: 16rpx 20rpx; background: #f0fdf4; border: 1rpx solid #bbf7d0; border-radius: 12rpx; color: #15803d; font-size: 25rpx; }
.empty { text-align: center; color: #94a3b8; padding: 60rpx 0; font-size: 26rpx; }
.rec-row { display: flex; align-items: center; gap: 16rpx; padding: 18rpx 0; border-bottom: 1rpx solid #f1f5f9; }
.rec-time { display: block; font-size: 27rpx; color: #2d3748; font-weight: 600; }
.muted { color: #718096; font-size: 23rpx; }
.tag { font-size: 22rpx; padding: 4rpx 16rpx; border-radius: 999rpx; flex: none; }
.tag-green { background: #dcfce7; color: #15803d; }
.tag-blue { background: #dbeafe; color: #1d4ed8; }
</style>
