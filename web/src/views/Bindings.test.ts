import { afterEach, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises } from '@vue/test-utils'
import { mountWithApp } from '../test/mount'
import Bindings from './Bindings.vue'
import { api } from '../api/client'

vi.mock('../element', () => ({
  ElLoading: { install: () => {} },
  ElMessage: { error: vi.fn() },
  ElMessageBox: { confirm: vi.fn() },
}))

vi.mock('../api/client', () => ({ api: {
  listBindings: vi.fn(async () => ({ items: [] })),
  modelHealth: vi.fn(async () => ({ items: {} })),
  listSites: vi.fn(async () => ({ items: [{ id: 1, enabled: true }, { id: 2, enabled: false }] })),
  listSiteModels: vi.fn(),
} }))

enableAutoUnmount(afterEach)

it('separates list timeouts from actual request latency', async () => {
  const w = mountWithApp(Bindings)
  await flushPromises()
  const vm = w.vm as any
  const target = { enabled: true, site_enabled: true, model_enabled: true, site_model_id: 7 }
  const probe = { state: 'timeout', latency_ms: 5000, checked_at: new Date().toISOString() }
  vm.health = { 7: probe }
  expect(vm.healthBadge(target).type).toBe('warning')
  expect(vm.observationText(probe)).toContain('列表超时')
  expect(vm.observationText(probe)).not.toContain('5000 ms')
  vm.health[7] = { ...probe, state: 'ok', latency_ms: 123, probe }
  expect(vm.healthBadge(target).type).toBe('success')
  expect(vm.observationText(vm.health[7])).toContain('实际请求 · 123 ms')
})

it('refreshes primary and backup choices and excludes disabled models and sites', async () => {
  const live = { id: 1, site_id: 1, enabled: true, site_name: 'A', upstream_name: 'live' }
  const models = vi.mocked(api.listSiteModels)
  models.mockResolvedValue({ items: [live, { ...live, id: 2, enabled: false }, { ...live, id: 3, site_id: 2 }] })
  const w = mountWithApp(Bindings)
  await flushPromises()
  const vm = w.vm as any
  await vm.openAddTarget({ id: 5 }, false)
  expect(vm.targetOptions).toEqual([live])
  const replacement = { ...live, id: 4, upstream_name: 'new' }
  models.mockResolvedValueOnce({ items: [replacement] })
  const pending = vm.openAddTarget({ id: 5 }, true)
  expect(vm.targetOptions).toEqual([])
  await pending
  expect(vm.targetOptions).toEqual([replacement])
  expect(vm.targetForm.backup).toBe(true)
})
