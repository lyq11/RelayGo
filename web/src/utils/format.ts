// 金额统一用「微美元」(1 USD = 1_000_000) 与后端一致
export function fmtUSD(micro?: number | null, digits = 6): string {
  const v = Number(micro || 0)
  const neg = v < 0
  const abs = Math.abs(v)
  const usd = abs / 1_000_000
  let s = usd.toFixed(digits)
  // 去掉多余的 0，但至少保留 2 位小数
  s = s.replace(/(\.\d{2}\d*?)0+$/, '$1').replace(/\.$/, '.00')
  return (neg ? '-$' : '$') + s
}

export function toMicro(usd: number | string): number {
  return Math.round(Number(usd || 0) * 1_000_000)
}

export function fromMicro(micro?: number | null): number {
  return Number(micro || 0) / 1_000_000
}

export function fmtInt(n?: number | null): string {
  return Number(n || 0).toLocaleString('en-US')
}

export function fmtTime(s?: string | null): string {
  if (!s) return '-'
  const d = new Date(s)
  if (isNaN(d.getTime())) return String(s)
  const p = (x: number) => String(x).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

export function fmtMs(ms?: number | null): string {
  const v = Number(ms || 0)
  if (v < 1000) return `${v} ms`
  return `${(v / 1000).toFixed(2)} s`
}

export function fmtPercent(v?: number | null): string {
  return `${(Number(v || 0) * 100).toFixed(1)}%`
}

export function dateRangeToParams(range: [Date, Date] | null): { from?: string; to?: string } {
  if (!range || !range[0] || !range[1]) return {}
  const start = new Date(range[0])
  start.setHours(0, 0, 0, 0)
  const end = new Date(range[1])
  end.setHours(23, 59, 59, 999)
  return { from: start.toISOString(), to: end.toISOString() }
}

export function lastDays(n: number): [Date, Date] {
  const end = new Date()
  const start = new Date()
  start.setDate(start.getDate() - (n - 1))
  return [start, end]
}

export function copyText(text: string): Promise<void> {
  if (navigator.clipboard?.writeText) return navigator.clipboard.writeText(text)
  const ta = document.createElement('textarea')
  ta.value = text
  document.body.appendChild(ta)
  ta.select()
  document.execCommand('copy')
  document.body.removeChild(ta)
  return Promise.resolve()
}
