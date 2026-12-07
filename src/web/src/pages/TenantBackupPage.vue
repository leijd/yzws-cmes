<script setup lang="ts">
/**
 * 租户数据库备份与恢复页：仅操作当前租户数据。
 * 备份包 = 明文 JSONL（服务端解密敏感列）+ manifest + attachments/ 原始文件（图片/文档/音视频等）。
 * 恢复前强制自动备份，异步执行；租户边界由登录态 tenant_id 与 manifest 双重校验。
 */
import { onMounted, onUnmounted, ref } from 'vue'
import { api } from '../api'
import { toastError, toastSuccess } from '../toast'
import ModalDialog from '../components/ModalDialog.vue'

interface BackupJob {
  id: string; status: string; manifest_sha256?: string | null
  total_rows: number; table_count: number
  snapshot_at?: number | null; finished_at?: number | null
  downloaded: boolean; error?: string | null
  includes_attachments?: boolean; attachment_count?: number
}
interface RestoreJob {
  id: string; source_backup_id: string; status: string; pre_backup_id?: string | null
  restored_tables: number; restored_rows: number; restored_attachments: number
  started_at?: number | null; finished_at?: number | null; error?: string | null
}

const items = ref<BackupJob[]>([])
const restores = ref<RestoreJob[]>([])
const loading = ref(false)
const error = ref('')
const exporting = ref(false)
const includeAttachments = ref(true)
const verifyResults = ref<Record<string, { ok: boolean; checked_tables: number; mismatch: string[] }>>({})
const verifying = ref<Record<string, boolean>>({})
const restoreTarget = ref<BackupJob | null>(null)
const restoring = ref(false)
let pollTimer: number | undefined

async function load() {
  loading.value = true; error.value = ''
  try {
    const [b, r] = await Promise.all([
      api<{ items: BackupJob[] }>('/tenant/plain-backups', {}, { silent: true }),
      api<{ items: RestoreJob[] }>('/tenant/plain-restores', {}, { silent: true }),
    ])
    items.value = b.items || []
    restores.value = r.items || []
  } catch (e) { error.value = (e as Error).message } finally { loading.value = false }
}

async function startExport() {
  if (!window.confirm('备份包含解密后的业务数据（含敏感字段）'
    + (includeAttachments.value ? '与原始附件文件（图片/文档/音视频等）' : '')
    + '，均为非加密内容。\n\n确认已获授权并能够按高敏感文件安全保管？')) return
  exporting.value = true
  try {
    const r = await api<{ tables: number; total_rows: number; attachments: number }>('/tenant/plain-backups', {
      method: 'POST', body: JSON.stringify({
        reason: '用户主动申请的租户数据库备份',
        include_attachments: includeAttachments.value,
      }),
    })
    toastSuccess(`备份完成：${r.tables} 张表 / ${r.total_rows} 行 / ${r.attachments || 0} 个附件`)
    await load()
  } catch (e) {
    toastError((e as Error).message || '备份失败')
  } finally { exporting.value = false }
}

async function verify(job: BackupJob) {
  verifying.value[job.id] = true
  try {
    const r = await api<{ ok: boolean; checked_tables: number; mismatch: string[] }>(`/tenant/plain-backups/${job.id}/verify`, { method: 'POST' })
    verifyResults.value[job.id] = r
    if (r.ok) toastSuccess(`校验通过：${r.checked_tables} 张表`)
    else toastError(`校验未通过：${r.mismatch.length} 项不一致`)
  } catch (e) {
    toastError((e as Error).message || '校验失败')
  } finally { verifying.value[job.id] = false }
}

async function download(job: BackupJob) {
  try {
    const t = await api<{ token: string }>(`/tenant/plain-backups/${job.id}/download-ticket`, { method: 'POST' })
    const link = document.createElement('a')
    link.href = `/api/v1/tenant/plain-backups/${job.id}/download?token=${encodeURIComponent(t.token)}`
    link.download = `tenant-backup-${job.id}.zip`
    document.body.appendChild(link)
    link.click()
    link.remove()
    toastSuccess('下载已开始；该备份包的一次性凭证已作废')
    setTimeout(() => { void load() }, 1500)
  } catch (e) {
    toastError((e as Error).message || '下载失败')
  }
}

function openRestore(job: BackupJob) { restoreTarget.value = job; restoring.value = false }

async function confirmRestore() {
  if (!restoreTarget.value) return
  restoring.value = true
  try {
    const r = await api<{ id: string; pre_backup_id: string }>(`/tenant/plain-backups/${restoreTarget.value.id}/restore`, { method: 'POST', body: '{}' })
    toastSuccess(`恢复任务已提交，前置自动备份：${r.pre_backup_id?.slice(0, 12)}…`)
    restoreTarget.value = null
    await load()
    startPolling()
  } catch (e) {
    toastError((e as Error).message || '恢复任务提交失败')
  } finally { restoring.value = false }
}

function startPolling() {
  if (pollTimer) window.clearInterval(pollTimer)
  pollTimer = window.setInterval(async () => {
    const active = restores.value.some(j => j.status === 'running')
    await load()
    if (!active && !restores.value.some(j => j.status === 'running')) {
      window.clearInterval(pollTimer); pollTimer = undefined
    }
  }, 2000)
}

function fmtTime(micros?: number | null) {
  if (!micros) return '—'
  return new Date(micros / 1000).toLocaleString('zh-CN')
}
function restoreStatusText(s: string) {
  return ({ running: '进行中', success: '成功', failed: '失败' } as Record<string, string>)[s] || s
}

onMounted(() => { void load(); startPolling() })
onUnmounted(() => { if (pollTimer) window.clearInterval(pollTimer) })
</script>

<template>
  <div class="page-header">
    <div><h1>数据库备份与恢复</h1><p>仅备份/恢复当前租户数据；下载包为非加密数据与原始附件文件</p></div>
    <div class="header-actions">
      <label class="inline-check"><input v-model="includeAttachments" type="checkbox"> 包含附件</label>
      <button class="button" :disabled="exporting" @click="startExport">{{ exporting ? '备份中…' : '发起备份' }}</button>
      <button class="button secondary" @click="load">刷新</button>
    </div>
  </div>

  <div class="notice">
    备份包含解密后的身份证号、手机号等敏感数据，以及图片/文档/音视频等原始附件，<strong>均为非加密内容</strong>。
    请按高敏感文件离线保管；下载凭证 10 分钟内有效且取包即作废。恢复仅覆盖本租户数据，且<strong>恢复前强制自动备份</strong>。
  </div>
  <div v-if="error" class="notice error">{{ error }}</div>

  <section class="panel">
    <h2>备份记录</h2>
    <div class="table-wrap">
      <table>
        <thead><tr>
          <th>任务 ID</th><th>表数</th><th>行数</th><th>附件</th><th>快照时间</th><th>状态</th><th>下载</th><th>操作</th>
        </tr></thead>
        <tbody>
          <tr v-if="loading"><td colspan="8">加载中…</td></tr>
          <tr v-else-if="!items.length"><td colspan="8">暂无备份记录</td></tr>
          <tr v-for="j in items" :key="j.id">
            <td class="mono">{{ j.id.slice(0, 13) }}…</td>
            <td>{{ j.table_count }}</td>
            <td>{{ j.total_rows }}</td>
            <td>{{ j.includes_attachments ? (j.attachment_count ?? 0) : '不含' }}</td>
            <td>{{ fmtTime(j.snapshot_at) }}</td>
            <td>
              <span class="status" :class="j.status === 'succeeded' ? 'active' : 'pending'">
                {{ j.status === 'succeeded' ? '成功' : j.status }}{{ j.error ? '：' + j.error : '' }}
              </span>
            </td>
            <td><span class="status" :class="j.downloaded ? '' : 'active'">{{ j.downloaded ? '已取包' : '未下载' }}</span></td>
            <td class="row-actions">
              <button class="button link" :disabled="verifying[j.id]" @click="verify(j)">{{ verifying[j.id] ? '校验中…' : '校验' }}</button>
              <button v-if="j.status === 'succeeded' && !j.downloaded" class="button link" @click="download(j)">下载</button>
              <button v-if="j.status === 'succeeded'" class="button link danger" @click="openRestore(j)">恢复</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>

  <section class="panel">
    <h2>恢复记录</h2>
    <div class="table-wrap">
      <table>
        <thead><tr><th>任务 ID</th><th>来源备份</th><th>前置备份</th><th>结果</th><th>表/行/附件</th><th>时间</th></tr></thead>
        <tbody>
          <tr v-if="!restores.length"><td colspan="6">暂无恢复记录</td></tr>
          <tr v-for="j in restores" :key="j.id">
            <td class="mono">{{ j.id.slice(0, 13) }}…</td>
            <td class="mono">{{ j.source_backup_id.slice(0, 13) }}…</td>
            <td class="mono">{{ j.pre_backup_id ? j.pre_backup_id.slice(0, 13) + '…' : '—' }}</td>
            <td>
              <span class="status" :class="j.status === 'success' ? 'active' : (j.status === 'failed' ? 'rejected' : 'pending')">
                {{ restoreStatusText(j.status) }}{{ j.error ? '：' + j.error : '' }}
              </span>
            </td>
            <td>{{ j.restored_tables }}/{{ j.restored_rows }}/{{ j.restored_attachments }}</td>
            <td>{{ fmtTime(j.finished_at || j.started_at) }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>

  <div v-for="(v, id) in verifyResults" :key="id" class="notice" :class="v.ok ? 'success' : 'error'">
    {{ id.slice(0, 13) }}… 校验{{ v.ok ? `通过（${v.checked_tables} 张表）` : '未通过' }}
    <ul v-if="!v.ok && v.mismatch.length"><li v-for="m in v.mismatch" :key="m">{{ m }}</li></ul>
  </div>

  <ModalDialog v-if="restoreTarget" title="恢复租户数据库" @close="restoreTarget = null">
    <div class="notice error">
      恢复会用备份时的本租户数据覆盖当前数据（增删改均回滚），并恢复备份中的原始附件文件。
      系统<strong>强制先自动创建一份当前数据的备份</strong>，无法跳过。
    </div>
    <p>来源备份：<span class="mono">{{ restoreTarget.id }}</span></p>
    <p>快照时间：{{ fmtTime(restoreTarget.snapshot_at) }}；附件：{{ restoreTarget.includes_attachments ? (restoreTarget.attachment_count || 0) + ' 个' : '不含' }}</p>
    <p>恢复范围：仅当前租户（登录态租户 ID 与备份包租户一致才允许执行）。</p>
    <template #footer>
      <button class="button secondary" @click="restoreTarget = null">取消</button>
      <button class="button" :disabled="restoring" @click="confirmRestore">{{ restoring ? '提交中…' : '确认恢复（自动前置备份）' }}</button>
    </template>
  </ModalDialog>
</template>

<style scoped>
.mono{font-family:ui-monospace,Consolas,monospace;font-size:12px}
.row-actions{white-space:nowrap}
.row-actions .button.link{padding:2px 8px}
.inline-check{display:inline-flex;align-items:center;gap:6px;margin-right:8px;font-size:13px}
.notice ul{margin:6px 0 0;padding-left:18px}
.panel{margin-top:16px}
.panel h2{font-size:16px;margin:0 0 10px}
.button.link.danger{color:#dc2626}
</style>
