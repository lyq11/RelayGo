import { describe, expect, it, vi } from 'vitest'
import {
  copyText,
  dateRangeToParams,
  fmtInt,
  fmtMs,
  fmtPercent,
  fmtTime,
  fmtUSD,
  fromMicro,
  lastDays,
  toMicro,
} from './format'

describe('fmtUSD（微美元 → 美元展示）', () => {
  it('零与小额', () => {
    expect(fmtUSD(0)).toBe('$0.00')
    expect(fmtUSD(104)).toBe('$0.000104')
    expect(fmtUSD(100_000)).toBe('$0.10')
  })
  it('常见金额并去掉多余 0（至少保留 2 位小数）', () => {
    expect(fmtUSD(1_500_000)).toBe('$1.50')
    expect(fmtUSD(1_000_000)).toBe('$1.00')
    expect(fmtUSD(1_230_000)).toBe('$1.23')
    expect(fmtUSD(1_234_567)).toBe('$1.234567')
  })
  it('负数与空值', () => {
    expect(fmtUSD(-2_000_000)).toBe('-$2.00')
    expect(fmtUSD(null)).toBe('$0.00')
    expect(fmtUSD(undefined)).toBe('$0.00')
  })
})

describe('微美元与美元互转', () => {
  it('toMicro 避免浮点误差（四舍五入到整数微美元）', () => {
    expect(toMicro('0.5')).toBe(500_000)
    expect(toMicro(1.1)).toBe(1_100_000)
    expect(toMicro(0.000001)).toBe(1)
    expect(toMicro(0)).toBe(0)
  })
  it('fromMicro', () => {
    expect(fromMicro(1_500_000)).toBe(1.5)
    expect(fromMicro(null)).toBe(0)
  })
})

describe('fmtInt / fmtPercent / fmtMs', () => {
  it('千分位整数', () => {
    expect(fmtInt(1234567)).toBe('1,234,567')
    expect(fmtInt(null)).toBe('0')
  })
  it('百分比保留 1 位', () => {
    expect(fmtPercent(0.1234)).toBe('12.3%')
    expect(fmtPercent(1)).toBe('100.0%')
  })
  it('毫秒与秒', () => {
    expect(fmtMs(999)).toBe('999 ms')
    expect(fmtMs(1500)).toBe('1.50 s')
  })
})

describe('fmtTime', () => {
  it('空值与非法值', () => {
    expect(fmtTime(null)).toBe('-')
    expect(fmtTime(undefined)).toBe('-')
    expect(fmtTime('not-a-date')).toBe('not-a-date')
  })
  it('格式化为本地时间 YYYY-MM-DD HH:mm:ss', () => {
    const iso = '2026-01-02T03:04:05'
    const d = new Date(iso)
    const p = (x: number) => String(x).padStart(2, '0')
    const want = `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
    expect(fmtTime(iso)).toBe(want)
  })
})

describe('日期区间工具', () => {
  it('dateRangeToParams 覆盖整天（00:00:00 ~ 23:59:59.999）', () => {
    const params = dateRangeToParams([new Date(2026, 0, 1), new Date(2026, 0, 3)])
    const start = new Date(2026, 0, 1, 0, 0, 0, 0)
    const end = new Date(2026, 0, 3, 23, 59, 59, 999)
    expect(params.from).toBe(start.toISOString())
    expect(params.to).toBe(end.toISOString())
  })
  it('dateRangeToParams 空值返回空对象', () => {
    expect(dateRangeToParams(null)).toEqual({})
  })
  it('lastDays 返回 N 天区间（含今天）', () => {
    const [start, end] = lastDays(7)
    expect(end.getTime() - start.getTime()).toBeGreaterThanOrEqual(6 * 24 * 3600 * 1000)
    expect(start.getDate()).not.toBe(end.getDate() + 1)
  })
})

describe('copyText', () => {
  it('优先使用 navigator.clipboard.writeText', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal('navigator', { clipboard: { writeText } })
    await copyText('sk-ml-secret')
    expect(writeText).toHaveBeenCalledWith('sk-ml-secret')
    vi.unstubAllGlobals()
  })
  it('没有 clipboard API 时回退到 execCommand', async () => {
    vi.stubGlobal('navigator', {})
    const execCommand = vi.fn().mockReturnValue(true)
    ;(document as any).execCommand = execCommand
    await copyText('fallback-text')
    expect(execCommand).toHaveBeenCalledWith('copy')
    vi.unstubAllGlobals()
  })
})
