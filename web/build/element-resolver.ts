// Element Plus 按需引入解析器（F10）。
//
// 为什么不用官方 ElementPlusResolver：它对 2.x 会从 `element-plus/es` 桶入口导入，
// 桶入口里每个组件都带 `withInstall(...)` 这类有副作用的语句，打包器摇不掉未使用的组件，
// 整库（~860KB）依然进包。
//
// 这里解析到 `element-plus/es/components/<dir>/index.mjs` 深路径，并按需带上
// `es/components/<name>/style/css.mjs`（含 base 与依赖组件样式）。
// 注意子组件（ElFormItem / ElTableColumn / ElOption ...）在 es/components 下没有独立入口，
// 必须从父组件入口导入 —— 所以这里扫描各入口的导出表建立「导出名 → 入口目录」索引。
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { createRequire } from 'node:module'

export function kebabOf(name: string): string {
  return name
    .slice(2)
    .replace(/([a-z0-9])([A-Z])/g, '$1-$2')
    .replace(/([A-Z])([A-Z][a-z])/g, '$1-$2')
    .toLowerCase()
}

export function buildElementExportIndex(pkgRoot: string): Map<string, string> {
  const index = new Map<string, string>()
  const dir = `${pkgRoot}es/components`
  let dirs: string[] = []
  try {
    dirs = readdirSync(dir, { withFileTypes: true })
      .filter((d) => d.isDirectory())
      .map((d) => d.name)
  } catch {
    return index
  }
  for (const name of dirs) {
    const entry = `${dir}/${name}/index.mjs`
    if (!existsSync(entry)) continue
    let src = ''
    try {
      src = readFileSync(entry, 'utf8')
    } catch {
      continue
    }
    // 入口文件末尾形如：export { ElForm, ElForm as default, ElFormItem, ... }
    const re = /export\s*\{([^}]*)\}/g
    let m: RegExpExecArray | null
    while ((m = re.exec(src))) {
      for (const raw of m[1].split(',')) {
        const exported = raw.trim().split(/\s+as\s+/).pop()?.trim() || ''
        if (/^El[A-Z]/.test(exported) && !index.has(exported)) {
          index.set(exported, name)
        }
      }
    }
  }
  return index
}

export function elementPkgRoot(): string {
  const require = createRequire(import.meta.url)
  return require.resolve('element-plus/package.json').replace(/package\.json$/, '')
}

export function elementDeepResolver(pkgRoot: string = elementPkgRoot()) {
  const compRoot = `${pkgRoot}es/components`
  const exportIndex = buildElementExportIndex(pkgRoot)

  return {
    type: 'component' as const,
    resolve(name: string) {
      if (!/^El[A-Z]/.test(name)) return
      const kebab = kebabOf(name)
      // 优先用导出索引找到真正导出该组件的入口目录；退而求其次用同名目录
      const dir = exportIndex.get(name) || kebab
      if (!existsSync(`${compRoot}/${dir}/index.mjs`)) return
      const styleEntry = `${compRoot}/${kebab}/style/css.mjs`
      return {
        name,
        from: `element-plus/es/components/${dir}/index.mjs`,
        sideEffects: existsSync(styleEntry) ? `element-plus/es/components/${kebab}/style/css.mjs` : undefined,
      }
    },
  }
}
