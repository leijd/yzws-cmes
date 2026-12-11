<template>
  <BrandNavBar title="生产直播" />
  <view class="page">
    <view class="row between" style="margin-bottom: 16rpx">
      <text class="section-title" style="margin: 0">直播间</text>
      <button class="btn btn-solid btn-sm" @click="goPublish()">🎥 我要开播</button>
    </view>

    <view v-if="loading && !rooms.length" class="empty">加载中…</view>
    <view v-else-if="!rooms.length" class="empty">暂无直播间，请联系管理员新建</view>

    <view v-for="room in rooms" :key="room.id" class="card">
      <view class="row between">
        <text class="title" style="font-size: 28rpx">{{ room.code }} · {{ room.name }}</text>
        <text class="tag" :class="room.live_now ? 'tag-red' : room.status === 'disabled' ? 'tag-gray' : 'tag-green'">
          {{ room.live_now ? "● 直播中" : room.status === "disabled" ? "已停用" : "可开播" }}
        </text>
      </view>
      <text class="muted">{{ room.location_desc || "—" }} · {{ room.visibility === "invite" ? "邀请观看" : "厂内公开" }}</text>
      <view v-for="s in room.live_sessions || []" :key="s.id" class="live-row">
        <view>
          <text class="live-title">{{ s.title || "直播" }}</text>
          <text class="muted">主播 {{ s.host_name || "—" }} · 观看 {{ s.viewer_count || 0 }} 人{{ s.publisher_online ? " · 推流中" : "" }}</text>
        </view>
        <button class="btn btn-solid btn-sm" @click="goWatch(s.id)">观看</button>
      </view>
      <view class="actions">
        <button class="btn btn-outline btn-sm" :disabled="room.status === 'disabled'" @click="goPublish(room.id)">在该间开播</button>
        <button class="btn btn-outline btn-sm" @click="loadSessions(room)">场次</button>
      </view>
      <view v-if="expandedRoom === room.id">
        <view v-if="!roomSessions.length" class="empty" style="padding: 24rpx">暂无场次</view>
        <view v-for="s in roomSessions" :key="s.id" class="live-row">
          <view>
            <text class="live-title">{{ s.title || "直播" }}</text>
            <text class="muted">{{ s.host_name || "—" }} · {{ formatTime(s.started_at) }} · {{ s.status === "live" ? "直播中" : "已结束" }}</text>
          </view>
          <button class="btn btn-outline btn-sm" @click="goWatch(s.id)">{{ s.status === "live" ? "观看" : "回放" }}</button>
        </view>
      </view>
    </view>
  </view>
</template>

<script setup lang="ts">
import { ref, onMounted } from "vue";
import { onShow } from "@dcloudio/uni-app";
import { request } from "../../utils/request";

interface LiveSession {
  id: string; room_id: string; title?: string; host_name?: string;
  started_at: number; status: string; viewer_count?: number; publisher_online?: boolean;
}
interface LiveRoom {
  id: string; code: string; name: string; location_desc?: string;
  visibility: string; status: string; live_now: boolean;
  viewer_count?: number; live_sessions?: LiveSession[];
}

const rooms = ref<LiveRoom[]>([]);
const loading = ref(false);
const expandedRoom = ref("");
const roomSessions = ref<LiveSession[]>([]);

function formatTime(micros: number) {
  if (!micros) return "—";
  const d = new Date(Math.floor(micros / 1000));
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

async function load() {
  loading.value = true;
  try {
    const res = await request<{ items: LiveRoom[] }>("/live/rooms", { silent: true });
    rooms.value = res.items || [];
  } catch { rooms.value = []; }
  finally { loading.value = false; }
}

async function loadSessions(room: LiveRoom) {
  if (expandedRoom.value === room.id) { expandedRoom.value = ""; return; }
  expandedRoom.value = room.id;
  try {
    const res = await request<{ items: LiveSession[] }>(`/live/rooms/${room.id}/sessions`, { silent: true });
    roomSessions.value = res.items || [];
  } catch { roomSessions.value = []; }
}

function goWatch(sessionID: string) {
  uni.navigateTo({ url: `/pages/live/watch?session_id=${encodeURIComponent(sessionID)}` });
}
function goPublish(roomID = "") {
  uni.navigateTo({ url: `/pages/live/publish${roomID ? `?room_id=${encodeURIComponent(roomID)}` : ""}` });
}

onMounted(load);
onShow(load);
</script>

<style scoped>
.page { padding: 24rpx; background: #f5f7fa; min-height: 100vh; box-sizing: border-box; }
.section-title { font-size: 26rpx; font-weight: 600; color: #334155; }
.card { background: #fff; border-radius: 16rpx; padding: 24rpx; margin-bottom: 20rpx; }
.row { display: flex; align-items: center; }
.between { justify-content: space-between; }
.title { font-size: 30rpx; font-weight: 600; color: #1e293b; }
.live-title { display: block; font-size: 27rpx; font-weight: 600; color: #1e293b; }
.muted { display: block; color: #718096; font-size: 23rpx; margin-top: 6rpx; }
.empty { text-align: center; color: #94a3b8; padding: 60rpx 0; font-size: 26rpx; }
.tag { font-size: 22rpx; padding: 4rpx 16rpx; border-radius: 999rpx; }
.tag-red { background: #fee2e2; color: #dc2626; font-weight: 700; }
.tag-green { background: #dcfce7; color: #15803d; }
.tag-gray { background: #f1f5f9; color: #64748b; }
.live-row { display: flex; align-items: center; justify-content: space-between; gap: 16rpx; margin-top: 16rpx; padding-top: 16rpx; border-top: 1px solid #eef2f7; }
.actions { margin-top: 16rpx; display: flex; gap: 16rpx; }
.btn { border-radius: 12rpx; padding: 12rpx 24rpx; font-size: 26rpx; }
.btn-solid { background: #dc2626; color: #fff; }
.btn-outline { background: #fff; color: #1d4ed8; border: 1rpx solid #2563eb; }
.btn-sm { font-size: 24rpx; padding: 8rpx 20rpx; }
.btn[disabled] { opacity: 0.45; }
</style>
