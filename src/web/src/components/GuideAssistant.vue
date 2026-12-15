<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { guides, permissionNames, type Guide, type GuideStep } from '../guides'
import HelpBot from './HelpBot.vue'

/**
 * 体验助手：右下角悬浮开关（可随时开启/关闭），选择功能后按脚本逐步引导——
 * 自动跳转页面、高亮目标元素并显示动画箭头（游戏教学式）。
 * 悬浮按钮支持拖拽移动位置（位置持久化）并可在面板中隐藏（从顶栏 / 移动端悬浮按钮恢复）。
 *
 * 按当前用户权限导航：无权限的步骤自动跳过，引导结束后提示
 * 「添加用户并分配权限」或「切换到有权限的账号登录」；整条引导都无权限时直接进入开通引导。
 */
const props = defineProps<{ permissions?: Record<string, boolean>; platform?: boolean; canManage?: boolean }>()
/* 隐藏状态由父级 App 管理并持久化，隐藏后顶栏提供恢复入口 */
const hidden = defineModel<boolean>('hidden', { default: false })
/* 助手模式：体验引导 + 问题助手合并同一个悬浮入口；默认打开问题助手 */
const mode = ref<'guide' | 'help'>('help')
const perms = computed(() => props.permissions || {})
const router = useRouter()
/* 助手面板开关：由父级（顶栏按钮）控制 */
const panelOpen = defineModel<boolean>('open', { default: false })
const running = ref(false)
const guide = ref<Guide | null>(null)
const stepIndex = ref(0)
const rect = ref<DOMRect | null>(null)
const viewport = ref({ w: window.innerWidth, h: window.innerHeight })
const skippedFeatures = ref<string[]>([])
const permHint = ref(false)

/* 悬浮按钮位置：默认右下角，拖拽后保存 left/top（视口坐标），刷新后保持 */
const POSITION_KEY = 'clothp_guide_assistant_pos'
const FAB_SIZE = 48
const fabEl = ref<HTMLElement | null>(null)
const panelEl = ref<HTMLElement | null>(null)
/* 内嵌的问题助手：打开面板时调用其 scrollToBottom，保证显示最新对话 */
const helpBotRef = ref<{ scrollToBottom: () => Promise<void> } | null>(null)
const pos = ref<{ x: number; y: number } | null>(loadPosition())
const dragging = ref(false)
const panelPos = ref<{ left: number; top: number } | null>(null)
let dragState: { pointerId: number; offsetX: number; offsetY: number; startX: number; startY: number; moved: boolean } | null = null
let suppressClick = false

function loadPosition(): { x: number; y: number } | null {
  try {
    const raw = localStorage.getItem(POSITION_KEY)
    if (!raw) return null
    const saved = JSON.parse(raw)
    if (typeof saved?.x === 'number' && typeof saved?.y === 'number') return { x: saved.x, y: saved.y }
  } catch { /* ignore bad saved prefs */ }
  return null
}
function clampPosition() {
  if (!pos.value) return
  const maxX = Math.max(8, window.innerWidth - FAB_SIZE - 8)
  const maxY = Math.max(8, window.innerHeight - FAB_SIZE - 8)
  const x = Math.max(8, Math.min(maxX, pos.value.x))
  const y = Math.max(8, Math.min(maxY, pos.value.y))
  if (x !== pos.value.x || y !== pos.value.y) pos.value = { x, y }
}
watch(pos, value => {
  try {
    if (value) localStorage.setItem(POSITION_KEY, JSON.stringify(value))
    else localStorage.removeItem(POSITION_KEY)
  } catch { /* ignore storage failure */ }
}, { deep: true })
const fabStyle = computed(() => pos.value ? { left: `${pos.value.x}px`, top: `${pos.value.y}px`, right: 'auto', bottom: 'auto' } : {})
const menuPanelStyle = computed(() => panelPos.value ? { left: `${panelPos.value.left}px`, top: `${panelPos.value.top}px`, right: 'auto', bottom: 'auto' } : {})

/* 问题助手面板宽度：默认 440px，可拖拽调整（最小 150pt≈200px，最大视口 80%） */
const HELP_MIN_WIDTH = Math.round(150 * 96 / 72) // 150pt = 200px（96dpi）
const HELP_DEFAULT_WIDTH = Math.round(180 * 96 / 72) // 默认 180pt = 240px
const HELP_WIDTH_KEY = 'clothp_help_width'
const helpWidth = ref(loadHelpWidth())
function loadHelpWidth(): number {
  const v = Number(localStorage.getItem(HELP_WIDTH_KEY))
  return Number.isFinite(v) && v > 0 ? v : HELP_DEFAULT_WIDTH
}
function clampHelpWidth(w: number): number {
  const max = Math.max(HELP_MIN_WIDTH, Math.floor(window.innerWidth * 0.8))
  return Math.max(HELP_MIN_WIDTH, Math.min(w, max))
}
function startHelpResize(e: PointerEvent) {
  e.preventDefault()
  const startX = e.clientX
  const startW = helpWidth.value
  const move = (ev: PointerEvent) => {
    helpWidth.value = clampHelpWidth(startW + (startX - ev.clientX))
  }
  const up = () => {
    window.removeEventListener('pointermove', move)
    window.removeEventListener('pointerup', up)
    localStorage.setItem(HELP_WIDTH_KEY, String(helpWidth.value))
  }
  window.addEventListener('pointermove', move)
  window.addEventListener('pointerup', up)
}
const panelStyleWithWidth = computed(() => {
  if (mode.value !== 'help') return menuPanelStyle.value
  // 顶部默认落在页面工具栏底部（不低于 50px）；拖动上边缘可在此之上/之下调整
  const top = effectiveTop()
  const available = Math.max(160, window.innerHeight - top - 8)
  const height = Math.min(Math.max(helpHeight.value, Math.min(HELP_MIN_HEIGHT, available)), available)
  return {
    left: 'auto', right: '22px', top: `${top}px`, bottom: 'auto',
    width: `${helpWidth.value}px`, height: `${height}px`,
  }
})

/* 用户拖动上边缘后的顶部位置（null 表示跟随页面工具栏底部） */
const panelTop = ref<number | null>(null)
function effectiveTop(): number {
  return Math.max(50, Math.round(panelTop.value ?? pageTop.value))
}

/* 页面顶部工具栏（标题栏与其右侧操作按钮）的底部：聊天窗口上边从这里开始，避免遮挡。
 * 同时保证不进入页面右上角 50px 及以上的区域（最小 top = 50px）。 */
const pageTop = ref(50)
function measurePageTop() {
  let bottom = 0
  document.querySelectorAll<HTMLElement>('.content .page-header, .content .toolbar').forEach(el => {
    const r = el.getBoundingClientRect()
    if (r.height > 0 && r.top >= 0 && r.bottom < window.innerHeight * 0.6) {
      bottom = Math.max(bottom, r.bottom)
    }
  })
  pageTop.value = Math.max(50, Math.round(bottom) + 12)
}

/* 问题助手面板高度：默认视口 80%（不低于 300pt≈400px），可拖拽调整（最小 300pt，最大视口 95%） */
const HELP_MIN_HEIGHT = Math.round(300 * 96 / 72) // 300pt = 400px（96dpi）
const HELP_HEIGHT_KEY = 'clothp_help_height'
const helpHeight = ref(loadHelpHeight())
function loadHelpHeight(): number {
  const v = Number(localStorage.getItem(HELP_HEIGHT_KEY))
  if (Number.isFinite(v) && v > 0) return v
  return Math.max(HELP_MIN_HEIGHT, Math.round(window.innerHeight * 0.8))
}
function clampHelpHeight(h: number): number {
  const max = Math.max(HELP_MIN_HEIGHT, Math.floor(window.innerHeight * 0.95))
  return Math.max(HELP_MIN_HEIGHT, Math.min(h, max))
}
/* 上边缘拖拽：移动顶部并保持底边不动（可向上越过工具栏，最小 50px） */
function startHelpHeightResize(e: PointerEvent) {
  e.preventDefault()
  const startY = e.clientY
  const startTop = effectiveTop()
  const bottomAnchor = startTop + helpHeight.value
  const minTop = 50
  const maxTop = Math.max(minTop, bottomAnchor - HELP_MIN_HEIGHT)
  const move = (ev: PointerEvent) => {
    const top = Math.max(minTop, Math.min(maxTop, startTop + (ev.clientY - startY)))
    panelTop.value = Math.round(top)
    helpHeight.value = Math.round(bottomAnchor - top)
  }
  const up = () => {
    window.removeEventListener('pointermove', move)
    window.removeEventListener('pointerup', up)
    localStorage.setItem(HELP_HEIGHT_KEY, String(helpHeight.value))
  }
  window.addEventListener('pointermove', move)
  window.addEventListener('pointerup', up)
}

/* 下边缘拖拽：向下拖动增高、向上拖动缩短（顶部固定） */
function startHelpHeightResizeBottom(e: PointerEvent) {
  e.preventDefault()
  const startY = e.clientY
  const startH = helpHeight.value
  const move = (ev: PointerEvent) => {
    const max = Math.max(HELP_MIN_HEIGHT, window.innerHeight - effectiveTop() - 8)
    helpHeight.value = Math.max(HELP_MIN_HEIGHT, Math.min(startH + (ev.clientY - startY), max))
  }
  const up = () => {
    window.removeEventListener('pointermove', move)
    window.removeEventListener('pointerup', up)
    localStorage.setItem(HELP_HEIGHT_KEY, String(helpHeight.value))
  }
  window.addEventListener('pointermove', move)
  window.addEventListener('pointerup', up)
}

/* 面板贴着悬浮按钮显示：优先在按钮上方，空间不足则放下方，并限制在视口内 */
function updatePanelPos() {
  if (!panelOpen.value) return
  void nextTick(() => {
    const fab = fabEl.value?.getBoundingClientRect()
    const panel = panelEl.value
    if (!fab || !panel) return
    const pw = panel.offsetWidth || 264
    const ph = panel.offsetHeight || 240
    let left = fab.right - pw
    let top = fab.top - ph - 10
    if (top < 8) top = fab.bottom + 10
    left = Math.max(8, Math.min(window.innerWidth - pw - 8, left))
    top = Math.max(8, Math.min(window.innerHeight - ph - 8, top))
    panelPos.value = { left: Math.round(left), top: Math.round(top) }
  })
}
watch(panelOpen, open => {
  if (open) {
    measurePageTop()
    updatePanelPos()
    // 打开即滚到最新一条消息
    void nextTick(() => helpBotRef.value?.scrollToBottom())
  } else {
    panelPos.value = null
  }
})
watch(mode, () => {
  updatePanelPos()
  if (mode.value === 'help') void nextTick(() => helpBotRef.value?.scrollToBottom())
})
/* 切换页面后工具栏高度会变，重新测量聊天窗口上边界 */
watch(() => router.currentRoute.value.path, () => {
  if (panelOpen.value) void nextTick(measurePageTop)
})

function onFabPointerDown(event: PointerEvent) {
  if (event.button !== 0 || !fabEl.value) return
  const rect = fabEl.value.getBoundingClientRect()
  dragState = {
    pointerId: event.pointerId,
    offsetX: event.clientX - rect.left,
    offsetY: event.clientY - rect.top,
    startX: event.clientX,
    startY: event.clientY,
    moved: false,
  }
  try { fabEl.value.setPointerCapture(event.pointerId) } catch { /* ignore */ }
  window.addEventListener('pointermove', onFabPointerMove)
  window.addEventListener('pointerup', onFabPointerUp)
  window.addEventListener('pointercancel', onFabPointerUp)
}
function onFabPointerMove(event: PointerEvent) {
  if (!dragState || event.pointerId !== dragState.pointerId) return
  const dx = event.clientX - dragState.startX
  const dy = event.clientY - dragState.startY
  if (!dragState.moved && Math.hypot(dx, dy) < 4) return
  dragState.moved = true
  dragging.value = true
  const maxX = Math.max(8, window.innerWidth - FAB_SIZE - 8)
  const maxY = Math.max(8, window.innerHeight - FAB_SIZE - 8)
  const x = Math.max(8, Math.min(maxX, event.clientX - dragState.offsetX))
  const y = Math.max(8, Math.min(maxY, event.clientY - dragState.offsetY))
  pos.value = { x: Math.round(x), y: Math.round(y) }
  updatePanelPos()
  event.preventDefault()
}
function onFabPointerUp() {
  if (!dragState) return
  const moved = dragState.moved
  dragState = null
  dragging.value = false
  window.removeEventListener('pointermove', onFabPointerMove)
  window.removeEventListener('pointerup', onFabPointerUp)
  window.removeEventListener('pointercancel', onFabPointerUp)
  if (moved) {
    suppressClick = true
    window.setTimeout(() => { suppressClick = false }, 60)
  }
}
function onFabClick() {
  if (suppressClick) return
  panelOpen.value = !panelOpen.value
}
function hideAssistant() {
  panelOpen.value = false
  hidden.value = true
}

const step = () => (guide.value && guide.value.steps[stepIndex.value]) || null
const progress = () => guide.value ? `${stepIndex.value + 1}/${guide.value.steps.length}` : ''

function hasPerm(p?: string) { return !p || !!perms.value[p] }
function permLabel(p: string) { return permissionNames[p] || p }
function missingOf(item: Guide) {
  const out: string[] = []
  for (const s of item.steps) {
    if (s.permission && !hasPerm(s.permission)) {
      const name = s.label || permLabel(s.permission)
      if (!out.includes(name)) out.push(name)
    }
  }
  return out
}
function itemDesc(item: Guide) {
  const missing = missingOf(item)
  const accessible = item.steps.filter(s => hasPerm(s.permission))
  if (accessible.length === 0) return `当前账号暂无权限：${missing.join('、')} · 点击查看如何开通`
  if (missing.length) return `${item.desc} · 缺权限：${missing.join('、')}（将自动跳过）`
  return `${item.desc} · ${item.steps.length} 步`
}

/* 「如何开通权限」引导：添加用户并分配权限 / 切换账号登录 */
const permGuide = computed<Guide>(() => {
  const steps: GuideStep[] = [
    { route: '/masterdata/B06', targetText: '员工与账号', title: '方式一 · 添加用户（1/2）', text: '由您厂的管理员在「员工与账号」中新增员工并创建用户账号。' },
  ]
  if (hasPerm('identity:read')) {
    steps.push({ route: '/identity/G05', targetText: '用户角色权限', title: '方式一 · 分配权限（2/2）', text: '在「用户角色权限」中为账号勾选所需权限，保存后重新登录生效。' })
  } else {
    steps.push({ title: '方式一 · 分配权限（2/2）', text: '「用户角色权限」页面需要 identity:read 权限才能查看，请联系您厂的管理员为您分配。' })
  }
  steps.push({ title: '方式二 · 切换账号登录', text: '如果已有带权限的账号：点击下方「退出并切换账号」，退出后用该账号重新登录即可。' })
  return { id: 'perm-guide', name: '如何开通权限', desc: '', steps }
})

function panelStyle() {
  const r = rect.value
  const top = r ? (r.bottom + 80 + 12 < viewport.value.h ? r.bottom + 80 + 12 : Math.max(16, r.top - 80 - 190)) : 0
  const left = r ? Math.max(16, Math.min(viewport.value.w - 310, r.left + r.width / 2 - 150)) : 0
  return { left: left + 'px', top: top + 'px' }
}

function arrowStyle() {
  const r = rect.value
  if (!r) return { display: 'none' }
  const panel = panelStyle()
  const fromTop = parseInt(panel.top) > r.bottom
  const x = Math.max(30, Math.min(viewport.value.w - 60, r.left + r.width / 2 - 12))
  return fromTop
    ? { left: x + 'px', top: r.bottom + 8 + 'px' }
    : { left: x + 'px', top: r.top - 32 + 'px', transform: 'rotate(180deg)' }
}

function findTarget(step: GuideStep): Element | null {
  if (step.targetText) {
    const links = Array.from(document.querySelectorAll<HTMLElement>('.sidebar a'))
    const hit = links.find(a => (a.textContent || '').trim().includes(step.targetText!)
      || a.getAttribute('title') === step.targetText)
    if (hit) return hit
  }
  if (step.selector) {
    const el = document.querySelector(step.selector)
    if (el) return el
  }
  return null
}

async function measure() {
  viewport.value = { w: window.innerWidth, h: window.innerHeight }
  const current = step()
  if (!current || !running.value) { rect.value = null; return }
  await nextTick()
  await new Promise(r => setTimeout(r, current.route ? 420 : 60))
  const el = findTarget(current)
  rect.value = el ? el.getBoundingClientRect() : null
}

async function start(item: Guide) {
  panelOpen.value = false
  permHint.value = false
  const missing = missingOf(item)
  const accessible = item.steps.filter(s => hasPerm(s.permission))
  /* 整条引导都无权限 → 直接进入「如何开通权限」引导 */
  if (accessible.length === 0) { await startRaw(permGuide.value, missing); return }
  await startRaw({ ...item, steps: accessible }, missing)
}

async function startRaw(item: Guide, missing: string[]) {
  running.value = true
  guide.value = item
  skippedFeatures.value = missing
  stepIndex.value = 0
  await measure()
}

async function go(delta: number) {
  if (!guide.value) return
  const nextIndex = stepIndex.value + delta
  if (nextIndex < 0) return
  if (nextIndex >= guide.value.steps.length) {
    /* 引导结束：有被跳过的越权功能时，提示如何开通权限 */
    if (delta > 0 && skippedFeatures.value.length) { permHint.value = true; rect.value = null; return }
    stop(); return
  }
  permHint.value = false
  const target = guide.value.steps[nextIndex]
  stepIndex.value = nextIndex
  if (target.route && router.currentRoute.value.path !== target.route) {
    await router.push(target.route)
  } else {
    const el = findTarget(target)
    el?.scrollIntoView({ behavior: 'smooth', block: 'center' })
  }
  await measure()
}

function stop() {
  running.value = false
  guide.value = null
  rect.value = null
  permHint.value = false
  skippedFeatures.value = []
}

function switchAccount() {
  localStorage.removeItem('clothp_access_token')
  localStorage.removeItem('clothp_refresh_token')
  window.location.href = '/login'
}

/* 从问题助手跳转页面：收起面板并进入目标页面 */
function onPageNavigate(path: string) {
  panelOpen.value = false
  void router.push(path)
}

function onResize() {  clampPosition()
  helpWidth.value = clampHelpWidth(helpWidth.value)
  helpHeight.value = clampHelpHeight(helpHeight.value)
  measurePageTop()
  updatePanelPos()
  if (running.value) void measure()
}

onMounted(() => {
  clampPosition()
  helpWidth.value = clampHelpWidth(helpWidth.value)
  helpHeight.value = clampHelpHeight(helpHeight.value)
  measurePageTop()
  window.addEventListener('resize', onResize)
  window.addEventListener('scroll', onResize, true)
})
onBeforeUnmount(() => {
  window.removeEventListener('resize', onResize)
  window.removeEventListener('scroll', onResize, true)
})
</script>

<template>
  <!-- 注意：这里不能用无指令的嵌套 <template> 当容器（会被编译成原生 template 元素，内容不渲染）；Vue 3 支持多根节点 -->
  <!-- 悬浮开关：可拖动移动位置，点击展开/收起面板（默认隐藏，由顶栏按钮打开面板） -->
  <button v-if="!hidden && !running" ref="fabEl" type="button" class="ga-fab" :class="{ active: panelOpen, dragging }" :style="fabStyle" title="助手（可拖动移动位置）" @pointerdown="onFabPointerDown" @click="onFabClick">
      <span v-if="!panelOpen">?</span><span v-else>×</span>
    </button>

    <!-- 功能选择面板 -->
    <div v-if="panelOpen && !running" ref="panelEl" class="ga-panel" :class="{ 'help-mode': mode === 'help', 'ga-narrow': mode === 'help' && helpWidth < 280 }" :style="panelStyleWithWidth" v-drag-window="{ handle: '.ga-panel-head' }">
      <div v-if="mode === 'help'" class="ga-resize" title="拖动调整宽度（150pt ~ 视口 80%）" @pointerdown="startHelpResize"></div>
      <div v-if="mode === 'help'" class="ga-resize-top" title="拖动上边缘调整高度（300pt ~ 视口 95%）" @pointerdown="startHelpHeightResize"></div>
      <div v-if="mode === 'help'" class="ga-resize-bottom" title="拖动下边缘调整高度（300pt ~ 视口 95%）" @pointerdown="startHelpHeightResizeBottom"></div>
      <div class="ga-panel-head">
        <div v-if="mode === 'guide'" class="ga-panel-head-row">
          <strong>体验助手</strong>
          <button type="button" class="ga-hide-btn" title="隐藏体验助手（可从顶栏恢复）" @click="hideAssistant">隐藏</button>
        </div>
        <div class="ga-tabs">
          <button type="button" class="ga-tab" :class="{ on: mode === 'guide' }" @click="mode = 'guide'">体验引导</button>
          <button type="button" class="ga-tab" :class="{ on: mode === 'help' }" @click="mode = 'help'">问题助手</button>
          <button v-if="mode === 'help'" type="button" class="ga-hide-btn" title="隐藏体验助手（可从顶栏恢复）" @click="hideAssistant">隐藏</button>
        </div>
        <small v-if="mode === 'guide'">按您的权限推荐功能；无权限的功能会提示如何开通</small>
      </div>
      <div v-show="mode === 'guide'" class="ga-guide-list">
        <button v-for="g in guides" :key="g.id" type="button" class="ga-item" @click="start(g)">
          <strong>{{ g.name }}<span v-if="missingOf(g).length" class="ga-lock" title="当前账号缺少部分权限">🔒</span></strong>
          <small>{{ itemDesc(g) }}</small>
        </button>
      </div>
      <HelpBot ref="helpBotRef" v-show="mode === 'help'" embedded :open="true" :platform="platform" :can-manage="canManage" @close="mode = 'guide'" @navigate="onPageNavigate" />
    </div>

    <!-- 引导中：高亮框 + 动画箭头 + 提示卡 -->
    <template v-if="running && guide && !permHint">
      <div class="ga-mask" @click="stop"></div>
      <div v-if="rect" class="ga-spot" :style="{ left: rect.left - 6 + 'px', top: rect.top - 6 + 'px', width: rect.width + 12 + 'px', height: rect.height + 12 + 'px' }"></div>
      <div v-if="rect" class="ga-arrow" :style="arrowStyle()"><span></span></div>
      <div class="ga-card" :style="rect ? panelStyle() : { left: '50%', top: '38%', transform: 'translateX(-50%)' }">
        <div class="ga-card-head">
          <span class="ga-progress">{{ progress() }}</span>
          <strong>{{ step()?.title }}</strong>
        </div>
        <p>{{ step()?.text }}</p>
        <div class="ga-card-actions">
          <button type="button" class="ga-btn ghost" @click="stop">退出</button>
          <button v-if="stepIndex > 0" type="button" class="ga-btn ghost" @click="go(-1)">上一步</button>
          <button v-if="guide.id === 'perm-guide' && stepIndex === guide.steps.length - 1" type="button" class="ga-btn solid" @click="switchAccount">退出并切换账号</button>
          <button type="button" class="ga-btn solid" @click="go(1)">{{ stepIndex === guide.steps.length - 1 ? (skippedFeatures.length ? '下一步' : '完成') : '下一步' }}</button>
        </div>
      </div>
    </template>

    <!-- 引导结束：越权功能提示（开通权限 / 切换账号） -->
    <template v-if="running && permHint">
      <div class="ga-mask" @click="stop"></div>
      <div class="ga-card" style="left:50%;top:34%;transform:translateX(-50%)">
        <div class="ga-card-head">
          <span class="ga-progress">权限提示</span>
          <strong>以下功能超出当前账号权限</strong>
        </div>
        <p><span class="ga-chips"><span v-for="f in skippedFeatures" :key="f" class="ga-chip">{{ f }}</span></span></p>
        <p>您可以：<br>① 由管理员在「用户角色权限」中为您的账号分配上述权限；<br>② 或切换到有权限的账号登录。</p>
        <div class="ga-card-actions">
          <button type="button" class="ga-btn ghost" @click="stop">完成</button>
          <button type="button" class="ga-btn ghost" @click="switchAccount">退出并切换账号</button>
          <button type="button" class="ga-btn solid" @click="start(permGuide)">查看如何开通</button>
        </div>
      </div>
    </template>
</template>

<style scoped>
.ga-fab{position:fixed;right:22px;bottom:88px;z-index:1200;width:48px;height:48px;border-radius:50%;border:none;cursor:pointer;
  color:#fff;font-size:20px;font-weight:700;background:linear-gradient(135deg,#2563eb,#06b6d4);
  box-shadow:0 10px 26px rgba(37,99,235,.4);transition:transform .15s;font-family:inherit}
.ga-fab:hover{transform:scale(1.08)}
.ga-fab.dragging{cursor:grabbing;transition:none;transform:scale(1.06)}
.ga-fab.active{background:linear-gradient(135deg,#334155,#64748b)}
.ga-fab{touch-action:none;user-select:none}
.ga-panel{position:fixed;right:22px;bottom:146px;z-index:1200;width:264px;background:#fff;border:1px solid #e2e8f0;
  border-radius:14px;padding:14px;box-shadow:0 18px 48px rgba(15,23,42,.18)}
.ga-panel.help-mode{width:240px;max-width:calc(100vw - 28px);padding:0;overflow:hidden;display:flex;flex-direction:column;
  border:1px solid #93c5fd;border-radius:14px;box-shadow:0 18px 48px rgba(15,23,42,.22)}
.ga-panel.help-mode .ga-panel-head{flex:0 0 auto}
/* 问题助手宽/高拖拽手柄（左边缘 / 上边缘） */
.ga-resize{position:absolute;left:0;top:0;bottom:0;width:6px;cursor:ew-resize;z-index:5}
.ga-resize:hover{background:rgba(37,99,235,.15)}
.ga-resize-top{position:absolute;left:0;right:0;top:0;height:6px;cursor:ns-resize;z-index:5}
.ga-resize-top:hover{background:rgba(37,99,235,.15)}
/* 下边缘高度拖拽手柄 */
.ga-resize-bottom{position:absolute;left:0;right:0;bottom:0;height:6px;cursor:ns-resize;z-index:5}
.ga-resize-bottom:hover{background:rgba(37,99,235,.15)}
/* 窄面板（默认 180pt）：页签紧凑、隐藏“隐藏”按钮，避免换行挤压 */
.ga-panel.ga-narrow .ga-panel-head{padding:8px}
.ga-panel.ga-narrow .ga-tabs{gap:4px;flex-wrap:nowrap}
.ga-panel.ga-narrow .ga-tab{flex:1 1 auto;padding:4px 6px;font-size:12px;white-space:nowrap}
.ga-panel.ga-narrow .ga-hide-btn{display:none}
.ga-panel.ga-narrow .hb-head{padding:8px 10px;gap:6px}
.ga-panel.ga-narrow .hb-title{font-size:13px}
.ga-panel.ga-narrow .hb-chat{padding:8px}
.ga-panel.ga-narrow .hb-compose{padding:6px 8px}
.ga-panel.help-mode .ga-panel-head{padding:10px 12px 8px;margin-bottom:0;border-bottom:1px solid #eef2f7}
.ga-panel-head{display:flex;flex-direction:column;gap:2px;margin-bottom:10px}
.ga-panel-head-row{display:flex;align-items:center;justify-content:space-between;gap:8px}
.ga-panel-head strong{font-size:15px;color:#0f172a}
.ga-panel-head small{color:#64748b;font-size:12px}
.ga-tabs{display:flex;align-items:center;gap:6px}
.ga-tab{flex:1;border:1px solid #e2e8f0;background:#f8fafc;color:#64748b;border-radius:8px;padding:5px 10px;font-size:12.5px;font-weight:600;cursor:pointer;font-family:inherit}
.ga-tab:hover{border-color:#93c5fd;color:#2563eb}
.ga-tab.on{background:linear-gradient(90deg,#2563eb,#06b6d4);border-color:transparent;color:#fff}
.ga-panel.help-mode .ga-tab{flex:0 0 auto;padding:4px 12px}
.ga-hide-btn{border:1px solid #cbd5e1;background:#fff;color:#64748b;border-radius:6px;padding:2px 8px;font-size:11.5px;line-height:1.5;cursor:pointer;font-family:inherit}
.ga-hide-btn:hover{border-color:#94a3b8;color:#334155}
.ga-guide-list{display:flex;flex-direction:column}
.ga-item{display:flex;flex-direction:column;gap:2px;width:100%;text-align:left;border:1px solid #e2e8f0;background:#f8fafc;
  border-radius:10px;padding:10px 12px;margin-top:8px;cursor:pointer;font-family:inherit}
.ga-item:hover{border-color:#2563eb;background:#eff6ff}
.ga-item strong{font-size:13.5px;color:#0f172a}
.ga-item small{font-size:12px;color:#64748b}
.ga-lock{font-size:12px;margin-left:6px}
.ga-mask{position:fixed;inset:0;z-index:1150;background:rgba(15,23,42,.45)}
.ga-spot{position:fixed;z-index:1160;border-radius:10px;border:2px solid #38bdf8;pointer-events:none;
  box-shadow:0 0 0 9999px rgba(15,23,42,.45),0 0 22px rgba(56,189,248,.75);transition:all .25s ease}
.ga-arrow{position:fixed;z-index:1170;pointer-events:none}
.ga-arrow span{display:block;width:0;height:0;border-left:12px solid transparent;border-right:12px solid transparent;
  border-top:18px solid #38bdf8;animation:ga-bounce .9s ease-in-out infinite;filter:drop-shadow(0 2px 6px rgba(56,189,248,.6))}
@keyframes ga-bounce{0%,100%{transform:translateY(0)}50%{transform:translateY(10px)}}
.ga-card{position:fixed;z-index:1180;width:320px;background:#fff;border:1px solid #e2e8f0;border-radius:14px;padding:14px 16px;
  box-shadow:0 18px 48px rgba(15,23,42,.25)}
.ga-card-head{display:flex;align-items:center;gap:8px;margin-bottom:6px}
.ga-progress{font-size: 12px;font-weight:700;color:#1d4ed8;background:#dbeafe;border-radius:999px;padding:2px 8px}
.ga-card-head strong{font-size:15px;color:#0f172a}
.ga-card p{margin:4px 0 12px;font-size:13px;line-height:1.7;color:#475569}
.ga-chips{display:flex;flex-wrap:wrap;gap:6px}
.ga-chip{font-size:12px;color:#b45309;background:#fef3c7;border-radius:999px;padding:2px 10px}
.ga-card-actions{display:flex;gap:8px;justify-content:flex-end;flex-wrap:wrap}
.ga-btn{border-radius:8px;padding:7px 14px;font-size:12.5px;font-weight:600;cursor:pointer;border:1px solid transparent;font-family:inherit}
.ga-btn.solid{background:linear-gradient(90deg,#2563eb,#06b6d4);color:#fff}
.ga-btn.ghost{background:#fff;border-color:#cbd5e1;color:#475569}
.ga-btn:hover{filter:brightness(1.05)}
@media(max-width:640px){.ga-fab{right:14px;bottom:70px}.ga-panel{right:14px;width:calc(100vw - 28px)}.ga-card{width:calc(100vw - 40px)}}
</style>
