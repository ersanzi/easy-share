import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useEasyShare } from '../useEasyShare'
import type { AuthUser, CoreSnapshot, TransferTask } from '../../types/core'
const mocks = vi.hoisted(() => ({ snapshot: vi.fn(), currentUser: vi.fn(), retryTask: vi.fn(), mySpaces: vi.fn(), logDirectory: vi.fn(), reportError: vi.fn(), events: new Map<string, (...args: any[]) => void>() }))
vi.mock('../../services/core', () => ({ core: mocks }))
vi.mock('../useConfirm', () => ({ useConfirm: () => ({ confirm: vi.fn(), settle: vi.fn(), confirmState: {} }) }))
vi.mock('../../../wailsjs/runtime/runtime', () => ({ OnFileDrop: vi.fn(), OnFileDropOff: vi.fn(), EventsOff: vi.fn(), EventsOn: (name: string, callback: (...args: any[]) => void) => mocks.events.set(name, callback) }))
const user = (id: string): AuthUser => ({ loggedIn: true, userId: id, userName: id, nickName: id, avatar: '', isAdmin: false, adminScope: '', features: { drive: true, knowledge: true, shared: false, meeting: false, plugin: false } })
const task = (id: string, patch: Partial<TransferTask> = {}): TransferTask => ({ id, ownerId: 'A', kind: 'cloud_upload', fileName: id + '.pdf', direction: 'send', peer: '', totalBytes: 100, transferredBytes: 50, speed: 0, status: 'interrupted', retryable: true, retryMode: 'resume_or_restart', attempt: 1, ...patch })
const snapshot = (tasks: TransferTask[]): CoreSnapshot => ({ status: { core: true, discovery: true, receiver: true, webdav: true, cloudEnabled: true }, peers: [], tasks })
const deferred = <T,>() => { let resolve!: (v: T) => void; let reject!: (e: Error) => void; const promise = new Promise<T>((a,b) => { resolve=a; reject=b }); return { promise, resolve, reject } }
let api: ReturnType<typeof useEasyShare>
const Harness = defineComponent({ setup() { api = useEasyShare(); return api }, template: '<div />' })
enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.useFakeTimers(); vi.clearAllMocks(); mocks.events.clear()
  mocks.currentUser.mockResolvedValue(user('A')); mocks.snapshot.mockResolvedValue(snapshot([task('one'), task('two')]))
  mocks.retryTask.mockReset().mockResolvedValue(undefined); mocks.mySpaces.mockResolvedValue([]); mocks.logDirectory.mockResolvedValue('logs'); mocks.reportError.mockResolvedValue(undefined)
})
afterEach(() => vi.useRealTimers())
const start = async () => { const wrapper = mount(Harness); await flushPromises(); return wrapper }
describe('任务恢复状态', () => {
  it('同任务去重，另一任务可独立提交；受理不伪装为完成', async () => {
    await start(); const timersBeforeRecovery = vi.getTimerCount(); const first = deferred<void>(); const second = deferred<void>()
    mocks.retryTask.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)
    const one = api.retryTask('one'); void api.retryTask('one'); const two = api.retryTask('two')
    expect(mocks.retryTask.mock.calls).toEqual([['one'], ['two']])
    expect(api.taskRetryStates.value.one.phase).toBe('pending')
    expect(api.taskRetryStates.value.two.phase).toBe('pending')
    first.resolve(); await one
    expect(api.taskRetryStates.value.one.phase).toBe('accepted')
    expect(api.snapshot.value.tasks[0].status).toBe('interrupted')
    await api.retryTask('one'); expect(mocks.retryTask).toHaveBeenCalledTimes(2)
    second.resolve(); await two
    expect(vi.getTimerCount()).toBe(timersBeforeRecovery)
  })
  it('原行错误保留进度，可再次尝试；实时执行更新解除受理锁', async () => {
    await start(); mocks.retryTask.mockRejectedValueOnce(new Error('源文件已变化'))
    await api.retryTask('one')
    expect(api.taskRetryStates.value.one).toMatchObject({ phase: 'error', message: expect.stringContaining('源文件已变化') })
    expect(api.snapshot.value.tasks[0]).toMatchObject({ fileName: 'one.pdf', transferredBytes: 50, status: 'interrupted' })
    expect(api.error.value).toBe('')
    await api.retryTask('one')
    const updated = task('one', { status: 'running', attempt: 2, retryable: false })
    mocks.events.get('core-event')!(JSON.stringify({ type: 'transfer.updated', data: updated }))
    await flushPromises()
    expect(api.taskRetryStates.value.one).toBeUndefined()
  })
  it.each(['success', 'failure'] as const)('换号后忽略旧请求 %s，不能解除新账号的 pending', async outcome => {
    await start(); const old = deferred<void>(); const fresh = deferred<void>()
    mocks.retryTask.mockReturnValueOnce(old.promise).mockReturnValueOnce(fresh.promise)
    const previous = api.retryTask('one')
    mocks.snapshot.mockResolvedValue(snapshot([task('one', { ownerId: 'B' })]))
    mocks.events.get('auth:restored')!(user('B')); await flushPromises()
    expect(api.taskRetryStates.value).toEqual({})
    const current = api.retryTask('one')
    if (outcome === 'success') old.resolve(); else old.reject(new Error('A账号错误'))
    await previous
    expect(api.taskRetryStates.value.one.phase).toBe('pending')
    expect(JSON.stringify(api.taskRetryStates.value)).not.toContain('A账号错误')
    fresh.resolve(); await current
    expect(api.taskRetryStates.value.one.phase).toBe('accepted')
  })
  it('响应错误晚于后台执行事件时，不把已开始的任务显示为恢复失败', async () => {
    await start(); const pending = deferred<void>(); mocks.retryTask.mockReturnValueOnce(pending.promise)
    const request = api.retryTask('one')
    mocks.events.get('core-event')!(JSON.stringify({ type: 'transfer.updated', data: task('one', { status: 'running', retryable: false, attempt: 2 }) }))
    pending.reject(new Error('响应中断')); await request
    expect(api.taskRetryStates.value.one).toBeUndefined()
    expect(api.snapshot.value.tasks[0].status).toBe('running')
  })
  it('卸载后迟到结果不会更新状态或追加刷新', async () => {
    const wrapper = await start(); const pending = deferred<void>(); mocks.retryTask.mockReturnValueOnce(pending.promise)
    const request = api.retryTask('one'); const count = mocks.snapshot.mock.calls.length
    wrapper.unmount(); pending.resolve(); await request
    expect(api.taskRetryStates.value.one.phase).toBe('pending')
    expect(mocks.snapshot).toHaveBeenCalledTimes(count)
    expect(vi.getTimerCount()).toBe(0)
  })
  it('不可信的资格、运行中和未登录任务均不触发恢复', async () => {
    mocks.snapshot.mockResolvedValue(snapshot([task('one', { retryable: false }), task('two', { status: 'running' })]))
    await start(); await api.retryTask('one'); await api.retryTask('two'); await api.retryTask('unknown')
    expect(mocks.retryTask).not.toHaveBeenCalled()
    mocks.events.get('auth:expired')!(); await api.retryTask('one')
    expect(mocks.retryTask).not.toHaveBeenCalled()
  })
})

