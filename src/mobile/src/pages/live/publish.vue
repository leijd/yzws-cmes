<template>
  <BrandNavBar title="我要开播" />
  <view class="page">
    <view v-if="!session">
      <view class="field">
        <text class="field-label required">直播间</text>
        <picker :range="roomLabels" :value="roomIndex" @change="roomIndex = Number($event.detail.value)">
          <view class="picker-box">{{ roomLabels[roomIndex] || "请选择直播间" }}</view>
        </picker>
      </view>
      <view class="field">
        <text class="field-label">场次标题（可选）</text>
        <input class="input" v-model.trim="form.title" placeholder="留空默认直播间名称" />
      </view>
      <view class="field">
        <text class="field-label">关联单据号（可选）</text>
        <input class="input" v-model.trim="form.biz_id" placeholder="如工单号 / 质检单号" />
      </view>
      <!-- #ifndef H5 -->
      <view class="field">
        <text class="field-label">推流方式</text>
        <view class="strategy-grid">
          <text v-for="opt in strategyOptions" :key="opt.value" class="strategy-chip" :class="{ active: strategy === opt.value }" @click="strategy = opt.value">{{ opt.label }}</text>
        </view>
        <view v-if="isRTMP" class="row mic-row">
          <switch :checked="micOn" color="#2563eb" style="transform: scale(0.85)" @change="onMicChange" />
          <text class="muted" style="margin-left: 8rpx">开启麦克风（关闭后纯画面推流）</text>
        </view>
      </view>
      <!-- #endif -->
      <view class="row seal-row" @click="form.seal = !form.seal">
        <checkbox :checked="form.seal" style="transform: scale(0.85)" />
        <text class="muted" style="margin-left: 8rpx">结束时把录像封存为证据</text>
      </view>
      <view v-if="errorText" class="error-text">{{ errorText }}</view>
      <button class="btn btn-live btn-block" :disabled="starting" @click="startLive">{{ starting ? "正在开启…" : "● 开始直播" }}</button>
      <text class="muted" style="margin-top: 16rpx">开播后请保持本页在前台，直播间其他人可在网页或手机端实时观看。</text>
    </view>

    <view v-else>
      <view class="row between">
        <text class="title" style="font-size: 28rpx">● 直播中</text>
        <text class="muted" style="margin:0">{{ statusText }}</text>
      </view>

      <!-- #ifdef H5 -->
      <view class="video-channel-wrap">
        <text class="video-clock-osd">{{ nowClockText }}</text>
        <video id="livePublishVideo" class="preview" autoplay muted playsinline />
      </view>
      <!-- #endif -->
      <!-- #ifndef H5 -->
      <!-- 方案 1（默认）：plus.video.createLivePusher 原生控件直接挂载在占位盒位置（原生控件会盖住同区域页面元素，时钟水印以观看端 OSD 为准，此处仅连接前可见） -->
      <view v-if="activeMode === 'plus-rtmp'" id="nativePusherSlot" class="preview preview-slot video-channel-wrap">
        <text class="video-clock-osd">{{ nowClockText }}</text>
        <text class="segment-tip-text">{{ pusherConnected ? "RTMP 推流中" : "正在打开摄像头并连接推流服务器…" }}</text>
      </view>
      <!-- 方案 2：<live-pusher> 组件（严格按 uni-app-view.umd.js 实际支持的 props：mode=SD、muted、无 autopush） -->
      <live-pusher
        v-else-if="activeMode === 'comp-rtmp'"
        id="livePusher"
        class="preview"
        :url="pushUrl"
        mode="SD"
        :muted="!micOn"
        :enable-camera="true"
        :auto-focus="true"
        :beauty="0"
        :whiteness="0"
        aspect="9:16"
        @statechange="onCompState"
        @netstatus="onCompNetStatus"
        @error="onCompError"
      >
        <cover-view class="video-clock-osd">{{ nowClockText }}</cover-view>
      </live-pusher>
      <view v-else class="preview segment-tip video-channel-wrap">
        <text class="video-clock-osd">{{ nowClockText }}</text>
        <text class="segment-tip-text">{{ modeHint }}</text>
      </view>
      <!-- #endif -->

      <view class="actions-col">
        <!-- #ifndef H5 -->
        <button v-if="activeMode === 'plus-rtmp' || activeMode === 'comp-rtmp'" class="btn btn-outline btn-block" @click="switchPusherCamera">🔄 切换前后摄像头</button>
        <button v-if="activeMode !== 'plus-rtmp' && activeMode !== 'comp-rtmp' && !recording" class="btn btn-outline btn-block" @click="startRecord">🎬 {{ activeMode === 'chooser-frames' || activeMode === 'plus-camera' ? '拍摄并推送画面帧' : '录制视频段并上传' }}</button>
        <button v-if="activeMode !== 'plus-rtmp' && activeMode !== 'comp-rtmp' && recording" class="btn btn-live btn-block" @click="stopRecord">{{ activeMode === 'plus-video' ? '⏹ 停止录像并上传本段' : '⏹ 停止循环' }}</button>
        <!-- #endif -->
        <button class="btn btn-outline btn-block" :disabled="photoBusy" @click="takePhoto">{{ photoBusy ? "拍照中…" : "📷 拍照片存入相册" }}</button>
        <button class="btn btn-danger btn-block" :disabled="ending" @click="stopLive">{{ ending ? "正在结束…" : "结束直播" }}</button>
      </view>
      <view v-if="errorText" class="error-text">{{ errorText }}</view>
    </view>

    <!-- 诊断日志 -->
    <view class="debug-panel">
      <view class="row between">
        <text class="debug-title">诊断日志</text>
        <button class="btn btn-outline btn-sm" @click="copyDebug">复制日志</button>
      </view>
      <text v-for="(line, i) in debugLog" :key="i" class="debug-line" selectable>{{ line }}</text>
      <text v-if="!debugLog.length" class="debug-line">点击开始直播后这里记录每一步结果。</text>
    </view>
  </view>
</template>

<script setup lang="ts">
import { ref, computed, nextTick, onMounted, onUnmounted } from "vue";
import { onLoad } from "@dcloudio/uni-app";
import { request, getToken } from "../../utils/request";
import { API_BASE_URL } from "../../config";

interface LiveRoom { id: string; code: string; name: string; status: string }
type PushStrategy = "plus-rtmp" | "comp-rtmp" | "segment" | "chooser-frames" | "plus-video" | "plus-camera";

const rooms = ref<LiveRoom[]>([]);
const roomIndex = ref(0);
const roomLabels = computed(() => rooms.value.map((r) => `${r.code} · ${r.name}`));
const form = ref({ title: "", biz_id: "", seal: true });
const session = ref<{ id: string } | null>(null);
const starting = ref(false);
const ending = ref(false);
const photoBusy = ref(false);
const errorText = ref("");
const statusText = ref("");
const debugLog = ref<string[]>([]);

const strategyOptions: { value: PushStrategy; label: string }[] = [
  { value: "plus-rtmp", label: "RTMP直推(推荐)" },
  { value: "comp-rtmp", label: "RTMP组件推流" },
  { value: "segment", label: "分段录制" },
  { value: "chooser-frames", label: "拍照帧直播" },
  { value: "plus-video", label: "原生录像(plus)" },
  { value: "plus-camera", label: "原生拍照(plus)" },
];
const strategy = ref<PushStrategy>("plus-rtmp");
const activeMode = ref<PushStrategy>("plus-rtmp");
const micOn = ref(true);
const recording = ref(false);
const pushUrl = ref("");
let pushUrls: string[] = [];

/* 实时当前时间水印（每秒刷新，叠加在开播预览画面上；观看端各通道亦有同款 OSD） */
function formatClockNow(d = new Date()) {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}
const nowClockText = ref(formatClockNow());
let clockTimer: ReturnType<typeof setInterval> | undefined;
const pusherConnected = ref(false);

const isRTMP = computed(() => strategy.value === "plus-rtmp" || strategy.value === "comp-rtmp");
const modeHint = computed(() => {
  if (activeMode.value === "chooser-frames" || activeMode.value === "plus-camera") {
    return "拍照帧模式：每次系统相机拍照并确认后，立即推送一帧到直播间，观众端实时更新画面。";
  }
  return "分段录制模式：用系统相机录制视频段并确认后，直接上传到直播服务器，观众端按分片播放。";
});

let segSeq = 0;
let loopStop = true;
let frameTimer: ReturnType<typeof setInterval> | undefined;
let uploadChain: Promise<void> = Promise.resolve();
let pusherWatchdog: ReturnType<typeof setTimeout> | undefined;

// #ifdef H5
let mediaStream: MediaStream | null = null;
let recorder: MediaRecorder | null = null;
// #endif

// #ifndef H5
let plusPusher: any = null;
let compPusherCtx: any = null;
let plusVideoStopFn: (() => void) | null = null;
// #endif

function setStatus(s: string) { statusText.value = s; }
function sleep(ms: number): Promise<void> { return new Promise((r) => setTimeout(r, ms)); }
function onMicChange(e: any) { micOn.value = !!e?.detail?.value; }
function sessionIDOf(): string { return session.value?.id || ""; }

function dlog(msg: string) {
  const d = new Date();
  const p = (n: number) => String(n).padStart(2, "0");
  const line = `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())} ${msg}`;
  debugLog.value = [line, ...debugLog.value].slice(0, 50);
}
function errText(e: any): string {
  return e?.errMsg || e?.message || e?.detail?.message || e?.detail?.errMsg || String(e ?? "");
}
function copyDebug() {
  if (typeof uni.setClipboardData !== "function") { uni.showToast({ title: "当前环境不支持复制", icon: "none" }); return; }
  uni.setClipboardData({
    data: debugLog.value.slice().reverse().join("\n"),
    success: () => uni.showToast({ title: "日志已复制", icon: "success" }),
    fail: () => uni.showToast({ title: "复制失败，请截屏", icon: "none" }),
  });
}

function probeCapabilities() {
  const plusObj: any = (globalThis as any).plus;
  const page = currentPage();
  dlog(`能力探测 plusVideoPusher=${typeof plusObj?.video?.createLivePusher}/${typeof plusObj?.video?.LivePusher} uploadFile=${typeof uni.uploadFile} createLivePusherContext=${typeof uni.createLivePusherContext} chooseVideo=${typeof uni.chooseVideo} plusCamera=${typeof plusObj?.camera?.getCamera} pageHasMeta=${!!page?.$page?.meta} pageWebview=${typeof page?.$getAppWebview}`);
}

function currentPage(): any {
  try {
    const pages = getCurrentPages();
    return pages && pages.length ? pages[pages.length - 1] : null;
  } catch { return null; }
}

/** 二进制上行（H5 Blob 使用）。 */
function uploadRaw(path: string, data: ArrayBuffer, mime: string): Promise<void> {
  return new Promise((resolve, reject) => {
    uni.request({
      url: API_BASE_URL + "/api/v1" + path,
      method: "POST",
      data,
      header: { Authorization: `Bearer ${getToken()}`, "Content-Type": mime },
      success: (r: any) => {
        if (r.statusCode >= 200 && r.statusCode < 300) { resolve(); return; }
        reject(new Error(`上传失败 (${r.statusCode}) ${(r.data as any)?.message || ""}`.trim()));
      },
      fail: (e: any) => reject(new Error(errText(e) || "上传失败")),
    } as any);
  });
}

/** 本地文件原生直传（uni.uploadFile 底层走 plus.uploader.createUpload，不经过 JS FileReader，彻底规避 plus.io 超时）。 */
function uploadLocalFile(apiPath: string, filePath: string, mime: string): Promise<void> {
  const sep = apiPath.includes("?") ? "&" : "?";
  const url = `${API_BASE_URL}/api/v1${apiPath}${sep}mime=${encodeURIComponent(mime)}`;
  dlog(`uploadFile 开始 path=${filePath} -> ${apiPath}`);
  return new Promise((resolve, reject) => {
    uni.uploadFile({
      url,
      filePath,
      name: "file",
      header: { Authorization: `Bearer ${getToken()}` },
      success: (r: any) => {
        if (r.statusCode >= 200 && r.statusCode < 300) {
          dlog(`uploadFile 成功 HTTP ${r.statusCode} ${apiPath}`);
          resolve();
          return;
        }
        dlog(`uploadFile 失败 HTTP ${r.statusCode} body=${String(r.data || "").slice(0, 120)}`);
        reject(new Error(`上传失败 (${r.statusCode})`));
      },
      fail: (e: any) => {
        dlog(`uploadFile 网络失败：${errText(e)} 完整=${JSON.stringify(e || "")}`);
        reject(new Error(errText(e) || "上传失败"));
      },
    });
  });
}

async function loadRooms(preferID = "") {
  try {
    const res = await request<{ items: LiveRoom[] }>("/live/rooms", { silent: true });
    rooms.value = (res.items || []).filter((r) => r.status === "active");
    const idx = rooms.value.findIndex((r) => r.id === preferID);
    if (idx >= 0) roomIndex.value = idx;
  } catch { rooms.value = []; }
}

// #ifndef H5
const PUSHER_CODE_TEXT: Record<number, string> = {
  1001: "已连接推流服务器",
  1002: "握手成功，开始推流",
  1003: "打开摄像头成功",
  1005: "调整分辨率",
  1006: "调整码率",
  1007: "首帧画面采集完成",
  1008: "编码器已启动",
  [-1301]: "打开摄像头失败",
  [-1302]: "打开麦克风失败",
  [-1303]: "视频编码失败",
  [-1304]: "音频编码失败",
  [-1307]: "网络断连",
};

function handlePusherState(source: string, e: any) {
  const d = e?.detail || e || {};
  const code = Number(d.code);
  const desc = PUSHER_CODE_TEXT[code] || d.message || "";
  dlog(`${source} statechange code=${code} ${desc}`);
  if (code === 1001 || code === 1002 || code === 1007 || code === 1008) {
    if (code === 1001 || code === 1002) {
      pusherConnected.value = true;
      setStatus("RTMP 实时推流中");
    }
  } else if (code < 0) {
    errorText.value = `推流异常 (${code})：${desc}`;
    setStatus("推流异常");
  }
}

function handlePusherNetStatus(source: string, e: any) {
  const info = e?.detail?.info || e?.detail || {};
  const kbps = Number(info.videoBitrate || info.audioBitrate || 0);
  const fps = Number(info.videoFPS || 0);
  if (kbps > 0 && !pusherConnected.value) {
    pusherConnected.value = true;
    dlog(`${source} netstatus 上行 ${kbps}kbps ${fps}fps，推流已通`);
    setStatus(`RTMP 推流中 (${kbps}kbps)`);
  }
}

function handlePusherError(source: string, e: any) {
  const msg = errText(e) + " " + JSON.stringify(e?.detail || e || "");
  dlog(`${source} error：${msg}`);
  errorText.value = `推流错误：${msg}`;
}

function onCompState(e: any) { handlePusherState("comp-rtmp", e); }
function onCompNetStatus(e: any) { handlePusherNetStatus("comp-rtmp", e); }
function onCompError(e: any) { handlePusherError("comp-rtmp", e); }

function armPusherWatchdog(label: string) {
  pusherConnected.value = false;
  if (pusherWatchdog) clearTimeout(pusherWatchdog);
  pusherWatchdog = setTimeout(() => {
    if (!pusherConnected.value && session.value && (activeMode.value === "plus-rtmp" || activeMode.value === "comp-rtmp")) {
      dlog(`${label} 10 秒未收到连接成功码(1001/1002)，请检查上方日志（不自动切模式，方便排查）`);
      errorText.value = "10 秒未连上推流服务器，请查看下方诊断日志；可结束直播换另一种推流方式。";
      setStatus("未连上推流服务器");
    }
  }, 10000);
}

function clearWatchdog() {
  if (pusherWatchdog) clearTimeout(pusherWatchdog);
  pusherWatchdog = undefined;
}

function querySlotRect(selector: string): Promise<{ top: number; left: number; width: number; height: number } | null> {
  return new Promise((resolve) => {
    try {
      uni.createSelectorQuery().select(selector).boundingClientRect((rect: any) => {
        if (rect && rect.width > 10 && rect.height > 10) resolve(rect);
        else resolve(null);
      }).exec();
    } catch { resolve(null); }
  });
}

async function authorizeCameraAndMic(): Promise<boolean> {
  const plusObj: any = (globalThis as any).plus;
  if (typeof plusObj?.android?.requestPermissions === "function") {
    const reqList = micOn.value
      ? ["android.permission.CAMERA", "android.permission.RECORD_AUDIO"]
      : ["android.permission.CAMERA"];
    try {
      const res: any = await new Promise((resolve, reject) =>
        plusObj.android.requestPermissions(reqList, resolve, reject));
      const granted: string[] = res?.granted || [];
      const camOk = granted.includes("android.permission.CAMERA");
      dlog(`Android 权限 granted=${JSON.stringify(granted)} cam=${camOk}`);
      if (camOk) return true;
      uni.showModal({
        title: "需要相机权限",
        content: "直播需要使用相机权限，请在系统设置中开启后重试。",
        showCancel: false,
      });
      return false;
    } catch (e) {
      dlog("plus 权限请求异常：" + errText(e));
    }
  }
  return true;
}

/** 方案 1（推荐）：直接调用 HTML5+ 原生 plus.video.createLivePusher，不经过 Vue 组件桥接。
 * 支持多候选推流地址：某个端口连不上（运营商封锁等）时自动换下一个。 */
async function startPlusRTMP(urls: string[]) {
  const plusObj: any = (globalThis as any).plus;
  if (!plusObj?.video || (typeof plusObj.video.createLivePusher !== "function" && typeof plusObj.video.LivePusher !== "function")) {
    throw new Error("plus.video.LivePusher 不可用（当前基座可能未勾选 LivePusher 模块）");
  }
  const candidates = urls.filter(Boolean);
  if (!candidates.length) throw new Error("服务端未下发 RTMP 推流地址");
  await nextTick();
  await sleep(300);
  const rect = await querySlotRect("#nativePusherSlot");
  const sys: any = uni.getSystemInfoSync();
  const top = rect ? Math.round(rect.top) : 130;
  const left = rect ? Math.round(rect.left) : 12;
  const width = rect ? Math.round(rect.width) : Math.max(240, (sys?.windowWidth || 360) - 24);
  const height = rect ? Math.round(rect.height) : 260;

  for (let i = 0; i < candidates.length; i++) {
    const url = candidates[i];
    const port = (url.match(/rtmp:\/\/([^/]+)/)?.[1] || "").split(":").pop();
    dlog(`尝试推流地址 ${i + 1}/${candidates.length} 端口=${port} rect=${left},${top},${width}x${height} mode=SD muted=${!micOn.value}`);

    const styles = {
      url,
      mode: "SD",
      muted: !micOn.value,
      "enable-camera": true,
      "auto-focus": true,
      beauty: 0,
      whiteness: 0,
      aspect: "9:16",
      top: `${top}px`,
      left: `${left}px`,
      width: `${width}px`,
      height: `${height}px`,
      position: "static",
    };
    const id = "clothpPusher" + Date.now();
    plusPusher = typeof plusObj.video.createLivePusher === "function"
      ? plusObj.video.createLivePusher(id, styles)
      : new plusObj.video.LivePusher(id, styles);

    let connected = false;
    let lastError = "";
    plusPusher.addEventListener("statechange", (e: any) => {
      const code = Number((e?.detail || {}).code);
      if (code === 1001 || code === 1002) connected = true;
      handlePusherState(`plus-rtmp:${port}`, e);
    });
    plusPusher.addEventListener("netstatus", (e: any) => {
      handlePusherNetStatus(`plus-rtmp:${port}`, e);
      if (pusherConnected.value) connected = true;
    });
    plusPusher.addEventListener("error", (e: any) => {
      lastError = errText(e);
      handlePusherError(`plus-rtmp:${port}`, e);
    });

    const page = currentPage();
    const wv = page?.$getAppWebview?.() || plusObj.webview?.currentWebview?.();
    if (!wv) throw new Error("无法获取当前页面 Webview");
    wv.append(plusPusher);
    dlog(`plusPusher 已 append（端口 ${port}），等待 500ms 后预览并推流`);
    setStatus(`正在连接推流服务器（端口 ${port}）…`);
    armPusherWatchdog(`plus-rtmp:${port}`);

    await sleep(500);
    if (!plusPusher || !session.value) return;
    try { plusPusher.preview(); dlog(`plusPusher.preview() 已调用（端口 ${port}）`); }
    catch (e) { dlog("plusPusher.preview() 异常：" + errText(e)); }
    await sleep(300);
    if (!plusPusher || !session.value) return;
    plusPusher.start(
      () => { dlog(`plusPusher.start() success（端口 ${port}）`); setStatus("推流已启动，等待连接…"); },
      (e: any) => { lastError = errText(e); dlog(`plusPusher.start() error（端口 ${port}）：` + lastError + " " + JSON.stringify(e || "")); }
    );
    dlog(`plusPusher.start() 已调用（端口 ${port}）`);

    // 等待最多 8 秒观察是否连上；连上则结束，未连上则换下一个候选地址
    const waitStart = Date.now();
    while (Date.now() - waitStart < 8000) {
      await sleep(400);
      if (!session.value) return;
      if (connected || pusherConnected.value) break;
    }
    if (connected || pusherConnected.value) {
      dlog(`推流已连上服务器（端口 ${port}）`);
      return;
    }
    clearWatchdog();
    dlog(`端口 ${port} 未连上（${lastError || "无连接成功码"}），释放并尝试下一个候选`);
    try { plusPusher.stop(); } catch { /* */ }
    try { plusPusher.close(); } catch { /* */ }
    plusPusher = null;
  }
  errorText.value = "所有候选推流端口均连接失败（见诊断日志），请检查手机网络是否封锁 RTMP 端口。";
  setStatus("推流未连接");
}

function stopPlusRTMP() {
  clearWatchdog();
  if (!plusPusher) return;
  try { plusPusher.stop(); } catch { /* */ }
  try { plusPusher.close(); } catch { /* */ }
  plusPusher = null;
  dlog("plusPusher 已停止并释放");
}

/** 方案 2：uni-app <live-pusher> 组件，按框架源码要求传 getCurrentPages 末页实例，且无参调 startPreview + start。 */
async function startCompRTMP() {
  await nextTick();
  await sleep(700);
  const page = currentPage();
  if (!page || !page.$page) throw new Error("无法获取页面实例 ($page 为空)");
  compPusherCtx = uni.createLivePusherContext("livePusher", page);
  dlog(`comp-rtmp 上下文已创建 pageId=${page.$page.id}`);
  armPusherWatchdog("comp-rtmp");
  setStatus("正在开启预览并推流…");
  compPusherCtx.startPreview();
  dlog("comp-rtmp startPreview() 已调用");
  await sleep(400);
  if (!session.value || activeMode.value !== "comp-rtmp") return;
  compPusherCtx.start();
  dlog("comp-rtmp start() 无参已调用");
}

function stopCompRTMP() {
  clearWatchdog();
  try { compPusherCtx?.stop(); } catch { /* */ }
  compPusherCtx = null;
}

function switchPusherCamera() {
  try {
    if (activeMode.value === "plus-rtmp" && plusPusher) { plusPusher.switchCamera(); dlog("plusPusher 切换摄像头"); }
    else if (activeMode.value === "comp-rtmp" && compPusherCtx) { compPusherCtx.switchCamera(); dlog("compPusher 切换摄像头"); }
  } catch (e) { uni.showToast({ title: errText(e) || "切换失败", icon: "none" }); }
}

/** 分段录制（uni.chooseVideo + uni.uploadFile 原生直传） */
async function startSegmentLoop() {
  if (recording.value) return;
  recording.value = true;
  loopStop = false;
  try {
    while (!loopStop && session.value) {
      try {
        dlog("打开系统相机录制视频段…");
        const res: any = await new Promise((resolve, reject) =>
          uni.chooseVideo({ sourceType: ["camera"], compressed: true, maxDuration: 30, camera: "back", success: resolve, fail: reject }));
        const path = res.tempFilePath as string;
        if (!path || loopStop || !session.value) break;
        const seq = ++segSeq;
        await uploadLocalFile(`/live/sessions/${sessionIDOf()}/segments?seq=${seq}`, path, "video/mp4");
        setStatus(`分段直播中 · 已上传 ${seq} 段`);
      } catch (e) {
        const msg = errText(e);
        dlog("分段录制结束/失败：" + msg);
        if (!/cancel/i.test(msg)) uni.showToast({ title: msg || "录制结束", icon: "none" });
        break;
      }
    }
  } finally {
    recording.value = false;
    loopStop = true;
  }
}

/** 拍照帧直播（uni.chooseImage + uni.uploadFile 原生直传） */
async function startChooserFrameLoop() {
  if (recording.value) return;
  recording.value = true;
  loopStop = false;
  let frameNo = 0;
  try {
    while (!loopStop && session.value) {
      try {
        const res: any = await new Promise((resolve, reject) =>
          uni.chooseImage({ count: 1, sourceType: ["camera"], sizeType: ["compressed"], success: resolve, fail: reject }));
        const path = res.tempFilePaths?.[0] as string;
        if (!path || loopStop || !session.value) break;
        await uploadLocalFile(`/live/sessions/${sessionIDOf()}/frames`, path, "image/jpeg");
        frameNo++;
        setStatus(`拍照帧直播中 · 已推送 ${frameNo} 帧`);
      } catch (e) {
        dlog("拍照帧结束：" + errText(e));
        break;
      }
    }
  } finally {
    recording.value = false;
    loopStop = true;
  }
}

/** plus.camera 拍照帧（原生相机 + uni.uploadFile 直传） */
async function startPlusCameraLoop() {
  if (recording.value) return;
  recording.value = true;
  loopStop = false;
  let frameNo = 0;
  const plusObj: any = (globalThis as any).plus;
  try {
    while (!loopStop && session.value) {
      try {
        const cam = plusObj.camera.getCamera(1);
        const path: string = await new Promise((resolve, reject) =>
          cam.captureImage((p: string) => resolve(p), reject, { filename: "_doc/frame-" + Date.now() + ".jpg", format: "jpg", index: 1 }));
        if (!path || loopStop || !session.value) break;
        await uploadLocalFile(`/live/sessions/${sessionIDOf()}/frames`, path, "image/jpeg");
        frameNo++;
        setStatus(`原生拍照帧中 · 已推送 ${frameNo} 帧`);
      } catch (e) {
        dlog("plus 拍照帧结束：" + errText(e) + " " + JSON.stringify(e || ""));
        break;
      }
    }
  } finally {
    recording.value = false;
    loopStop = true;
  }
}

/** plus.camera 录像分段（原生录像 + uni.uploadFile 直传） */
async function startPlusVideoLoop() {
  if (recording.value) return;
  recording.value = true;
  loopStop = false;
  const plusObj: any = (globalThis as any).plus;
  try {
    while (!loopStop && session.value) {
      try {
        const cam = plusObj.camera.getCamera(1);
        const filename = "_doc/seg-" + Date.now() + ".mp4";
        const path: string = await new Promise((resolve, reject) => {
          let done = false;
          const ok = (r: any) => { if (!done) { done = true; resolve(typeof r === "string" ? r : filename); } };
          const bad = (e: any) => { if (!done) { done = true; reject(e); } };
          plusVideoStopFn = () => { try { cam.stopVideoCapture(); } catch (e) { bad(e); } };
          cam.startVideoCapture(ok, bad, { filename, format: "mp4", index: 1 });
        });
        plusVideoStopFn = null;
        if (!path || !session.value) break;
        const seq = ++segSeq;
        await uploadLocalFile(`/live/sessions/${sessionIDOf()}/segments?seq=${seq}`, path, "video/mp4");
        setStatus(`原生录像中 · 已上传 ${seq} 段`);
      } catch (e) {
        dlog("plus 录像结束：" + errText(e) + " " + JSON.stringify(e || ""));
        break;
      }
    }
  } finally {
    recording.value = false;
    loopStop = true;
    plusVideoStopFn = null;
  }
}

function startRecord() {
  if (activeMode.value === "segment") void startSegmentLoop();
  else if (activeMode.value === "chooser-frames") void startChooserFrameLoop();
  else if (activeMode.value === "plus-camera") void startPlusCameraLoop();
  else if (activeMode.value === "plus-video") void startPlusVideoLoop();
}

function stopRecord() {
  loopStop = true;
  if (activeMode.value === "plus-video") {
    try { plusVideoStopFn?.(); } catch { /* */ }
  }
  uni.showToast({ title: "已请求停止", icon: "none" });
}

async function nativeTakePhoto() {
  if (activeMode.value === "plus-rtmp" && plusPusher) {
    const snapPath = await new Promise<string>((resolve, reject) => {
      plusPusher.snapshot(
        (res: any) => {
          const p = typeof res === "string" ? res : (res?.message?.tempImagePath || res?.tempImagePath || res?.tempFilePath || "");
          if (p) resolve(p); else reject(new Error("快照未返回路径：" + JSON.stringify(res || "")));
        },
        (e: any) => reject(new Error(errText(e) || "推流快照失败"))
      );
    });
    await uploadLocalFile(`/live/sessions/${sessionIDOf()}/photos`, snapPath, "image/jpeg");
    return;
  }
  const res: any = await new Promise((resolve, reject) =>
    uni.chooseImage({ count: 1, sourceType: ["camera"], sizeType: ["compressed"], success: resolve, fail: reject }));
  const path = res.tempFilePaths?.[0] as string;
  if (!path) throw new Error("未拿到照片");
  await uploadLocalFile(`/live/sessions/${sessionIDOf()}/photos`, path, "image/jpeg");
}
// #endif

// #ifdef H5
function canvasBlobFromVideo(video: HTMLVideoElement, maxW: number, quality: number): Promise<Blob | null> {
  return new Promise((resolve) => {
    const w = video.videoWidth || 854;
    const scale = Math.min(1, maxW / w);
    const canvas = document.createElement("canvas");
    canvas.width = Math.max(2, Math.round(w * scale));
    canvas.height = Math.max(2, Math.round((video.videoHeight || 480) * scale));
    const ctx = canvas.getContext("2d");
    if (!ctx) { resolve(null); return; }
    ctx.drawImage(video, 0, 0, canvas.width, canvas.height);
    // 在推送帧/照片右上角叠加当前时间水印（观众端帧回退画面与封存照片携带同一时刻）
    const ts = formatClockNow();
    const fontSize = Math.max(12, Math.round(canvas.width * 0.022));
    ctx.font = `600 ${fontSize}px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace`;
    const padX = Math.round(fontSize * 0.6), padY = Math.round(fontSize * 0.35);
    const tw = ctx.measureText(ts).width;
    const boxW = tw + padX * 2, boxH = fontSize + padY * 2;
    const boxX = Math.max(6, canvas.width - boxW - 10), boxY = 10;
    ctx.fillStyle = "rgba(15, 23, 42, 0.68)";
    ctx.fillRect(boxX, boxY, boxW, boxH);
    ctx.fillStyle = "#ffffff";
    ctx.textBaseline = "top";
    ctx.fillText(ts, boxX + padX, boxY + padY);
    canvas.toBlob((b) => resolve(b), "image/jpeg", quality);
  });
}
async function startH5Publish(sessionID: string) {
  const nav: any = navigator as any;
  if (!nav.mediaDevices?.getUserMedia) throw new Error("当前浏览器不支持摄像头推流，请用 App 开播");
  mediaStream = await nav.mediaDevices.getUserMedia({ video: { facingMode: "environment" }, audio: false });
  await nextTick();
  const videoEl = document.getElementById("livePublishVideo") as unknown as HTMLVideoElement | null;
  if (videoEl) { videoEl.srcObject = mediaStream; await (videoEl.play() as any).catch(() => {}); }
  segSeq = 0;
  uploadChain = Promise.resolve();
  if (typeof MediaRecorder !== "undefined" && mediaStream) {
    const mime = ["video/webm;codecs=vp9", "video/webm;codecs=vp8", "video/webm", "video/mp4"].find((m) => MediaRecorder.isTypeSupported(m)) || "";
    recorder = new MediaRecorder(mediaStream, mime ? { mimeType: mime } : undefined);
    recorder.ondataavailable = (e: BlobEvent) => {
      if (!e.data || e.data.size === 0) return;
      const seq = ++segSeq;
      const blob = e.data;
      uploadChain = uploadChain.then(async () => {
        await uploadRaw(`/live/sessions/${sessionID}/segments?seq=${seq}`, await blob.arrayBuffer(), blob.type || mime || "video/webm");
        setStatus(`已上传 ${seq} 个视频分片`);
      }).catch(() => {});
    };
    recorder.start(6000);
  }
  let frameBusy = false;
  frameTimer = setInterval(async () => {
    if (frameBusy) return;
    const v = document.getElementById("livePublishVideo") as unknown as HTMLVideoElement | null;
    if (!v || v.readyState < 2) return;
    frameBusy = true;
    try {
      const blob = await canvasBlobFromVideo(v, 854, 0.7);
      if (blob) await uploadRaw(`/live/sessions/${sessionID}/frames`, await blob.arrayBuffer(), "image/jpeg");
    } catch { /* */ } finally { frameBusy = false; }
  }, 800);
}
async function stopH5Publish() {
  if (frameTimer) clearInterval(frameTimer);
  frameTimer = undefined;
  try { if (recorder && recorder.state !== "inactive") recorder.stop(); } catch { /* */ }
  mediaStream?.getTracks().forEach((t) => t.stop());
  mediaStream = null; recorder = null;
  await uploadChain.catch(() => {});
}
async function h5TakePhoto(sessionID: string) {
  const v = document.getElementById("livePublishVideo") as unknown as HTMLVideoElement | null;
  if (!v) throw new Error("预览未就绪");
  const blob = await canvasBlobFromVideo(v, 1600, 0.85);
  if (!blob) throw new Error("拍照失败");
  await uploadRaw(`/live/sessions/${sessionID}/photos`, await blob.arrayBuffer(), "image/jpeg");
}
// #endif

async function startLive() {
  errorText.value = "";
  const room = rooms.value[roomIndex.value];
  if (!room) { errorText.value = "请选择直播间"; return; }
  starting.value = true;
  try {
    // #ifndef H5
    if (!(await authorizeCameraAndMic())) { starting.value = false; return; }
    // #endif
    const s = await request<{ id: string; publish_rtmp_url?: string; publish_rtmp_urls?: string[] }>(`/live/rooms/${room.id}/sessions`, {
      method: "POST",
      data: {
        title: form.value.title || undefined,
        biz_type: form.value.biz_id ? "general" : undefined,
        biz_id: form.value.biz_id || undefined,
      },
    });
    session.value = s;
    activeMode.value = strategy.value;
    pushUrl.value = s.publish_rtmp_url || "";
    pushUrls = (s.publish_rtmp_urls && s.publish_rtmp_urls.length ? s.publish_rtmp_urls : (s.publish_rtmp_url ? [s.publish_rtmp_url] : []));
    segSeq = 0;
    dlog(`场次已创建 id=${s.id} 策略=${activeMode.value} 候选推流地址=${pushUrls.length} 首个=${pushUrls[0] ? pushUrls[0].slice(0, 70) + "…" : "(空)"}`);
    try { uni.setKeepScreenOn({ keepScreenOn: true }); } catch { /* */ }

    // #ifdef H5
    await startH5Publish(s.id);
    setStatus("画面推送中");
    // #endif
    // #ifndef H5
    if (activeMode.value === "plus-rtmp") {
      if (!pushUrls.length) throw new Error("服务端未下发 RTMP 推流地址");
      await startPlusRTMP(pushUrls);
    } else if (activeMode.value === "comp-rtmp") {
      if (!pushUrl.value) throw new Error("服务端未下发 RTMP 推流地址");
      await startCompRTMP();
    } else {
      startRecord();
    }
    // #endif
  } catch (e) {
    dlog("开播失败：" + errText(e));
    errorText.value = errText(e) || "开播失败";
    if (session.value) {
      // #ifndef H5
      stopPlusRTMP();
      stopCompRTMP();
      // #endif
      try { await request(`/live/sessions/${session.value.id}/end`, { method: "POST", data: { seal: false } }); } catch { /* */ }
      session.value = null;
    }
  } finally {
    starting.value = false;
  }
}

async function takePhoto() {
  if (!session.value || photoBusy.value) return;
  photoBusy.value = true;
  errorText.value = "";
  try {
    // #ifdef H5
    await h5TakePhoto(session.value.id);
    // #endif
    // #ifndef H5
    await nativeTakePhoto();
    // #endif
    uni.showToast({ title: "照片已存入相册", icon: "success" });
  } catch (e) {
    errorText.value = errText(e) || "拍照失败";
  } finally { photoBusy.value = false; }
}

async function stopLive() {
  if (!session.value || ending.value) return;
  ending.value = true;
  try { uni.setKeepScreenOn({ keepScreenOn: false }); } catch { /* */ }
  loopStop = true;
  // #ifdef H5
  await stopH5Publish();
  // #endif
  // #ifndef H5
  stopPlusRTMP();
  stopCompRTMP();
  try { plusVideoStopFn?.(); } catch { /* */ }
  // #endif
  const sid = session.value.id;
  session.value = null;
  try {
    const r = await request<{ evidence_clip_id?: string }>(`/live/sessions/${sid}/end`, {
      method: "POST", data: { seal: form.value.seal },
    });
    uni.showToast({ title: r.evidence_clip_id ? "已结束并封存" : "直播已结束", icon: "success" });
  } catch (e) {
    uni.showToast({ title: errText(e) || "结束失败", icon: "none" });
  } finally { ending.value = false; }
}

onLoad((options: any) => {
  probeCapabilities();
  void loadRooms(options?.room_id || "");
});
onMounted(() => {
  clockTimer = setInterval(() => { nowClockText.value = formatClockNow(); }, 1000);
  if (!session.value) void loadRooms();
});
onUnmounted(() => {
  if (clockTimer) clearInterval(clockTimer);
  loopStop = true;
  clearWatchdog();
  if (frameTimer) clearInterval(frameTimer);
  // #ifdef H5
  mediaStream?.getTracks().forEach((t) => t.stop());
  // #endif
  // #ifndef H5
  stopPlusRTMP();
  stopCompRTMP();
  // #endif
});
</script>

<style scoped>
.page { padding: 24rpx; background: #f5f7fa; min-height: 100vh; box-sizing: border-box; }
.field { margin-bottom: 18rpx; }
.field-label { display: block; font-size: 24rpx; color: #475569; margin-bottom: 8rpx; }
.field-label.required::after { content: " *"; color: #d92d20; }
.input { background: #f8fafc; border: 1rpx solid #e2e8f0; border-radius: 12rpx; padding: 14rpx 18rpx; font-size: 27rpx; }
.picker-box { background: #f8fafc; border: 1rpx solid #e2e8f0; border-radius: 12rpx; padding: 14rpx 18rpx; font-size: 27rpx; color: #2d3748; }
.row { display: flex; align-items: center; }
.between { justify-content: space-between; }
.title { font-size: 30rpx; font-weight: 600; color: #dc2626; }
.muted { display: block; color: #718096; font-size: 23rpx; margin-top: 6rpx; }
.seal-row { margin-bottom: 20rpx; }
.preview { width: 100%; height: 560rpx; border-radius: 16rpx; margin: 16rpx 0; background: #0f172a; }
.video-channel-wrap { position: relative; }
.video-clock-osd { position: absolute; top: 28rpx; right: 20rpx; z-index: 9; padding: 6rpx 16rpx; border-radius: 8rpx; background: rgba(15, 23, 42, 0.72); color: #ffffff; font-size: 22rpx; font-weight: 600; }
.preview-slot { display: flex; align-items: center; justify-content: center; }
.actions-col { display: flex; flex-direction: column; gap: 14rpx; }
.btn { border-radius: 12rpx; padding: 20rpx 24rpx; font-size: 28rpx; }
.btn-block { width: 100%; }
.btn-sm { font-size: 22rpx; padding: 6rpx 16rpx; }
.btn-live { background: #dc2626; color: #fff; font-weight: 700; }
.btn-danger { background: #fff; color: #dc2626; border: 1rpx solid #dc2626; }
.btn-outline { background: #fff; color: #1d4ed8; border: 1rpx solid #2563eb; }
.btn[disabled] { opacity: 0.5; }
.error-text { color: #d92d20; font-size: 24rpx; margin: 12rpx 0; }
.strategy-grid { display: flex; flex-wrap: wrap; gap: 12rpx; }
.strategy-chip { font-size: 24rpx; padding: 10rpx 22rpx; border-radius: 999rpx; background: #f1f5f9; color: #475569; border: 1rpx solid #e2e8f0; }
.strategy-chip.active { background: #2563eb; color: #fff; border-color: #2563eb; font-weight: 700; }
.mic-row { margin-top: 14rpx; }
.segment-tip { display: flex; align-items: center; justify-content: center; padding: 0 32rpx; box-sizing: border-box; }
.segment-tip-text { color: #cbd5e1; font-size: 25rpx; line-height: 1.6; text-align: center; }
.debug-panel { margin-top: 24rpx; background: #0f172a; border-radius: 12rpx; padding: 16rpx 20rpx; }
.debug-title { color: #e2e8f0; font-size: 24rpx; font-weight: 600; }
.debug-line { display: block; color: #94a3b8; font-size: 21rpx; line-height: 1.5; margin-top: 8rpx; word-break: break-all; }
</style>
