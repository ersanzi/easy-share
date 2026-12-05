import { flushPromises } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { PluginInfo } from '../../types/core'

const mocks = vi.hoisted(() => ({ pluginList: vi.fn(), pluginInvoke: vi.fn(), eventsOn: vi.fn() }))
vi.mock('../../services/core', () => ({ core: mocks }))
vi.mock('../../../wailsjs/runtime/runtime', () => ({ EventsOn: mocks.eventsOn }))
const info = (disabled = false): PluginInfo => ({ id: 'example', name: '示例', version: '1.0.0', entry: 'index.html', icon: '', description: '', builtin: false, disabled, permissions: [] })
const deferred = <T,>() => {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(done => { resolve = done })
  return { promise, resolve }
}
afterEach(() => { vi.restoreAllMocks(); vi.clearAllMocks(); vi.resetModules() })

describe('插件状态与桥接生命周期', () => {
  it('迟到的旧列表不能重新启用已停用的插件', async () => {
    mocks.pluginList.mockResolvedValueOnce([info()])
    const { usePlugins } = await import('../usePlugins')
    const plugins = usePlugins()
    await flushPromises()
    const older = deferred<PluginInfo[]>()
    mocks.pluginList.mockReturnValueOnce(older.promise).mockResolvedValueOnce([info(true)])
    const first = plugins.refreshPlugins()
    await plugins.refreshPlugins()
    older.resolve([info()])
    await first
    expect(plugins.plugins.value[0]?.disabled).toBe(true)
  })

  it('刷新失败保留最近可用列表，不把当前插件页踢回首页', async () => {
    mocks.pluginList.mockResolvedValueOnce([info()])
    const { usePlugins } = await import('../usePlugins')
    const plugins = usePlugins()
    await flushPromises()
    vi.useFakeTimers()
    mocks.pluginList.mockRejectedValueOnce(new Error('暂时离线'))
    await plugins.refreshPlugins()
    expect(plugins.plugins.value.map(item => item.id)).toEqual(['example'])
    vi.clearAllTimers(); vi.useRealTimers()
  })

  it('旧页面的响应不能发给重新登记后的页面', async () => {
    let listener!: (event: MessageEvent) => void
    vi.spyOn(window, 'addEventListener').mockImplementation((type, handler) => {
      if (type === 'message') listener = handler as (event: MessageEvent) => void
    })
    mocks.pluginList.mockResolvedValue([info()])
    const { usePlugins } = await import('../usePlugins')
    const plugins = usePlugins()
    await flushPromises()
    const win = { postMessage: vi.fn() } as unknown as Window
    plugins.registerFrame(win, info())
    const response = deferred<{ ok: boolean; data: string }>()
    mocks.pluginInvoke.mockReturnValue(response.promise)
    listener(new MessageEvent('message', { source: win, data: { __eshare: 1, id: 1, api: 'storage.get', args: { key: 'secret' } } }))
    plugins.unregisterFrame(win)
    plugins.registerFrame(win, info())
    response.resolve({ ok: true, data: 'old-page-result' })
    await flushPromises()
    expect(win.postMessage).not.toHaveBeenCalled()
  })

  it.each(['异步拒绝', '同步序列化失败'])('%s时返回失败结果，不让插件等到RPC超时', async failure => {
    let listener!: (event: MessageEvent) => void
    vi.spyOn(window, 'addEventListener').mockImplementation((type, handler) => {
      if (type === 'message') listener = handler as (event: MessageEvent) => void
    })
    mocks.pluginList.mockResolvedValue([info()])
    if (failure === '异步拒绝') mocks.pluginInvoke.mockRejectedValue(new Error('service unavailable'))
    else mocks.pluginInvoke.mockImplementation(() => { throw new Error('serialization failed') })
    const { usePlugins } = await import('../usePlugins')
    const plugins = usePlugins()
    await flushPromises()
    const win = { postMessage: vi.fn() } as unknown as Window
    plugins.registerFrame(win, info())
    listener(new MessageEvent('message', { source: win, data: { __eshare: 1, id: 7, api: 'storage.get' } }))
    await flushPromises()
    expect(win.postMessage).toHaveBeenCalledWith(expect.objectContaining({ id: 7, ok: false, error: '插件服务暂时不可用，请重试' }), '*')
  })
})
