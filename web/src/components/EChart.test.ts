import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'

const setOption = vi.fn()
const resize = vi.fn()
const dispose = vi.fn()
const init = vi.fn((_element: HTMLElement) => ({ setOption, resize, dispose }))
const use = vi.fn()

vi.mock('echarts/core', () => ({ use: (...a: any[]) => use(...a), init: (element: HTMLElement) => init(element) }))
vi.mock('echarts/charts', () => ({ LineChart: 'LineChart', BarChart: 'BarChart', PieChart: 'PieChart' }))
vi.mock('echarts/components', () => ({ GridComponent: 'Grid', TooltipComponent: 'Tooltip', LegendComponent: 'Legend' }))
vi.mock('echarts/renderers', () => ({ CanvasRenderer: 'Canvas' }))

import EChart from './EChart.vue'

enableAutoUnmount(afterEach) // 每个用例后自动卸载，避免上一用例的 window 监听残留

beforeEach(() => {
  init.mockClear()
  setOption.mockClear()
  resize.mockClear()
  dispose.mockClear()
  use.mockClear()
})

describe('EChart 组件（按需引入 echarts）', () => {
  it('挂载时用 echarts/core 初始化并 setOption(e, true)', async () => {
    const option = { xAxis: { type: 'category', data: ['a'] }, series: [{ type: 'line', data: [1] }] }
    const w = mount(EChart, { props: { option, height: '300px' } })
    await w.vm.$nextTick()
    expect(use).toHaveBeenCalled() // 按需注册图表/组件/renderer
    expect(init).toHaveBeenCalledTimes(1)
    expect(setOption).toHaveBeenCalledWith(option, true)
    expect(w.element.getAttribute('style')).toContain('height: 300px')
  })

  it('option 变化时重新 setOption 但复用同一个实例', async () => {
    const w = mount(EChart, { props: { option: { a: 1 } } })
    await w.vm.$nextTick()
    const next = { a: 2 }
    await w.setProps({ option: next })
    expect(init).toHaveBeenCalledTimes(1)
    expect(setOption).toHaveBeenLastCalledWith(next, true)
  })

  it('窗口 resize 时调用 chart.resize，卸载时 dispose 并移除监听', async () => {
    const w = mount(EChart, { props: { option: {} } })
    await w.vm.$nextTick()
    window.dispatchEvent(new Event('resize'))
    expect(resize).toHaveBeenCalled()
    w.unmount()
    expect(dispose).toHaveBeenCalled()
    resize.mockClear()
    window.dispatchEvent(new Event('resize'))
    expect(resize).not.toHaveBeenCalled()
  })
})
