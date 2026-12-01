import { defineComponent } from 'vue'
import { mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useKnowledgeSession } from '../useKnowledgeSession'

const mocks = vi.hoisted(() => ({
  knowledgeStatus: vi.fn(),
  eventsOn: vi.fn(),
  stopTarget: vi.fn(),
  stopSession: vi.fn(),
}))

vi.mock('../../services/core', () => ({
  core: {
    knowledgeStatus: mocks.knowledgeStatus,
  },
}))

vi.mock('../../../wailsjs/runtime/runtime', () => ({
  EventsOn: mocks.eventsOn,
}))

describe('useKnowledgeSession', () => {
  beforeEach(() => {
    mocks.knowledgeStatus.mockReset()
    mocks.eventsOn.mockReset()
    mocks.stopTarget.mockReset()
    mocks.stopSession.mockReset()
    mocks.eventsOn.mockImplementation((event: string) =>
      event === 'knowledge:target-changed' ? mocks.stopTarget : mocks.stopSession)
  })

  it('refreshes status, derives loopback/sso flags, and unsubscribes on unmount', async () => {
    mocks.knowledgeStatus.mockResolvedValue({
      configured: true,
      loggedIn: true,
      serverUrl: 'http://127.0.0.1:8000',
      username: 'alice',
      role: 'user',
      mode: 'sso',
    })
    const onTargetChanged = vi.fn()
    const onSessionChanged = vi.fn()
    let api!: ReturnType<typeof useKnowledgeSession>

    const Host = defineComponent({
      setup() {
        api = useKnowledgeSession({ onTargetChanged, onSessionChanged })
        api.subscribe()
        return () => null
      },
    })

    const wrapper = mount(Host)
    await api.refreshStatus()

    expect(api.status.value.loggedIn).toBe(true)
    expect(api.statusLoading.value).toBe(false)
    expect(api.serverIsLoopback.value).toBe(true)
    expect(api.ssoSession.value).toBe(true)
    expect(mocks.eventsOn).toHaveBeenCalledWith('knowledge:target-changed', onTargetChanged)
    expect(mocks.eventsOn).toHaveBeenCalledWith('knowledge:session-changed', expect.any(Function))

    wrapper.unmount()
    expect(mocks.stopTarget).toHaveBeenCalledTimes(1)
    expect(mocks.stopSession).toHaveBeenCalledTimes(1)
  })

  it('ignores stale status responses after invalidateStatus', async () => {
    let resolveFirst!: (value: unknown) => void
    mocks.knowledgeStatus.mockReturnValueOnce(new Promise(resolve => { resolveFirst = resolve }))
    let api!: ReturnType<typeof useKnowledgeSession>

    const Host = defineComponent({
      setup() {
        api = useKnowledgeSession()
        return () => null
      },
    })

    const wrapper = mount(Host)
    const pending = api.refreshStatus()
    api.invalidateStatus()
    resolveFirst({
      configured: true,
      loggedIn: true,
      serverUrl: 'https://kb.example.com',
      username: 'stale',
      role: 'user',
      mode: 'password',
    })
    await pending

    expect(api.status.value.loggedIn).toBe(false)
    wrapper.unmount()
  })
})
