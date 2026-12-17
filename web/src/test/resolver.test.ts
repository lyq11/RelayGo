// 按需引入解析器的回归测试：
// 上一版直接按「组件名 → 同名目录」解析，导致 ElFormItem / ElTableColumn / ElOption 这类
// 没有独立入口的子组件解析失败（页面上会渲染成未解析的自定义元素）。
// 这里固定两条约束：1) 控制台用到的每个 el-* 组件都能解析到真实存在的入口文件；
// 2) 子组件解析到父组件入口，且带上自己的样式入口。
import { describe, expect, it } from 'vitest'
import { existsSync } from 'node:fs'
import { createRequire } from 'node:module'
import { dirname } from 'node:path'
import { elementDeepResolver, elementPkgRoot, kebabOf } from '../../build/element-resolver'

const require = createRequire(import.meta.url)
const pkgRoot = elementPkgRoot()
const resolver = elementDeepResolver(pkgRoot)

// 控制台模板里实际用到的组件（新增 el-* 用法时请同步这里）
const USED = [
  'ElAlert', 'ElAside', 'ElButton', 'ElCheckbox', 'ElCol', 'ElContainer', 'ElDatePicker',
  'ElDialog', 'ElDrawer', 'ElDropdown', 'ElDropdownItem', 'ElDropdownMenu', 'ElForm',
  'ElFormItem', 'ElHeader', 'ElIcon', 'ElInput', 'ElInputNumber', 'ElMain', 'ElMenu',
  'ElMenuItem', 'ElOption', 'ElPagination', 'ElProgress', 'ElRadioButton', 'ElRadioGroup',
  'ElRow', 'ElSelect', 'ElSubMenu', 'ElSwitch', 'ElTable', 'ElTableColumn', 'ElTag',
]

function resolveFile(from: string): string {
  // 把 'element-plus/es/...' 换成磁盘路径
  return `${pkgRoot}${from.replace(/^element-plus\//, '')}`
}

describe('Element Plus 按需解析器', () => {
  it('控制台用到的每个组件都能解析到存在入口与样式', () => {
    for (const name of USED) {
      const r: any = resolver.resolve(name)
      expect(r, `${name} 解析失败`).toBeTruthy()
      const entry = resolveFile(r.from)
      expect(existsSync(entry), `${name} → ${r.from} 文件不存在`).toBe(true)
      expect(r.sideEffects, `${name} 缺少样式入口`).toBeTruthy()
      expect(existsSync(resolveFile(r.sideEffects)), `${name} → ${r.sideEffects} 不存在`).toBe(true)
    }
  })

  it('子组件解析到父组件入口（form-item → form、table-column → table、option → select）', () => {
    expect((resolver.resolve('ElFormItem') as any).from).toBe('element-plus/es/components/form/index.mjs')
    expect((resolver.resolve('ElFormItem') as any).sideEffects).toBe('element-plus/es/components/form-item/style/css.mjs')
    expect((resolver.resolve('ElTableColumn') as any).from).toBe('element-plus/es/components/table/index.mjs')
    expect((resolver.resolve('ElTableColumn') as any).sideEffects).toBe('element-plus/es/components/table-column/style/css.mjs')
    expect((resolver.resolve('ElOption') as any).from).toBe('element-plus/es/components/select/index.mjs')
    expect((resolver.resolve('ElDropdownItem') as any).from).toBe('element-plus/es/components/dropdown/index.mjs')
    expect((resolver.resolve('ElMenuItem') as any).from).toBe('element-plus/es/components/menu/index.mjs')
  })

  it('独立组件解析到自己的入口', () => {
    expect((resolver.resolve('ElButton') as any).from).toBe('element-plus/es/components/button/index.mjs')
    expect((resolver.resolve('ElDatePicker') as any).from).toBe('element-plus/es/components/date-picker/index.mjs')
    expect((resolver.resolve('ElInputNumber') as any).from).toBe('element-plus/es/components/input-number/index.mjs')
  })

  it('非 Element 组件名返回 undefined（交给其它解析器/本地组件）', () => {
    expect(resolver.resolve('StatCard')).toBeUndefined()
    expect(resolver.resolve('MyComponent')).toBeUndefined()
    expect(resolver.resolve('EChart')).toBeUndefined()
  })

  it('kebab 转换', () => {
    expect(kebabOf('ElFormItem')).toBe('form-item')
    expect(kebabOf('ElTableColumn')).toBe('table-column')
    expect(kebabOf('ElInputNumber')).toBe('input-number')
    expect(kebabOf('ElDatePicker')).toBe('date-picker')
    expect(kebabOf('ElButton')).toBe('button')
  })

  it('解析到的入口里确实导出了同名组件（防止导出索引漂移）', () => {
    for (const name of USED) {
      const r: any = resolver.resolve(name)
      const src = require('node:fs').readFileSync(resolveFile(r.from), 'utf8')
      expect(src, `${name} 的入口 ${r.from} 未导出该组件`).toContain(name)
    }
  })
})

// 避免 dirname 未使用告警（保留给后续路径断言）
void dirname
