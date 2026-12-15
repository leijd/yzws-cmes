<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api, platformApi } from '../api'
import { nav } from '../nav'
import MarkdownView from './MarkdownView.vue'
import { permissionKnowledge, quickQuestions, type KnowledgeItem } from '../help/permissionKnowledge'

/** 问题助手：上方为可滚动的聊天记录，底部为多行输入框；常见问题与解答收在右上角「?」打开的 QA 窗口。
 *  检索优先走后端知识库 /api/v1/kb/search（按登录身份过滤），不可用时回退到本地静态知识。 */
const props = defineProps<{ open: boolean; platform?: boolean; canManage?: boolean; embedded?: boolean }>()
const emit = defineEmits<{ close: []; navigate: [path: string] }>()
const router = useRouter()

/** 从用户问题里匹配可进入的菜单页面（辅助跳转）。 */
function matchNavs(text: string): { label: string; path: string }[] {
  const t = text.replace(/\s+/g, '')
  const out: { label: string; path: string }[] = []
  for (const item of nav) {
    const p = item.path.split('?')[0]
    if (t.includes(item.label) || t.includes(item.label.replace(/管理$/, '')) || t.includes(p)) {
      if (!out.some(o => o.path === item.path)) out.push({ label: item.label, path: item.path })
    }
    if (out.length >= 3) break
  }
  return out
}

function goPage(path: string) {
  emit('navigate', path)
  if (!props.embedded) {
    void router.push(path)
    emit('close')
  }
}
const dragOptions = computed(() => props.embedded ? { handle: '.hb-embedded-disabled' } : { handle: '.hb-head', preserveSize: true })

type Scope = 'auto' | 'all' | 'platform' | 'tenant'
/** 后端知识库命中（content 为整块原文）。 */
interface RemoteHit { id: string; doc_id: string; kind: string; heading: string; score: number; snippet: string; content: string }
interface ChatMessage { id: number; role: 'bot' | 'user'; text: string; hits?: KnowledgeItem[]; remote?: RemoteHit[]; refs?: RemoteHit[]; streaming?: boolean; images?: string[]; navs?: { label: string; path: string }[]; live?: string }

const scopeOptions: { value: Scope; label: string }[] = [
  { value: 'auto', label: '本角色' }, { value: 'all', label: '全部' },
  { value: 'platform', label: '平台管理员' }, { value: 'tenant', label: '制衣厂管理员' },
]
const welcomeText = '你好，我是问题助手。描述遇到的现象或权限提示，我会给出原因与解决步骤；点击右上角「?」可浏览全部常见问题与解答。'

/** 聊天记录：服务端按「租户 + 用户」保存（平台端按管理员），换设备登录同一账号可恢复；
 *  本地 localStorage 按身份分键作为缓存与离线兜底。旧版共享键/旧用户键在首次同步时迁移上传。 */
const CHAT_KEY = 'clothp_helpbot_messages'
const MAX_MESSAGES = 100

/** 当前登录身份（tenant:<租户ID>:<用户ID> / platform:<管理员ID>）；未登录为空。 */
const identityKey = ref('')
let identityUserId = ''
function chatKey(): string {
  return identityKey.value ? `${CHAT_KEY}:${identityKey.value}` : CHAT_KEY
}

function tokenPresent(): boolean {
  return !!localStorage.getItem(props.platform ? 'clothp_platform_access_token' : 'clothp_access_token')
}

function isWelcomeOnly(m: ChatMessage): boolean {
  return m.role === 'bot' && m.text === welcomeText && !m.hits?.length && !m.remote?.length && !m.refs?.length && !m.live && !m.navs?.length
}

/** 规范化消息：过滤欢迎语与非法项，剥离图片/流式标记，最多 100 条并重排 id。 */
function normalizeMessages(list: ChatMessage[]): ChatMessage[] {
  const out: ChatMessage[] = []
  for (const m of Array.isArray(list) ? list : []) {
    if (!m || (m.role !== 'user' && m.role !== 'bot') || isWelcomeOnly(m)) continue
    out.push({ ...m, id: out.length + 1, streaming: false, images: [] })
  }
  return out.slice(-MAX_MESSAGES).map((m, i) => ({ ...m, id: i + 1 }))
}

function parseStored(raw: string | null): ChatMessage[] {
  if (!raw) return []
  try {
    return normalizeMessages(JSON.parse(raw) as ChatMessage[])
  } catch {
    return []
  }
}

/** 合并多份记录并按「角色+文本+同文本序号」去重，保留各来源内部重复消息。 */
function mergeMessages(...groups: ChatMessage[][]): ChatMessage[] {
  const out: ChatMessage[] = []
  const seen = new Set<string>()
  for (const group of groups) {
    const counts = new Map<string, number>()
    for (const m of normalizeMessages(group)) {
      const base = `${m.role}\u0000${m.text || ''}`
      const n = counts.get(base) || 0
      counts.set(base, n + 1)
      const key = `${base}\u0000${n}`
      if (seen.has(key)) continue
      seen.add(key)
      out.push(m)
    }
  }
  return normalizeMessages(out)
}

function loadMessages(): ChatMessage[] {
  return parseStored(localStorage.getItem(chatKey()))
}

/** 解析当前登录身份（/me 或 /auth/me）；未登录后 identityKey 为空。 */
async function resolveIdentity(): Promise<void> {
  if (!tokenPresent()) {
    identityKey.value = ''
    identityUserId = ''
    return
  }
  try {
    if (props.platform) {
      const me = await platformApi<{ id: string }>('/auth/me', {}, { silent: true })
      identityKey.value = 'platform:' + me.id
      identityUserId = me.id
    } else {
      const me = await api<{ user: { id: string; tenant_id?: string } }>('/me', {}, { silent: true })
      identityKey.value = `tenant:${me.user.tenant_id || ''}:${me.user.id}`
      identityUserId = me.user.id
    }
  } catch { /* 接口失败：保持原值，由同步逻辑降级到本地缓存 */ }
}

interface ServerHistory { messages: ChatMessage[]; updatedAt: number }

async function fetchServerHistory(): Promise<ServerHistory | null> {
  if (!tokenPresent()) return null
  try {
    const res = props.platform
      ? await platformApi<{ messages?: ChatMessage[]; updated_at?: number }>('/kb/history', {}, { silent: true })
      : await api<{ messages?: ChatMessage[]; updated_at?: number }>('/kb/history', {}, { silent: true })
    return { messages: normalizeMessages(res.messages || []), updatedAt: Number(res.updated_at) || 0 }
  } catch {
    return null
  }
}

async function putServerHistory(list: ChatMessage[]): Promise<boolean> {
  if (!tokenPresent()) return false
  try {
    const options: RequestInit = { method: 'PUT', body: JSON.stringify({ messages: list }) }
    if (props.platform) await platformApi('/kb/history', options, { silent: true })
    else await api('/kb/history', options, { silent: true })
    return true
  } catch {
    return false
  }
}

let historyReady = false
let serverReady = false
let syncedKey = ''
let lastServerJSON = ''

/** 从服务端加载本人记录；服务端尚无记录时把本机旧记录（含旧版共享键）迁移上传。 */
async function syncHistory(): Promise<void> {
  if (!tokenPresent()) {
    identityKey.value = ''
    identityUserId = ''
    serverReady = false
    lastServerJSON = ''
    syncedKey = 'guest'
    historyReady = true
    applyMessages(loadMessages())
    return
  }
  await resolveIdentity()
  const identity = identityKey.value
  if (!identity) {
    applyMessages([])
    historyReady = false
    return
  }
  if (syncedKey === identity && historyReady) return
  historyReady = false
  const server = await fetchServerHistory()
  const own = parseStored(localStorage.getItem(chatKey()))
  // 旧版按用户键（tenant:<用户ID>，不含租户）与旧版共享键：仅作为首次迁移来源
  const oldUserKey = (!props.platform && identityUserId) ? `${CHAT_KEY}:tenant:${identityUserId}` : ''
  const legacyShared = parseStored(localStorage.getItem(CHAT_KEY))
  const legacyUser = oldUserKey && oldUserKey !== chatKey() ? parseStored(localStorage.getItem(oldUserKey)) : []
  const migrated = mergeMessages(legacyShared, legacyUser)
  if (server === null) {
    // 服务端暂时不可用：只展示本地缓存，不覆盖服务端
    serverReady = false
    lastServerJSON = ''
    syncedKey = ''
    historyReady = true
    applyMessages(mergeMessages(migrated, own))
    return
  }
  if (server.updatedAt > 0) {
    // 服务端已有记录（含其他设备清空后的空记录）：以服务端为准；
    // 若本机仍有未迁移过的旧版记录，则与服务端合并上传，避免原有聊天丢失。
    serverReady = true
    let list = server.messages
    let synced = true
    if (list.length > 0 && migrated.length > 0) {
      const merged = mergeMessages(migrated, list)
      const json = JSON.stringify(merged)
      if (json !== JSON.stringify(list)) {
        synced = await putServerHistory(merged)
        list = merged
        lastServerJSON = synced ? json : JSON.stringify(server.messages)
      }
    }
    if (synced) lastServerJSON = JSON.stringify(list)
    historyReady = true
    applyMessages(list)
    try { localStorage.setItem(chatKey(), JSON.stringify(list)) } catch { /* ignore */ }
    if (synced) {
      try {
        localStorage.removeItem(CHAT_KEY)
        if (oldUserKey && oldUserKey !== chatKey()) localStorage.removeItem(oldUserKey)
      } catch { /* ignore */ }
      syncedKey = identity
    }
    return
  }
  // 服务端尚无记录：迁移本机旧记录（旧版共享键/旧用户键/本人缓存）
  const list = mergeMessages(migrated, own)
  serverReady = true
  if (list.length) {
    const ok = await putServerHistory(list)
    lastServerJSON = ok ? JSON.stringify(list) : '[]'
    if (ok) {
      try {
        localStorage.removeItem(CHAT_KEY)
        if (oldUserKey && oldUserKey !== chatKey()) localStorage.removeItem(oldUserKey)
      } catch { /* ignore */ }
      syncedKey = identity
    }
  } else {
    lastServerJSON = '[]'
    try {
      localStorage.removeItem(CHAT_KEY)
      if (oldUserKey && oldUserKey !== chatKey()) localStorage.removeItem(oldUserKey)
    } catch { /* ignore */ }
    syncedKey = identity
  }
  historyReady = true
  applyMessages(list)
  if (list.length) {
    try { localStorage.setItem(chatKey(), JSON.stringify(list)) } catch { /* ignore */ }
  }
}

let historyPromise: Promise<void> | null = null
function ensureHistory(): Promise<void> {
  if (historyPromise) return historyPromise
  const p = syncHistory().finally(() => { if (historyPromise === p) historyPromise = null })
  historyPromise = p
  return p
}

const scope = ref<Scope>('auto')
const qaOpen = ref(false)
const qaQuery = ref('')
const draft = ref('')
const expanded = ref<Record<string, boolean>>({})
const chatBody = ref<HTMLElement | null>(null)
let seq = 1
const messages = ref<ChatMessage[]>([])
/** 应用一批消息（保持 id 递增，最多 MAX_MESSAGES 条；空列表时显示欢迎语）。 */
function applyMessages(list: ChatMessage[]) {
  messages.value = list.length ? list.slice(-MAX_MESSAGES) : [{ id: seq++, role: 'bot', text: welcomeText }]
  for (const m of messages.value) {
    if (m.id >= seq) seq = m.id + 1
  }
}
applyMessages([])

/** AI 故障信息：AI 问答失败时记录原因并弹窗提示（可随时从标题栏 ⚠ 重开）。 */
interface AiIssue { code?: string; message: string }
const aiIssue = ref<AiIssue | null>(null)
const aiIssueOpen = ref(false)

function noteAiIssue(e: unknown) {
  const err = e as Error & { code?: string }
  const issue: AiIssue = { code: err?.code, message: err?.message || '网络或服务异常' }
  const changed = !aiIssue.value || aiIssue.value.code !== issue.code || aiIssue.value.message !== issue.message
  aiIssue.value = issue
  if (changed) aiIssueOpen.value = true
}

const aiIssueText = computed(() => {
  const issue = aiIssue.value
  if (!issue) return ''
  switch (issue.code) {
    case 'AI_NOT_CONFIGURED': return issue.message || '服务器未配置 AI 问答。'
    case 'AI_UPSTREAM_FAILED': return issue.message || 'AI 上游调用失败。'
    case 'UNAUTHENTICATED': return '登录状态失效，请重新登录后再使用 AI 问答。'
    default: return issue.message || '网络或服务异常，无法连接 AI。'
  }
})

/* 聊天记录持久化：先写本地缓存，再防抖同步到服务端（按租户+用户保存）。超过 100 条丢弃最旧的。 */
let persistTimer: number | undefined
function persistMessages() {
  const list = normalizeMessages(messages.value)
  // 已登录但身份尚未解析：不写共享键，避免记录串号
  if (tokenPresent() && !identityKey.value) return
  try { localStorage.setItem(chatKey(), JSON.stringify(list)) } catch { /* 存储空间不足时忽略 */ }
  if (!serverReady || !identityKey.value || !tokenPresent()) return
  if (messages.value.some(m => m.streaming)) return
  if (!list.length) return
  const json = JSON.stringify(list)
  if (json === lastServerJSON) return
  const identity = identityKey.value
  void putServerHistory(list).then(ok => {
    if (ok && identity === identityKey.value) lastServerJSON = json
  })
}
watch(() => messages.value.length, n => {
  if (n > MAX_MESSAGES) messages.value = messages.value.slice(-MAX_MESSAGES)
})
watch(messages, () => {
  if (!historyReady) return
  window.clearTimeout(persistTimer)
  persistTimer = window.setTimeout(persistMessages, 500)
}, { deep: true })

const audience = computed(() => props.platform ? '平台管理员' : (props.canManage ? '制衣厂管理员' : '当前账号'))

function inScope(item: KnowledgeItem) {
  if (scope.value === 'all') return true
  if (scope.value === 'auto') {
    const role = props.platform ? 'platform' : 'tenant'
    return item.audience === 'both' || item.audience === role
  }
  return item.audience === 'both' || item.audience === scope.value
}

function score(item: KnowledgeItem, q: string) {
  if (!q) return 1
  const terms = q.toLowerCase().split(/\s+/).filter(Boolean)
  const haystack = [item.question, item.category, item.symptom, ...item.keywords, ...item.causes,
    ...item.steps, ...(item.permissions || []).flatMap(p => [p.code, p.name])].join(' ').toLowerCase()
  return terms.reduce((sum, term) => sum + (haystack.includes(term) ? 1 : 0), 0)
}

function search(q: string): KnowledgeItem[] {
  return permissionKnowledge
    .filter(inScope)
    .map(item => ({ item, score: score(item, q) }))
    .filter(row => !q || row.score > 0)
    .sort((a, b) => b.score - a.score)
    .map(row => row.item)
}

const qaResults = computed(() => search(qaQuery.value.trim()))

/** 后端知识库检索结果；null 表示回退到本地静态知识。 */
const qaRemote = ref<RemoteHit[] | null>(null)
let qaTimer: number | undefined

/** 查询后端知识库；未登录或接口不可用时返回空数组，由本地知识兜底。 */
async function remoteSearch(q: string, limit = 10): Promise<RemoteHit[]> {
  const query = q.trim()
  if (!query) return []
  const key = props.platform ? 'clothp_platform_access_token' : 'clothp_access_token'
  if (!localStorage.getItem(key)) return [] // 游客/未登录：不请求，避免 401 跳转
  const body = JSON.stringify({ q: query, limit })
  try {
    const res = props.platform
      ? await platformApi<{ hits: RemoteHit[] }>('/kb/search', { method: 'POST', body }, { silent: true })
      : await api<{ hits: RemoteHit[] }>('/kb/search', { method: 'POST', body }, { silent: true })
    return res.hits || []
  } catch {
    return []
  }
}

watch(qaQuery, q => {
  window.clearTimeout(qaTimer)
  const query = q.trim()
  if (!query) {
    qaRemote.value = null
    return
  }
  qaTimer = window.setTimeout(async () => {
    const hits = await remoteSearch(query, 30)
    if (qaQuery.value.trim() === query) qaRemote.value = hits.length ? hits : null
  }, 300)
})

/* ---------- 窗口宽度调整（最小 150pt≈200px，最大浏览器 80% 宽度） ---------- */
const MIN_WIDTH = Math.round(150 * 96 / 72) // 150pt = 200px（96dpi）
const DEFAULT_WIDTH = 430
const panelWidth = ref(loadPanelWidth())

function loadPanelWidth(): number {
  const v = Number(localStorage.getItem('clothp_helpbot_width'))
  return Number.isFinite(v) && v > 0 ? v : DEFAULT_WIDTH
}
function clampWidth(w: number): number {
  const max = Math.max(MIN_WIDTH, Math.floor(window.innerWidth * 0.8))
  return Math.max(MIN_WIDTH, Math.min(w, max))
}
function startResize(e: PointerEvent) {
  e.preventDefault()
  const startX = e.clientX
  const startW = panelWidth.value
  const move = (ev: PointerEvent) => {
    panelWidth.value = clampWidth(startW + (startX - ev.clientX))
  }
  const up = () => {
    window.removeEventListener('pointermove', move)
    window.removeEventListener('pointerup', up)
    localStorage.setItem('clothp_helpbot_width', String(panelWidth.value))
  }
  window.addEventListener('pointermove', move)
  window.addEventListener('pointerup', up)
}

/* ---------- 图片提问（粘贴或选择，最多 2 张，单张 ≤ 2MB） ---------- */
const MAX_IMAGES = 2
const MAX_IMAGE_BYTES = 2 * 1024 * 1024
const pendingImages = ref<string[]>([])
const attachErr = ref('')
const fileInput = ref<HTMLInputElement | null>(null)

function fileToDataURL(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result || ''))
    reader.onerror = () => reject(reader.error)
    reader.readAsDataURL(file)
  })
}

async function addFiles(files: File[]) {
  attachErr.value = ''
  for (const f of files) {
    if (!f.type.startsWith('image/')) continue
    if (pendingImages.value.length >= MAX_IMAGES) {
      attachErr.value = `最多 ${MAX_IMAGES} 张图片`
      break
    }
    if (f.size > MAX_IMAGE_BYTES) {
      attachErr.value = '图片过大（单张不超过 2MB）'
      continue
    }
    pendingImages.value.push(await fileToDataURL(f))
  }
}

function onPaste(e: ClipboardEvent) {
  const files: File[] = []
  for (const item of Array.from(e.clipboardData?.items || [])) {
    if (item.type.startsWith('image/')) {
      const f = item.getAsFile()
      if (f) files.push(f)
    }
  }
  if (files.length) {
    e.preventDefault()
    void addFiles(files)
  }
}

function onFiles(e: Event) {
  const input = e.target as HTMLInputElement
  void addFiles(Array.from(input.files || []))
  input.value = ''
}

async function scrollToBottom() {
  await nextTick()
  if (chatBody.value) chatBody.value.scrollTop = chatBody.value.scrollHeight
}

/* 打开/重新显示时滚到最新一条（嵌入面板内也由父组件调用） */
watch(() => props.open, open => {
  if (open) void scrollToBottom()
})
defineExpose({ scrollToBottom })

/** 回答渲染方式：rich=Markdown/流程图插件渲染；plain=纯文本。切换后记住偏好。 */
type RenderMode = 'rich' | 'plain'
const RENDER_KEY = 'clothp_help_render_mode'
const renderMode = ref<RenderMode>(localStorage.getItem(RENDER_KEY) === 'plain' ? 'plain' : 'rich')
watch(renderMode, v => {
  try { localStorage.setItem(RENDER_KEY, v) } catch { /* ignore */ }
})

/* ---------- 模型选择：auto = 多模型混用（按提供方优先级自动降级） ---------- */
interface ModelOption { id: string; provider: string }
const MODEL_KEY = 'clothp_help_model'
const modelOptions = ref<ModelOption[]>([])
const selectedModel = ref(localStorage.getItem(MODEL_KEY) || 'auto')
watch(selectedModel, v => {
  try { localStorage.setItem(MODEL_KEY, v) } catch { /* ignore */ }
})
let modelsLoaded = false

/** 拉取可用模型列表（需登录；失败时只保留“自动”选项）。 */
async function loadModels() {
  if (modelsLoaded) return
  const platform = !!props.platform
  const key = platform ? 'clothp_platform_access_token' : 'clothp_access_token'
  if (!localStorage.getItem(key)) return
  try {
    const res = platform
      ? await platformApi<{ models: ModelOption[] }>('/kb/models', {}, { silent: true })
      : await api<{ models: ModelOption[] }>('/kb/models', {}, { silent: true })
    modelOptions.value = res.models || []
    modelsLoaded = true
    // 已保存的模型若不在列表里，回退到自动
    if (selectedModel.value !== 'auto' && !modelOptions.value.some(m => m.id === selectedModel.value)) selectedModel.value = 'auto'
  } catch { modelOptions.value = [] }
}
// 面板打开时拉取模型列表并同步本人聊天记录（嵌入模式下 open 恒为 true，用 immediate 立即执行）
watch(() => props.open, open => {
  if (!open) return
  void loadModels()
  void ensureHistory()
}, { immediate: true })

/** 当前所在页面（中文名 + 路径），用于让 AI 聚焦该模块。 */
function currentPage(): string {
  const path = window.location.pathname
  const item = nav.find(n => {
    const base = n.path.split('?')[0]
    return path === base || path.startsWith(base + '/')
  })
  return item ? `${item.label}（${item.path.split('?')[0]}）` : path
}

/** 流式调用后端 AI 问答；返回最终答案与来源，失败时返回 null 并记录故障（回退检索结果）。 */
async function askRemoteStream(
  q: string,
  history: { role: string; text: string }[],
  images: string[],
  onDelta: (text: string) => void,
): Promise<{ answer: string; hits: RemoteHit[]; live?: string } | null> {
  const query = q.trim()
  if (!query) return null
  const platform = !!props.platform
  const key = platform ? 'clothp_platform_access_token' : 'clothp_access_token'
  const token = localStorage.getItem(key)
  if (!token) return null
  const url = platform ? '/api/v1/platform/kb/ask/stream' : '/api/v1/kb/ask/stream'
  let res: Response
  try {
    res = await fetch(url, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
      body: JSON.stringify({ question: query, history, page: currentPage(), images, model: selectedModel.value }),
    })
  } catch (e) {
    noteAiIssue(e)
    return null
  }
  if (!res.ok) {
    const body = await res.json().catch(() => ({}))
    noteAiIssue(Object.assign(new Error(body.message || `请求失败 (${res.status})`), { code: body.code }))
    return null
  }
  if (!res.body) return null
  // 无可见知识时后端返回普通 JSON（answer 为空），继续回退
  if (!(res.headers.get('Content-Type') || '').includes('text/event-stream')) {
    const body = await res.json().catch(() => ({}))
    return body.answer ? { answer: body.answer, hits: body.hits || [], live: body.live || '' } : null
  }

  const reader = res.body.getReader()
  const decoder = new TextDecoder()
  let buf = ''
  let answer = ''
  let hits: RemoteHit[] = []
  let live = ''
  let streamErr = ''
  const handle = (payload: { type?: string; text?: string; hits?: RemoteHit[]; message?: string } | null) => {
    if (!payload) return
    if (payload.type === 'hits') {
      hits = payload.hits || []
    } else if (payload.type === 'live') {
      live = payload.text || ''
    } else if (payload.type === 'delta') {
      answer += payload.text || ''
      onDelta(payload.text || '')
    } else if (payload.type === 'error') {
      streamErr = payload.message || 'AI 服务调用失败'
    }
  }
  for (;;) {
    const { value, done } = await reader.read()
    if (done) break
    buf += decoder.decode(value, { stream: true })
    let idx: number
    while ((idx = buf.indexOf('\n\n')) >= 0) {
      const raw = buf.slice(0, idx)
      buf = buf.slice(idx + 2)
      for (const line of raw.split('\n')) {
        if (!line.startsWith('data:')) continue
        const data = line.slice(5).trim()
        if (!data) continue
        try { handle(JSON.parse(data)) } catch { /* 忽略非 JSON 行 */ }
      }
    }
  }
  if (streamErr) {
    noteAiIssue(Object.assign(new Error(streamErr), { code: 'AI_UPSTREAM_FAILED' }))
    return null
  }
  if (!answer) return null
  aiIssue.value = null
  aiIssueOpen.value = false
  return { answer, hits, live }
}

async function send(text?: string) {
  const content = (text ?? draft.value).trim()
  const images = pendingImages.value.slice()
  if (!content && !images.length) return
  draft.value = ''
  pendingImages.value = []
  attachErr.value = ''
  // 首次打开时等记录同步完成，避免新消息被服务端历史覆盖
  if (historyPromise) await historyPromise
  const question = content || '请看图片'
  // 携带最近几轮对话作为上下文（不含知识卡片，只保留文本）
  const history = messages.value.slice(-6).map(m => ({ role: m.role, text: m.text }))
  messages.value.push({ id: seq++, role: 'user', text: content, images })
  const botId = seq++
  messages.value.push({ id: botId, role: 'bot', text: '', streaming: true })
  const update = (fn: (m: ChatMessage) => void) => {
    const msg = messages.value.find(m => m.id === botId)
    if (msg) fn(msg)
  }
  const streamed = await askRemoteStream(question, history, images, delta => {
    update(m => { m.text += delta })
    void scrollToBottom()
  })
  if (streamed) {
    const navs = matchNavs(content)
    update(m => { m.streaming = false; m.refs = streamed.hits; if (!m.text) m.text = streamed.answer; if (navs.length) m.navs = navs; if (streamed.live) m.live = streamed.live })
    void scrollToBottom()
    return
  }
  // AI 不可用：结束占位（已有部分回答则保留并标注中断），再回退到后端检索 / 本地知识
  update(m => { m.streaming = false; if (m.text) m.text += '\n（回答中断）' })
  messages.value = messages.value.filter(m => m.id !== botId || m.text !== '')
  const remote = await remoteSearch(content, 3)
  if (remote.length) {
    messages.value.push({ id: seq++, role: 'bot', text: `为你找到 ${remote.length} 条相关知识条目：`, remote })
  } else {
    const hits = search(content).slice(0, 3)
    messages.value.push(hits.length
      ? { id: seq++, role: 'bot', text: `为你找到 ${hits.length} 条相关解答，已展开最匹配的一条：`, hits }
      : { id: seq++, role: 'bot', text: '没有找到匹配的解答。可点右上角「?」打开 QA 窗口切换范围，或换个关键词（如 403、角色、模板、登录验证）。' })
  }
  void scrollToBottom()
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Enter' && !event.shiftKey) {
    event.preventDefault()
    send()
  }
}
function toggle(id: string) { expanded.value[id] = !expanded.value[id] }
function clearChat() {
  messages.value = [{ id: seq++, role: 'bot', text: welcomeText }]
  draft.value = ''
  expanded.value = {}
  window.clearTimeout(persistTimer)
  if (tokenPresent() && !identityKey.value) return
  try { localStorage.setItem(chatKey(), '[]') } catch { /* ignore */ }
  // 已登录：服务端保存空记录，其他设备同步后也会清空
  if (tokenPresent() && identityKey.value && serverReady) {
    lastServerJSON = '[]'
    const identity = identityKey.value
    void putServerHistory([]).then(ok => {
      if (ok && identity === identityKey.value) lastServerJSON = '[]'
    })
  }
}
function openQa(id?: string) {
  qaOpen.value = true
  if (!id) return
  expanded.value[id] = true
  void nextTick(() => document.querySelector(`[data-kb-id="${id}"]`)?.scrollIntoView({ block: 'start', behavior: 'smooth' }))
}
</script>

<template>
  <aside v-if="open" class="help-bot" :class="{ embedded }" :style="embedded ? undefined : { width: panelWidth + 'px' }" v-drag-window="dragOptions" role="complementary" aria-label="问题助手">
    <div v-if="!embedded" class="hb-resize" title="拖动调整宽度" @pointerdown="startResize"></div>
    <header class="hb-head">
      <div class="hb-avatar">🤖</div>
      <strong class="hb-title">问题助手</strong>
      <button class="hb-icon-button" title="常见问题与解答（QA）" aria-label="打开 QA" @click="openQa()">?</button>
      <button class="hb-mode-button" :class="{ on: renderMode === 'rich' }" :title="renderMode === 'rich' ? '当前：Markdown 富文本渲染（点击切换为纯文本）' : '当前：纯文本（点击切换为 Markdown 富文本渲染）'" aria-label="切换渲染方式" @click="renderMode = renderMode === 'rich' ? 'plain' : 'rich'">{{ renderMode === 'rich' ? '富文本' : '纯文本' }}</button>
      <button v-if="aiIssue" class="hb-icon-button" title="AI 故障详情" aria-label="AI 故障详情" @click="aiIssueOpen = true">⚠</button>
      <button class="hb-close" aria-label="关闭" @click="emit('close')">×</button>
    </header>

    <div ref="chatBody" class="hb-chat">
      <div v-for="msg in messages" :key="msg.id" class="hb-message" :class="msg.role">
        <div v-if="msg.images?.length" class="hb-message-images">
          <img v-for="(img, i) in msg.images" :key="i" :src="img" alt="附图" />
        </div>
        <div class="hb-bubble">
          <MarkdownView v-if="renderMode === 'rich' && !msg.streaming" :text="msg.text" />
          <template v-else>{{ msg.text }}<span v-if="msg.streaming" class="hb-typing">正在回答…</span></template>
        </div>
        <div v-if="msg.live" class="hb-live">
          <div class="hb-live-title">实时数据（按当前账号权限查询）</div>
          <MarkdownView :text="msg.live" />
        </div>
        <div v-if="msg.refs?.length" class="hb-refs">
          <div v-for="(h, i) in msg.refs" :key="h.id" class="hb-ref">[{{ i + 1 }}] {{ h.doc_id }}<span v-if="h.heading"> › {{ h.heading }}</span></div>
        </div>
        <div v-if="msg.navs?.length" class="hb-navs">
          <button v-for="n in msg.navs" :key="n.path" type="button" class="button small hb-nav-btn" @click="goPage(n.path)">打开「{{ n.label }}」→</button>
        </div>
        <div v-if="msg.hits?.length" class="hb-answers">
          <div v-for="(item, idx) in msg.hits" :key="item.id" class="hb-card">
            <button class="hb-question" @click="toggle(item.id)">
              <span class="hb-q-text"><span class="hb-tag">{{ item.category }}</span>{{ item.question }}</span>
              <span class="hb-arrow">{{ idx === 0 || expanded[item.id] ? '−' : '+' }}</span>
            </button>
            <div v-if="idx === 0 || expanded[item.id]" class="hb-answer">
              <div class="hb-section"><strong>现象</strong><p>{{ item.symptom }}</p></div>
              <div class="hb-section"><strong>原因</strong><ul><li v-for="(c, i) in item.causes" :key="i">{{ c }}</li></ul></div>
              <div class="hb-section"><strong>解决步骤</strong><ol><li v-for="(s, i) in item.steps" :key="i">{{ s }}</li></ol></div>
              <div v-if="item.permissions?.length" class="hb-section">
                <strong>相关权限点</strong>
                <div class="hb-perms"><span v-for="p in item.permissions" :key="p.code" class="hb-perm">{{ p.name }} <code>{{ p.code }}</code></span></div>
              </div>
              <button class="button link" @click="openQa(item.id)">在 QA 窗口中查看</button>
            </div>
          </div>
        </div>
        <div v-if="msg.remote?.length" class="hb-answers">
          <div v-for="h in msg.remote" :key="h.id" class="hb-card hb-refcard">
            <button class="hb-question" @click="toggle(h.id)">
              <span class="hb-q-text"><span class="hb-tag">{{ h.kind }}</span>{{ h.heading || h.doc_id }}</span>
              <span class="hb-arrow">{{ expanded[h.id] ? '−' : '+' }}</span>
            </button>
            <div v-if="expanded[h.id]" class="hb-answer">
              <p class="hb-pre">{{ h.content }}</p>
              <div class="hb-source">来源：{{ h.doc_id }}</div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <footer class="hb-compose">
      <div v-if="pendingImages.length || attachErr" class="hb-attachments">
        <div v-for="(img, i) in pendingImages" :key="i" class="hb-attachment">
          <img :src="img" alt="待发送图片" />
          <button class="hb-attachment-remove" aria-label="移除图片" @click="pendingImages.splice(i, 1)">×</button>
        </div>
        <span v-if="attachErr" class="hb-attach-err">{{ attachErr }}</span>
      </div>
      <textarea v-model="draft" rows="2" placeholder="输入问题、页面名或权限提示；可粘贴图片；Enter 发送，Shift+Enter 换行" @keydown="onKeydown" @paste="onPaste"></textarea>
      <div class="hb-compose-actions">
        <div class="hb-compose-left">
          <select v-model="selectedModel" class="hb-model-select" title="选择回答模型（自动 = 多模型混用，按提供方优先级自动降级）">
            <option value="auto">自动（混用）</option>
            <option v-for="m in modelOptions" :key="m.id" :value="m.id">{{ m.provider ? `${m.id}（${m.provider}）` : m.id }}</option>
          </select>
          <button class="button secondary small" @click="fileInput?.click()">📎 图片</button>
          <input ref="fileInput" type="file" accept="image/*" multiple hidden @change="onFiles" />
          <button class="button secondary small" @click="clearChat()">清空聊天</button>
        </div>
        <button class="button" :disabled="!draft.trim() && !pendingImages.length" @click="send()">发送</button>
      </div>
    </footer>

    <!-- QA 窗口：通过标题栏「?」图标打开，完整罗列常见问题与解答 -->
    <section v-if="qaOpen" class="hb-qa" aria-label="常见问题与解答">
      <header class="hb-qa-head">
        <strong>常见问题与解答（QA）</strong>
        <span class="hb-qa-role">{{ audience }}</span>
        <button class="hb-close" aria-label="关闭 QA" @click="qaOpen = false">×</button>
      </header>
      <div class="hb-qa-toolbar">
        <div class="hb-scopes">
          <button v-for="opt in scopeOptions" :key="opt.value" class="hb-chip" :class="{ on: scope === opt.value }" @click="scope = opt.value">{{ opt.label }}</button>
        </div>
        <input v-model="qaQuery" class="hb-qa-search" placeholder="检索问题、页面名或权限码，如 物料入库 / project:read">
        <div class="hb-quick">
          <button v-for="q in quickQuestions" :key="q" class="hb-quick-item" @click="qaQuery = q">{{ q }}</button>
        </div>
      </div>
      <div class="hb-qa-list">
        <template v-if="qaRemote">
          <div v-for="h in qaRemote" :key="h.id" class="hb-card">
            <button class="hb-question" @click="toggle(h.id)">
              <span class="hb-q-text"><span class="hb-tag">{{ h.kind }}</span>{{ h.heading || h.doc_id }}</span>
              <span class="hb-arrow">{{ expanded[h.id] ? '−' : '+' }}</span>
            </button>
            <div v-if="expanded[h.id]" class="hb-answer">
              <p class="hb-pre">{{ h.content }}</p>
              <div class="hb-source">来源：{{ h.doc_id }}</div>
              <button class="button link" @click="qaOpen = false; send(h.heading || h.doc_id)">向助手提问此条目</button>
            </div>
          </div>
        </template>
        <template v-else>
          <div v-for="item in qaResults" :key="item.id" :data-kb-id="item.id" class="hb-card">
            <button class="hb-question" @click="toggle(item.id)">
              <span><span class="hb-tag">{{ item.category }}</span>{{ item.question }}</span>
              <span class="hb-arrow">{{ expanded[item.id] ? '−' : '+' }}</span>
            </button>
            <div v-if="expanded[item.id]" class="hb-answer">
              <div class="hb-section"><strong>现象</strong><p>{{ item.symptom }}</p></div>
              <div class="hb-section"><strong>原因</strong><ul><li v-for="(c, i) in item.causes" :key="i">{{ c }}</li></ul></div>
              <div class="hb-section"><strong>解决步骤</strong><ol><li v-for="(s, i) in item.steps" :key="i">{{ s }}</li></ol></div>
              <div v-if="item.permissions?.length" class="hb-section">
                <strong>相关权限点</strong>
                <div class="hb-perms"><span v-for="p in item.permissions" :key="p.code" class="hb-perm">{{ p.name }} <code>{{ p.code }}</code></span></div>
              </div>
              <button class="button link" @click="qaOpen = false; send(item.question)">向助手提问此问题</button>
            </div>
          </div>
          <div v-if="!qaResults.length" class="hb-empty">没有匹配的解答，可切换范围或换个关键词。</div>
        </template>
      </div>
      <footer class="hb-qa-foot">
        {{ qaRemote ? `知识库命中 ${qaRemote.length} 条` : `共 ${qaResults.length} / ${permissionKnowledge.length} 条` }} · 仅供排查参考，不改变权限配置
      </footer>
    </section>

    <!-- AI 故障弹窗：AI 问答不可用时说明原因，标题栏 ⚠ 可随时重新打开 -->
    <div v-if="aiIssueOpen && aiIssue" class="hb-issue-backdrop" @click.self="aiIssueOpen = false">
      <div class="hb-issue" role="alertdialog" aria-label="AI 问答故障">
        <header class="hb-issue-head">
          <strong>⚠ AI 问答暂不可用</strong>
          <button class="hb-issue-close" aria-label="关闭" @click="aiIssueOpen = false">×</button>
        </header>
        <p class="hb-issue-msg">{{ aiIssueText }}</p>
        <p class="hb-issue-hint">
          已自动降级为知识库检索。若持续失败，请管理员检查服务器环境变量
          <code>OPENROUTER_API_KEY</code> 以及 <code>ai.base_url</code> / <code>ai.chat_model</code> 配置。
        </p>
        <div class="hb-issue-actions">
          <button class="button secondary small" @click="qaOpen = true; aiIssueOpen = false">浏览知识库</button>
          <button class="button small" @click="aiIssueOpen = false">知道了</button>
        </div>
      </div>
    </div>
  </aside>
</template>

<style scoped>
.help-bot {
  position: fixed; right: 20px; top: 84px; bottom: 88px; width: 430px; max-width: calc(100vw - 40px);
  display: flex; flex-direction: column; z-index: 90;
  background: #fff; border: 1px solid #dbe7fb; border-radius: 18px; overflow: hidden;
  box-shadow: 0 20px 60px rgba(13, 27, 62, .22);
}
/* 嵌入体验助手面板：取消独立悬浮定位，随面板排布并填满剩余高度 */
.help-bot.embedded {
  position: relative; inset: auto; width: 100% !important; max-width: none;
  flex: 1 1 auto; min-height: 0; height: auto;
  border: 0; border-radius: 0; box-shadow: none; z-index: auto;
}
.hb-head { display: flex; align-items: center; gap: 10px; padding: 12px 14px; color: #fff; background: linear-gradient(120deg, #102a56, #2563eb); }
.hb-avatar { width: 34px; height: 34px; flex: none; display: grid; place-items: center; font-size: 19px; border-radius: 11px; background: rgba(255,255,255,.18); }
.hb-title { flex: 1; font-size: 15px; }
.hb-icon-button { width: 26px; height: 26px; flex: none; border: 1px solid rgba(255,255,255,.6); border-radius: 50%; background: rgba(255,255,255,.14); color: #fff; font-size: 14px; font-weight: 700; cursor: pointer; }
.hb-icon-button:hover { background: rgba(255,255,255,.32); }
/* 渲染方式切换（富文本 / 纯文本） */
.hb-mode-button { flex: none; height: 22px; padding: 0 7px; border: 1px solid rgba(255,255,255,.55); border-radius: 11px; background: rgba(255,255,255,.14); color: #fff; font-size: 12px !important; line-height: 20px; cursor: pointer; white-space: nowrap; }
.hb-mode-button:hover { background: rgba(255,255,255,.32); }
.hb-mode-button.on { background: rgba(255,255,255,.3); }
.hb-close { border: 0; background: transparent; color: #fff; font-size: 22px; cursor: pointer; line-height: 1; padding: 0 4px; }
.hb-chat { flex: 1; min-height: 0; overflow-y: auto; overscroll-behavior: contain; padding: 10px 12px; display: flex; flex-direction: column; gap: 10px; background: #f8fafd; }
.hb-message { flex: 0 0 auto; display: flex; flex-direction: column; gap: 6px; align-items: flex-start; }
.hb-message.user { align-items: flex-end; }
.hb-bubble { max-width: 92%; background: #eaf1ff; color: #17255f; border-radius: 12px 12px 12px 2px; padding: 7px 10px; font-size: 12px; line-height: 1.55; white-space: pre-wrap; word-break: break-word; }
/* 「正在回答…」：光线扫过的闪动效果，回答完成后消失 */
.hb-typing {
  display: inline-block;
  margin-left: 4px;
  font-style: italic;
  background: linear-gradient(90deg, #94a3b8 0%, #cbd5e1 35%, #2563eb 50%, #cbd5e1 65%, #94a3b8 100%);
  background-size: 200% 100%;
  -webkit-background-clip: text;
  background-clip: text;
  color: transparent;
  animation: hb-shimmer 1.4s linear infinite;
}
@keyframes hb-shimmer {
  from { background-position: 200% 0; }
  to { background-position: -200% 0; }
}
/* 参考来源：比正文小两号，宋体 */
/* 参考来源：整体小五号字（9pt = 12px），宋体。
 * 注意：styles.css 有全局 `*{font-size:16px !important}`（网页端最小字号 12pt），
 * 这里必须用 !important 且覆盖所有子元素，才能让整块参考文字显示为小五号。 */
.hb-refs { width: 100%; display: flex; flex-direction: column; gap: 2px; padding: 0 2px; }
.hb-refs, .hb-refs * { font-size: 12px !important; font-family: "SimSun", "宋体", serif !important; }
.hb-ref { color: #94a3b8; line-height: 1.5; word-break: break-all; }
/* 实时数据表格（后端按当前账号权限查询后展示） */
.hb-live { width: 100%; max-width: 100%; overflow-x: auto; background: #f8fbff; border: 1px solid #dbe7fb; border-radius: 8px; padding: 6px 8px; }
.hb-live-title { font-size: 12px !important; font-weight: 700; color: #1d4ed8; margin-bottom: 4px; }
/* 辅助跳转按钮：点击进入对应模块页面 */
.hb-navs { width: 100%; display: flex; flex-wrap: wrap; gap: 4px; }
.hb-nav-btn { font-size: 12px !important; padding: 3px 8px; }
.hb-refcard .hb-question { padding: 6px 8px; font-weight: 500; }
.hb-refcard, .hb-refcard * { font-size: 12px !important; font-family: "SimSun", "宋体", serif !important; }
/* 用户提问：蓝底白字（覆盖 Markdown 渲染组件自带的深色文字） */
.hb-message.user .hb-bubble { background: #2563eb; border-radius: 12px 12px 2px 12px; }
.hb-message.user .hb-bubble,
.hb-message.user .hb-bubble :deep(.md),
.hb-message.user .hb-bubble :deep(.md *) { color: #fff !important; }
.hb-message.user .hb-bubble :deep(.md-inline-code) { background: rgba(255,255,255,.2); color: #fff !important; }
.hb-answers { width: 100%; display: flex; flex-direction: column; gap: 6px; }
.hb-compose { border-top: 1px solid #eef2f7; padding: 8px 10px; display: flex; flex-direction: column; gap: 6px; }
/* 宽度拖拽手柄（左边缘） */
.hb-resize { position: absolute; left: 0; top: 0; bottom: 0; width: 6px; cursor: ew-resize; z-index: 5; }
.hb-resize:hover { background: rgba(37, 99, 235, .15); }
/* 消息中的图片 */
.hb-message-images { display: flex; flex-wrap: wrap; gap: 4px; max-width: 92%; }
.hb-message-images img { max-width: 160px; max-height: 160px; border-radius: 8px; border: 1px solid #e2e8f0; object-fit: cover; }
/* 待发送图片 */
.hb-attachments { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.hb-attachment { position: relative; }
.hb-attachment img { width: 52px; height: 52px; object-fit: cover; border-radius: 8px; border: 1px solid #e2e8f0; }
.hb-attachment-remove { position: absolute; top: -6px; right: -6px; width: 16px; height: 16px; border-radius: 50%; border: 0; background: #475569; color: #fff; font-size: 11px; line-height: 1; cursor: pointer; }
.hb-attach-err { font-size: 11px; color: #dc2626; }
.hb-compose-left { display: flex; gap: 6px; align-items: center; flex-wrap: wrap; }
/* 模型选择器：窄面板下可收缩 */
.hb-model-select { max-width: 170px; height: 26px; padding: 0 6px; border: 1px solid #c7dcff; border-radius: 8px; background: #fff; color: #17255f; font-size: 12px !important; }
.hb-compose textarea { width: 100%; resize: vertical; min-height: 56px; max-height: 140px; line-height: 1.5; font-size: 13px; }
.hb-compose-actions { display: flex; justify-content: space-between; align-items: center; }
.hb-card { flex: 0 0 auto; border: 1px solid #e2e8f0; border-radius: 10px; background: #fff; overflow: hidden; }
.hb-question { width: 100%; display: flex; align-items: center; justify-content: space-between; gap: 8px; text-align: left; border: 0; background: transparent; padding: 8px 10px; font-size: 13px; font-weight: 600; line-height: 1.5; color: #17255f; cursor: pointer; }
.hb-q-text { flex: 1; min-width: 0; white-space: normal; word-break: break-word; }
.hb-tag { display: inline-block; margin-right: 6px; padding: 1px 6px; border-radius: 6px; background: #eff6ff; color: #1d4ed8; font-size: 12px; font-weight: 500; }
.hb-arrow { flex: none; color: #64748b; font-size: 16px; }
.hb-answer { padding: 0 10px 10px; font-size: 12px; color: #41537e; line-height: 1.55; word-break: break-word; }
.hb-pre { margin: 0; white-space: pre-wrap; word-break: break-word; font-family: inherit; }
.hb-source { margin-top: 6px; color: #94a3b8; font-size: 12px; }
.hb-section { margin-top: 8px; }
.hb-section strong { display: block; color: #17255f; margin-bottom: 4px; }
.hb-section p { margin: 0; }
.hb-section ul, .hb-section ol { margin: 0; padding-left: 18px; }
.hb-perms { display: flex; flex-wrap: wrap; gap: 6px; }
.hb-perm { border: 1px solid #dbe7fb; background: #f8fbff; border-radius: 8px; padding: 3px 7px; font-size: 12px; }
.hb-perm code { color: #2563eb; }
.hb-empty { text-align: center; color: #94a3b8; font-size: 12px; padding: 20px 8px; }
.hb-qa { position: absolute; inset: 0; z-index: 2; display: flex; flex-direction: column; background: #fff; }
.hb-qa-head { display: flex; align-items: center; gap: 10px; padding: 12px 14px; color: #fff; background: linear-gradient(120deg, #102a56, #2563eb); font-size: 14px; }
.hb-qa-head strong { flex: 1; }
.hb-qa-role { font-size: 12px; opacity: .85; }
.hb-qa-toolbar { padding: 8px 10px; border-bottom: 1px solid #eef2f7; display: flex; flex-direction: column; gap: 6px; }
.hb-scopes, .hb-quick { display: flex; flex-wrap: wrap; gap: 4px; }
.hb-chip, .hb-quick-item { border: 1px solid #c7dcff; background: #fff; color: #41537e; border-radius: 999px; padding: 3px 8px; font-size: 12px; line-height: 1.4; cursor: pointer; }
.hb-chip.on { background: #2563eb; border-color: #2563eb; color: #fff; }
.hb-quick-item { border-color: #e2e8f0; color: #64748b; }
.hb-quick-item:hover { border-color: #2563eb; color: #2563eb; }
.hb-qa-search { width: 100%; }
.hb-qa-list { flex: 1; min-height: 0; overflow-y: auto; overscroll-behavior: contain; -webkit-overflow-scrolling: touch; padding: 8px 10px; display: flex; flex-direction: column; gap: 6px; background: #f8fafd; }
.hb-qa-list > .hb-empty { flex: 0 0 auto; }
.hb-qa-foot { padding: 6px 10px; border-top: 1px solid #eef2f7; font-size: 12px; color: #94a3b8; }
/* AI 故障弹窗 */
.hb-issue-backdrop { position: absolute; inset: 0; z-index: 3; display: grid; place-items: center; padding: 16px; background: rgba(15, 23, 42, .35); }
.hb-issue { width: 100%; max-width: 360px; background: #fff; border-radius: 14px; box-shadow: 0 20px 50px rgba(13, 27, 62, .25); padding: 14px; }
.hb-issue-head { display: flex; align-items: center; justify-content: space-between; color: #b45309; font-size: 14px; }
.hb-issue-close { border: 0; background: transparent; font-size: 20px; line-height: 1; cursor: pointer; color: #64748b; }
.hb-issue-msg { margin: 10px 0 6px; font-size: 13px; color: #17255f; line-height: 1.55; word-break: break-word; }
.hb-issue-hint { margin: 0; font-size: 12px; color: #64748b; line-height: 1.55; }
.hb-issue-hint code { color: #2563eb; }
.hb-issue-actions { display: flex; justify-content: flex-end; gap: 8px; margin-top: 12px; }
/* 固定区不参与压缩，滚动只发生在聊天区 / QA 列表内 */
.hb-head, .hb-compose, .hb-qa-head, .hb-qa-toolbar, .hb-qa-foot { flex: 0 0 auto; }
@media (max-width: 760px) {
  .help-bot { inset: 12px; width: auto; bottom: 76px; top: 12px; }
}
</style>
