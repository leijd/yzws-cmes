<script setup lang="ts">
/**
 * 人员与组织管理页（设计 6.4）：筛选、列表（手机号默认脱敏）、管理人员/工人共用建档表单、
 * 换线（编辑归属）、重置密码（临时密码仅显示一次）、停用（二次确认）。
 * 级联：车间变化清空并重新加载产线；产线变化清空并重新加载班组。
 */
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { toastError, toastSuccess } from '../toast'
import ModalDialog from '../components/ModalDialog.vue'
import FilterSelect from '../components/FilterSelect.vue'
import { dictOptions, type DictOption } from '../dictionaries'

/* embedded=true 时作为「员工信息」模块的一个页签复用，隐藏独立页面大标题 */
defineProps<{ embedded?: boolean }>()

interface Person {
  id: string; employee_no: string; name: string; person_type: string
  phone_masked: string; status: string; position?: string; remark?: string; version: number
  workshop_id?: string | null; line_id?: string | null; team_id?: string | null
  workshop_name?: string | null; line_name?: string | null; team_name?: string | null
  role_names?: string | null; account_status?: string | null
}
interface OrgOption { id: string; code?: string; name: string }
interface RoleOption { id: string; name: string; code: string }
interface ProcessOption { id: string; process_code: string; name: string }

const items = ref<Person[]>([])
const loading = ref(false)
const error = ref('')
const filters = reactive({ workshop_id: '', line_id: '', role_id: '', status: '', keyword: '' })
const workshops = ref<OrgOption[]>([])
const lines = ref<OrgOption[]>([])
const roles = ref<RoleOption[]>([])
const processes = ref<ProcessOption[]>([])
const positionOptions = ref<DictOption[]>([])

const modalOpen = ref(false)
const saving = ref(false)
const formError = ref('')
const form = reactive({
  person_type: 'worker', employee_no: '', name: '', phone: '', password: '',
  role_ids: [] as string[], workshop_org_id: '', line_org_id: '', team_org_id: '',
  skill_process_ids: [] as string[],
  id_card_no: '', bank_name: '', bank_card: '', emergency_contact: '', emergency_phone: '',
  address: '', position: '', remark: '', as_line_manager: false, version: 0,
})
const formLines = ref<OrgOption[]>([])
const formTeams = ref<OrgOption[]>([])
const editing = ref<Person | null>(null)
const detail = ref<any>({})

const bindOpen = ref(false)
const bindSaving = ref(false)
const bindTarget = ref<Person | null>(null)
const bindForm = reactive({ workshop_org_id: '', line_org_id: '', team_org_id: '', reason: '' })
const bindLines = ref<OrgOption[]>([])
const bindTeams = ref<OrgOption[]>([])

const tempPassword = ref('')
const resetTarget = ref('')

async function load() {
  loading.value = true; error.value = ''
  try {
    const query = new URLSearchParams()
    for (const [k, v] of Object.entries(filters)) if (v) query.set(k, v)
    const r = await api<{ items: Person[] }>(`/people?${query}`, {}, { silent: true })
    items.value = r.items || []
  } catch (e) { error.value = (e as Error).message } finally { loading.value = false }
}

async function loadFilters() {
  try {
    const [w, r, p, pos] = await Promise.all([
      api<{ items: OrgOption[] }>('/workshops', {}, { silent: true }),
      api<{ items: RoleOption[] }>('/roles', {}, { silent: true }),
      api<{ items: ProcessOption[] }>('/process-definitions', {}, { silent: true }).catch(() => ({ items: [] as ProcessOption[] })),
      dictOptions('position', 'name'),
    ])
    workshops.value = w.items || []
    roles.value = r.items || []
    processes.value = p.items || []
    positionOptions.value = pos
  } catch { /* 下拉失败不阻断列表 */ }
}

async function loadLines(workshopID: string): Promise<OrgOption[]> {
  if (!workshopID) return []
  const r = await api<{ items: OrgOption[] }>(`/lines?workshop_id=${encodeURIComponent(workshopID)}&status=active`, {}, { silent: true })
  return r.items || []
}

async function loadTeams(lineID: string): Promise<OrgOption[]> {
  if (!lineID) return []
  const r = await api<{ items: OrgOption[] }>(`/lines/${encodeURIComponent(lineID)}/teams`, {}, { silent: true })
  return r.items || []
}

async function onFilterWorkshop() {
  filters.line_id = ''
  lines.value = await loadLines(filters.workshop_id)
  await load()
}

async function onFormWorkshop() {
  form.line_org_id = ''
  form.team_org_id = ''
  formTeams.value = []
  formLines.value = await loadLines(form.workshop_org_id)
}

async function onFormLine() {
  form.team_org_id = ''
  formTeams.value = await loadTeams(form.line_org_id)
}

async function onBindWorkshop() {
  bindForm.line_org_id = ''
  bindForm.team_org_id = ''
  bindTeams.value = []
  bindLines.value = await loadLines(bindForm.workshop_org_id)
}

async function onBindLine() {
  bindForm.team_org_id = ''
  bindTeams.value = await loadTeams(bindForm.line_org_id)
}

const isWorker = computed(() => form.person_type === 'worker')

function openCreate() {
  Object.assign(form, {
    person_type: 'worker', employee_no: '', name: '', phone: '', password: '',
    role_ids: [], workshop_org_id: '', line_org_id: '', team_org_id: '',
    skill_process_ids: [], id_card_no: '', bank_name: '', bank_card: '',
    emergency_contact: '', emergency_phone: '', address: '', position: '', remark: '', as_line_manager: false, version: 0,
  })
  editing.value = null
  detail.value = {}
  formLines.value = []
  formTeams.value = []
  formError.value = ''
  modalOpen.value = true
  /* 工号自动生成：{制衣厂代码}-{5 位流水号}（后端 next-no 按租户分配） */
  api<{ employee_no: string }>('/employees/next-no', {}, { silent: true })
    .then(r => { if (!form.employee_no) form.employee_no = r.employee_no })
    .catch(() => { /* 拉取失败时保持空，由服务端建档兜底 */ })
}

async function openEdit(person: Person) {
  if (!window.confirm('修改员工姓名、手机号、角色、组织归属等信息可能影响历史业务流程（报工、审核、工资、审批链等），历史记录不会自动更新。请确认只修改必要信息。')) return
  error.value = ''
  try {
    const d = await api<any>(`/people/${person.id}`)
    detail.value = d
    Object.assign(form, {
      person_type: d.person_type || person.person_type,
      employee_no: d.employee_no || person.employee_no,
      name: d.name || '', phone: d.phone || '', password: '',
      role_ids: d.role_ids || [], workshop_org_id: d.workshop_org_id || '',
      line_org_id: d.line_org_id || '', team_org_id: d.team_org_id || '',
      skill_process_ids: d.skill_process_ids || [],
      id_card_no: d.id_card_no || '', bank_name: d.bank_name || '', bank_card: d.bank_card || '',
      emergency_contact: d.emergency_contact || '', emergency_phone: d.emergency_phone || '',
      address: d.address || '', position: d.position || '', remark: d.remark || '',
      as_line_manager: false, version: Number(d.version || person.version || 0),
    })
    formLines.value = await loadLines(form.workshop_org_id)
    formTeams.value = await loadTeams(form.line_org_id)
    editing.value = person
    formError.value = ''
    modalOpen.value = true
  } catch (e) {
    toastError((e as Error).message || '加载人员详情失败')
  }
}

async function deletePerson(person: Person) {
  if (!window.confirm(`确定删除「${person.name}」？若该员工已参与业务，系统将拒绝删除并提示改为停用。`)) return
  try {
    await api(`/people/${person.id}`, { method: 'DELETE' })
    toastSuccess('人员已删除')
    await load()
  } catch (e) {
    const err = e as Error & { code?: string }
    if (err.code === 'EMPLOYEE_IN_USE') {
      toastError(`${err.message}。请改用“停用”，档案会保留。`)
    } else {
      toastError(err.message || '删除失败')
    }
  }
}

async function save() {
  if (saving.value) return
  formError.value = ''
  if (!form.employee_no || !form.name || (!editing.value && !form.password)) { formError.value = '工号、姓名必填；新增时初始密码必填'; return }
  if (!editing.value && form.password.length < 12) { formError.value = '初始密码至少 12 位'; return }
  saving.value = true
  try {
    if (editing.value) {
      await api(`/people/${editing.value.id}`, {
        method: 'PATCH',
        body: JSON.stringify({
          version: form.version, person_type: form.person_type, name: form.name, phone: form.phone, position: form.position, remark: form.remark,
          role_ids: form.role_ids, skill_process_ids: isWorker.value ? form.skill_process_ids : [],
          id_card_no: form.id_card_no, bank_name: form.bank_name, bank_card: form.bank_card,
          emergency_contact: form.emergency_contact, emergency_phone: form.emergency_phone, address: form.address,
        }),
      })
      toastSuccess('人员信息已保存')
    } else {
      await api('/people', {
        method: 'POST',
        body: JSON.stringify({
          person_type: form.person_type, employee_no: form.employee_no, name: form.name,
          phone: form.phone, password: form.password, role_ids: form.role_ids,
          workshop_org_id: form.workshop_org_id, line_org_id: form.line_org_id, team_org_id: form.team_org_id,
          skill_process_ids: isWorker.value ? form.skill_process_ids : [],
          id_card_no: form.id_card_no, bank_name: form.bank_name, bank_card: form.bank_card,
          emergency_contact: form.emergency_contact, emergency_phone: form.emergency_phone,
          address: form.address, position: form.position, remark: form.remark,
          as_line_manager: form.as_line_manager,
        }),
      })
      toastSuccess(isWorker.value ? '工人已创建（仅允许手机端登录）' : '管理人员已创建')
    }
    modalOpen.value = false
    editing.value = null
    await load()
  } catch (e) {
    const err = e as Error & { code?: string }
    if (err.code === 'DUPLICATE_EMPLOYEE_NO') formError.value = '工号已存在，请更换'
    else if (err.code === 'DUPLICATE_PHONE') formError.value = '该手机号已被本厂其他人员使用'
    else if (err.code === 'VERSION_CONFLICT') formError.value = '人员信息已被其他人修改，请关闭后重新打开再试'
    else formError.value = err.message || (editing.value ? '保存失败，请稍后重试' : '创建失败，请稍后重试')
  } finally { saving.value = false }
}

async function openBind(person: Person) {
  bindTarget.value = person
  Object.assign(bindForm, {
    workshop_org_id: person.workshop_id || '', line_org_id: person.line_id || '',
    team_org_id: person.team_id || '', reason: '',
  })
  bindTeams.value = []
  bindLines.value = await loadLines(bindForm.workshop_org_id)
  bindTeams.value = await loadTeams(bindForm.line_org_id)
  bindOpen.value = true
}

async function saveBind() {
  if (bindSaving.value || !bindTarget.value) return
  bindSaving.value = true
  try {
    await api(`/people/${bindTarget.value.id}/org-binding`, {
      method: 'PUT',
      body: JSON.stringify({
        workshop_org_id: bindForm.workshop_org_id, line_org_id: bindForm.line_org_id,
        team_org_id: bindForm.team_org_id, reason: bindForm.reason, version: bindTarget.value.version,
      }),
    })
    toastSuccess('换线已生效')
    bindOpen.value = false
    await load()
  } catch (e) {
    toastError((e as Error).message || '换线失败')
  } finally { bindSaving.value = false }
}

async function resetPassword(person: Person) {
  if (!window.confirm(`确定为「${person.name}」重置密码？其全部会话将被撤销。`)) return
  try {
    const r = await api<{ temporary_password: string }>(`/people/${person.id}/reset-password`, { method: 'POST' })
    tempPassword.value = r.temporary_password
    resetTarget.value = person.name
    toastSuccess('密码已重置')
  } catch (e) {
    toastError((e as Error).message || '重置失败')
  }
}

async function disablePerson(person: Person) {
  if (!window.confirm(`确定停用「${person.name}」？账号会话将被撤销，档案保留。`)) return
  try {
    await api(`/people/${person.id}/disable`, { method: 'POST' })
    toastSuccess('已停用')
    await load()
  } catch (e) {
    toastError((e as Error).message || '停用失败')
  }
}

/* 登录验证方式：厂管理员可为单个员工、勾选的员工或全部员工开通/关闭（短信验证恒开不可关闭） */
interface AuthMethodRow {
  user_id: string; employee_no: string; name: string
  methods: { sms: boolean; password: boolean; wechat: boolean }
}
const authRows = ref<AuthMethodRow[]>([])
const selectedEmployeeNos = ref<string[]>([])
const authDialog = ref(false)
const authScope = ref<'single' | 'selected' | 'all'>('selected')
const authTargetUserIds = ref<string[]>([])
const authForm = reactive({ password: false, wechat: false })
const authSaving = ref(false)
const authByEmployeeNo = computed(() => new Map(authRows.value.map(row => [row.employee_no, row])))
const accountEmployeeNos = computed(() => items.value.filter(p => authByEmployeeNo.value.has(p.employee_no)).map(p => p.employee_no))
const allSelected = computed(() => accountEmployeeNos.value.length > 0 && accountEmployeeNos.value.every(no => selectedEmployeeNos.value.includes(no)))
const selectedUserIds = computed(() => selectedEmployeeNos.value.map(no => authByEmployeeNo.value.get(no)?.user_id).filter((id): id is string => !!id))
function authOf(p: Person) { return authByEmployeeNo.value.get(p.employee_no) }
function methodText(row?: AuthMethodRow) {
  if (!row) return '无账号'
  const parts = ['短信']
  if (row.methods.password) parts.push('密码')
  if (row.methods.wechat) parts.push('微信')
  return parts.join('+')
}
function toggleAll(ev: Event) {
  selectedEmployeeNos.value = (ev.target as HTMLInputElement).checked ? [...accountEmployeeNos.value] : []
}
function toggleOne(no: string, ev: Event) {
  const checked = (ev.target as HTMLInputElement).checked
  selectedEmployeeNos.value = checked
    ? [...new Set([...selectedEmployeeNos.value, no])]
    : selectedEmployeeNos.value.filter(item => item !== no)
}
async function loadAuthRows() {
  try { authRows.value = (await api<{ items: AuthMethodRow[] }>('/users/auth-methods', {}, { silent: true })).items || [] }
  catch { authRows.value = [] }
}
function openAuthDialog(scope: 'single' | 'selected' | 'all', p?: Person) {
  error.value = ''
  if (scope === 'single') {
    const row = p ? authOf(p) : undefined
    if (!row) { error.value = '该员工尚未开通账号，无法设置验证方式'; return }
    authTargetUserIds.value = [row.user_id]
    authForm.password = row.methods.password
    authForm.wechat = row.methods.wechat
  } else if (scope === 'all') {
    authTargetUserIds.value = authRows.value.map(row => row.user_id)
    authForm.password = false; authForm.wechat = false
  } else {
    authTargetUserIds.value = [...selectedUserIds.value]
    if (!authTargetUserIds.value.length) { error.value = '请先勾选员工'; return }
    authForm.password = false; authForm.wechat = false
  }
  authScope.value = scope
  authDialog.value = true
}
async function saveAuthDialog() {
  authSaving.value = true; error.value = ''
  try {
    const body = authScope.value === 'all'
      ? { scope: 'all', ...authForm }
      : { scope: 'selected', user_ids: authTargetUserIds.value, ...authForm }
    const r = await api<{ updated: number }>('/users/auth-methods', { method: 'PUT', body: JSON.stringify(body) })
    authDialog.value = false
    selectedEmployeeNos.value = []
    toastSuccess(`已更新 ${r.updated} 个账号的登录验证方式`)
    await loadAuthRows()
  } catch (e) { error.value = (e as Error).message } finally { authSaving.value = false }
}
onMounted(() => { void load(); void loadFilters(); void loadAuthRows() })
</script>

<template>
  <div class="page-header">
    <div v-if="!embedded"><h1>人员与组织</h1><p>管理人员与工人建档、组织归属与换线；手机号默认脱敏展示</p></div>
    <div v-else class="text-muted">人员建档、组织归属、账号与登录验证方式维护</div>
    <div class="header-actions"><button class="button" @click="openCreate">+ 新增人员</button></div>
  </div>

  <div class="toolbar">
    <FilterSelect v-model="filters.workshop_id" :options="[
      { value: '', label: '全部车间' }, ...workshops.map(w => ({ value: w.id, label: w.name })),
    ]" @update:model-value="onFilterWorkshop" />
    <FilterSelect v-model="filters.line_id" :options="[
      { value: '', label: '全部产线' }, ...lines.map(l => ({ value: l.id, label: l.name })),
    ]" @update:model-value="load" />
    <FilterSelect v-model="filters.role_id" :options="[
      { value: '', label: '全部角色' }, ...roles.map(r => ({ value: r.id, label: r.name })),
    ]" @update:model-value="load" />
    <FilterSelect v-model="filters.status" :options="[
      { value: '', label: '全部状态' }, { value: 'active', label: '在职' }, { value: 'terminated', label: '离职' },
    ]" @update:model-value="load" />
    <input v-model.trim="filters.keyword" class="search-input" placeholder="工号/姓名（回车）" @keyup.enter="load">
    <button class="button secondary" @click="load">查询</button>
    <span class="toolbar-spacer"></span>
    <button class="button secondary" @click="openAuthDialog('selected')">验证方式（勾选 {{ selectedUserIds.length }} 人）</button>
    <button class="button secondary" @click="openAuthDialog('all')">验证方式（全部员工）</button>
  </div>

  <div v-if="error" class="notice error">{{ error }}</div>
  <div class="table-wrap">
    <table>
      <thead><tr>
        <th style="width:44px"><input type="checkbox" :checked="allSelected" @change="toggleAll"></th>
        <th>工号</th><th>姓名</th><th>手机号</th><th>角色</th>
        <th>车间</th><th>产线</th><th>班组</th><th>在职</th><th>账号</th><th>验证方式</th><th>操作</th>
      </tr></thead>
      <tbody>
        <tr v-if="loading"><td colspan="12">加载中…</td></tr>
        <tr v-else-if="!items.length"><td colspan="12">暂无人员</td></tr>
        <tr v-for="p in items" :key="p.id">
          <td><input v-if="authOf(p)" type="checkbox" :checked="selectedEmployeeNos.includes(p.employee_no)" @change="toggleOne(p.employee_no, $event)"><span v-else class="text-muted">—</span></td>
          <td><strong>{{ p.employee_no }}</strong></td>
          <td>{{ p.name }}</td>
          <td>{{ p.phone_masked || '—' }}</td>
          <td>{{ p.role_names || '—' }}</td>
          <td>{{ p.workshop_name || '—' }}</td>
          <td>{{ p.line_name || '—' }}</td>
          <td>{{ p.team_name || '—' }}</td>
          <td>{{ p.status === 'active' ? '在职' : '离职' }}</td>
          <td><span class="status" :class="p.account_status === 'active' ? 'active' : 'pending'">{{ p.account_status === 'active' ? '正常' : (p.account_status || '无账号') }}</span></td>
          <td>{{ methodText(authOf(p)) }}</td>
          <td class="row-actions">
            <button class="button link" @click="openEdit(p)">编辑</button>
            <button class="button link danger" @click="deletePerson(p)">删除</button>
            <button class="button link" @click="openAuthDialog('single', p)">验证设置</button>
            <button class="button link" @click="openBind(p)">换线</button>
            <button class="button link" @click="resetPassword(p)">重置密码</button>
            <button v-if="p.status === 'active'" class="button link danger" @click="disablePerson(p)">停用</button>
          </td>
        </tr>
      </tbody>
    </table>
  </div>

  <!-- 建档弹窗：管理人员与工人共用（设计 6.4） -->
  <ModalDialog v-if="modalOpen" wide :title="editing ? `编辑员工 · ${editing.name}` : '新增人员'" @close="modalOpen = false">
    <div v-if="editing" class="notice" style="background:#fff7e6;color:#9a6700">修改姓名、手机号、角色或组织归属可能影响历史业务流程，历史记录不会自动更新。请仅修改必要信息。</div>
    <div class="form-grid">
      <div class="field"><label class="required">工号（自动生成：厂代码-5位流水号）</label><input v-model.trim="form.employee_no" maxlength="32" :disabled="!!editing" placeholder="打开弹窗自动分配"></div>
      <div class="field"><label class="required">姓名</label><input v-model.trim="form.name" maxlength="30"></div>
      <div class="field"><label>手机号</label><input v-model.trim="form.phone" maxlength="11" type="tel"></div>
      <div v-if="!editing" class="field"><label class="required">初始密码（至少 12 位，仅显示一次）</label><input v-model="form.password" maxlength="64"></div>
      <div class="field"><label>岗位</label><FilterSelect v-model="form.position" :options="positionOptions" placeholder="从字典选择"/></div>

      <div class="field">
        <label>所属车间（可不选）</label>
        <select v-model="form.workshop_org_id" @change="onFormWorkshop">
          <option value="">暂不分配</option>
          <option v-for="w in workshops" :key="w.id" :value="w.id">{{ w.name }}</option>
        </select>
      </div>
      <div class="field">
        <label>所属产线（可不选）</label>
        <select v-model="form.line_org_id" :disabled="!formLines.length" @change="onFormLine">
          <option value="">{{ formLines.length ? '暂不分配' : '请先选择车间' }}</option>
          <option v-for="l in formLines" :key="l.id" :value="l.id">{{ l.name }}</option>
        </select>
      </div>
      <div class="field">
        <label>所属班组</label>
        <select v-model="form.team_org_id" :disabled="!formTeams.length">
          <option value="">{{ formTeams.length ? '不分配' : '（该产线无班组）' }}</option>
          <option v-for="t in formTeams" :key="t.id" :value="t.id">{{ t.name }}</option>
        </select>
      </div>
      <div v-if="!isWorker" class="field">
        <label class="required">角色（可多选）</label>
        <select multiple v-model="form.role_ids" size="4">
          <option v-for="r in roles" :key="r.id" :value="r.id">{{ r.name }}</option>
        </select>
      </div>
      <div v-if="isWorker" class="field">
        <label>角色（固定工人模板）</label>
        <select v-model="form.role_ids" multiple size="4">
          <option v-for="r in roles.filter(x => ['sewer', 'worker'].includes(x.code))" :key="r.id" :value="r.id">{{ r.name }}</option>
        </select>
      </div>
      <div v-if="isWorker" class="field full">
        <label>工序专长（多选）</label>
        <div class="check-grid">
          <label v-for="p in processes" :key="p.id" class="check-item">
            <input v-model="form.skill_process_ids" type="checkbox" :value="p.id"> {{ p.name }}
          </label>
          <span v-if="!processes.length" class="text-muted">暂无工序数据</span>
        </div>
      </div>
      <div v-if="isWorker" class="field full">
        <label class="check-item"><input v-model="form.as_line_manager" type="checkbox"> 同时登记为该产线线长</label>
      </div>

      <div class="field"><label>身份证号</label><input v-model.trim="form.id_card_no" maxlength="18"></div>
      <div class="field"><label>开户行</label><input v-model.trim="form.bank_name" maxlength="60"></div>
      <div class="field"><label>银行卡号</label><input v-model.trim="form.bank_card" maxlength="32"></div>
      <div class="field"><label>紧急联系人</label><input v-model.trim="form.emergency_contact" maxlength="30"></div>
      <div class="field"><label>紧急联系电话</label><input v-model.trim="form.emergency_phone" maxlength="20"></div>
      <div class="field full"><label>现住址</label><input v-model.trim="form.address" maxlength="120"></div>
      <div class="field full"><label>备注</label><input v-model.trim="form.remark" maxlength="200"></div>
    </div>
    <div v-if="formError" class="notice error">{{ formError }}</div>
    <div class="form-actions">
      <button class="button secondary" @click="modalOpen = false">取消</button>
      <button class="button" :disabled="saving" @click="save">{{ saving ? (editing ? '保存中…' : '创建中…') : (editing ? '保存修改' : '创建') }}</button>
    </div>
  </ModalDialog>

  <!-- 换线弹窗 -->
  <ModalDialog v-if="bindOpen" :title="bindTarget ? `换线 · ${bindTarget.name}` : '换线'" @close="bindOpen = false">
    <div class="form-grid">
      <div class="field">
        <label class="required">新车间</label>
        <select v-model="bindForm.workshop_org_id" @change="onBindWorkshop">
          <option value="" disabled>请选择</option>
          <option v-for="w in workshops" :key="w.id" :value="w.id">{{ w.name }}</option>
        </select>
      </div>
      <div class="field">
        <label class="required">新产线</label>
        <select v-model="bindForm.line_org_id" :disabled="!bindLines.length" @change="onBindLine">
          <option value="" disabled>{{ bindLines.length ? '请选择' : '请先选择车间' }}</option>
          <option v-for="l in bindLines" :key="l.id" :value="l.id">{{ l.name }}</option>
        </select>
      </div>
      <div class="field">
        <label>新班组</label>
        <select v-model="bindForm.team_org_id" :disabled="!bindTeams.length">
          <option value="">不分配</option>
          <option v-for="t in bindTeams" :key="t.id" :value="t.id">{{ t.name }}</option>
        </select>
      </div>
      <div class="field full"><label>换线原因</label><input v-model.trim="bindForm.reason" maxlength="120"></div>
    </div>
    <div class="form-actions">
      <button class="button secondary" @click="bindOpen = false">取消</button>
      <button class="button" :disabled="bindSaving || !bindForm.workshop_org_id || !bindForm.line_org_id" @click="saveBind">
        {{ bindSaving ? '提交中…' : '确认换线' }}
      </button>
    </div>
  </ModalDialog>

  <!-- 临时密码一次性展示 -->
  <ModalDialog v-if="tempPassword" :title="`临时密码 · ${resetTarget}`" @close="tempPassword = ''">
    <p>请立即通过安全渠道告知本人；关闭后不再显示：</p>
    <div class="temp-password">{{ tempPassword }}</div>
    <div class="form-actions">
      <button class="button" @click="tempPassword = ''">我已保存</button>
    </div>
  </ModalDialog>

  <!-- 登录验证方式：单个员工 / 勾选员工 / 全部员工 -->
  <ModalDialog v-if="authDialog" title="设置登录验证方式" @close="authDialog = false">
    <div class="notice">短信验证码为基础验证，始终开启且不可关闭；以下验证方式可开通或关闭。</div>
    <p class="text-muted">设置范围：{{ authScope === 'all' ? '全部员工账号' : authScope === 'single' ? '单个员工' : `已勾选 ${authTargetUserIds.length} 个员工` }}（共 {{ authTargetUserIds.length }} 个账号）</p>
    <div class="progress-list">
      <div style="display:flex;align-items:center;justify-content:space-between;gap:20px"><div><strong>短信验证码</strong><p class="text-muted">登录时必选，固定开启</p></div><input type="checkbox" checked disabled></div>
      <div style="display:flex;align-items:center;justify-content:space-between;gap:20px"><div><strong>密码验证</strong><p class="text-muted">开通后，短信验证之外还需输入账号密码</p></div><input v-model="authForm.password" type="checkbox"></div>
      <div style="display:flex;align-items:center;justify-content:space-between;gap:20px"><div><strong>微信设备快捷登录</strong><p class="text-muted">开通并绑定设备后可扫码快捷登录；关闭时自动解绑</p></div><input v-model="authForm.wechat" type="checkbox"></div>
    </div>
    <template #footer><button class="button secondary" @click="authDialog = false">取消</button><button class="button" :disabled="authSaving" @click="saveAuthDialog">保存设置</button></template>
  </ModalDialog>
</template>

<style scoped>
.toolbar{display:flex;gap:10px;align-items:center;margin:14px 0;flex-wrap:wrap}
.toolbar-spacer{flex:1}
.row-actions{white-space:nowrap}
.row-actions .button.link{padding:2px 8px}
.danger{color:#d92d20}
.check-grid{display:flex;flex-wrap:wrap;gap:8px 16px;max-height:120px;overflow:auto}
.check-item{display:flex;align-items:center;gap:6px;font-size:13px}
.temp-password{font-size:22px;font-weight:700;letter-spacing:2px;text-align:center;padding:14px;background:#f1f5f9;border-radius:10px;margin:10px 0}
</style>
