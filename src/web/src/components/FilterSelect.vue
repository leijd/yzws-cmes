<script lang="ts">
let activeFilterSelectClose: (() => void) | null = null
</script>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'

const props = withDefaults(defineProps<{
  modelValue?: string | number | null
  options: { value: any; label: string }[]
  placeholder?: string
  allowCreate?: boolean
  wide?: boolean
  display?: string | null
  panelWidth?: number | 'viewport'
  wrap?: boolean
}>(), { placeholder: '请选择', allowCreate: false, wide: false, display: null, panelWidth: 0, wrap: false })
const emit = defineEmits<{ 'update:modelValue': [any]; change: [any] }>()

const open = ref(false)
const keyword = ref('')
const pos = ref({ left: 0, top: 0 })
const searchInput = ref<HTMLInputElement>()

const current = computed(() => props.options.find(o => o.value === props.modelValue))
const display = computed(() => props.display !== null && props.display !== undefined
  ? props.display
  : current.value?.label || (props.allowCreate && typeof props.modelValue === 'string' && props.modelValue !== '' ? props.modelValue : ''))
const filtered = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  return kw ? props.options.filter(o => o.label.toLowerCase().includes(kw)) : props.options
})
const panelStyle = computed(() => ({
  left: `${pos.value.left}px`,
  top: `${pos.value.top}px`,
  width: props.panelWidth === 'viewport' ? 'min(1400px, calc(100vw - 32px))' : Number(props.panelWidth) > 0 ? `${props.panelWidth}px` : undefined,
}))

function close() {
  open.value = false
  if (activeFilterSelectClose === close) activeFilterSelectClose = null
}
async function toggle(event: MouseEvent) {
  if (open.value) { close(); return }
  const rect = (event.currentTarget as HTMLElement).getBoundingClientRect()
  const viewport = props.panelWidth === 'viewport'
  const width = viewport ? Math.min(1400, window.innerWidth - 32) : Math.max(rect.width, Number(props.panelWidth) || 260)
  const height = 320
  const below = rect.bottom + 6
  const left = viewport ? Math.max(16, (window.innerWidth - width) / 2) : Math.min(rect.left, window.innerWidth - width - 8)
  pos.value = { left, top: below + height > window.innerHeight - 8 ? Math.max(8, rect.top - height - 6) : below }
  keyword.value = ''
  activeFilterSelectClose?.()
  open.value = true
  activeFilterSelectClose = close
  await nextTick()
  searchInput.value?.focus()
}
function choose(option: { value: any; label: string }) {
  emit('update:modelValue', option.value)
  emit('change', option.value)
  close()
}
function onTyped(event: Event) {
  const value = (event.target as HTMLInputElement).value
  emit('update:modelValue', value)
  emit('change', value)
}
function commitTyped() {
  // 手填文本保持为值本身，由使用方决定如何解析成主数据 ID
  close()
}
function onDocumentMouseDown(event: MouseEvent) {
  const target = event.target as HTMLElement
  if (!target.closest('.filter-select') && !target.closest('.fs-panel')) close()
}
function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') close()
}
onMounted(() => {
  document.addEventListener('mousedown', onDocumentMouseDown)
  window.addEventListener('keydown', onKeydown)
})
onBeforeUnmount(() => {
  if (activeFilterSelectClose === close) activeFilterSelectClose = null
  document.removeEventListener('mousedown', onDocumentMouseDown)
  window.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <span class="filter-select" :class="{ wide }">
    <input v-if="allowCreate" :value="display" :placeholder="placeholder" @input="onTyped" @blur="commitTyped" @focus="open && close()">
    <input v-else :value="display" :placeholder="placeholder" readonly @click="toggle">
    <button v-if="allowCreate" type="button" class="fs-toggle" @click="toggle" aria-label="展开选项">▾</button>
    <Teleport to="body">
      <div v-if="open" class="fs-panel" :class="{ wrap }" :style="panelStyle">
        <input ref="searchInput" v-model="keyword" class="fs-search" placeholder="输入关键字筛选">
        <div class="fs-options">
          <button
            v-for="option in filtered"
            :key="String(option.value)"
            type="button"
            :class="{ active: option.value === modelValue }"
            @click="choose(option)"
          >{{ option.label }}</button>
          <div v-if="!filtered.length" class="fs-empty">无匹配项</div>
        </div>
      </div>
    </Teleport>
  </span>
</template>

<style scoped>
.filter-select { position: relative; display: inline-block; }
.filter-select > input { cursor: pointer; min-width: 160px; }
.filter-select.wide, .filter-select.wide > input { width: 100%; min-width: 320px; }
.filter-select > input:not([readonly]) { padding-right: 28px; }
.fs-toggle { position: absolute; right: 4px; top: 50%; transform: translateY(-50%); border: 0; background: transparent; color: #7b8ab0; padding: 2px 6px; cursor: pointer; }
.fs-panel {
  position: fixed; z-index: 9000; min-width: 260px; max-width: 380px; background: #fff;
  border: 1px solid #e4e9f0; border-radius: 10px; box-shadow: 0 12px 32px rgba(16, 24, 40, 0.18);
  padding: 10px; font-size: 12pt;
}
.fs-panel.wrap { max-width: none; }
.fs-search { width: 100%; margin-bottom: 8px; font-size: 12pt; }
.fs-options { display: flex; flex-direction: column; gap: 2px; max-height: 250px; overflow: auto; }
.fs-options button {
  flex: 0 0 auto;
  border: 0; background: transparent; text-align: left; padding: 9px 10px; border-radius: 7px;
  font-size: 12pt; line-height: 1.4; color: #344054; cursor: pointer; white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
}
.fs-panel.wrap .fs-options button { white-space: normal; overflow: visible; text-overflow: clip; line-height: 1.5; }
.fs-options button:hover { background: #eff4ff; }
.fs-options button.active { background: var(--primary, #155eef); color: #fff; }
.fs-empty { padding: 18px; text-align: center; color: #98a2b3; font-size: 12pt; }
</style>
