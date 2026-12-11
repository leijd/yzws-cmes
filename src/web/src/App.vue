<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from './api'
import { confirmLogout } from './session'
import { setMoneyRegion } from './money'
import { nav, defaultHiddenPaths } from './nav'
import { loadUiPrefs } from './uiPrefs'
import ToastHost from './components/ToastHost.vue'
import GuideAssistant from './components/GuideAssistant.vue'
import HelpBot from './components/HelpBot.vue'
import ModalDialog from './components/ModalDialog.vue'
import SensitiveRequestDetail from './components/SensitiveRequestDetail.vue'

const route = useRoute()
const router = useRouter()
const collapsed = ref(false)
/* 菜单分组可折叠/展开：默认仅展开「生产管理」，其余分组折叠；手动切换后持久化到 localStorage */
const groupCollapseKey = 'clothp_collapsed_nav_groups'
const defaultCollapsedGroups = Object.fromEntries(
  [...new Set(nav.map(item => item.group))].filter(g => g !== '生产管理').map(g => [g, true]),
)
function loadCollapsedGroups(): Record<string, boolean> {
  if (typeof localStorage === 'undefined') return { ...defaultCollapsedGroups }
  const saved = localStorage.getItem(groupCollapseKey)
  return saved ? JSON.parse(saved) : { ...defaultCollapsedGroups }
}
const collapsedGroups = ref<Record<string, boolean>>(loadCollapsedGroups())
function toggleGroup(group: string) {
  collapsedGroups.value = { ...collapsedGroups.value, [group]: !collapsedGroups.value[group] }
  localStorage.setItem(groupCollapseKey, JSON.stringify(collapsedGroups.value))
}
/* 导航中的权限问答 Bot：按当前登录角色给出对应知识库解答 */
const helpBotOpen = ref(false)
const isPlatformAdmin = computed(() => !!route.meta.platform || route.path.startsWith('/platform'))
/* 仅平台管理页（/platform/tenants 等）提供浮动 Bot 入口；平台门户、登录页均不展示 */
const showPlatformHelp = computed(() => !!route.meta.platform && !route.meta.public)
/* 路由尚未解析（matched 为空）时也按独立页处理，避免误判为业务页去请求 /me */
const isLogin = computed(() => route.matched.length === 0 || !!route.meta.standalone)
const permissions = ref<Record<string, boolean>>({})
const canManageIdentity = computed(() => !!permissions.value['identity:write'])
const currentUserName = ref('')
/* 工作页面品牌：本厂配置的 logo 与系统名称（未配置时显示本厂厂名） */
const branding = ref<{ system_name?: string | null; tenant_name?: string | null; logo_url?: string | null }>({})
/* 场景化菜单与默认隐藏项已抽到 ./nav，供流程待办拓扑配置共享。 */
const revealHiddenNav = typeof localStorage !== 'undefined' && localStorage.getItem('clothp_reveal_hidden_nav') === '1'
const visibleNav = computed(() => nav.filter(item => {
  const codes = item.permission ? item.permission.split(',') : []
  return (!codes.length || codes.some(code => permissions.value[code])) &&
    (revealHiddenNav || !defaultHiddenPaths.includes(item.path))
}))
const groups = computed(() => [...new Set(visibleNav.value.map(item => item.group))])
/* 手机端岗位首页固定入口（设计 6.6 / 6.12.9）：按可见权限取常用岗位动作，不混排全部分组 */
const mobilePaths = ['/workbench/A03', '/tasks/D01', '/reports/D06?tab=report', '/reports/D06?tab=review', '/quality/process-inspections', '/materials/receipts', '/mywage/H02']
const mobileNav = computed(() => mobilePaths.map(path => visibleNav.value.find(item => item.path === path)).filter((v): v is (typeof nav)[number] => !!v).slice(0, 5))
/* 菜单高亮：同一路径仅靠 query 区分的入口（报工 / 审核报工）必须精确匹配 query。
 * RouterLink 内置的 router-link-active 只按路由记录匹配，会导致两个入口同时高亮。 */
function isNavActive(item: (typeof nav)[number]) {
  const [path, search = ''] = item.path.split('?')
  if (route.path !== path) return false
  if (!search) {
    /* 同一路径存在带 query 的入口（产品信息 / 报工）时，无 query 入口仅在 URL 无参数时高亮，
     * 避免 /products/B01?tab=products 下「产品工序」与「产品信息」同时高亮 */
    const hasQuerySibling = nav.some(n => n.path !== item.path && n.path.split('?')[0] === path && n.path.includes('?'))
    return hasQuerySibling ? Object.keys(route.query).length === 0 : true
  }
  const [key, expected] = search.split('=')
  const current = route.query[key]
  const value = Array.isArray(current) ? current[0] : current
  return (value ?? 'review') === expected
}
/* 从工作页面退出：服务端注销会话（吊销访问令牌与刷新令牌）后再回登录页 */
function logout() {
  void confirmLogout()
}
async function loadPermissions() {
  if (isLogin.value || !localStorage.getItem('clothp_access_token')) {
    permissions.value = {}
    currentUserName.value = ''
    return
  }
  try {
    /* 外壳信息的请求失败不弹提示，由各业务页自行处理 */
    const [permissionData, me] = await Promise.all([
      api<{ actions: Record<string, boolean> }>('/me/permissions', {}, { silent: true }),
      api<{ user: { login_name: string; employee_name?: string | null }; tenant?: { region?: string | null } }>('/me', {}, { silent: true }),
    ])
    permissions.value = permissionData.actions
    currentUserName.value = me.user.employee_name || me.user.login_name
    setMoneyRegion(me.tenant?.region)
    void loadReminders()
  } catch {
    permissions.value = {}
    currentUserName.value = ''
  }
}
async function loadBranding() {
  if (isLogin.value || !localStorage.getItem('clothp_access_token')) {
    branding.value = {}
    return
  }
  try {
    branding.value = await api<{ system_name?: string | null; tenant_name?: string | null; logo_url?: string | null }>('/tenant/branding', {}, { silent: true })
  } catch {
    branding.value = {}
  }
}

watch(isLogin, () => { void loadPermissions(); void loadBranding(); void loadFactories(); void loadUiPrefs() }, { immediate: true })

/* ===== 多制衣厂切换：名下多家厂时品牌区显示下拉，选择后换新会话并重载页面 ===== */
const factories = ref<{ code: string; name: string; current?: boolean; kind?: string }[]>([])
const currentFactoryCode = ref('')
const switchingFactory = ref(false)
async function loadFactories() {
  if (isLogin.value || !localStorage.getItem('clothp_access_token')) { factories.value = []; return }
  try {
    const r = await api<{ items: { code: string; name: string; current?: boolean; kind?: string }[] }>('/auth/my-factories', {}, { silent: true })
    factories.value = r.items || []
    currentFactoryCode.value = factories.value.find(f => f.current)?.code || ''
  } catch { factories.value = [] }
}
const brandMenuOpen = ref(false)
async function onFactoryChange(code: string) {
  brandMenuOpen.value = false
  if (!code || code === currentFactoryCode.value || switchingFactory.value) return
  switchingFactory.value = true
  try {
    const r = await api<{ access_token: string }>('/auth/switch-tenant', { method: 'POST', body: JSON.stringify({ tenant_code: code, node_id: 'web-local' }) }, { silent: true })
    localStorage.setItem('clothp_access_token', r.access_token)
    localStorage.removeItem('clothp_platform_access_token')
  } catch { /* 失败也重载，恢复原状 */ }
  location.reload()
}

/* 门户设置页保存 logo/系统名称后即时刷新左侧品牌区 */
function onBrandingUpdated() { void loadBranding() }

/* ===== 顶栏提醒：网页版点击后弹窗显示未读提醒；敏感信息授权申请可继续查看请求详情并审批 ===== */
const reminderOpen = ref(false)
const reminders = ref<any[]>([])
const reminderUnread = ref(0)
const navBadges = ref<Record<string, number>>({})
const reminderLoading = ref(false)
const reminderError = ref('')
const reminderDetailId = ref('')
const reminderGeneric = ref<any>(null)
const canReviewRequests = computed(() => !!permissions.value['identity:write'])
let reminderTimer: ReturnType<typeof setInterval> | undefined
const reminderTypeLabels: Record<string, string> = {
  sensitive_view_request: '敏感信息授权申请', sensitive_view_request_result: '授权申请结果',
  report_pending_review: '待审核报工',
  material_issue_pending_confirm: '待确认领料', material_issue_confirmed: '领料已确认',
}
async function loadReminders() {
  if (isLogin.value || !localStorage.getItem('clothp_access_token')) return
  reminderLoading.value = true; reminderError.value = ''
  try {
    const [res, badgeRes] = await Promise.all([
      api<{ items: any[]; unread_count: number }>('/notifications?read=false&limit=20', {}, { silent: true }),
      api<{ badges: Record<string, number> }>('/workflow-badges', {}, { silent: true }).catch(() => ({ badges: {} })),
    ])
    reminders.value = res.items || []
    reminderUnread.value = res.unread_count || 0
    navBadges.value = badgeRes.badges || {}
  } catch { /* 外壳提醒加载失败不弹提示 */ } finally { reminderLoading.value = false }
}
function openReminders() { reminderOpen.value = true; void loadReminders() }
/* 提醒类型 → 业务页面：点「详细」直接跳到对应处理页面 */
const reminderRoutes: Record<string, string> = {
  report_pending_review: '/reports/D06?tab=review',
  material_issue_pending_confirm: '/materials/outbound',
  material_issue_confirmed: '/materials/outbound',
  project_confirmed_pending_receipt: '/materials/receipts',
}
async function openReminderDetail(item: any) {
  reminderOpen.value = false
  try { await api('/notifications/read', { method: 'POST', body: JSON.stringify({ ids: [item.id] }) }, { silent: true }) } catch { /* 标记失败不阻塞查看 */ }
  const target = reminderRoutes[item.type]
  if (target) { void router.push(target); void loadReminders(); return }
  if (item.type === 'sensitive_view_request' && item.owner_id) reminderDetailId.value = item.owner_id
  else reminderGeneric.value = item
  void loadReminders()
}
function onReminderReviewed() { reminderDetailId.value = ''; void loadReminders() }
/* 登录后从独立页切回工作台时立即刷新提醒（不用 immediate，避免 setup 阶段引用未初始化的函数） */
watch(isLogin, login => { if (!login) void loadReminders() })

function onMaterialOutboundChanged() { void loadReminders() }
onMounted(() => {
  window.addEventListener('clothp-branding-updated', onBrandingUpdated)
  window.addEventListener('clothp-material-outbound-changed', onMaterialOutboundChanged)
  void loadReminders()
  reminderTimer = setInterval(() => { void loadReminders() }, 30000)
})
onBeforeUnmount(() => {
  window.removeEventListener('clothp-branding-updated', onBrandingUpdated)
  window.removeEventListener('clothp-material-outbound-changed', onMaterialOutboundChanged)
  if (reminderTimer) clearInterval(reminderTimer)
})
</script>

<template>
  <router-view v-if="isLogin" />
  <div v-else class="app-shell" :class="{ collapsed }">
    <aside class="sidebar" @click="brandMenuOpen = false">
      <div class="brand" :class="{ clickable: factories.length > 1 }"
        @click.stop="factories.length > 1 && (brandMenuOpen = !brandMenuOpen)">
        <img v-if="branding.logo_url" class="brand-logo" :src="branding.logo_url" alt="本厂 logo">
        <span v-else class="brand-mark">{{ (branding.tenant_name || '厂').slice(0, 1) }}</span>
        <template v-if="!collapsed">
          <span class="brand-name">{{ branding.system_name || branding.tenant_name || '生产管理' }}</span>
          <!-- 名下多家制衣厂：厂名右侧下拉箭头，点击弹出列表切换；单厂保持纯展示 -->
          <span v-if="factories.length > 1" class="brand-caret" :class="{ open: brandMenuOpen }">▾</span>
          <div v-if="brandMenuOpen && factories.length > 1" class="brand-menu" @click.stop>
            <button v-for="f in factories" :key="f.code" type="button" class="brand-menu-item"
              :class="{ current: f.code === currentFactoryCode }" :disabled="switchingFactory" @click="onFactoryChange(f.code)">
              {{ f.name }}<span v-if="f.code === currentFactoryCode"> · 当前</span>
            </button>
          </div>
        </template>
      </div>
      <nav v-for="group in groups" :key="group">
        <div v-if="!collapsed" class="nav-group nav-group-toggle" role="button" :aria-expanded="!collapsedGroups[group]" @click="toggleGroup(group)">
          <span class="nav-group-caret">{{ collapsedGroups[group] ? '▸' : '▾' }}</span><span>{{ group }}</span>
        </div>
        <template v-if="collapsed || !collapsedGroups[group]">
          <RouterLink v-for="item in visibleNav.filter(n => n.group === group)" :key="item.path" :to="item.path" :title="item.label" active-class="" exact-active-class="" :class="{ 'nav-active': isNavActive(item) }">
            <span class="nav-icon">{{ item.icon }}</span><span v-if="!collapsed">{{ item.label }}</span>
            <span v-if="(navBadges[item.path] || 0) > 0" class="nav-badge">{{ (navBadges[item.path] || 0) > 99 ? '··' : navBadges[item.path] }}</span>
          </RouterLink>
        </template>
      </nav>
      <!-- 导航中的问题助手入口：平台管理员与制衣厂管理员排查「没有权限」 -->
      <button class="help-bot-entry" title="问题助手" @click="helpBotOpen = !helpBotOpen">
        <span class="hb-entry-icon">🤖</span><span v-if="!collapsed">问题助手</span>
      </button>
    </aside>
    <header class="topbar">
      <button class="icon-button" @click="collapsed = !collapsed" aria-label="折叠菜单">☰</button>
      <div class="topbar-title">服装生产管理平台</div>
      <div class="topbar-right"><span class="sync-dot"></span><span class="hide-mobile">中心节点 · 已连接</span><button class="reminder-button" title="查看提醒" @click="openReminders">✉ 提醒<span v-if="reminderUnread > 0" class="reminder-badge">{{ reminderUnread }}</span></button><button class="user-button" @click="logout" title="注销当前账号并返回登录页">{{ currentUserName || '当前用户' }} · 退出登录</button></div>
    </header>
    <main class="content" :class="{ 'fill-height': route.meta.fillHeight }"><router-view /></main>
    <nav class="mobile-nav">
      <RouterLink v-for="item in mobileNav" :key="item.path" :to="item.path" active-class="" exact-active-class="" :class="{ 'nav-active': isNavActive(item) }"><span>{{ item.icon }}</span>{{ item.label }}</RouterLink>
    </nav>
    <!-- 体验助手：悬浮开关 + 分步操作引导（动画箭头），按当前用户权限过滤步骤 -->
    <GuideAssistant :permissions="permissions" />
  </div>
  <!-- 平台管理页为独立布局，单独提供右下角 Bot 入口；门户页/登录页不显示 -->
  <button v-if="showPlatformHelp && isLogin" class="help-bot-fab" title="问题助手" @click="helpBotOpen = !helpBotOpen">🤖 问题助手</button>
  <HelpBot :open="helpBotOpen && (showPlatformHelp || !isLogin)" :platform="isPlatformAdmin" :can-manage="canManageIdentity" @close="helpBotOpen = false" />
  <!-- 网页版提醒弹窗：点击顶栏「提醒」显示未读提醒列表，点详细查看请求信息 -->
  <ModalDialog v-if="reminderOpen" title="提醒消息" @close="reminderOpen = false">
    <div v-if="reminderError" class="notice error">{{ reminderError }}</div>
    <div v-if="reminderLoading" class="text-muted">加载中…</div>
    <div v-else-if="!reminders.length" class="notice">暂无未读提醒。</div>
    <div v-for="item in reminders" :key="item.id" class="notice" style="display:flex;align-items:flex-start;justify-content:space-between;gap:12px">
      <div><strong>{{ item.title }}</strong><div class="text-muted" style="font-size:12px;margin-top:4px">{{ reminderTypeLabels[item.type] || item.type }}</div><div style="font-size:13px;margin-top:6px">{{ item.body }}</div></div>
      <button class="button link" style="flex:none" @click="openReminderDetail(item)">详细</button>
    </div>
    <template #footer>
      <RouterLink to="/notifications/A04" class="button secondary" @click="reminderOpen = false">查看全部消息</RouterLink>
      <button class="button" @click="reminderOpen = false">关闭</button>
    </template>
  </ModalDialog>

  <ModalDialog v-if="reminderGeneric" :title="reminderGeneric.title" @close="reminderGeneric = null">
    <p style="font-size:14px;line-height:1.8;white-space:pre-wrap">{{ reminderGeneric.body }}</p>
    <template #footer><button class="button" @click="reminderGeneric = null">知道了</button></template>
  </ModalDialog>
  <SensitiveRequestDetail v-if="reminderDetailId" :request-id="reminderDetailId" :can-review="canReviewRequests" @close="reminderDetailId = ''" @reviewed="onReminderReviewed" />

  <ToastHost />
</template>

<style scoped>
.brand-logo{width:34px;height:34px;border-radius:9px;object-fit:contain;flex:none;background:rgba(255,255,255,.14)}
.brand{position:relative}
.brand.clickable{cursor:pointer}
.brand-name{max-width:130px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.brand-caret{margin-left:.3rem;color:#9db4e8;font-size:12px;transition:transform .15s}
.brand-caret.open{transform:rotate(180deg)}
.brand-menu{position:absolute;top:calc(100% + 8px);left:0;min-width:180px;background:#fff;border:1px solid #e3e9f4;border-radius:12px;box-shadow:0 12px 32px rgba(2,12,40,.35);padding:6px;z-index:80}
.brand-menu-item{display:block;width:100%;text-align:left;padding:9px 12px;border:0;background:transparent;border-radius:8px;font-size:13px;color:#24365e;cursor:pointer}
.brand-menu-item:hover{background:#f2f6ff}
.brand-menu-item.current{color:#2563eb;font-weight:600}
.reminder-button{position:relative;border:1px solid #c7dcff;background:white;border-radius:8px;padding:6px 12px;color:#17255f;cursor:pointer;font-size:13px}
.reminder-badge{display:inline-block;margin-left:6px;min-width:18px;padding:0 5px;border-radius:9px;background:#e11d48;color:#fff;font-size: 12px;line-height:18px;text-align:center}
.nav-badge{display:inline-block;margin-left:auto;min-width:18px;padding:0 5px;border-radius:9px;background:#e11d48;color:#fff;font-size: 12px;line-height:18px;text-align:center}
.help-bot-entry{position:sticky;bottom:0;width:100%;margin-top:18px;display:flex;align-items:center;gap:10px;border:1px solid rgba(255,255,255,.18);border-radius:10px;background:rgba(37,99,235,.28);color:#e8f0ff;padding:10px 12px;font-size:13px;text-align:left}
.help-bot-entry:hover{background:rgba(37,99,235,.55)}
.hb-entry-icon{font-size:16px;flex:none}
.help-bot-fab{position:fixed;right:24px;bottom:24px;z-index:95;border:0;border-radius:999px;padding:11px 18px;background:linear-gradient(120deg,#102a56,#2563eb);color:#fff;font-size:13px;font-weight:600;box-shadow:0 10px 26px rgba(23,37,95,.28)}
.help-bot-fab:hover{filter:brightness(1.1)}
</style>
