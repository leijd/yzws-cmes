<template>
  <BrandNavBar title="扫码方案测试" />
  <view class="page">
    <view class="card">
      <text class="card-title">逐个测试，把结果截图反馈</text>
      <text class="hint">每种方案点对应按钮启动；能出相机画面并扫到码即为可用。</text>
    </view>

    <!-- 方案一：uni.scanCode 系统扫码 -->
    <view class="card">
      <text class="card-title">① uni.scanCode 系统扫码</text>
      <text class="hint">全屏系统扫码界面，识别到第一个码即返回。</text>
      <button class="btn btn-solid btn-block" @click="testUniScanCode">启动系统扫码</button>
    </view>

    <!-- 方案二：nvue 原生 barcode 组件页 -->
    <view class="card">
      <text class="card-title">② nvue 原生扫码页（barcode 组件）</text>
      <text class="hint">独立原生页面，相机内嵌页面上半屏，支持 5 秒聚焦与多码点选。</text>
      <button class="btn btn-solid btn-block" @click="testNvueBarcode">打开 nvue 扫码页</button>
    </view>

    <!-- 方案三：plus.barcode 内嵌控件 -->
    <view class="card">
      <text class="card-title">③ plus.barcode 内嵌控件</text>
      <text class="hint">在本页上半部叠加原生扫码控件（覆盖顶部约 45% 区域）。</text>
      <button class="btn btn-solid btn-block" @click="testPlusBarcode">启动内嵌扫码</button>
      <button class="btn btn-outline btn-block" @click="stopPlusBarcode">停止并关闭</button>
    </view>

    <!-- 环境诊断 -->
    <view class="card">
      <text class="card-title">④ 环境诊断</text>
      <button class="btn btn-outline btn-block" @click="diagEnv">输出环境信息</button>
    </view>

    <!-- 日志 -->
    <view class="card">
      <view class="row-between">
        <text class="card-title" style="margin-bottom: 0">测试日志</text>
        <text class="mini-link" @click="logs = []">清空</text>
      </view>
      <scroll-view scroll-y class="log-box">
        <text v-for="(l, i) in logs" :key="i" class="log-line" :class="l.level">{{ l.time }} {{ l.text }}</text>
        <text v-if="!logs.length" class="log-line">（暂无日志）</text>
      </scroll-view>
    </view>
  </view>
</template>

<script setup lang="ts">
import { ref } from "vue";
import { onShow, onUnload } from "@dcloudio/uni-app";

const REPORT_SCAN_RESULT_KEY = "clothp_report_scan_result";
const logs = ref<{ time: string; text: string; level: string }[]>([]);

function log(text: string, level = "") {
  const d = new Date();
  const time = `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}:${String(d.getSeconds()).padStart(2, "0")}`;
  logs.value.unshift({ time, text, level });
}

/* ① uni.scanCode */
function testUniScanCode() {
  log("① 启动 uni.scanCode …");
  uni.scanCode({
    success: (res) => log(`① 成功：${res.result}`, "ok"),
    fail: (err) => log(`① 失败：${JSON.stringify(err)}`, "err"),
  });
}

/* ② nvue 原生扫码页（结果经 storage 回传，下方 onShow 接收） */
function testNvueBarcode() {
  log("② 打开 nvue 扫码页 …");
  uni.navigateTo({
    url: "/pages/report/scan-camera",
    fail: (err) => log(`② 打开失败：${JSON.stringify(err)}`, "err"),
  });
}

/* ③ plus.barcode 内嵌控件：每步都记日志，暴露具体失败点 */
let bc: any = null;
function getPlus(): any {
  return (globalThis as any).plus;
}
function testPlusBarcode() {
  // #ifdef APP-PLUS
  const p = getPlus();
  if (!p?.barcode) {
    log("③ plus.barcode 不存在", "err");
    return;
  }
  try {
    const stale = p.barcode.getBarcodeById?.("scanTest");
    if (stale) {
      try { stale.cancel(); stale.close(); } catch { /* 忽略 */ }
      log("③ 已清理残留控件");
    }
    const winHeight = uni.getSystemInfoSync().windowHeight || 640;
    bc = p.barcode.create("scanTest", [p.barcode.QR], {
      top: "0px",
      left: "0px",
      width: "100%",
      height: `${Math.round(winHeight * 0.45)}px`,
      frameColor: "#16a34a",
      scanbarColor: "#16a34a",
    });
    if (!bc) {
      log("③ create 返回空", "err");
      return;
    }
    log("③ create 成功");
    p.webview.currentWebview().append(bc);
    log("③ append 成功");
    bc.onmarked = (_t: number, code: string) => log(`③ 识别到：${code}`, "ok");
    bc.onerror = (e: any) => log(`③ onerror：${JSON.stringify(e)}`, "err");
    bc.start();
    log("③ start 已调用，请观察上半屏是否出现相机画面");
  } catch (e: any) {
    log(`③ 异常：${e?.message || e}`, "err");
  }
  // #endif
  // #ifndef APP-PLUS
  log("③ 仅 App 端可测", "err");
  // #endif
}
function stopPlusBarcode() {
  if (!bc) {
    log("③ 控件不存在或已关闭");
    return;
  }
  // #ifdef APP-PLUS
  try { bc.cancel(); } catch { /* 忽略 */ }
  try { getPlus()?.webview?.currentWebview()?.remove(bc); } catch { /* 忽略 */ }
  try { bc.close(); } catch { /* 忽略 */ }
  // #endif
  bc = null;
  log("③ 已停止并关闭");
}

/* ④ 环境诊断 */
function diagEnv() {
  // #ifdef APP-PLUS
  const p = getPlus();
  log(`④ plus 存在：${!!p}`);
  if (p) {
    log(`④ runtime：${p.runtime?.version || "?"}，通道：${p.runtime?.channel || "?"}`);
    log(`④ barcode 模块：${!!p.barcode}，QR 常量：${p.barcode?.QR}`);
    log(`④ 设备：${p.device?.vendor || "?"} ${p.device?.model || "?"}，OS：${p.os?.name || "?"} ${p.os?.version || "?"}`);
  }
  // #endif
  // #ifndef APP-PLUS
  log("④ 非 App 环境");
  // #endif
}

/* ② 的扫码结果经 storage 回传：回到本页时读取并记录 */
onShow(() => {
  const code = uni.getStorageSync(REPORT_SCAN_RESULT_KEY);
  if (code) {
    uni.removeStorageSync(REPORT_SCAN_RESULT_KEY);
    log(`② 扫码页返回结果：${code}`, "ok");
  }
});

onUnload(() => {
  if (bc) {
    // #ifdef APP-PLUS
    try { bc.cancel(); } catch { /* 忽略 */ }
    try { getPlus()?.webview?.currentWebview()?.remove(bc); } catch { /* 忽略 */ }
    try { bc.close(); } catch { /* 忽略 */ }
    // #endif
    bc = null;
  }
});
</script>

<style scoped>
.page { min-height: 100vh; background: #f5f7fa; padding: 24rpx; box-sizing: border-box; }
.card { background: #fff; border-radius: 16rpx; padding: 24rpx; margin-bottom: 20rpx; }
.card-title { display: block; font-size: 28rpx; font-weight: 600; color: #1e293b; margin-bottom: 12rpx; }
.hint { display: block; color: #718096; font-size: 24rpx; margin-bottom: 16rpx; }
.btn { border-radius: 12rpx; font-size: 27rpx; margin-top: 10rpx; }
.btn-solid { background: #2b6cb0; color: #fff; }
.btn-outline { background: #fff; color: #475569; border: 1rpx solid #cbd5e0; }
.btn-block { width: 100%; }
.row-between { display: flex; justify-content: space-between; align-items: center; margin-bottom: 12rpx; }
.mini-link { color: #2b6cb0; font-size: 24rpx; }
.log-box { max-height: 420rpx; background: #0f172a; border-radius: 12rpx; padding: 16rpx; }
.log-line { display: block; color: #d1d5db; font-size: 22rpx; line-height: 1.7; word-break: break-all; }
.log-line.ok { color: #4ade80; }
.log-line.err { color: #f87171; }
</style>
