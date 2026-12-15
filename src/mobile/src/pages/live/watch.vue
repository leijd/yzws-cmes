<template>
  <BrandNavBar title="观看直播" />
  <view class="page">
    <view class="card">
      <view class="row between">
        <text class="title">{{ sessionTitle || "直播" }}</text>
        <text class="tag" :class="status === 'live' ? 'tag-red' : 'tag-gray'">{{ status === 'live' ? '● 直播中' : '已结束' }}</text>
      </view>
      <text class="muted">主播 {{ hostName || '—' }} · {{ status === 'live' ? (publisherOnline ? '推流中' : '主播暂未推送画面') : '可观看分片回放' }}</text>

      <!-- 实时画面：App 端 .vue 的 <live-player> 是空壳，必须用 <video :is-live="true"> 调原生 VideoPlayer 播放 RTMP 直播流；失败回退帧轮询 -->
      <view class="video-channel-wrap">
        <video v-if="livePlayerUrl" class="live-frame" :src="livePlayerUrl" :is-live="true" :autoplay="true" :controls="true" @error="onLivePlayerError">
          <cover-view class="video-clock-osd">{{ nowClockText }}</cover-view>
        </video>
        <view v-else-if="frameSrc && frameOk" class="frame-box">
          <image class="live-frame" :src="frameSrc" mode="aspectFit" @error="onFrameError" />
          <text class="video-clock-osd">{{ nowClockText }}</text>
        </view>
        <view v-else class="live-placeholder">
          <text class="video-clock-osd">{{ nowClockText }}</text>
          <text>{{ status === 'live' ? '等待主播画面…' : '直播已结束，下方视频分片可回放' }}</text>
        </view>
      </view>
    </view>

    <view class="card">
      <view class="row between">
        <text class="section-title" style="margin:0">视频回放（分片顺序播放）</text>
        <button class="btn btn-outline btn-sm" :disabled="!segments.length" @click="followLatest">跟到最新</button>
      </view>
      <view v-if="currentVideoUrl" class="video-channel-wrap">
        <video class="live-video" :src="currentVideoUrl" controls autoplay playsinline @ended="onVideoEnded">
          <cover-view class="video-clock-osd">{{ nowClockText }}</cover-view>
        </video>
      </view>
      <view v-else class="empty">暂无视频分片（主播开播约 6 秒后出现）</view>
      <view class="seg-row" v-if="segments.length">
        <text v-for="(sg, i) in segments" :key="sg.seq" class="seg-chip" :class="{ active: i === segIndex }" @click="segIndex = i">片{{ sg.seq }}</text>
      </view>
    </view>

    <view class="card">
      <text class="section-title" style="margin:0">直播照片（{{ photos.length }}）</text>
      <view v-if="photos.length" class="photo-grid">
        <image v-for="ph in photos" :key="ph.seq" class="photo" :src="absUrl(ph.content_url)" mode="aspectFill" @click="previewPhoto(ph)" />
      </view>
      <view v-else class="empty">暂无照片</view>
    </view>
  </view>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from "vue";
import { onLoad } from "@dcloudio/uni-app";
import { request } from "../../utils/request";
import { API_BASE_URL } from "../../config";

interface MediaItem {
  seq: number; kind: string; mime_type: string; size_bytes: number;
  duration_ms: number; created_at: number; content_url: string;
}
interface WatchTicket {
  ticket: string; frame_url: string; stream_url: string; events_url: string;
  flv_url?: string; rtmp_url?: string;
  session: { id: string; title?: string; host_name?: string; status: string; publisher_online?: boolean };
}

const sessionID = ref("");
const sessionTitle = ref("");
const hostName = ref("");
const status = ref("");
const publisherOnline = ref(false);
const ticket = ref<WatchTicket | null>(null);
const frameBust = ref(0);
const frameOk = ref(true);
const segments = ref<MediaItem[]>([]);
const photos = ref<MediaItem[]>([]);
const segIndex = ref(-1);

let pollTimer: ReturnType<typeof setInterval> | undefined;
let frameTimer: ReturnType<typeof setInterval> | undefined;
let clockTimer: ReturnType<typeof setInterval> | undefined;

function formatClockNow(d = new Date()) {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}
const nowClockText = ref(formatClockNow());

const livePlayerError = ref(false);
/* SRS RTMP 直拉地址（仅直播中且未报错时使用；报错后回退到帧轮询） */
const livePlayerUrl = computed(() => {
  if (!ticket.value?.rtmp_url || status.value !== "live" || livePlayerError.value) return "";
  return absUrl(ticket.value.rtmp_url);
});
function onLivePlayerError(e: any) {
  console.warn("[live-player]", e);
  livePlayerError.value = true;
}

const frameSrc = computed(() => {
  if (!ticket.value) return "";
  return absUrl(ticket.value.frame_url) + (ticket.value.frame_url.includes("?") ? "&" : "?") + "t=" + frameBust.value;
});
const currentVideoUrl = computed(() => {
  if (segIndex.value < 0 || !segments.value[segIndex.value]) return "";
  return absUrl(segments.value[segIndex.value].content_url);
});

function absUrl(url: string) {
  if (!url) return "";
  if (url.startsWith("http")) return url;
  return API_BASE_URL + url;
}
function onFrameError() {
  frameOk.value = false;
}
function onVideoEnded() {
  if (segIndex.value < segments.value.length - 1) segIndex.value++;
}
function followLatest() {
  if (segments.value.length) segIndex.value = segments.value.length - 1;
}
function previewPhoto(ph: MediaItem) {
  uni.previewImage({ urls: photos.value.map(p => absUrl(p.content_url)), current: absUrl(ph.content_url) });
}

async function loadMedia() {
  if (!sessionID.value) return;
  try {
    const [v, p] = await Promise.all([
      request<{ items: MediaItem[] }>(`/live/sessions/${sessionID.value}/media?kind=video`, { silent: true }),
      request<{ items: MediaItem[] }>(`/live/sessions/${sessionID.value}/media?kind=image`, { silent: true }),
    ]);
    const wasFollowing = segIndex.value >= segments.value.length - 1 && segments.value.length > 0;
    // 后端每次轮询会重新签发票据，content_url 字符串每次都不同；
    // 若每次整体替换，播放器 src 每次变化会从头重播。保留已加载分片的原地址，只追加新分片。
    const incomingVideo = v.items || [];
    const oldVideoBySeq = new Map(segments.value.map((x) => [x.seq, x]));
    segments.value = incomingVideo.map((item) => {
      const old = oldVideoBySeq.get(item.seq);
      return old?.content_url ? { ...item, content_url: old.content_url } : item;
    });
    const incomingPhoto = p.items || [];
    const oldPhotoBySeq = new Map(photos.value.map((x) => [x.seq, x]));
    photos.value = incomingPhoto.map((item) => {
      const old = oldPhotoBySeq.get(item.seq);
      return old?.content_url ? { ...item, content_url: old.content_url } : item;
    });
    if (segments.value.length && segIndex.value < 0) segIndex.value = 0;
    else if (wasFollowing) segIndex.value = segments.value.length - 1;
  } catch { /* 保持旧列表 */ }
}

async function init() {
  if (!sessionID.value) return;
  try {
    const detail = await request<{ title?: string; host_name?: string; status: string; publisher_online?: boolean }>(
      `/live/sessions/${sessionID.value}`, { silent: true });
    sessionTitle.value = detail.title || "";
    hostName.value = detail.host_name || "";
    status.value = detail.status;
    publisherOnline.value = !!detail.publisher_online;
    const t = await request<WatchTicket>(`/live/sessions/${sessionID.value}/watch-ticket`, { silent: true });
    ticket.value = t;
    if (t.session) {
      status.value = t.session.status || status.value;
      publisherOnline.value = !!t.session.publisher_online;
    }
    frameOk.value = true;
    await loadMedia();
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "加载直播失败", icon: "none" });
  }
  // 画面帧轮询（约 0.9 秒）+ 分片/状态轮询（约 4 秒）
  frameTimer = setInterval(() => { frameBust.value = Date.now(); }, 900);
  pollTimer = setInterval(() => { void loadMedia(); }, 4000);
}

onLoad((options: any) => {
  sessionID.value = options?.session_id || "";
});
onMounted(() => {
  clockTimer = setInterval(() => { nowClockText.value = formatClockNow(); }, 1000);
  void init();
});
onUnmounted(() => {
  if (clockTimer) clearInterval(clockTimer);
  if (pollTimer) clearInterval(pollTimer);
  if (frameTimer) clearInterval(frameTimer);
});
</script>

<style scoped>
.page { padding: 24rpx; background: #f5f7fa; min-height: 100vh; box-sizing: border-box; }
.card { background: #fff; border-radius: 16rpx; padding: 24rpx; margin-bottom: 20rpx; }
.row { display: flex; align-items: center; }
.between { justify-content: space-between; }
.title { font-size: 30rpx; font-weight: 600; color: #1e293b; }
.section-title { font-size: 26rpx; font-weight: 600; color: #334155; }
.muted { display: block; color: #718096; font-size: 23rpx; margin-top: 6rpx; }
.empty { text-align: center; color: #94a3b8; padding: 40rpx 0; font-size: 26rpx; }
.tag { font-size: 22rpx; padding: 4rpx 16rpx; border-radius: 999rpx; }
.tag-red { background: #fee2e2; color: #dc2626; font-weight: 700; }
.tag-gray { background: #f1f5f9; color: #64748b; }
.live-frame { width: 100%; height: 420rpx; background: #0f172a; border-radius: 12rpx; margin-top: 16rpx; position: relative; }
.live-placeholder { height: 240rpx; display: flex; align-items: center; justify-content: center; color: #94a3b8; background: #0f172a; border-radius: 12rpx; margin-top: 16rpx; font-size: 26rpx; position: relative; }
.live-video { width: 100%; height: 420rpx; border-radius: 12rpx; margin-top: 16rpx; background: #000; position: relative; }
.video-channel-wrap { position: relative; width: 100%; }
.frame-box { position: relative; width: 100%; }
.video-clock-osd { position: absolute; top: 28rpx; right: 20rpx; z-index: 9; padding: 6rpx 16rpx; border-radius: 8rpx; background: rgba(15, 23, 42, 0.72); color: #ffffff; font-size: 22rpx; font-weight: 600; }
.seg-row { display: flex; flex-wrap: wrap; gap: 10rpx; margin-top: 14rpx; }
.seg-chip { font-size: 22rpx; padding: 6rpx 16rpx; border-radius: 999rpx; background: #f1f5f9; color: #475569; }
.seg-chip.active { background: #fee2e2; color: #dc2626; font-weight: 700; }
.photo-grid { display: flex; flex-wrap: wrap; gap: 12rpx; margin-top: 16rpx; }
.photo { width: calc((100% - 24rpx) / 3); height: 150rpx; border-radius: 10rpx; background: #f1f5f9; }
.btn { border-radius: 12rpx; padding: 12rpx 24rpx; font-size: 26rpx; }
.btn-outline { background: #fff; color: #1d4ed8; border: 1rpx solid #2563eb; }
.btn-sm { font-size: 24rpx; padding: 8rpx 20rpx; }
.btn[disabled] { opacity: 0.45; }
</style>
