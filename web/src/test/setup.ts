// Vitest 全局准备：补齐 jsdom 缺失的浏览器 API（Element Plus 依赖），并清理测试间的本地状态。
import { afterEach, beforeEach } from 'vitest'

// Node 26 自带一个实验性的 localStorage 全局（没开 --localstorage-file 时是 undefined），
// 在 jsdom 环境里会盖住 window.localStorage，导致业务代码里的 localStorage.xxx 报错。
// 这里在缺失时补一个内存实现（行为与 Storage 接口一致），测试断言的是存取逻辑而非浏览器存储实现。
function memoryStorage(): Storage {
  const m = new Map<string, string>()
  return {
    getItem: (k: string) => (m.has(k) ? (m.get(k) as string) : null),
    setItem: (k: string, v: string) => {
      m.set(k, String(v))
    },
    removeItem: (k: string) => {
      m.delete(k)
    },
    clear: () => {
      m.clear()
    },
    key: (i: number) => Array.from(m.keys())[i] ?? null,
    get length() {
      return m.size
    },
  } as Storage
}
for (const name of ['localStorage', 'sessionStorage'] as const) {
  if (!(globalThis as any)[name]) {
    Object.defineProperty(globalThis, name, { value: memoryStorage(), writable: true, configurable: true })
  }
  if (typeof window !== 'undefined' && !(window as any)[name]) {
    Object.defineProperty(window, name, { value: (globalThis as any)[name], writable: true, configurable: true })
  }
}

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}
if (!(globalThis as any).ResizeObserver) {
  ;(globalThis as any).ResizeObserver = ResizeObserverStub
}
if (!(globalThis as any).IntersectionObserver) {
  ;(globalThis as any).IntersectionObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
    takeRecords() {
      return []
    }
  }
}
if (!window.matchMedia) {
  window.matchMedia = ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener() {},
    removeListener() {},
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent() {
      return false
    },
  })) as any
}
// Element Plus 的 el-table / popper 会在 jsdom 里读 scrollTo / requestAnimationFrame
if (!Element.prototype.scrollTo) {
  ;(Element.prototype as any).scrollTo = () => {}
}
if (!globalThis.requestAnimationFrame) {
  ;(globalThis as any).requestAnimationFrame = (cb: FrameRequestCallback) => setTimeout(() => cb(Date.now()), 0) as any
  ;(globalThis as any).cancelAnimationFrame = (id: any) => clearTimeout(id)
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  document.body.innerHTML = ''
})

afterEach(() => {
  localStorage.clear()
  sessionStorage.clear()
})
