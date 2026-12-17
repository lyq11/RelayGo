import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import StatCard from './StatCard.vue'

describe('StatCard', () => {
  it('渲染标题与数值', () => {
    const w = mount(StatCard, { props: { label: '总请求数', value: 12345 } })
    expect(w.find('.label').text()).toBe('总请求数')
    expect(w.find('.value').text()).toBe('12345')
    expect(w.find('.sub').exists()).toBe(false)
  })

  it('有副标题时展示副标题，并支持自定义颜色', () => {
    const w = mount(StatCard, { props: { label: '成本', value: '$1.50', sub: '含缓存', color: '#f56c6c' } })
    expect(w.find('.sub').text()).toBe('含缓存')
    expect(w.find('.value').attributes('style')).toContain('color: rgb(245, 108, 108)')
  })

  it('props 变化时响应式更新', async () => {
    const w = mount(StatCard, { props: { label: 'l', value: 1 } })
    await w.setProps({ value: 2, sub: 's' })
    expect(w.find('.value').text()).toBe('2')
    expect(w.find('.sub').text()).toBe('s')
  })
})
