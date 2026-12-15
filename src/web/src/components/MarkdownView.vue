<script setup lang="ts">
import { computed, defineComponent, h } from 'vue'
import MermaidDiagram from './MermaidDiagram.vue'

/** 轻量 Markdown 渲染：标题、表格、列表、代码块、加粗/行内代码、Mermaid 流程图。 */
const props = defineProps<{ text: string }>()

interface Seg { t: 'text' | 'b' | 'code'; v: string }
function inline(text: string): Seg[] {
  const out: Seg[] = []
  const re = /(\*\*[^*]+\*\*|`[^`]+`)/g
  let last = 0
  let m: RegExpExecArray | null
  while ((m = re.exec(text)) !== null) {
    if (m.index > last) out.push({ t: 'text', v: text.slice(last, m.index) })
    const s = m[0]
    if (s.startsWith('**')) out.push({ t: 'b', v: s.slice(2, -2) })
    else out.push({ t: 'code', v: s.slice(1, -1) })
    last = m.index + s.length
  }
  if (last < text.length) out.push({ t: 'text', v: text.slice(last) })
  return out
}

const Inline = defineComponent({
  props: { text: { type: String, default: '' } },
  setup(p) {
    return () => inline(p.text || '').map((s, i) => {
      if (s.t === 'b') return h('strong', { key: i }, s.v)
      if (s.t === 'code') return h('code', { key: i, class: 'md-inline-code' }, s.v)
      return s.v
    })
  },
})

type Block =
  | { type: 'mermaid'; content: string }
  | { type: 'code'; content: string }
  | { type: 'heading'; level: number; text: string }
  | { type: 'table'; header: string[]; rows: string[][] }
  | { type: 'list'; ordered: boolean; items: string[] }
  | { type: 'hr' }
  | { type: 'paragraph'; text: string }

function splitRow(line: string): string[] {
  let s = line.trim()
  if (s.startsWith('|')) s = s.slice(1)
  if (s.endsWith('|')) s = s.slice(0, -1)
  return s.split('|').map(c => c.trim())
}
function isSepRow(line: string): boolean {
  const t = line.trim()
  return /^\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?$/.test(t)
}

function parse(text: string): Block[] {
  const lines = (text || '').replace(/\r/g, '').split('\n')
  const out: Block[] = []
  let i = 0
  while (i < lines.length) {
    const line = lines[i]
    const trim = line.trim()
    // 代码块
    const fence = trim.match(/^```(\w*)/)
    if (fence) {
      const lang = fence[1].toLowerCase()
      const buf: string[] = []
      i++
      while (i < lines.length && !lines[i].trim().startsWith('```')) { buf.push(lines[i]); i++ }
      i++
      const content = buf.join('\n').trim()
      if (lang === 'mermaid' || lang === 'flow') out.push({ type: 'mermaid', content })
      else out.push({ type: 'code', content })
      continue
    }
    if (!trim) { i++; continue }
    const h = trim.match(/^(#{1,4})\s+(.*)$/)
    if (h) { out.push({ type: 'heading', level: h[1].length, text: h[2].trim() }); i++; continue }
    if (/^(-{3,}|\*{3,})$/.test(trim)) { out.push({ type: 'hr' }); i++; continue }
    // 表格
    if (trim.includes('|') && i + 1 < lines.length && isSepRow(lines[i + 1])) {
      const header = splitRow(trim)
      const rows: string[][] = []
      i += 2
      while (i < lines.length && lines[i].includes('|') && lines[i].trim()) {
        rows.push(splitRow(lines[i]))
        i++
      }
      out.push({ type: 'table', header, rows })
      continue
    }
    // 列表
    const ul = trim.match(/^[-*]\s+(.*)$/)
    const ol = trim.match(/^\d+[.)、]\s*(.*)$/)
    if (ul || ol) {
      const ordered = !!ol && !ul
      const items: string[] = []
      while (i < lines.length) {
        const t = lines[i].trim()
        const m = ordered ? t.match(/^\d+[.)、]\s*(.*)$/) : t.match(/^[-*]\s+(.*)$/)
        if (!m) break
        items.push(m[1])
        i++
      }
      out.push({ type: 'list', ordered, items })
      continue
    }
    // 段落（合并连续非空行）
    const buf: string[] = [trim]
    i++
    while (i < lines.length) {
      const t = lines[i].trim()
      if (!t || t.startsWith('#') || t.startsWith('```') || t.startsWith('|') || /^[-*]\s+/.test(t) || /^\d+[.)、]\s+/.test(t)) break
      buf.push(t)
      i++
    }
    out.push({ type: 'paragraph', text: buf.join(' ') })
  }
  return out
}

const blocks = computed(() => parse(props.text))
</script>

<template>
  <div class="md">
    <template v-for="(b, i) in blocks" :key="i">
      <MermaidDiagram v-if="b.type === 'mermaid'" :code="b.content" />
      <pre v-else-if="b.type === 'code'" class="md-code">{{ b.content }}</pre>
      <div v-else-if="b.type === 'heading'" class="md-heading" :class="'md-h' + b.level"><Inline :text="b.text" /></div>
      <table v-else-if="b.type === 'table'" class="md-table">
        <thead><tr><th v-for="(h, j) in b.header" :key="j"><Inline :text="h" /></th></tr></thead>
        <tbody><tr v-for="(r, j) in b.rows" :key="j"><td v-for="(c, k) in r" :key="k"><Inline :text="c" /></td></tr></tbody>
      </table>
      <ol v-else-if="b.type === 'list' && b.ordered" class="md-list"><li v-for="(it, j) in b.items" :key="j"><Inline :text="it" /></li></ol>
      <ul v-else-if="b.type === 'list'" class="md-list"><li v-for="(it, j) in b.items" :key="j"><Inline :text="it" /></li></ul>
      <hr v-else-if="b.type === 'hr'" class="md-hr" />
      <p v-else class="md-p"><Inline :text="b.type === 'paragraph' ? b.text : ''" /></p>
    </template>
  </div>
</template>

<style scoped>
.md { font-size: 12px; line-height: 1.6; color: #17255f; word-break: break-word; }
.md :deep(.md-p) { margin: 2px 0 4px; }
.md :deep(.md-heading) { margin: 6px 0 3px; font-weight: 700; color: #0f2a5c; }
.md :deep(.md-h1) { font-size: 13px; }
.md :deep(.md-h2) { font-size: 12.5px; }
.md :deep(.md-h3), .md :deep(.md-h4) { font-size: 12px; }
.md :deep(.md-list) { margin: 2px 0 4px; padding-left: 16px; }
.md :deep(.md-list li) { margin: 1px 0; }
.md :deep(.md-inline-code) { background: #eef4ff; color: #1d4ed8; border-radius: 4px; padding: 0 3px; font-size: 12px; font-family: Consolas, Menlo, monospace; }
.md :deep(.md-table) { width: 100%; border-collapse: collapse; margin: 4px 0 6px; font-size: 12px; display: block; overflow-x: auto; white-space: nowrap; }
.md :deep(.md-table th) { background: #eaf3ff; color: #1d4ed8; font-weight: 600; padding: 3px 6px; border: 1px solid #4b5563; text-align: left; }
.md :deep(.md-table td) { padding: 3px 6px; border: 1px solid #4b5563; color: #17255f; }
.md :deep(.md-code) { margin: 4px 0; padding: 6px; background: #f4f7fb; border-radius: 6px; overflow-x: auto; font-size: 12px; white-space: pre; }
.md :deep(.md-hr) { border: 0; border-top: 1px solid #e2e8f0; margin: 6px 0; }
</style>
