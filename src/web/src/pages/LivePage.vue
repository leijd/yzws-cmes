<script setup lang="ts">
/* 生产直播（直播间维护 + 手机/浏览器开播 + 多人实时观看）：
 * - 直播间：编码/名称/绑定车间/可见范围/邀请观看人；正在直播的房间有 LIVE 徽标与观众数
 * - 观看：MJPEG 实时流（<img> 直连）+ SSE 事件（观众数/主播在线/结束）+ 视频分片顺序回放 + 照片墙
 * - 开播：getUserMedia 摄像头预览 → 周期 JPEG 帧（低延迟预览）+ MediaRecorder 视频分片（完整回放）；
 *   也可拍照存入直播间相册；结束时可选把分片拼接封存为证据。 */
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { api, formatTime } from '../api'
import { toastError, toastSuccess } from '../toast'
import { usePermissions } from '../permissions'
import ModalDialog from '../components/ModalDialog.vue'
import FilterSelect from '../components/FilterSelect.vue'
import PageState from '../components/PageState.vue'

const { has } = usePermissions()
const canManage = computed(() => has('video:manage'))

const loading = ref(false)
const rooms = ref<any[]>([])
const orgOptions = ref<any[]>([])
const employeeOptions = ref<{ value: string; label: string }[]>([])
const selectedRoomID = ref('')

/* 实时当前时间水印（每秒刷新，叠加在各直播/回放/开播视频通道画面上） */
function formatClockNow(d = new Date()) {
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}
const nowClockText = ref(formatClockNow())
let clockTimer: number | undefined

async function loadRooms() {
  loading.value = true
  try {
    rooms.value = (await api<{ items: any[] }>('/live/rooms')).items
    if (!selectedRoomID.value && rooms.value.length) selectedRoomID.value = rooms.value[0].id
    if (selectedRoomID.value) void loadSessions()
  } finally { loading.value = false }
}
async function loadOrgs() {
  try { orgOptions.value = (await api<{ items: any[] }>('/workshops')).items.map((w: any) => ({ value: w.id, label: `${w.code} · ${w.name}` })) } catch { orgOptions.value = [] }
}
async function loadEmployees() {
  try {
    employeeOptions.value = (await api<{ items: any[] }>('/employees', {}, { silent: true })).items
      .map((e: any) => ({ value: e.id, label: `${e.employee_no || ''} ${e.name || ''}`.trim() || e.id }))
  } catch { employeeOptions.value = [] }
}

/* ===== 直播间维护 ===== */
const roomModal = ref(false)
const roomForm = reactive({
  id: '', code: '', name: '', bind_org_id: '', location_desc: '',
  visibility: 'public', watchers: [] as string[], remark: '', version: 0,
})
function openRoom(item?: any) {
  Object.assign(roomForm, item ? {
    id: item.id, code: item.code, name: item.name, bind_org_id: item.bind_org_id || '',
    location_desc: item.location_desc || '', visibility: item.visibility || 'public',
    watchers: [...(item.watchers || [])], remark: item.remark || '', version: item.version || 0,
  } : { id: '', code: '', name: '', bind_org_id: '', location_desc: '', visibility: 'public', watchers: [], remark: '', version: 0 })
  roomModal.value = true
  // 新建时拉取编码预览（最终编码以服务端保存时生成为准）
  if (!item) {
    void api<{ code: string }>('/live/rooms/next-code', {}, { silent: true })
      .then(r => { if (!roomForm.id) roomForm.code = r.code }).catch(() => { roomForm.code = '' })
  }
}
function toggleWatcher(id: string, checked: boolean) {
  roomForm.watchers = checked ? [...new Set([...roomForm.watchers, id])] : roomForm.watchers.filter(w => w !== id)
}
async function saveRoom() {
  try {
    // 显式载荷：后端严格解码，禁止把表单整表（含 id/预览编码）直接提交
    const payload = {
      name: roomForm.name, bind_org_id: roomForm.bind_org_id, location_desc: roomForm.location_desc,
      visibility: roomForm.visibility, watchers: roomForm.watchers, remark: roomForm.remark,
    }
    if (roomForm.id) {
      await api(`/live/rooms/${roomForm.id}`, { method: 'PATCH', body: JSON.stringify({ ...payload, version: roomForm.version }) })
      toastSuccess('已保存')
    } else {
      const r = await api<{ code: string }>('/live/rooms', { method: 'POST', body: JSON.stringify(payload) })
      toastSuccess(`已新建直播间，编码 ${r.code}`)
    }
    roomModal.value = false; await loadRooms()
  } catch { /* */ }
}
async function disableRoom(item: any) {
  if (!window.confirm(`确认停用直播间「${item.name}」？停用后不能再开播，历史场次与回放保留。`)) return
  try { await api(`/live/rooms/${item.id}/disable`, { method: 'POST', body: '{}' }); toastSuccess('已停用'); await loadRooms() } catch { /* */ }
}
const plainWatchers = computed(() => roomForm.watchers.filter(id => !employeeOptions.value.some(o => o.value === id)))

/* ===== 场次列表 ===== */
const sessions = ref<any[]>([])
const selectedIDs = ref<string[]>([])
const storage = ref<{ used_mb: number; quota_mb: number; percent: number; used_bytes: number; quota_bytes: number }>({ used_mb: 0, quota_mb: 1024, percent: 0, used_bytes: 0, quota_bytes: 0 })
async function loadStorage() {
  try { storage.value = await api<any>('/live/storage', {}, { silent: true }) } catch { /* */ }
}
async function loadSessions() {
  selectedIDs.value = []
  void loadStorage()
  if (!selectedRoomID.value) { sessions.value = []; return }
  try { sessions.value = (await api<{ items: any[] }>(`/live/rooms/${selectedRoomID.value}/sessions`)).items } catch { sessions.value = [] }
}
function fmtMB(mb?: number) {
  const v = Number(mb || 0)
  return v >= 1 ? `${v.toFixed(1)} MB` : `${Math.round(v * 1024)} KB`
}
const allSelected = computed(() => sessions.value.length > 0 && selectedIDs.value.length >= sessions.value.length)
function toggleSelectAll(e: Event) {
  selectedIDs.value = (e.target as HTMLInputElement).checked ? sessions.value.map(s => s.id) : []
}
function toggleSelectOne(id: string, checked: boolean) {
  selectedIDs.value = checked ? [...new Set([...selectedIDs.value, id])] : selectedIDs.value.filter(x => x !== id)
}
async function deleteSession(s: any) {
  const tip = s.status === 'live'
    ? `该场次正在直播，将先强制结束再删除，删除后不可恢复（已封存的证据片段保留）。确认删除？`
    : `确认删除该场次？删除后不可恢复（回放分片与照片文件将一并删除，已封存的证据片段保留）。`
  if (!window.confirm(tip)) return
  try {
    await api(`/live/sessions/${s.id}`, { method: 'DELETE' })
    toastSuccess('场次已删除'); await loadRooms()
  } catch { /* */ }
}
async function batchDeleteSessions() {
  const targets = sessions.value.filter(s => selectedIDs.value.includes(s.id))
  const liveCount = targets.filter(s => s.status === 'live').length
  const tip = `将删除 ${targets.length} 个场次${liveCount ? `，其中 ${liveCount} 个正在直播（先强制结束再删除）` : ''}，删除后不可恢复（已封存证据保留）。确认？`
  if (!window.confirm(tip)) return
  try {
    const r = await api<{ message: string; failed: any[] }>('/live/sessions/batch-delete', {
      method: 'POST', body: JSON.stringify({ ids: selectedIDs.value }),
    })
    if (r.failed?.length) toastError(r.message)
    else toastSuccess(r.message)
    selectedIDs.value = []
    await loadRooms()
  } catch { /* */ }
}
const selectedRoom = computed(() => rooms.value.find(r => r.id === selectedRoomID.value))
const roomOptions = computed(() => rooms.value.map(r => ({ value: r.id, label: `${r.code} · ${r.name}` })))
const activeRoomOptions = computed(() => rooms.value.filter(r => r.status === 'active').map(r => ({ value: r.id, label: `${r.code} · ${r.name}` })))
function sessionDuration(s: any) {
  const end = s.ended_at || Date.now() * 1000
  const sec = Math.max(0, Math.floor((end - s.started_at) / 1e6))
  if (sec < 60) return `${sec} 秒`
  return `${Math.floor(sec / 60)} 分 ${sec % 60} 秒`
}

/* ===== 观看 ===== */
const watchModal = ref(false)
const watch = reactive({
  session: null as any, ticket: '', streamUrl: '', frameUrl: '', eventsUrl: '', flvUrl: '',
  viewers: 0, publisherOnline: false, status: '', error: '',
})
/* SRS HTTP-FLV 低延迟播放（mpegts.js）：可用时优先于 MJPEG，失败自动回退 MJPEG */
const flvVideoRef = ref<HTMLVideoElement | null>(null)
const flvOn = ref(false)
const flvFailed = ref(false)
const flvWaiting = ref(false)
let flvPlayer: any = null
let flvWaitTimer: number | undefined
function destroyFlv() {
  window.clearTimeout(flvWaitTimer); flvWaitTimer = undefined
  try { flvPlayer?.pause?.(); flvPlayer?.unload?.(); flvPlayer?.detachMediaElement?.(); flvPlayer?.destroy?.() } catch { /* */ }
  flvPlayer = null; flvOn.value = false; flvWaiting.value = false
}
function onFlvPlaying() { flvWaiting.value = false }
async function startFlvPlayer() {
  if (!watch.flvUrl || watch.status !== 'live' || flvFailed.value) return
  try {
    const mpegts = (await import('mpegts.js')).default as any
    await nextTick()
    const el = flvVideoRef.value
    if (!el) return
    destroyFlv()
    flvPlayer = mpegts.createPlayer(
      { type: 'flv', url: watch.flvUrl, isLive: true },
      { enableWorker: false, enableStashBuffer: false, lazyLoad: false },
    )
    flvPlayer.attachMediaElement(el)
    flvPlayer.on(mpegts.Events.ERROR, (_t: any, d: any) => { console.warn('[live-flv]', d); flvFailed.value = true; destroyFlv() })
    flvPlayer.load()
    flvOn.value = true
    flvWaiting.value = true
    // 8 秒仍无画面（主播未真正推流）→ 回退到帧预览/等待提示，避免黑屏无限转圈
    window.clearTimeout(flvWaitTimer)
    flvWaitTimer = window.setTimeout(() => {
      if (flvWaiting.value) { flvFailed.value = true; destroyFlv() }
    }, 8000)
    flvPlayer.play().catch(() => { /*  muted 自动播放一般允许，失败不阻断 */ })
  } catch { flvFailed.value = true }
}
const segments = ref<any[]>([])
const photos = ref<any[]>([])
const segIndex = ref(-1)
const segSrc = computed(() => (segIndex.value >= 0 && segments.value[segIndex.value]) ? segments.value[segIndex.value].content_url : '')
/* 播放器 key 用稳定的分片序号，不用每次轮询会重新签发的 content_url，避免重建播放器从头重播 */
const segKey = computed(() => {
  const cur = segments.value[segIndex.value]
  return cur ? `${watch.session?.id || ''}-${cur.seq}` : ''
})
let eventSource: EventSource | null = null
let mediaTimer: number | undefined

async function loadMedia(sessionID: string) {
  try {
    const [v, p] = await Promise.all([
      api<{ items: any[] }>(`/live/sessions/${sessionID}/media?kind=video`, {}, { silent: true }),
      api<{ items: any[] }>(`/live/sessions/${sessionID}/media?kind=image`, {}, { silent: true }),
    ])
    const wasFollowing = segIndex.value >= segments.value.length - 1 && segments.value.length > 0
    // 后端每次轮询会重新签发票据，content_url 字符串每次都不同；
    // 若每次整体替换，播放器 src/key 每次变化会从头重播。保留已加载分片的原地址，只追加新分片。
    const oldVideoBySeq = new Map(segments.value.map((x: any) => [x.seq, x]))
    const nextVideo = v.items.map((item: any) => {
      const old = oldVideoBySeq.get(item.seq)
      return old?.content_url ? { ...item, content_url: old.content_url } : item
    })
    const oldPhotoBySeq = new Map(photos.value.map((x: any) => [x.seq, x]))
    const nextPhoto = p.items.map((item: any) => {
      const old = oldPhotoBySeq.get(item.seq)
      return old?.content_url ? { ...item, content_url: old.content_url } : item
    })
    segments.value = nextVideo; photos.value = nextPhoto
    if (segments.value.length && segIndex.value < 0) segIndex.value = 0
    else if (wasFollowing) segIndex.value = segments.value.length - 1
  } catch { /* 保持旧列表 */ }
}
function onSegmentEnded() {
  if (segIndex.value < segments.value.length - 1) segIndex.value++
}
async function openWatch(session: any) {
  watch.session = session; watch.error = ''; watch.viewers = session.viewer_count || 0
  watch.publisherOnline = !!session.publisher_online; watch.status = session.status
  segIndex.value = -1; segments.value = []; photos.value = []
  watchModal.value = true
  try {
    const t = await api<any>(`/live/sessions/${session.id}/watch-ticket`)
    watch.ticket = t.ticket; watch.streamUrl = t.stream_url; watch.frameUrl = t.frame_url; watch.eventsUrl = t.events_url; watch.flvUrl = t.flv_url || ''
    watch.status = t.session?.status || watch.status
    flvFailed.value = false
    void startFlvPlayer()
    await loadMedia(session.id)
    eventSource?.close()
    eventSource = new EventSource(t.events_url)
    eventSource.addEventListener('viewers', (e: any) => { try { watch.viewers = JSON.parse(e.data).viewer_count ?? watch.viewers } catch { /* */ } })
    eventSource.addEventListener('frame', () => { watch.publisherOnline = true })
    eventSource.addEventListener('publisher', (e: any) => {
      try {
        const online = !!JSON.parse(e.data).publisher_online
        watch.publisherOnline = online
        // 观众先开窗口、主播后推流：收到主播上线通知时自动重连 FLV
        if (online && watch.status === 'live' && !flvOn.value) {
          flvFailed.value = false
          void startFlvPlayer()
        }
      } catch { /* */ }
    })
    eventSource.addEventListener('segment', (e: any) => { watch.publisherOnline = true; void loadMedia(session.id) })
    eventSource.addEventListener('photo', () => { void loadMedia(session.id) })
    eventSource.addEventListener('ended', () => { watch.status = 'ended'; watch.publisherOnline = false; destroyFlv(); void loadMedia(session.id); void loadRooms() })
    eventSource.onerror = () => { /* MJPEG 主画面不受 SSE 影响，事件断开后由媒体轮询兜底 */ }
  } catch { watch.error = '获取观看票据失败（可能不在邀请观看名单内）' }
  window.clearInterval(mediaTimer)
  mediaTimer = window.setInterval(() => { if (watch.session) void loadMedia(watch.session.id) }, 6000)
}
function closeWatch() {
  destroyFlv()
  eventSource?.close(); eventSource = null
  window.clearInterval(mediaTimer); mediaTimer = undefined
  watchModal.value = false
}

/* ===== 开播（手机/电脑浏览器摄像头） ===== */
const pubModal = ref(false)
const pubForm = reactive({ room_id: '', title: '', biz_type: '', biz_id: '', seal: true })
const pubBusy = ref(false)
const pubStatus = ref('')
const pubVideo = ref<HTMLVideoElement | null>(null)
const pubSession = ref<any>(null)
let pubStream: MediaStream | null = null
let pubRecorder: MediaRecorder | null = null
let pubFrameTimer: number | undefined
let pubSegSeq = 0
let pubUploadChain: Promise<void> = Promise.resolve()
let pubFrameBusy = false

const bizOptions = [
  { value: '', label: '不关联单据' }, { value: 'line_inspection', label: '线检' },
  { value: 'final_inspection', label: '总检' }, { value: 'report_review', label: '审核报工' },
  { value: 'finished_receipt', label: '成品入库' }, { value: 'shipment', label: '发货' },
  { value: 'outsource_return', label: '外协回货验收' }, { value: 'general', label: '通用生产' },
]

function openPublish(room?: any) {
  Object.assign(pubForm, {
    room_id: room?.id || selectedRoomID.value || activeRoomOptions.value[0]?.value || '',
    title: room ? `${room.name} 直播` : '', biz_type: '', biz_id: '', seal: true,
  })
  pubStatus.value = ''; pubSession.value = null
  pubModal.value = true
}
function authHeaders(extra?: Record<string, string>) {
  return { Authorization: `Bearer ${localStorage.getItem('clothp_access_token') || ''}`, ...(extra || {}) }
}
async function uploadBlob(path: string, blob: Blob, mime: string, query = '') {
  const res = await fetch(path + query, {
    method: 'POST', headers: authHeaders({ 'Content-Type': mime }), body: blob,
  })
  if (!res.ok) throw new Error(`上传失败 (${res.status})`)
  return res.json().catch(() => ({}))
}
function canvasBlob(video: HTMLVideoElement, maxW: number, quality: number): Promise<Blob | null> {
  return new Promise(resolve => {
    const w = video.videoWidth || 854
    const scale = Math.min(1, maxW / w)
    const canvas = document.createElement('canvas')
    canvas.width = Math.max(2, Math.round(w * scale)); canvas.height = Math.max(2, Math.round((video.videoHeight || 480) * scale))
    const ctx = canvas.getContext('2d')
    if (!ctx) { resolve(null); return }
    ctx.drawImage(video, 0, 0, canvas.width, canvas.height)
    // 在推送帧/照片右上角叠加当前时间水印
    const ts = formatClockNow()
    const fontSize = Math.max(12, Math.round(canvas.width * 0.022))
    ctx.font = `600 ${fontSize}px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace`
    const padX = Math.round(fontSize * 0.6), padY = Math.round(fontSize * 0.35)
    const tw = ctx.measureText(ts).width
    const boxW = tw + padX * 2, boxH = fontSize + padY * 2
    const boxX = Math.max(6, canvas.width - boxW - 10), boxY = 10
    ctx.fillStyle = 'rgba(15, 23, 42, 0.68)'
    ctx.fillRect(boxX, boxY, boxW, boxH)
    ctx.fillStyle = '#ffffff'
    ctx.textBaseline = 'top'
    ctx.fillText(ts, boxX + padX, boxY + padY)
    canvas.toBlob(b => resolve(b), 'image/jpeg', quality)
  })
}
async function startPublish() {
  if (!pubForm.room_id) { toastError('请选择直播间'); return }
  if (!navigator.mediaDevices?.getUserMedia) {
    pubStatus.value = '当前浏览器不支持摄像头调用（需 HTTPS 或 localhost 安全环境），请改用手机 App 开播。'
    return
  }
  pubBusy.value = true
  try {
    const s = await api<any>(`/live/rooms/${pubForm.room_id}/sessions`, {
      method: 'POST', body: JSON.stringify({ title: pubForm.title, biz_type: pubForm.biz_type || undefined, biz_id: pubForm.biz_id || undefined }),
    })
    pubSession.value = s
    pubStream = await navigator.mediaDevices.getUserMedia({ video: { facingMode: 'environment' }, audio: false })
    if (pubVideo.value) { pubVideo.value.srcObject = pubStream; await pubVideo.value.play().catch(() => { }) }
    // 视频分片录制（每 6 秒一片，顺序上传，观看端延迟约一片时长）
    const mime = ['video/webm;codecs=vp9', 'video/webm;codecs=vp8', 'video/webm', 'video/mp4']
      .find(m => typeof MediaRecorder !== 'undefined' && MediaRecorder.isTypeSupported(m)) || ''
    if (typeof MediaRecorder !== 'undefined') {
      pubRecorder = new MediaRecorder(pubStream, mime ? { mimeType: mime } : undefined)
      pubSegSeq = 0; pubUploadChain = Promise.resolve()
      pubRecorder.ondataavailable = (e: BlobEvent) => {
        if (!e.data || e.data.size === 0) return
        const seq = ++pubSegSeq
        const blob = e.data
        const type = blob.type || mime || 'video/webm'
        pubUploadChain = pubUploadChain.then(async () => {
          try { await uploadBlob(`/api/v1/live/sessions/${s.id}/segments`, blob, type, `?seq=${seq}`); pubStatus.value = `直播中 · 已上传 ${seq} 个视频分片` }
          catch { pubStatus.value = `直播中 · 第 ${seq} 个分片上传失败（网络波动将自动顺序补传）` }
        }).catch(() => { })
      }
      pubRecorder.start(6000)
    }
    // 画面帧推送（每 0.8 秒一帧 JPEG，观看端 MJPEG 实时预览）
    pubFrameTimer = window.setInterval(async () => {
      if (pubFrameBusy || !pubVideo.value) return
      pubFrameBusy = true
      try {
        const blob = await canvasBlob(pubVideo.value, 854, 0.7)
        if (blob) await uploadBlob(`/api/v1/live/sessions/${s.id}/frames`, blob, 'image/jpeg')
      } catch { /* 单帧失败下轮重试 */ } finally { pubFrameBusy = false }
    }, 800)
    pubStatus.value = '直播中 · 已上传 0 个视频分片'
  } catch (e) {
    pubStatus.value = (e as Error).message || '开播失败'
    if (pubSession.value) { try { await api(`/live/sessions/${pubSession.value.id}/end`, { method: 'POST', body: JSON.stringify({ seal: false }) }) } catch { /* */ } pubSession.value = null }
  } finally { pubBusy.value = false }
}
async function snapshotPhoto() {
  if (!pubSession.value || !pubVideo.value) return
  const blob = await canvasBlob(pubVideo.value, 1600, 0.85)
  if (!blob) return
  try { await uploadBlob(`/api/v1/live/sessions/${pubSession.value.id}/photos`, blob, 'image/jpeg'); toastSuccess('照片已存入直播间相册') }
  catch { /* api 已提示 */ }
}
async function stopPublish() {
  window.clearInterval(pubFrameTimer); pubFrameTimer = undefined
  try { if (pubRecorder && pubRecorder.state !== 'inactive') pubRecorder.stop() } catch { /* */ }
  pubStream?.getTracks().forEach(t => t.stop()); pubStream = null
  await pubUploadChain.catch(() => { })
  if (pubSession.value) {
    try {
      const r = await api<any>(`/live/sessions/${pubSession.value.id}/end`, { method: 'POST', body: JSON.stringify({ seal: pubForm.seal }) })
      toastSuccess(r.evidence_clip_id ? '直播已结束并封存为证据' : '直播已结束')
    } catch { /* */ }
  }
  pubSession.value = null; pubRecorder = null; pubStatus.value = ''
  pubModal.value = false
  await loadRooms()
}
function closePublish() {
  if (pubSession.value) { void stopPublish(); return }
  window.clearInterval(pubFrameTimer); pubFrameTimer = undefined
  pubStream?.getTracks().forEach(t => t.stop()); pubStream = null
  pubModal.value = false
}
async function endSessionNow(s: any) {
  if (!window.confirm('确认结束该场直播？（场次视频分片保留可回放）')) return
  try { await api(`/live/sessions/${s.id}/end`, { method: 'POST', body: JSON.stringify({ seal: false }) }); toastSuccess('已结束'); await loadRooms() } catch { /* */ }
}

onMounted(() => {
  clockTimer = window.setInterval(() => { nowClockText.value = formatClockNow() }, 1000)
  void loadRooms(); void loadOrgs(); void loadEmployees()
})
onBeforeUnmount(() => { window.clearInterval(clockTimer); destroyFlv(); eventSource?.close(); window.clearInterval(mediaTimer); window.clearInterval(pubFrameTimer); pubStream?.getTracks().forEach(t => t.stop()) })
</script>

<template>
  <section class="page">
    <header class="page-header">
      <h2>生产直播</h2>
      <div class="toolbar">
        <button v-if="canManage" class="button" @click="openRoom()">新建直播间</button>
        <button class="button" @click="openPublish()">我要开播</button>
        <button class="button secondary" @click="loadRooms">刷新</button>
      </div>
    </header>

    <!-- 内容存储用量（视频+照片+封存证据，上限 1GB） -->
    <div class="storage-bar">
      <span class="storage-label">内容存储</span>
      <div class="storage-track">
        <div class="storage-fill" :class="{ warn: storage.percent >= 80, full: storage.percent >= 100 }" :style="{ width: Math.min(100, storage.percent) + '%' }"></div>
      </div>
      <span class="storage-text">
        {{ fmtMB(storage.used_mb) }} / {{ Math.round(storage.quota_mb) }} MB（{{ storage.percent }}%）
        <em v-if="storage.percent >= 80" class="storage-hint">接近上限，请删除历史场次释放空间</em>
      </span>
    </div>

    <div class="live-layout"><!-- 直播间列表 -->
      <div class="card room-list">
        <FilterSelect v-model="selectedRoomID" :options="roomOptions" @update:model-value="loadSessions" />
        <div v-for="r in rooms" :key="r.id" class="room-item" :class="{ active: r.id === selectedRoomID }" @click="selectedRoomID = r.id; loadSessions()">
          <div class="room-head">
            <strong>{{ r.code }} · {{ r.name }}</strong>
            <span v-if="r.live_now" class="live-badge">● 直播中</span>
            <span v-else-if="r.status === 'disabled'" class="status disabled">已停用</span>
          </div>
          <div class="text-muted room-meta">
            {{ r.location_desc || '—' }} · {{ r.visibility === 'invite' ? `邀请观看（${(r.watchers || []).length}人）` : '厂内公开' }}
            <template v-if="r.live_now"> · 观众 {{ r.viewer_count }}</template>
          </div>
          <div class="room-actions" @click.stop>
            <button v-for="s in (r.live_sessions || [])" :key="s.id" class="button link" @click="openWatch(s)">观看直播</button>
            <button class="button link" :disabled="r.status === 'disabled'" @click="openPublish(r)">开播</button>
            <button v-if="canManage" class="button link" @click="openRoom(r)">编辑</button>
            <button v-if="canManage && r.status !== 'disabled'" class="button link text-danger" @click="disableRoom(r)">停用</button>
          </div>
        </div>
        <PageState :empty="!rooms.length && !loading" text="暂无直播间，请新建" />
      </div>

      <!-- 当前直播间场次 -->
      <div class="card">
        <div class="toolbar">
          <strong>{{ selectedRoom ? `${selectedRoom.code} · ${selectedRoom.name}` : '请选择直播间' }}</strong>
          <span class="spacer"></span>
          <button class="button secondary text-danger" :disabled="!selectedIDs.length" @click="batchDeleteSessions">批量删除{{ selectedIDs.length ? ` (${selectedIDs.length})` : '' }}</button>
          <button class="button secondary" @click="loadSessions">刷新场次</button>
        </div>
        <div class="table-wrap"><table><thead><tr><th style="width:36px"><input type="checkbox" :checked="allSelected" @change="toggleSelectAll" title="全选"></th><th>场次</th><th>主播</th><th>关联单据</th><th>开始时间</th><th>时长</th><th>占用空间</th><th>状态</th><th>观众</th><th>操作</th></tr></thead>
          <tbody><tr v-for="s in sessions" :key="s.id">
            <td><input type="checkbox" :checked="selectedIDs.includes(s.id)" @change="toggleSelectOne(s.id, ($event.target as HTMLInputElement).checked)"></td>
            <td><strong>{{ s.title || '—' }}</strong><div v-if="s.status === 'live' && s.publisher_online" class="text-muted">主播在线</div><div v-else-if="s.status === 'live'" class="text-muted">主播暂离线</div></td>
            <td>{{ s.host_name || s.host_user_id }}</td>
            <td>{{ s.biz_type ? `${s.biz_type}${s.biz_id ? ' · ' + s.biz_id : ''}` : '—' }}</td>
            <td>{{ formatTime(s.started_at) }}</td>
            <td>{{ sessionDuration(s) }}</td>
            <td><strong>{{ fmtMB(s.size_mb) }}</strong><div v-if="s.evidence_clip_id" class="text-muted">含封存证据</div></td>
            <td><span class="status" :class="s.status === 'live' ? 'active' : 'disabled'">{{ s.status === 'live' ? '直播中' : '已结束' }}</span></td>
            <td>{{ s.viewer_count || 0 }}</td>
            <td>
              <button class="button link" @click="openWatch(s)">{{ s.status === 'live' ? '观看' : '回放' }}</button>
              <button v-if="s.status === 'live'" class="button link text-danger" @click="endSessionNow(s)">结束直播</button>
              <button class="button link text-danger" @click="deleteSession(s)">删除</button>
              <span v-if="s.evidence_clip_id" class="text-muted">已封存证据</span>
            </td>
          </tr></tbody></table><PageState :empty="!sessions.length" text="该直播间暂无场次" /></div>
      </div>
    </div>

    <!-- 直播间新建/编辑 -->
    <ModalDialog v-if="roomModal" :title="roomForm.id ? '编辑直播间' : '新建直播间'" @close="roomModal = false">
      <div class="form-grid">
        <div class="field"><label>编码（自动生成）</label><input v-model.trim="roomForm.code" disabled placeholder="LIVE-日期-房间号-流水号"></div>
        <div class="field"><label class="required">名称</label><input v-model.trim="roomForm.name"></div>
        <div class="field"><label>绑定车间/产线</label><FilterSelect v-model="roomForm.bind_org_id" :options="orgOptions" /></div>
        <div class="field"><label>位置说明</label><input v-model.trim="roomForm.location_desc" placeholder="如 一车间线检台"></div>
        <div class="field"><label>可见范围</label><FilterSelect v-model="roomForm.visibility" :options="[{ value: 'public', label: '厂内公开（有观看权限即可看）' }, { value: 'invite', label: '邀请观看（仅名单内）' }]" /></div>
        <div class="field"><label>备注</label><input v-model.trim="roomForm.remark"></div>
        <div v-if="roomForm.visibility === 'invite'" class="field full">
          <label>邀请观看人（勾选员工）</label>
          <div class="watcher-box">
            <label v-for="e in employeeOptions" :key="e.value" class="watcher-item">
              <input type="checkbox" :checked="roomForm.watchers.includes(e.value)" @change="toggleWatcher(e.value, ($event.target as HTMLInputElement).checked)">
              {{ e.label }}
            </label>
            <p v-if="!employeeOptions.length" class="text-muted">暂无员工可选（请先维护员工信息）</p>
          </div>
          <p v-if="plainWatchers.length" class="text-muted">名单中另有未在员工列表中的 ID：{{ plainWatchers.join('、') }}（保存邀请名单时将一并保留勾选不变；如需移除请改代码外处理）</p>
        </div>
      </div>
      <template #footer><button class="button secondary" @click="roomModal = false">取消</button><button class="button" @click="saveRoom">保存</button></template>
    </ModalDialog>

    <!-- 观看 -->
    <ModalDialog v-if="watchModal" :title="`${watch.session?.title || '直播'} · ${watch.status === 'live' ? '直播中' : '回放'}`" wide width="min(1080px, 96vw)" @close="closeWatch">
      <div class="watch-head">
        <span>主播：{{ watch.session?.host_name || '—' }}</span>
        <span>{{ watch.publisherOnline && watch.status === 'live' ? '● 主播在线推送中' : '○ 主播未推送' }}</span>
        <span>观看中 {{ watch.viewers }} 人</span>
        <span class="spacer"></span>
        <button class="button secondary" @click="loadMedia(watch.session.id)">刷新回放列表</button>
      </div>
      <p v-if="watch.error" class="text-danger">{{ watch.error }}</p>
      <div class="watch-main">
        <div class="watch-screen">
          <div class="video-channel-wrap">
            <span class="video-clock-osd">{{ nowClockText }}</span>
            <video v-if="watch.flvUrl && watch.status === 'live' && !flvFailed" ref="flvVideoRef" class="live-img" muted autoplay playsinline controls @playing="onFlvPlaying" @canplay="onFlvPlaying" />
            <div v-if="flvWaiting && watch.status === 'live'" class="flv-waiting">等待主播推送画面…（手机端推流开始后这里会出画面）</div>
            <img v-else-if="watch.streamUrl && watch.status === 'live'" :src="watch.streamUrl" class="live-img" alt="直播画面">
            <img v-else-if="watch.frameUrl" :src="watch.frameUrl" class="live-img" alt="直播画面（最后一帧）">
            <div v-else class="live-placeholder">等待主播画面…</div>
          </div>
          <div class="watch-segbar">
            <span>视频流回放（按分片顺序播放）</span>
            <button class="button secondary" :disabled="!segments.length" @click="segIndex = segments.length - 1">跳到最新分片</button>
          </div>
          <div v-if="segSrc" class="video-channel-wrap" style="margin-top:8px">
            <span class="video-clock-osd">{{ nowClockText }}</span>
            <video :key="segKey" class="live-video" style="margin-top:0" :src="segSrc" controls autoplay muted playsinline @ended="onSegmentEnded" />
          </div>
          <p v-else class="text-muted">暂无视频分片（主播开播约 6 秒后出现第一片）</p>
        </div>
        <div class="watch-side">
          <h4>直播照片（{{ photos.length }}）</h4>
          <div class="photo-grid">
            <a v-for="ph in photos" :key="ph.seq" :href="ph.content_url" target="_blank" rel="noopener">
              <img :src="ph.content_url" :alt="`照片 ${ph.seq}`">
            </a>
            <p v-if="!photos.length" class="text-muted">暂无照片</p>
          </div>
          <h4>视频分片（{{ segments.length }}）</h4>
          <div class="seg-list">
            <button v-for="(sg, i) in segments" :key="sg.seq" class="button link" :class="{ current: i === segIndex }" @click="segIndex = i">分片 {{ sg.seq }}</button>
          </div>
        </div>
      </div>
      <template #footer><button class="button secondary" @click="closeWatch">关闭</button></template>
    </ModalDialog>

    <!-- 开播 -->
    <ModalDialog v-if="pubModal" :title="pubSession ? '正在直播' : '发起直播'" width="min(760px, 95vw)" @close="closePublish">
      <div v-if="!pubSession" class="form-grid">
        <div class="field"><label class="required">直播间</label><FilterSelect v-model="pubForm.room_id" :options="activeRoomOptions" /></div>
        <div class="field"><label>场次标题</label><input v-model.trim="pubForm.title" placeholder="留空默认直播间名称"></div>
        <div class="field"><label>关联环节</label><FilterSelect v-model="pubForm.biz_type" :options="bizOptions" /></div>
        <div class="field"><label>关联单据号</label><input v-model.trim="pubForm.biz_id" placeholder="可选"></div>
        <div class="field full"><label style="display:flex;align-items:center;gap:6px"><input type="checkbox" v-model="pubForm.seal">结束时把视频分片拼接封存为证据</label></div>
      </div>
      <div class="pub-preview">
        <div class="video-channel-wrap">
          <span class="video-clock-osd">{{ nowClockText }}</span>
          <video ref="pubVideo" class="pub-video" autoplay muted playsinline />
        </div>
        <p class="text-muted">手机浏览器打开本页同样可开播（摄像头向后）。需 HTTPS 或 others 安全环境。</p>
      </div>
      <p v-if="pubStatus" class="pub-status">{{ pubStatus }}</p>
      <template #footer>
        <button class="button secondary" @click="closePublish">关闭</button>
        <button v-if="pubSession" class="button secondary" @click="snapshotPhoto">📷 拍照存入相册</button>
        <button v-if="pubSession" class="button text-danger" @click="stopPublish">结束直播</button>
        <button v-else class="button" :disabled="pubBusy" @click="startPublish">{{ pubBusy ? '正在开启摄像头…' : '● 开始直播' }}</button>
      </template>
    </ModalDialog>
  </section>
</template>

<style scoped>
.live-layout { display: grid; grid-template-columns: 340px 1fr; gap: 16px; align-items: start; }
.storage-bar { display: flex; align-items: center; gap: 12px; margin-bottom: 12px; padding: 10px 14px; background: #fff; border: 1px solid #e5e9f2; border-radius: 10px; }
.storage-label { font-size: 13px; font-weight: 600; color: #334155; white-space: nowrap; }
.storage-track { flex: 1; height: 8px; background: #eef2f7; border-radius: 999px; overflow: hidden; }
.storage-fill { height: 100%; background: linear-gradient(90deg, #2f6bff, #06b6d4); transition: width .3s; }
.storage-fill.warn { background: linear-gradient(90deg, #f59e0b, #f97316); }
.storage-fill.full { background: linear-gradient(90deg, #dc2626, #ef4444); }
.storage-text { font-size: 12px; color: #475569; white-space: nowrap; }
.storage-hint { color: #dc2626; font-style: normal; margin-left: 6px; }@media (max-width: 900px) { .live-layout { grid-template-columns: 1fr; } }
.room-list { display: flex; flex-direction: column; gap: 8px; }
.room-item { border: 1px solid #e5e9f2; border-radius: 10px; padding: 10px 12px; cursor: pointer; }
.room-item.active { border-color: #2f6bff; background: #f4f8ff; }
.room-head { display: flex; align-items: center; gap: 8px; }
.live-badge { color: #dc2626; font-size: 12px; font-weight: 700; }
.room-meta { font-size: 12px; margin-top: 2px; }
.room-actions { display: flex; gap: 6px; margin-top: 6px; flex-wrap: wrap; }
.watcher-box { max-height: 180px; overflow: auto; border: 1px solid #e5e9f2; border-radius: 8px; padding: 8px; display: grid; grid-template-columns: repeat(auto-fill, minmax(150px, 1fr)); gap: 4px; }
.watcher-item { display: flex; align-items: center; gap: 6px; font-size: 13px; }
.watch-head { display: flex; align-items: center; gap: 16px; margin-bottom: 10px; font-size: 13px; }
.watch-main { display: grid; grid-template-columns: 1fr 260px; gap: 14px; }
@media (max-width: 900px) { .watch-main { grid-template-columns: 1fr; } }
.live-img, .live-video, .pub-video { width: 100%; border-radius: 10px; background: #0f172a; }
.live-img { aspect-ratio: 16/9; object-fit: contain; }
.live-video { margin-top: 8px; }
.live-placeholder { aspect-ratio: 16/9; display: flex; align-items: center; justify-content: center; color: #94a3b8; background: #0f172a; border-radius: 10px; }
.video-channel-wrap { position: relative; width: 100%; }
.video-clock-osd { position: absolute; top: 10px; right: 12px; z-index: 5; padding: 3px 10px; border-radius: 6px; background: rgba(15, 23, 42, 0.72); color: #ffffff; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 13px; font-weight: 600; letter-spacing: 0.5px; pointer-events: none; text-shadow: 0 1px 2px rgba(0, 0, 0, 0.8); }
.flv-waiting { position: absolute; left: 12px; right: 12px; bottom: 12px; background: rgba(15,23,42,.82); color: #e2e8f0; font-size: 13px; border-radius: 8px; padding: 8px 12px; pointer-events: none; }
.watch-segbar { display: flex; align-items: center; gap: 10px; margin-top: 10px; font-size: 13px; }
.photo-grid { display: grid; grid-template-columns: repeat(3, 1fr); gap: 6px; margin-bottom: 12px; }
.photo-grid img { width: 100%; height: 70px; object-fit: cover; border-radius: 6px; }
.seg-list { display: flex; flex-wrap: wrap; gap: 4px; }
.seg-list .current { font-weight: 700; color: #dc2626; }
.pub-preview { margin-top: 10px; }
.pub-status { color: #b45309; font-size: 13px; margin-top: 8px; }
</style>
