<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'

/** 流程图/图表渲染：把回答里的 Mermaid 代码块渲染成 SVG；渲染失败时回退显示源码。
 *  mermaid 体积较大，按需动态加载；饼图使用彩色主题，其余图表保持中性主题。
 *  窄面板里图形会被压缩，因此按原始尺寸渲染 + 横向滚动，点击可放大查看。 */
const props = defineProps<{ code: string }>()

const host = ref<HTMLElement | null>(null)
const failed = ref(false)
const zoomed = ref(false)
let seq = 0

/** 饼图配色：鲜艳的 12 色循环（Mermaid 默认中性主题是灰度的）。 */
const PIE_PALETTE = ['#3b82f6', '#f59e0b', '#10b981', '#ef4444', '#8b5cf6', '#06b6d4', '#f97316', '#84cc16', '#ec4899', '#14b8a6', '#a855f7', '#eab308']
const pieTheme: Record<string, string> = {
  pieStrokeColor: '#ffffff',
  pieStrokeWidth: '2px',
  pieOuterStrokeWidth: '2px',
  pieOuterStrokeColor: '#475569',
  pieTitleTextSize: '14px',
  pieSectionTextSize: '12px',
  pieLegendTextSize: '12px',
  pie1: PIE_PALETTE[0], pie2: PIE_PALETTE[1], pie3: PIE_PALETTE[2], pie4: PIE_PALETTE[3],
  pie5: PIE_PALETTE[4], pie6: PIE_PALETTE[5], pie7: PIE_PALETTE[6], pie8: PIE_PALETTE[7],
  pie9: PIE_PALETTE[8], pie10: PIE_PALETTE[9], pie11: PIE_PALETTE[10], pie12: PIE_PALETTE[11],
}

/* 串行渲染：mermaid.initialize 是全局状态，避免并发的多张图互相覆盖配置。 */
let queue: Promise<void> = Promise.resolve()

async function renderOne(code: string) {
  if (!host.value) return
  const mermaid = (await import('mermaid')).default
  const isPie = /^\s*pie\b/.test(code)
  mermaid.initialize({
    startOnLoad: false,
    securityLevel: 'strict',
    theme: isPie ? 'default' : 'neutral',
    themeVariables: isPie ? pieTheme : undefined,
    flowchart: { curve: 'basis', useMaxWidth: false },
    fontFamily: 'inherit',
  })
  const id = `kb-mermaid-${Date.now()}-${seq++}`
  const { svg } = await mermaid.render(id, code)
  if (host.value) {
    host.value.innerHTML = svg
    // 图表类（饼图等）加一个标记，用于立体阴影样式
    const el = host.value.querySelector('svg')
    if (el && isPie) el.classList.add('kb-pie')
  }
}

async function render() {
  const code = props.code.trim()
  if (!code) return
  queue = queue.then(async () => {
    try {
      await renderOne(code)
      failed.value = false
    } catch {
      failed.value = true
      if (host.value) host.value.textContent = ''
    }
  })
  await queue
}

watch(() => props.code, () => { void render() }, { flush: 'post' })
onBeforeUnmount(() => { if (host.value) host.value.innerHTML = '' })

// 首次挂载后渲染
watch(host, el => { if (el) void render() }, { flush: 'post' })
</script>

<template>
  <div class="kb-mermaid" :class="{ zoomed }">
    <div v-show="!failed" ref="host" class="kb-mermaid-svg" :title="zoomed ? '点击还原' : '点击放大'" @click="zoomed = !zoomed"></div>
    <pre v-if="failed" class="kb-mermaid-src">{{ code }}</pre>
  </div>
</template>

<style scoped>
.kb-mermaid { width: 100%; overflow: auto; background: #fff; border: 1px solid #e2e8f0; border-radius: 8px; padding: 6px; margin: 4px 0; }
.kb-mermaid-svg { display: block; width: max-content; min-width: 100%; cursor: zoom-in; }
.kb-mermaid-svg :deep(svg) { height: auto; }
/* 饼图“立体感”：扇区描白边 + 投影（Mermaid 只支持 2D，用阴影模拟厚度感） */
.kb-mermaid-svg :deep(svg.kb-pie) { filter: drop-shadow(0 6px 4px rgba(15, 23, 42, .3)); }
.kb-mermaid-svg :deep(svg.kb-pie .pieCircle) { filter: drop-shadow(0 2px 1px rgba(15, 23, 42, .25)); }
/* 放大：铺满视口，便于看清节点与箭头 */
.kb-mermaid.zoomed { position: fixed; inset: 24px; z-index: 4000; padding: 16px; box-shadow: 0 20px 60px rgba(13, 27, 62, .35); background: #fff; }
.kb-mermaid.zoomed .kb-mermaid-svg { cursor: zoom-out; }
.kb-mermaid-src { margin: 0; font-size: 12px; white-space: pre-wrap; word-break: break-all; color: #475569; }
</style>
