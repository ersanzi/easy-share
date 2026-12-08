import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import KnowledgePanel from '../KnowledgePanel.vue'
const mocks = vi.hoisted(() => ({ status: vi.fn(), ask: vi.fn(), connect: vi.fn(), health: vi.fn(), endpoints: vi.fn(), events: new Map<string, () => unknown>(), currentUser: null as any }))
vi.mock('../../services/core', () => ({ core: { knowledgeStatus: mocks.status, knowledgeAsk: mocks.ask, knowledgeConnect: mocks.connect, knowledgeHealth: mocks.health, serviceEndpoints: mocks.endpoints } }))
vi.mock('../../composables/useEasyShare', () => ({ useEasyShare: () => ({ currentUser: mocks.currentUser }) }))
vi.mock('../../../wailsjs/runtime/runtime', () => ({ EventsOn: (name: string, callback: () => unknown) => { mocks.events.set(name, callback); return () => mocks.events.delete(name) } }))
enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.clearAllMocks(); mocks.events.clear()
  mocks.currentUser = ref({ userId: '71', userName: 'alice', loggedIn: true, features: { knowledge: true } })
  mocks.status.mockResolvedValue({ configured: false, loggedIn: false, serverUrl: '', mode: '' })
  mocks.connect.mockRejectedValue(new Error('公司知识服务暂时无法连接'))
  mocks.health.mockResolvedValue(null)
  mocks.endpoints.mockResolvedValue({ knowledgeUrl: 'https://knowledge.test' })
})
describe('知识统一连接', () => {
  it('有效客户端账号连接失败后显示重试，不要求知识密码或地址', async () => {
    const wrapper = mount(KnowledgePanel); await flushPromises()
    expect(wrapper.find('input[type="password"]').exists()).toBe(false)
    expect(wrapper.find('#knowledgeServer').exists()).toBe(false)
    expect(wrapper.text()).toContain('重新连接')
    mocks.connect.mockResolvedValue({ configured: true, loggedIn: true, serverUrl: 'https://knowledge.test', username: 'alice', mode: 'sso' })
    await wrapper.get('[data-knowledge-reconnect]').trigger('click'); await flushPromises()
    expect(mocks.connect).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('统一登录')
  })
  it('管理员修改服务地址后重新连接，不提示重新输入账号密码', async () => {
    const wrapper = mount(KnowledgePanel); await flushPromises()
    mocks.status.mockResolvedValue({ configured: true, loggedIn: true, serverUrl: 'https://new-knowledge.test', username: 'alice', mode: 'sso' })
    await mocks.events.get('knowledge:target-changed')?.(); await flushPromises()
    expect(wrapper.text()).not.toContain('请重新登录')
    expect(wrapper.find('input[type="password"]').exists()).toBe(false)
  })
})

describe('同账号连接恢复', () => {
  it('自动恢复知识连接保留正在提问的内容并交付本次答案', async () => {
    const current = { configured: true, loggedIn: true, serverUrl: 'https://knowledge.test', username: 'alice', mode: 'sso' }
    mocks.status.mockResolvedValue(current)
    let finish!: (value: unknown) => void
    mocks.ask.mockReturnValue(new Promise(resolve => { finish = resolve }))
    const wrapper = mount(KnowledgePanel); await flushPromises()
    await wrapper.get('.knowledge-input').setValue('报销需要什么材料？')
    await wrapper.get('.knowledge-composer').trigger('submit'); await flushPromises()
    await mocks.events.get('knowledge:session-changed')?.(); await flushPromises()
    finish({ answer: '请提供发票和审批记录。', contexts: [] }); await flushPromises()
    expect(wrapper.text()).toContain('报销需要什么材料？')
    expect(wrapper.text()).toContain('请提供发票和审批记录。')
  })
})
