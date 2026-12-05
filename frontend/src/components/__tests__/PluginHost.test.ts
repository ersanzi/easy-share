import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import PluginHost from '../PluginHost.vue'
import type { PluginInfo } from '../../types/core'
const mocks = vi.hoisted(() => ({ pluginHostBase: vi.fn(), registerFrame: vi.fn(), unregisterFrame: vi.fn() }))
vi.mock('../../services/core', () => ({ core: mocks }))
vi.mock('../../composables/usePlugins', () => ({ usePlugins: () => mocks }))
const info: PluginInfo = { id: 'example', name: '示例', version: '1.0.0', entry: 'index.html', icon: '', description: '', builtin: false, disabled: false, permissions: [] }
const wrappers: ReturnType<typeof mount>[] = []
afterEach(() => { wrappers.forEach(w => w.unmount()); wrappers.length = 0; vi.useRealTimers(); vi.clearAllMocks() })
const open = () => { const w = mount(PluginHost, { props: { info } }); wrappers.push(w); return w }

describe('插件载入与恢复', () => {
  it('连接超时给出可重试结果，迟到旧连接不能覆盖重试结果', async () => {
    vi.useFakeTimers()
    let resolveOld!: (value: string) => void
    mocks.pluginHostBase.mockReturnValueOnce(new Promise<string>(resolve => { resolveOld = resolve }))
      .mockResolvedValueOnce('http://127.0.0.1:19099')
    const w = open()
    await vi.advanceTimersByTimeAsync(15000)
    expect(w.text()).toContain('重试')
    await w.get('button').trigger('click')
    await flushPromises()
    expect(w.get('iframe').attributes('src')).toContain('19099/plugins/example/index.html')
    resolveOld('http://127.0.0.1:19098')
    await flushPromises()
    expect(w.get('iframe').attributes('src')).toContain('19099/plugins/example/index.html')
  })
  it('页面加载超时可恢复，完成后不再有过期超时错误', async () => {
    vi.useFakeTimers()
    mocks.pluginHostBase.mockResolvedValue('http://127.0.0.1:19099')
    const w = open()
    await flushPromises()
    await vi.advanceTimersByTimeAsync(15000)
    expect(w.text()).toContain('重试')
    await w.get('button').trigger('click')
    await flushPromises()
    await w.get('iframe').trigger('load')
    await vi.advanceTimersByTimeAsync(15000)
    expect(w.attributes('aria-busy')).toBe('false')
    expect(w.find('button').exists()).toBe(false)
    expect(w.get('iframe').attributes('aria-hidden')).toBe('false')
  })
})
