import { ref } from 'vue'
import { api } from './api'

/**
 * 本厂系统设置（界面外观）：弹出窗口边框透明度与边框模糊因子。
 * - 由租户管理员在「系统设置」页统一配置，作用于本厂所有用户的弹出窗口（ModalDialog）外框；
 * - 透明度：0% = 边框完全不透明，100% = 边框完全透明（不可见），平台默认 38%；
 * - 模糊因子：平台默认模糊效果的倍数（%）。100% 保持默认的玻璃边框磨砂与白色光晕，
 *   0% 完全清晰，300% 最柔和；
 * - 本地缓存最近一次取值，避免刷新后弹窗边框先按默认值闪一下；接口读取失败时沿用缓存。
 */
export const MODAL_BORDER_TRANSPARENCY_DEFAULT = 38
export const MODAL_BORDER_BLUR_FACTOR_DEFAULT = 100
const ALPHA_CACHE_KEY = 'clothp_modal_border_transparency'
const BLUR_CACHE_KEY = 'clothp_modal_border_blur_factor'

function clampInt(value: number, min: number, max: number, fallback: number): number {
  const n = Number(value)
  if (!Number.isFinite(n)) return fallback
  return Math.min(max, Math.max(min, Math.round(n)))
}

function readCache(key: string, def: number, min: number, max: number): number {
  try {
    const raw = Number(localStorage.getItem(key))
    return Number.isFinite(raw) && raw >= min && raw <= max ? Math.round(raw) : def
  } catch {
    return def
  }
}

/* 当前生效的边框设置，供设置页回显 */
export const modalBorderTransparency = ref(readCache(ALPHA_CACHE_KEY, MODAL_BORDER_TRANSPARENCY_DEFAULT, 0, 100))
export const modalBorderBlurFactor = ref(readCache(BLUR_CACHE_KEY, MODAL_BORDER_BLUR_FACTOR_DEFAULT, 0, 300))

/* 透明度换算成 --modal-border-alpha（边框 alpha），模糊因子换成分倍数 --modal-blur-factor，并缓存 */
export function applyModalBorderAppearance(transparency: number, blurFactor: number) {
  const alphaPercent = clampInt(transparency, 0, 100, MODAL_BORDER_TRANSPARENCY_DEFAULT)
  const factorPercent = clampInt(blurFactor, 0, 300, MODAL_BORDER_BLUR_FACTOR_DEFAULT)
  modalBorderTransparency.value = alphaPercent
  modalBorderBlurFactor.value = factorPercent
  if (typeof document !== 'undefined') {
    const root = document.documentElement.style
    root.setProperty('--modal-border-alpha', ((100 - alphaPercent) / 100).toFixed(2))
    root.setProperty('--modal-blur-factor', (factorPercent / 100).toFixed(2))
  }
  try {
    localStorage.setItem(ALPHA_CACHE_KEY, String(alphaPercent))
    localStorage.setItem(BLUR_CACHE_KEY, String(factorPercent))
  } catch {
    /* 隐私模式下写入失败可忽略 */
  }
}

/* 登录后读取本厂设置；未登录（登录页等独立页）恢复平台默认，避免沿用上一家厂的样式 */
export async function loadUiPrefs() {
  if (!localStorage.getItem('clothp_access_token')) {
    applyModalBorderAppearance(MODAL_BORDER_TRANSPARENCY_DEFAULT, MODAL_BORDER_BLUR_FACTOR_DEFAULT)
    return
  }
  try {
    const data = await api<{ modal_border_transparency?: number; modal_border_blur_factor?: number }>('/tenant-ui/prefs', {}, { silent: true })
    if (typeof data.modal_border_transparency === 'number' || typeof data.modal_border_blur_factor === 'number') {
      applyModalBorderAppearance(
        data.modal_border_transparency ?? modalBorderTransparency.value,
        data.modal_border_blur_factor ?? modalBorderBlurFactor.value,
      )
    }
  } catch {
    /* 读取失败沿用本地缓存，不阻塞页面 */
  }
}

if (typeof document !== 'undefined') {
  const hasToken = !!localStorage.getItem('clothp_access_token')
  applyModalBorderAppearance(
    hasToken ? modalBorderTransparency.value : MODAL_BORDER_TRANSPARENCY_DEFAULT,
    hasToken ? modalBorderBlurFactor.value : MODAL_BORDER_BLUR_FACTOR_DEFAULT,
  )
}
