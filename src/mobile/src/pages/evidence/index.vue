<template>
  <BrandNavBar title="巡厂与证据" />
  <view class="page">
    <view class="row between" style="margin-bottom: 16rpx">
      <text class="section-title" style="margin: 0">证据列表</text>
      <view class="row" style="gap: 12rpx">
        <button class="btn btn-outline btn-sm" @click="goLive">📡 生产直播</button>
        <button class="btn btn-solid btn-sm" @click="openCapture">＋ 拍摄存证</button>
      </view>
    </view>

    <view v-if="loading && !items.length" class="empty">加载中…</view>
    <view v-else-if="!items.length" class="empty">暂无证据</view>
    <view v-for="item in items" :key="item.id" class="card">
      <view class="row between">
        <text class="title" style="font-size: 28rpx">{{ item.camera_name || "手机拍摄" }}</text>
        <text class="tag" :class="item.status === 'sealed' ? 'tag-green' : 'tag-orange'">{{ statusText(item.status) }}</text>
      </view>
      <text class="muted">{{ item.capturer_name || "—" }} · {{ formatTime(item.capture_at) }}</text>
      <text class="muted" v-if="item.biz_type">关联 {{ item.biz_type }}{{ item.biz_id ? " · " + item.biz_id : "" }}</text>
      <text class="muted" v-if="item.remark">备注 {{ item.remark }}</text>
      <view class="actions" v-if="item.status !== 'sealed'">
        <button class="btn btn-outline btn-sm" @click="seal(item)">封存</button>
      </view>
    </view>

    <!-- 拍摄存证 -->
    <view v-if="captureSheet" class="sheet-mask" @click="captureSheet = false">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 24rpx">拍摄存证</view>
        <view class="field">
          <button class="btn btn-outline btn-block" :disabled="uploading" @click="choosePhoto">{{ photoPath ? "重新拍摄" : "📷 拍照（禁止相册）" }}</button>
          <image v-if="photoPath" :src="photoPath" class="photo-preview" mode="aspectFit" />
        </view>
        <view class="field">
          <text class="field-label required">业务类型</text>
          <picker :range="bizTypeLabels" :value="bizTypeIndex" @change="bizTypeIndex = $event.detail.value">
            <view class="picker-box">{{ bizTypeLabels[bizTypeIndex] }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label">业务单据号（可选）</text>
          <input class="input" v-model.trim="captureForm.biz_id" placeholder="如报工单号 / 质检单号" />
        </view>
        <view class="field">
          <text class="field-label">备注</text>
          <input class="input" v-model.trim="captureForm.remark" placeholder="可选" />
        </view>
        <view v-if="captureError" class="error-text">{{ captureError }}</view>
        <button class="btn btn-solid btn-block" :disabled="uploading || !photoPath" @click="saveCapture">{{ uploading ? "存证中…" : "上传并登记存证" }}</button>
      </view>
    </view>
  </view>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from "vue";
import { sha256 } from "js-sha256";
import { request } from "../../utils/request";
import { API_BASE_URL } from "../../config";

const API_ROOT = API_BASE_URL + "/api/v1";

interface EvidenceItem {
  id: string; source_type: string; camera_name?: string; capturer_name?: string;
  capture_at: number; biz_type?: string; biz_id?: string; status: string; remark?: string;
}

const items = ref<EvidenceItem[]>([]);
const loading = ref(false);

const statusText = (s: string) => ({ capturing: "待封存", sealed: "已封存", exported: "已导出" }[s] || s || "—");

const bizTypes = [
  { value: "process_inspection", label: "线检" },
  { value: "final_inspection", label: "总检" },
  { value: "report_review", label: "审报工单" },
  { value: "finished_receipt", label: "成品入库" },
  { value: "shipment", label: "发货" },
  { value: "material_receipt", label: "物料入库" },
  { value: "rework", label: "返工复检" },
  { value: "general", label: "通用" },
];
const bizTypeLabels = computed(() => bizTypes.map((t) => t.label));
const bizTypeIndex = ref(7);

const captureSheet = ref(false);
const uploading = ref(false);
const photoPath = ref("");
let photoBuffer: ArrayBuffer | null = null;
let photoSize = 0;
const captureForm = ref({ biz_id: "", remark: "" });
const captureError = ref("");

function formatTime(micros: number) {
  if (!micros) return "—";
  const d = new Date(Math.floor(micros / 1000));
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

async function load() {
  loading.value = true;
  try {
    const res = await request<{ items: EvidenceItem[] }>("/evidence", { silent: true });
    items.value = res.items || [];
  } catch { items.value = []; }
  finally { loading.value = false; }
}

function goLive() {
  uni.navigateTo({ url: "/pages/live/index" });
}

function openCapture() {
  photoPath.value = "";
  photoBuffer = null;
  captureForm.value = { biz_id: "", remark: "" };
  captureError.value = "";
  captureSheet.value = true;
}

/* 拍照（仅相机）→ 读二进制 → 计算 sha256 */
function choosePhoto() {
  uni.chooseImage({
    count: 1,
    sourceType: ["camera"],
    sizeType: ["compressed"],
    success: (res) => {
      const path = res.tempFilePaths[0];
      uni.getFileSystemManager().readFile({
        filePath: path,
        success: (r: any) => {
          photoBuffer = r.data as ArrayBuffer;
          photoSize = photoBuffer.byteLength;
          photoPath.value = path;
        },
        fail: () => uni.showToast({ title: "读取照片失败", icon: "none" }),
      });
    },
    fail: () => {},
  });
}

/* 附件分片上传：init → 单分片 PUT（照片压缩后通常 < 4MB）→ complete */
async function uploadAttachment(): Promise<string> {
  if (!photoBuffer) throw new Error("请先拍照");
  const hash = sha256(photoBuffer);
  const init = await request<{ attachment_id: string; instant: boolean; chunk_size: number }>("/attachments/init", {
    method: "POST",
    data: { sha256: hash, size_bytes: photoSize, mime_type: "image/jpeg", owner_type: "evidence" },
  });
  if (!init.instant) {
    await new Promise<void>((resolve, reject) => {
      uni.request({
        url: `${API_ROOT}/attachments/${init.attachment_id}/chunks/0`,
        method: "PUT",
        data: photoBuffer,
        header: { "Content-Type": "application/octet-stream" },
        success: (r: any) => (r.statusCode >= 200 && r.statusCode < 300 ? resolve() : reject(new Error(`分片上传失败 (${r.statusCode})`))),
        fail: (e: any) => reject(new Error(e?.errMsg || "分片上传失败")),
      } as any);
    });
    await request(`/attachments/${init.attachment_id}/complete`, { method: "POST", data: { total_chunks: 1 } });
  }
  return init.attachment_id;
}

async function saveCapture() {
  captureError.value = "";
  uploading.value = true;
  try {
    const attachmentID = await uploadAttachment();
    await request("/evidence/mobile-capture", {
      method: "POST",
      data: {
        attachment_id: attachmentID,
        biz_type: bizTypes[bizTypeIndex.value].value,
        biz_id: captureForm.value.biz_id || undefined,
        device_info: "mobile-app",
        remark: captureForm.value.remark || undefined,
      },
    });
    uni.showToast({ title: "存证成功", icon: "success" });
    captureSheet.value = false;
    void load();
  } catch (e) {
    captureError.value = (e as Error).message || "存证失败";
  } finally {
    uploading.value = false;
  }
}

async function seal(item: EvidenceItem) {
  const ok = await new Promise<boolean>((resolve) => {
    uni.showModal({ title: "封存证据", content: "封存后不可修改，确认封存？", success: (r) => resolve(!!r.confirm) });
  });
  if (!ok) return;
  try {
    await request(`/evidence/${item.id}/bind`, { method: "POST", data: { biz_type: item.biz_type || "general", biz_id: item.biz_id || "" } });
    uni.showToast({ title: "已封存", icon: "success" });
    void load();
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "封存失败", icon: "none" });
  }
}

onMounted(load);
</script>

<style scoped>
.page { padding: 24rpx; background: #f5f7fa; min-height: 100vh; box-sizing: border-box; }
.section-title { font-size: 26rpx; font-weight: 600; color: #334155; }
.card { background: #fff; border-radius: 16rpx; padding: 24rpx; margin-bottom: 20rpx; }
.row { display: flex; align-items: center; }
.between { justify-content: space-between; }
.title { font-size: 30rpx; font-weight: 600; color: #1e293b; }
.muted { display: block; color: #718096; font-size: 23rpx; margin-top: 6rpx; }
.empty { text-align: center; color: #94a3b8; padding: 60rpx 0; font-size: 26rpx; }
.tag { font-size: 22rpx; padding: 4rpx 16rpx; border-radius: 999rpx; }
.tag-green { background: #dcfce7; color: #15803d; }
.tag-orange { background: #ffedd5; color: #c2410c; }
.actions { margin-top: 12rpx; display: flex; gap: 16rpx; }
.btn { border-radius: 12rpx; padding: 12rpx 24rpx; font-size: 26rpx; }
.btn-solid { background: #2563eb; color: #fff; }
.btn-outline { background: #fff; color: #1d4ed8; border: 1rpx solid #2563eb; }
.btn-block { width: 100%; padding: 16rpx 0; font-size: 29rpx; margin-top: 8rpx; }
.btn-sm { font-size: 24rpx; padding: 8rpx 20rpx; }
.sheet-mask { position: fixed; inset: 0; background: rgba(15,23,42,0.45); z-index: 50; display: flex; align-items: flex-end; }
.sheet { background: #fff; border-radius: 24rpx 24rpx 0 0; padding: 32rpx; width: 100%; max-height: 86vh; overflow-y: auto; box-sizing: border-box; }
.field { margin-bottom: 18rpx; }
.field-label { display: block; font-size: 24rpx; color: #475569; margin-bottom: 8rpx; }
.field-label.required::after { content: " *"; color: #d92d20; }
.input { background: #f8fafc; border: 1rpx solid #e2e8f0; border-radius: 12rpx; padding: 14rpx 18rpx; font-size: 27rpx; }
.picker-box { background: #f8fafc; border: 1rpx solid #e2e8f0; border-radius: 12rpx; padding: 14rpx 18rpx; font-size: 27rpx; color: #2d3748; }
.photo-preview { width: 100%; height: 320rpx; margin-top: 12rpx; border-radius: 12rpx; background: #0f172a; }
.error-text { color: #d92d20; font-size: 24rpx; margin: 12rpx 0; }
</style>
