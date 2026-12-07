<script setup lang="ts">
/**
 * 系统设置（本厂界面外观）：仅租户管理员可修改。
 * 目前提供「弹出窗口边框透明度」与「边框模糊因子」：作用于本厂所有用户的对话框（ModalDialog）外框，
 * 保存后全厂下次打开弹窗即生效（已打开的弹窗刷新后生效）。
 */
import { computed, onMounted, ref } from 'vue'
import type { CSSProperties } from 'vue'
import { api } from '../api'
import {
  applyModalBorderAppearance,
  MODAL_BORDER_BLUR_FACTOR_DEFAULT,
  MODAL_BORDER_TRANSPARENCY_DEFAULT,
} from '../uiPrefs'

/* 平台默认的弹窗模糊基准：玻璃边框磨砂 14px、白色光晕 26px，模糊因子按百分比缩放 */
const FRAME_BLUR_BASE = 14
const GLOW_BLUR_BASE = 26

const loading = ref(true)
const saving = ref(false)
const error = ref('')
const notice = ref('')
const canEdit = ref(false)
const value = ref(MODAL_BORDER_TRANSPARENCY_DEFAULT)
const savedValue = ref(MODAL_BORDER_TRANSPARENCY_DEFAULT)
const blurFactor = ref(MODAL_BORDER_BLUR_FACTOR_DEFAULT)
const savedBlurFactor = ref(MODAL_BORDER_BLUR_FACTOR_DEFAULT)
const dirty = computed(() => value.value !== savedValue.value || blurFactor.value !== savedBlurFactor.value)
const isDefault = computed(() => value.value === MODAL_BORDER_TRANSPARENCY_DEFAULT && blurFactor.value === MODAL_BORDER_BLUR_FACTOR_DEFAULT)

/* 透明度 → 白色边框 alpha：0% 不透明（1），100% 全透明（0） */
const previewBorderColor = computed(() => `rgba(255, 255, 255, ${(1 - value.value / 100).toFixed(2)})`)
/* 预览按当前模糊因子缩放磨砂与光晕，与实际弹窗一致 */
const previewStyle = computed<CSSProperties>(() => {
  const factor = blurFactor.value / 100
  const frameBlur = `${(FRAME_BLUR_BASE * factor).toFixed(1)}px`
  return {
    borderColor: previewBorderColor.value,
    backdropFilter: `blur(${frameBlur})`,
    WebkitBackdropFilter: `blur(${frameBlur})`,
    boxShadow: `0 0 ${(GLOW_BLUR_BASE * factor).toFixed(1)}px rgba(255, 255, 255, .35), 0 14px 34px rgba(13, 27, 62, .28)`,
  }
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    const data = await api<{ modal_border_transparency: number; modal_border_blur_factor: number; can_edit: boolean }>('/tenant-ui/prefs')
    canEdit.value = !!data.can_edit
    savedValue.value = data.modal_border_transparency
    value.value = data.modal_border_transparency
    savedBlurFactor.value = data.modal_border_blur_factor
    blurFactor.value = data.modal_border_blur_factor
  } catch (e) {
    error.value = (e as Error).message || '加载系统设置失败'
  } finally {
    loading.value = false
  }
}

async function save(overrideTransparency?: number, overrideBlurFactor?: number) {
  const targetTransparency = Math.round(overrideTransparency ?? value.value)
  const targetBlurFactor = Math.round(overrideBlurFactor ?? blurFactor.value)
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const data = await api<{ message: string; modal_border_transparency: number; modal_border_blur_factor: number }>('/tenant-ui/prefs', {
      method: 'PUT',
      body: JSON.stringify({
        modal_border_transparency: targetTransparency,
        modal_border_blur_factor: targetBlurFactor,
        reason: '租户管理员调整弹出窗口边框透明度与模糊因子',
      }),
    })
    savedValue.value = data.modal_border_transparency
    value.value = data.modal_border_transparency
    savedBlurFactor.value = data.modal_border_blur_factor
    blurFactor.value = data.modal_border_blur_factor
    applyModalBorderAppearance(data.modal_border_transparency, data.modal_border_blur_factor)
    notice.value = data.message || '系统设置已保存'
  } catch (e) {
    error.value = (e as Error).message || '保存失败'
  } finally {
    saving.value = false
  }
}

function resetDefault() {
  void save(MODAL_BORDER_TRANSPARENCY_DEFAULT, MODAL_BORDER_BLUR_FACTOR_DEFAULT)
}

onMounted(load)
</script>

<template>
  <div class="page-header">
    <div><h1>系统设置</h1><p>本厂界面外观设置，仅租户管理员可修改，保存后作用于本厂所有用户</p></div>
    <button class="button secondary" @click="load">刷新</button>
  </div>
  <div v-if="error" class="notice error">{{ error }}</div>
  <div v-if="notice" class="notice success">{{ notice }}</div>
  <div v-if="!loading && !canEdit" class="notice">仅租户管理员（本厂管理员）可修改系统设置，当前账号只能查看。</div>

  <section class="panel">
    <div class="panel-header">
      <h2>弹出窗口边框</h2>
      <span class="status" :class="{ active: isDefault }">{{ isDefault ? '平台默认' : '自定义' }}</span>
    </div>
    <div class="panel-body">
      <p class="text-muted" style="margin-top:0">
        弹出窗口（对话框）外框为白色描边。透明度 <strong>0%</strong> 表示边框完全不透明，<strong>100%</strong> 表示边框完全透明（看不到边框）；
        平台的默认透明度为 <strong>{{ MODAL_BORDER_TRANSPARENCY_DEFAULT }}%</strong>。
      </p>
      <div class="opacity-row">
        <label class="opacity-label">边框透明度</label>
        <input
          v-model.number="value"
          class="opacity-range"
          type="range"
          min="0"
          max="100"
          step="1"
          :disabled="!canEdit || saving || loading"
        >
        <span class="opacity-value">{{ value }}%</span>
      </div>
      <p class="text-muted" style="margin:14px 0 0">
        模糊因子是边框模糊程度的倍数：<strong>100%</strong> 为平台默认的边框磨砂与白色光晕，<strong>0%</strong> 完全清晰，
        最大可调到 <strong>300%</strong>（边框更柔和）。
      </p>
      <div class="opacity-row">
        <label class="opacity-label">边框模糊因子</label>
        <input
          v-model.number="blurFactor"
          class="opacity-range"
          type="range"
          min="0"
          max="300"
          step="5"
          :disabled="!canEdit || saving || loading"
        >
        <span class="opacity-value">{{ blurFactor }}%</span>
      </div>
      <div class="opacity-preview">
        <div class="preview-stage">
          <div class="preview-modal" :style="previewStyle">
            <div class="preview-modal-inner">
              <strong>弹出窗口预览</strong>
              <small>透明度 {{ value }}% · 模糊因子 {{ blurFactor }}%</small>
            </div>
          </div>
        </div>
      </div>
      <div class="opacity-actions">
        <button class="button" :disabled="!canEdit || saving || loading || !dirty" @click="save()">
          {{ saving ? '保存中…' : '保存设置' }}
        </button>
        <button class="button secondary" :disabled="!canEdit || saving || loading || isDefault" @click="resetDefault">
          恢复默认（{{ MODAL_BORDER_TRANSPARENCY_DEFAULT }}% / {{ MODAL_BORDER_BLUR_FACTOR_DEFAULT }}%）
        </button>
        <span v-if="dirty" class="text-muted">有未保存的改动</span>
      </div>
    </div>
  </section>
</template>

<style scoped>
.opacity-row{display:flex;align-items:center;gap:14px;max-width:520px}
.opacity-label{min-width:96px;font-size:13px;color:#41537e;font-weight:500}
.opacity-range{flex:1;padding:0;border:0;background:transparent;accent-color:#2563eb;cursor:pointer}
.opacity-range:disabled{cursor:not-allowed;opacity:.6}
.opacity-value{min-width:52px;text-align:right;font-weight:600;font-variant-numeric:tabular-nums;color:#17255f}
.opacity-preview{margin-top:18px;max-width:520px}
.preview-stage{display:grid;place-items:center;padding:26px 18px;border-radius:14px;
  background:linear-gradient(145deg,#102a56,#155eef);border:1px solid #cfd8e6}
.preview-modal{position:relative;width:min(260px,100%);padding:8px;border:1px solid;border-radius:16px;
  background:rgba(255,255,255,.26)}
.preview-modal-inner{background:rgba(255,255,255,.82);border-radius:11px;padding:14px 16px;text-align:center;color:#17255f}
.preview-modal-inner small{display:block;margin-top:6px;color:#7b8ab0;font-size:11px}
.opacity-actions{display:flex;align-items:center;gap:10px;margin-top:16px;flex-wrap:wrap}
</style>
