import { money } from '../money'

export interface ImportRow {
  row_no: number | string
  product_code?: string
  product_name?: string
  style_name?: string
  sequence_no?: string | number
  process_name?: string
  unit_price?: string
  report_ratio?: string
  description?: string
  customer?: string
  [key: string]: unknown
}

function compressSequenceLabels(labels: unknown[]): string {
  const numbers: number[] = []
  const others: string[] = []
  for (const value of labels) {
    const text = String(value ?? '').trim()
    if (!text) continue
    if (/^\d+$/.test(text)) numbers.push(Number(text))
    else if (!others.includes(text)) others.push(text)
  }
  const sorted = [...new Set(numbers)].sort((a, b) => a - b)
  const parts: string[] = []
  if (sorted.length) {
    let start = sorted[0], end = sorted[0]
    for (let i = 1; i < sorted.length; i++) {
      if (sorted[i] === end + 1) end = sorted[i]
      else { parts.push(start === end ? String(start) : `${start}~${end}`); start = end = sorted[i] }
    }
    parts.push(start === end ? String(start) : `${start}~${end}`)
  }
  return [...parts, ...others].join(',')
}

export function groupImportRows(rows: ImportRow[]): ImportRow[] {
  const buckets = new Map<string, ImportRow & { rowNumbers: number[]; sequences: unknown[]; processes: string[]; prices: string[]; ratios: string[]; descriptions: string[] }>()
  for (const row of rows) {
    const key = String(row.product_code || '').trim() || `行${row.row_no}`
    let item = buckets.get(key)
    if (!item) {
      item = { ...row, rowNumbers: [], sequences: [], processes: [], prices: [], ratios: [], descriptions: [] }
      buckets.set(key, item)
    }
    item.rowNumbers.push(Number(row.row_no))
    item.sequences.push(row.sequence_no)
    const process = String(row.process_name ?? '').trim()
    const price = String(row.unit_price ?? '').trim() || '—'
    const ratio = String(row.report_ratio ?? '1').trim() || '1'
    item.processes.push(`${process}(${price === '—' ? price : money(price)})(${ratio})`)
    item.prices.push(price)
    item.ratios.push(ratio)
    const description = String(row.description ?? '').trim()
    if (description) item.descriptions.push(description)
  }
  return [...buckets.values()].map(item => {
    const rows = item.rowNumbers
    return {
      ...item,
      row_no: rows.length > 1 ? `${Math.min(...rows)}~${Math.max(...rows)}` : String(rows[0] ?? ''),
      sequence_no: compressSequenceLabels(item.sequences),
      process_name: item.processes.filter(Boolean).join('、'),
      unit_price: [...new Set(item.prices)].join('、'),
      description: [...new Set(item.descriptions)].join('；'),
    }
  })
}
