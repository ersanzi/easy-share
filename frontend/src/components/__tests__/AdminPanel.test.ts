import { mount, flushPromises, enableAutoUnmount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import AdminPanel from '../AdminPanel.vue'

enableAutoUnmount(afterEach)

const identityEvents = vi.hoisted(() => new Map<string, () => void>())
vi.mock('../../../wailsjs/runtime/runtime', () => ({ EventsOn: (name: string, callback: () => void) => {
  identityEvents.set(name, callback)
  return () => identityEvents.delete(name)
} }))

const confirmAction = vi.hoisted(() => vi.fn())
vi.mock('../../composables/useConfirm', () => ({ useConfirm: () => ({ confirm: confirmAction }) }))
const adminSavePermissions = vi.fn()
const GB = 1024 * 1024 * 1024

const adminSetPersonalQuota = vi.fn()
const adminSetSharedQuota = vi.fn()
const adminGrantShared = vi.fn()
const adminListSpaces = vi.fn()
const adminSharedMembers = vi.fn()
const adminCapacity = vi.fn()
const adminListDepts = vi.fn()
const currentUser = vi.fn()
const adminPermissionMembers = vi.fn()
const adminPermissionRoles = vi.fn()
const adminAssignRoles = vi.fn()
const adminSavePermissionRole = vi.fn()
const adminDeletePermissionRole = vi.fn()
const adminListUsers = vi.fn()
const adminQueryUsers = vi.fn()
const adminSetUserDepartment = vi.fn()
const sharedFileList = vi.fn()
const fileMemberList = vi.fn()
const fileMemberReplace = vi.fn()
const fileMemberCandidates = vi.fn()
const adminPermissionBaseline = vi.fn()
const adminPermissionAudit = vi.fn()
const adminAiConfigGet = vi.fn()
const adminAiConfigSave = vi.fn()
const emptyAiConfig = {
  llmBaseUrl: '', llmModel: '', apiKeySet: false, apiKeyMasked: '',
  embeddingBaseUrl: '', embeddingModel: '', embeddingDim: null,
  embeddingApiKeySet: false, embeddingApiKeyMasked: '',
  rerankBaseUrl: '', rerankModel: '', rerankApiKeySet: false, rerankApiKeyMasked: '',
  asrEnabled: null, asrSpeakerEnabled: null, pushed: false, pushError: '',
}

const defaultUserRows = [{
  userId: '1761300000000000042',
  userName: 'zhang',
  nickName: '小张',
  deptName: '',
  status: '0',
  createTime: '',
  loginDate: '',
}]

describe('成员部门归属', () => {
  const prepare = async () => {
    adminListDepts.mockResolvedValue([{ deptId: '103', deptName: '研发部' }, { deptId: '104', deptName: '交付部' }])
    adminListUsers.mockResolvedValue({ total: 1, rows: [{ ...defaultUserRows[0], deptId: '103', deptName: '研发部' }] })
    const w = mount(AdminPanel); await flushPromises()
    await w.findAll('.admin-tab').find(button => button.text() === '成员')!.trigger('click')
    return w
  }
  it('调整部门明确提示空间授权变化，保存后按原查询读回', async () => {
    const w = await prepare()
    await w.get('select[aria-label="小张的所属部门"]').setValue('104')
    adminListUsers.mockResolvedValue({ total: 1, rows: [{ ...defaultUserRows[0], deptId: '104', deptName: '交付部' }] })
    await w.findAll('button').find(button => button.text() === '调整部门')!.trigger('click'); await flushPromises()
    expect(confirmAction).toHaveBeenCalledWith(expect.objectContaining({ title: '调整成员部门', message: expect.stringContaining('原部门空间的自动权限将失效') }))
    expect(adminSetUserDepartment).toHaveBeenCalledWith(defaultUserRows[0].userId, '104')
    expect((w.get('select[aria-label="小张的所属部门"]').element as HTMLSelectElement).value).toBe('104')
    expect(w.emitted('spacesChanged')).toHaveLength(1)
    expect(w.findAll('.admin-tab').find(button => button.text() === '成员')!.attributes('aria-selected')).toBe('true')
  })
  it('取消确认不改变部门，失败保留待修正选择', async () => {
    const w = await prepare()
    await w.get('select[aria-label="小张的所属部门"]').setValue('104')
    confirmAction.mockResolvedValueOnce(false)
    await w.findAll('button').find(button => button.text() === '调整部门')!.trigger('click'); await flushPromises()
    expect(adminSetUserDepartment).not.toHaveBeenCalled()
    adminSetUserDepartment.mockRejectedValueOnce(new Error('部门已停用'))
    await w.findAll('button').find(button => button.text() === '调整部门')!.trigger('click'); await flushPromises()
    expect(w.text()).toContain('部门已停用')
    expect((w.get('select[aria-label="小张的所属部门"]').element as HTMLSelectElement).value).toBe('104')
    expect(w.emitted('spacesChanged')).toBeUndefined()
  })
  it('确认期间身份失效阻止部门写入', async () => {
    const w = await prepare()
    await w.get('select[aria-label="小张的所属部门"]').setValue('104')
    const pending = deferred<boolean>(); confirmAction.mockReturnValueOnce(pending.promise)
    await w.findAll('button').find(button => button.text() === '调整部门')!.trigger('click')
    identityEvents.get('auth:expired')!(); pending.resolve(true); await flushPromises()
    expect(adminSetUserDepartment).not.toHaveBeenCalled()
    expect(w.text()).toContain('登录已失效')
  })
})

vi.mock('../../services/core', () => ({
  core: {
    currentUser: () => currentUser(),
    adminListUsers: (...args: unknown[]) => adminListUsers(...args),
    adminQueryUsers: (...args: unknown[]) => adminQueryUsers(...args),
    adminSetUserDepartment: (...args: unknown[]) => adminSetUserDepartment(...args),
    adminRegisterEnabled: () => Promise.resolve(false),
    adminListSpaces: () => adminListSpaces(),
    adminSharedMembers: () => adminSharedMembers(),
    adminListDepts: () => adminListDepts(),
    adminKnowledgeStats: () => Promise.resolve(null),
    adminCapacity: () => adminCapacity(),
    adminSetPersonalQuota: (...args: unknown[]) => adminSetPersonalQuota(...args),
    adminSetSharedQuota: (...args: unknown[]) => adminSetSharedQuota(...args),
    adminGrantShared: (...args: unknown[]) => adminGrantShared(...args),
    serviceEndpoints: () => Promise.resolve({ knowledgeUrl: '', knowledgeUrlSource: 'derived' }),
    adminAiConfigGet: () => adminAiConfigGet(),
    adminAiConfigSave: (...args: unknown[]) => adminAiConfigSave(...args),
    adminSavePermissions: (...args: unknown[]) => adminSavePermissions(...args),
    adminPermissionMembers: () => adminPermissionMembers(),
    adminPermissionRoles: () => adminPermissionRoles(),
    adminAssignRoles: (...args: unknown[]) => adminAssignRoles(...args),
    adminSavePermissionRole: (...args: unknown[]) => adminSavePermissionRole(...args),
    adminDeletePermissionRole: (...args: unknown[]) => adminDeletePermissionRole(...args),
    sharedFileList: () => sharedFileList(),
    fileMemberList: () => fileMemberList(),
    fileMemberReplace: (...args: unknown[]) => fileMemberReplace(...args),
    fileMemberCandidates: (...args: unknown[]) => fileMemberCandidates(...args),
    adminPermissionBaseline: () => adminPermissionBaseline(),
    adminPermissionAudit: (...args: unknown[]) => adminPermissionAudit(...args),
  },
}))

const sharedSpace = {
  spaceId: '1',
  spaceType: 'shared' as const,
  ownerId: '0',
  spaceName: '共享空间',
  quotaBytes: 10 * GB,
  usedBytes: 2 * GB,
  status: '0',
  permission: 'write' as const,
}

const mountSpaces = async () => {
  const wrapper = mount(AdminPanel)
  await new Promise(resolve => setTimeout(resolve, 0))
  // 切到「空间」页签（概览 Tab 加入后按文本找，避免索引漂移）
  const tabs = wrapper.findAll('.admin-tab')
  const spacesTab = tabs.find(b => b.text() === '空间')
  await (spacesTab ?? tabs[1]).trigger('click')
  return wrapper
}

describe('管理员模型服务配置', () => {
  it('首次配置能提交三类服务地址、模型和密钥，并解释向量兼容限制', async () => {
    const w = mount(AdminPanel); await flushPromises(); await w.findAll('.admin-tab').find(tab => tab.text() === '知识与 AI')!.trigger('click')
    expect(w.get('#embeddingCompatibility').text()).toContain('已有索引')
    expect(w.get('#embeddingCompatibility').text()).toContain('自动识别，无需填写')
    expect(w.find('input[name="embeddingDim"]').exists()).toBe(false)
    await w.get('#aiLlmBaseUrl').setValue('https://chat.example/v1')
    await w.get('#aiLlmModel').setValue('admin-chat')
    await w.get('#aiLlmApiKey').setValue('chat-secret')
    await w.get('#embeddingBaseUrl').setValue('https://embedding.example/v1')
    await w.get('#embeddingModel').setValue('admin-embedding')
    await w.get('#embeddingApiKey').setValue('embedding-secret')
    await w.get('#rerankBaseUrl').setValue('https://rerank.example/v1')
    await w.get('#rerankModel').setValue('admin-rerank')
    await w.get('#rerankApiKey').setValue('rerank-secret')
    await w.get('form[aria-labelledby="adminAiHeading"]').trigger('submit'); await flushPromises()
    expect(adminAiConfigSave).toHaveBeenCalledWith({
      llmBaseUrl: 'https://chat.example/v1', llmModel: 'admin-chat', llmApiKey: 'chat-secret',
      embeddingBaseUrl: 'https://embedding.example/v1', embeddingModel: 'admin-embedding', embeddingDim: null,
      embeddingApiKey: 'embedding-secret', rerankBaseUrl: 'https://rerank.example/v1',
      rerankModel: 'admin-rerank', rerankApiKey: 'rerank-secret', asrEnabled: null, asrSpeakerEnabled: null,
    })
    expect((w.get('#embeddingApiKey').element as HTMLInputElement).value).toBe('')
    expect(w.get('form[aria-labelledby="adminAiHeading"] [role="status"]').text()).toContain('配置热生效')
  })

  it('已识别的维度不会在模型切换时作为手动覆盖提交', async () => {
    adminAiConfigGet.mockResolvedValue({ ...emptyAiConfig, embeddingBaseUrl: 'https://embedding.example/v1',
      embeddingModel: 'existing', embeddingDim: 1536, embeddingApiKeySet: true })
    const w = mount(AdminPanel); await flushPromises(); await w.findAll('.admin-tab').find(tab => tab.text() === '知识与 AI')!.trigger('click')
    await w.get('#embeddingModel').setValue('different')
    await w.get('form[aria-labelledby="adminAiHeading"]').trigger('submit'); await flushPromises()
    expect(adminAiConfigSave.mock.calls[0][0]).toMatchObject({ embeddingModel: 'different', embeddingDim: null })
  })

  it('回显只展示掩码，空密钥提交保持空串，拒绝后保留待修正草稿', async () => {
    adminAiConfigGet.mockResolvedValue({ ...emptyAiConfig, apiKeySet: true, apiKeyMasked: '****1234',
      embeddingApiKeySet: true, embeddingApiKeyMasked: '****5678', embeddingModel: 'existing' })
    adminAiConfigSave.mockRejectedValue(new Error('已有索引不能切换模型'))
    const w = mount(AdminPanel); await flushPromises(); await w.findAll('.admin-tab').find(tab => tab.text() === '知识与 AI')!.trigger('click')
    expect(w.text()).toContain('****5678')
    expect((w.get('#embeddingApiKey').element as HTMLInputElement).value).toBe('')
    await w.get('#embeddingModel').setValue('different')
    await w.get('form[aria-labelledby="adminAiHeading"]').trigger('submit'); await flushPromises()
    expect(adminAiConfigSave.mock.calls[0][0]).toMatchObject({ llmApiKey: '', embeddingApiKey: '', rerankApiKey: '' })
    expect(w.text()).toContain('已有索引不能切换模型')
    expect((w.get('#embeddingModel').element as HTMLInputElement).value).toBe('different')
  })

  it('范围管理员不读取模型服务配置', async () => {
    currentUser.mockResolvedValue({ loggedIn: true, isAdmin: false, userId: '2', adminScope: 'dept' })
    const w = mount(AdminPanel); await flushPromises()
    expect(adminAiConfigGet).not.toHaveBeenCalled()
    expect(w.find('#adminAiHeading').exists()).toBe(false)
  })

  it('换号后旧配置响应不能覆盖新管理员模型设置', async () => {
    const old = deferred<typeof emptyAiConfig>()
    adminAiConfigGet.mockReturnValueOnce(old.promise)
    const w = mount(AdminPanel); await flushPromises()
    adminAiConfigGet.mockResolvedValue({ ...emptyAiConfig, llmModel: 'new-account-model' })
    currentUser.mockResolvedValue({ loggedIn: true, isAdmin: true, userId: 'new-admin', adminScope: 'all' })
    identityEvents.get('auth:restored')!(); await flushPromises()
    old.resolve({ ...emptyAiConfig, llmModel: 'old-account-model' }); await flushPromises()
    await w.findAll('.admin-tab').find(tab => tab.text() === '知识与 AI')!.trigger('click')
    expect((w.get('#aiLlmModel').element as HTMLInputElement).value).toBe('new-account-model')
  })
})

beforeEach(() => {
  vi.resetAllMocks()
  adminAiConfigGet.mockResolvedValue(emptyAiConfig)
  adminAiConfigSave.mockResolvedValue({ ...emptyAiConfig, pushed: true })
  adminPermissionBaseline.mockResolvedValue({ revision: 1, knowledge: false, meeting: true, drive: false, shared: false, plugin: false })
  adminPermissionAudit.mockResolvedValue({ items: [], nextBeforeId: null, hasMore: false })
  confirmAction.mockResolvedValue(true)
  adminSavePermissions.mockResolvedValue(undefined)
  currentUser.mockResolvedValue({
    loggedIn: true,
    userId: '1761100000000000001',
    userName: 'admin',
    nickName: '管理员',
    avatar: '',
    isAdmin: true,
    adminScope: 'all',
    features: { knowledge: true, meeting: true, drive: true, shared: true, plugin: true },
  })
  adminPermissionMembers.mockResolvedValue([])
  adminListUsers.mockResolvedValue({ total: 1, rows: defaultUserRows })
  adminQueryUsers.mockImplementation(query => adminListUsers(query.pageNum, query.pageSize))
  adminSetUserDepartment.mockResolvedValue(undefined)
  sharedFileList.mockResolvedValue([])
  fileMemberList.mockResolvedValue([])
  fileMemberCandidates.mockResolvedValue([])
  adminPermissionRoles.mockResolvedValue([])
  adminSetPersonalQuota.mockResolvedValue(undefined)
  adminSetSharedQuota.mockResolvedValue(undefined)
  adminGrantShared.mockResolvedValue(undefined)
  adminSharedMembers.mockResolvedValue([])
  adminListDepts.mockResolvedValue([])
  adminListSpaces.mockResolvedValue([sharedSpace])
  adminCapacity.mockResolvedValue({
    enabled: true,
    usableBytes: 100 * GB,
    poolBytes: 95 * GB,
    reservedBytes: 5 * GB,
    committedBytes: 10 * GB,
    usedBytes: 2 * GB,
    unlimitedCount: 0,
  })
})

describe('成员目录分页与失败恢复', () => {
  it('超过一百位成员仍可管理最后一页，联合查找会回到第一页', async () => {
    const rows = Array.from({ length: 105 }, (_, index) => ({ ...defaultUserRows[0], userId: String(1876001234567890000n + BigInt(index)), userName: `member_${index}`, nickName: `成员 ${index + 1}` }))
    adminListUsers.mockResolvedValue({ total: rows.length, rows: rows.slice(0, 1) })
    adminQueryUsers.mockImplementation(query => {
      const matching = rows.filter(row => (!query.status || row.status === query.status) && `${row.userName} ${row.nickName}`.includes(query.keyword))
      const start = (query.pageNum - 1) * query.pageSize
      return Promise.resolve({ total: matching.length, rows: matching.slice(start, start + query.pageSize) })
    })
    const wrapper = mount(AdminPanel); await flushPromises()
    await wrapper.findAll('.admin-tab').find(tab => tab.text() === '成员')!.trigger('click'); await flushPromises()
    for (let index = 0; index < 3; index++) { await wrapper.findAll('.admin-user-pagination button').find(button => button.text() === '下一页')!.trigger('click'); await flushPromises() }
    expect(wrapper.findAll('.admin-row')).toHaveLength(15)
    expect(wrapper.text()).toContain('成员 105')
    expect(adminQueryUsers).toHaveBeenLastCalledWith({ pageNum: 4, pageSize: 30, keyword: '', status: '' })
    await wrapper.get('input[name="keyword"]').setValue('member_104')
    await wrapper.get('select[name="status"]').setValue('0')
    await wrapper.get('.admin-member-search form').trigger('submit'); await flushPromises()
    expect(adminQueryUsers).toHaveBeenLastCalledWith({ pageNum: 1, pageSize: 30, keyword: 'member_104', status: '0' })
    expect(wrapper.findAll('.admin-row')).toHaveLength(1)
  })

  it('翻页失败时收起旧成员的修改入口，重试保持原来的查询条件', async () => {
    adminQueryUsers.mockResolvedValue({ total: 55, rows: defaultUserRows })
    const wrapper = mount(AdminPanel); await flushPromises()
    await wrapper.findAll('.admin-tab').find(tab => tab.text() === '成员')!.trigger('click'); await flushPromises()
    adminQueryUsers.mockRejectedValueOnce(new Error('目录连接中断'))
    await wrapper.findAll('.admin-user-pagination button').find(button => button.text() === '下一页')!.trigger('click'); await flushPromises()
    expect(wrapper.get('.admin-directory-error').text()).toContain('目录连接中断')
    expect(wrapper.find('.admin-row-actions').exists()).toBe(false)
    await wrapper.get('.admin-directory-error button').trigger('click'); await flushPromises()
    expect(adminQueryUsers).toHaveBeenLastCalledWith({ pageNum: 2, pageSize: 30, keyword: '', status: '' })
    expect(wrapper.find('.admin-directory-error').exists()).toBe(false)
    expect(wrapper.find('.admin-row-actions').exists()).toBe(true)
  })
})

describe('AdminPanel 空间分配', () => {
  it('把 GB 输入换算成字节后提交', async () => {
    const wrapper = await mountSpaces()
    const input = wrapper.findAll('input[type="number"]')[0]
    await input.setValue('20')
    await wrapper.findAll('.admin-space-form .primary-button')[0].trigger('click')
    await new Promise(resolve => setTimeout(resolve, 0))

    expect(adminSetSharedQuota).toHaveBeenCalledWith(20 * GB)
  })

  it('留空表示收回配额，提交 0 而不是跳过请求', async () => {
    const wrapper = await mountSpaces()
    const input = wrapper.findAll('input[type="number"]')[0]
    await input.setValue('')
    await wrapper.findAll('.admin-space-form .primary-button')[0].trigger('click')
    await new Promise(resolve => setTimeout(resolve, 0))

    expect(adminSetSharedQuota).toHaveBeenCalledWith(0)
  })

  it('负数被拒，不发请求', async () => {
    const wrapper = await mountSpaces()
    const input = wrapper.findAll('input[type="number"]')[0]
    await input.setValue('-5')
    await wrapper.findAll('.admin-space-form .primary-button')[0].trigger('click')
    await new Promise(resolve => setTimeout(resolve, 0))

    expect(adminSetSharedQuota).not.toHaveBeenCalled()
    expect(wrapper.find('.admin-message.error').exists()).toBe(true)
  })

  it('个人配额按雪花 ID 字符串提交，不转数字', async () => {
    const wrapper = await mountSpaces()
    const rows = wrapper.findAll('.space-row')
    await rows[0].find('input[type="number"]').setValue('5')
    await rows[0].find('.primary-button').trigger('click')
    await new Promise(resolve => setTimeout(resolve, 0))

    expect(adminSetPersonalQuota).toHaveBeenCalledWith('1761300000000000042', 5 * GB)
    // 关键：ID 必须是字符串，转成 number 会精度丢失指向别的账号
    expect(typeof adminSetPersonalQuota.mock.calls[0][0]).toBe('string')
  })

  it('共享授权必须明确选择并保存，撤销取消时不写入', async () => {
    adminSharedMembers.mockResolvedValueOnce([]).mockResolvedValue([{ memberType: 'user', memberId: '1761300000000000042', permission: 'read', name: '小张' }])
    const wrapper = await mountSpaces()
    await wrapper.get('.admin-perm').setValue('read')
    expect(adminGrantShared).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="save-shared-permission"]').trigger('click')
    await flushPromises()
    expect(adminGrantShared).toHaveBeenLastCalledWith('user', '1761300000000000042', 'read')
    expect(wrapper.text()).toContain('个人显式授权')
    await wrapper.get('.admin-perm').setValue('')
    confirmAction.mockResolvedValueOnce(false)
    await wrapper.get('[data-testid="save-shared-permission"]').trigger('click')
    await flushPromises()
    expect(confirmAction).toHaveBeenCalledWith(expect.objectContaining({ title: '撤销个人授权' }))
    expect(adminGrantShared).toHaveBeenCalledTimes(1)
    await wrapper.get('[data-testid="save-shared-permission"]').trigger('click')
    await flushPromises()
    expect(adminGrantShared).toHaveBeenLastCalledWith('user', '1761300000000000042', '')
  })

  it('未分配空间的账号显示待开空间', async () => {
    const wrapper = await mountSpaces()
    expect(wrapper.find('.space-row .admin-space-cell.pending').text()).toBe('待开空间')
  })

  it('账号页签显示真实配额，不是硬编码的待开空间', async () => {
    // 曾经这一格是写死的「待开空间」，已分配配额的账号也照样显示未开通。
    // 数据没错、只是没接上——这种错看着像正常，所以钉住它。
    adminListSpaces.mockResolvedValue([
      sharedSpace,
      {
        spaceId: '2',
        spaceType: 'personal' as const,
        ownerId: '1761300000000000042',
        spaceName: '个人空间',
        quotaBytes: 10 * GB,
        usedBytes: 3 * GB,
        status: '0',
        permission: 'owner' as const,
      },
    ])
    const wrapper = mount(AdminPanel)
    await new Promise(resolve => setTimeout(resolve, 0))
    await new Promise(resolve => setTimeout(resolve, 0))

    await wrapper.findAll('.admin-tab').find(tab => tab.text() === '成员')!.trigger('click')
    // 成员页签显示真实配额，不切到空间页签。
    const cell = wrapper.find('.admin-space-cell')
    expect(cell.classes()).toContain('granted')
    expect(cell.text()).toBe('3.00 GB / 10.00 GB')
  })

  it('未超配时不显示警告', async () => {
    const wrapper = await mountSpaces()
    expect(wrapper.find('.capacity-note.warn').exists()).toBe(false)
    expect(wrapper.find('.capacity-item strong.over').exists()).toBe(false)
  })

  it('超配时显示警告并标红已承诺', async () => {
    // 承诺 200 GB 而池只有 95 GB：管理员必须看得见，否则用户会看到
    // 「配额还剩很多」却传不上去
    adminCapacity.mockResolvedValue({
      enabled: true,
      usableBytes: 100 * GB,
      poolBytes: 95 * GB,
      reservedBytes: 5 * GB,
      committedBytes: 200 * GB,
      usedBytes: 2 * GB,
      unlimitedCount: 0,
    })
    const wrapper = await mountSpaces()
    expect(wrapper.find('.capacity-note.warn').exists()).toBe(true)
    expect(wrapper.find('.capacity-item strong.over').exists()).toBe(true)
  })

  it('未配置探测路径时说明池上限不生效', async () => {
    // 这种状态下可以分配出超过磁盘容量的配额，必须讲清楚而不是假装一切正常
    adminCapacity.mockResolvedValue({
      enabled: false,
      usableBytes: -1,
      poolBytes: -1,
      reservedBytes: 5 * GB,
      committedBytes: 10 * GB,
      usedBytes: 0,
      unlimitedCount: 0,
    })
    const wrapper = await mountSpaces()
    const note = wrapper.find('.capacity-note')
    expect(note.exists()).toBe(true)
    expect(note.text()).toContain('池上限不生效')
    // 未启用时不该谎报一个可分配容量
    expect(wrapper.text()).toContain('未探测')
  })

  it('有「不限」配额时说明已承诺数字偏小', async () => {
    adminCapacity.mockResolvedValue({
      enabled: true,
      usableBytes: 100 * GB,
      poolBytes: 95 * GB,
      reservedBytes: 5 * GB,
      committedBytes: 10 * GB,
      usedBytes: 0,
      unlimitedCount: 2,
    })
    const wrapper = await mountSpaces()
    expect(wrapper.text()).toContain('2 个空间配额为「不限」')
  })

  it('读接口失败时报错，不静默留空', async () => {
    adminListSpaces.mockRejectedValue(new Error('没有管理权限'))
    const wrapper = await mountSpaces()
    await new Promise(resolve => setTimeout(resolve, 0))
    expect(wrapper.find('.admin-message.error').text()).toContain('没有管理权限')
  })
})

const member = (overrides: Record<string, unknown> = {}) => ({
  userId: '1761300000000000042',
  userName: 'zhang',
  nickName: '小张',
  deptId: '10',
  deptName: '车间',
  status: '0',
  knowledge: true,
  meeting: true,
  drive: true,
  shared: true,
  plugin: true,
  roleIds: [] as string[],
  roleNames: [] as string[],
  adminScope: 'none',
  ...overrides,
})

const role = (overrides: Record<string, unknown> = {}) => ({
  roleId: '7',
  roleName: '只读成员',
  adminScope: 'none',
  knowledge: true,
  meeting: false,
  drive: true,
  shared: true,
  plugin: true,
  memberCount: 1,
  ...overrides,
})

const mountPermissions = async () => {
  // 原生 submit 的默认动作需要节点连接到 document；同时覆盖真实按钮提交行为。
  const wrapper = mount(AdminPanel, { attachTo: document.body })
  await new Promise(resolve => setTimeout(resolve, 0))
  await new Promise(resolve => setTimeout(resolve, 0))
  const tab = wrapper.findAll('.admin-tab').find(b => b.text() === '权限')
  await tab!.trigger('click')
  await new Promise(resolve => setTimeout(resolve, 0))
  return wrapper
}

describe('AdminPanel 权限角色', () => {
  it('挂了角色的成员开关只读，保存按钮说明由角色决定', async () => {
    adminPermissionMembers.mockResolvedValue([
      member({ roleIds: ['7'], roleNames: ['只读成员'] }),
    ])
    adminPermissionRoles.mockResolvedValue([role()])

    const wrapper = await mountPermissions()
    const row = wrapper.find('.perm-row:not(.perm-head)')
    const toggles = row.findAll('.admin-toggle')
    expect(toggles).toHaveLength(5)
    expect(toggles.every(t => t.attributes('disabled') !== undefined)).toBe(true)
    expect(row.text()).toContain('由角色决定')
  })

  it('勾选角色后提交角色 ID 列表', async () => {
    adminPermissionMembers.mockResolvedValue([member()])
    adminPermissionRoles.mockResolvedValue([role()])
    adminAssignRoles.mockResolvedValue(undefined)

    const wrapper = await mountPermissions()
    const row = wrapper.find('.perm-row:not(.perm-head)')
    await row.get('.perm-role-trigger').trigger('click')
    await row.find('.perm-role-menu input[type="checkbox"]').setValue(true)
    await row.find('.perm-role-menu .secondary-button').trigger('click')
    await new Promise(resolve => setTimeout(resolve, 0))

    expect(adminAssignRoles).toHaveBeenCalledWith('1761300000000000042', ['7'])
  })

  it('子管理员只看到权限与治理页签，且没有角色管理入口', async () => {
    currentUser.mockResolvedValue({
      loggedIn: true,
      userId: '1761300000000000099',
      userName: 'sub',
      nickName: '子管理员',
      avatar: '',
      isAdmin: false,
      adminScope: 'dept',
      features: { knowledge: true, meeting: true, drive: true, shared: true, plugin: true },
    })
    adminPermissionMembers.mockResolvedValue([member()])

    const wrapper = await mountPermissions()
    const labels = wrapper.findAll('.admin-tab').map(t => t.text())
    expect(labels).toEqual(['权限', '安全与审计'])
    expect(wrapper.text()).not.toContain('新建角色')
    // 角色列只读展示，不出现勾选菜单
    expect(wrapper.find('.perm-role-details').exists()).toBe(false)
  })

  it('指定部门范围：勾选部门后随角色提交，未勾选时不能保存', async () => {
    adminPermissionMembers.mockResolvedValue([member()])
    adminPermissionRoles.mockResolvedValue([])
    adminListDepts.mockResolvedValue([
      { deptId: '10', deptName: '车间' },
      { deptId: '20', deptName: '质检' },
    ])

    const wrapper = await mountPermissions()
    const newBtn = wrapper.findAll('button').find(b => b.text() === '新建角色')!
    await newBtn.trigger('click')
    const form = wrapper.find('.role-form')
    await form.find('input[type="text"]').setValue('质检管理')
    await form.find('select').setValue('specified')
    const saveBtn = form.findAll('button').find(b => b.text() === '保存角色')!

    // 指定部门档至少要勾一个部门，否则不给提交
    expect(saveBtn.attributes('disabled')).toBeDefined()
    await form.findAll('.role-dept-list input[type="checkbox"]')[0].setValue(true)
    expect(saveBtn.attributes('disabled')).toBeUndefined()
    await saveBtn.trigger('click')
    await new Promise(resolve => setTimeout(resolve, 0))

    expect(adminSavePermissionRole).toHaveBeenCalledWith(
      expect.objectContaining({ adminScope: 'specified', scopeDeptIds: ['10'] }))
  })

  it('本部门及下级档位保存时不携带部门列表', async () => {
    adminPermissionMembers.mockResolvedValue([member()])
    adminPermissionRoles.mockResolvedValue([])

    const wrapper = await mountPermissions()
    const newBtn = wrapper.findAll('button').find(b => b.text() === '新建角色')!
    await newBtn.trigger('click')
    const form = wrapper.find('.role-form')
    await form.find('input[type="text"]').setValue('华东管理')
    await form.find('select').setValue('dept_children')
    // 指定部门的勾选列表只在 specified 档出现
    expect(form.find('.role-dept-list').exists()).toBe(false)
    await form.findAll('button').find(b => b.text() === '保存角色')!.trigger('click')
    await new Promise(resolve => setTimeout(resolve, 0))

    expect(adminSavePermissionRole).toHaveBeenCalledWith(
      expect.objectContaining({ adminScope: 'dept_children' }))
    const payload = adminSavePermissionRole.mock.calls[0][0] as Record<string, unknown>
    expect('scopeDeptIds' in payload).toBe(false)
  })
})

describe('AdminPanel 文件访问角色', () => {
  it('选文件载入成员行，添加行后整组保存', async () => {
    sharedFileList.mockResolvedValue([
      { key: 'docs/报告.pdf', name: '报告.pdf', size: 1, uploadByName: '小张', fileId: '1761000000000000100' },
    ])
    fileMemberList.mockResolvedValue([
      { memberType: 'user', memberId: '1761300000000000042', role: 'read' },
    ])
    fileMemberReplace.mockResolvedValue(undefined)
    // 用户表给两个人：已有行是小张，新加的是小李
    adminListUsers.mockResolvedValue({
      total: 2,
      rows: [
        { userId: '1761300000000000042', userName: 'zhang', nickName: '小张', deptName: '', status: '0', createTime: '', loginDate: '' },
        { userId: '1761300000000000043', userName: 'li', nickName: '小李', deptName: '', status: '0', createTime: '', loginDate: '' },
      ],
    })

    const wrapper = await mountSpaces()
    const card = wrapper.findAll('section').find(s => s.text().includes('文件访问角色'))!
    // fileId 走字符串（雪花 ID 经 number 会撞值），未登记行（fileId=0）不进下拉
    await card.find('select').setValue('1761000000000000100')
    await new Promise(resolve => setTimeout(resolve, 0))
    expect(card.text()).toContain('仅可查看')

    // 复用编辑器从文件级候选搜索获取小李，不借管理全员列表授权。
    fileMemberCandidates.mockResolvedValue([{ memberType:'user', memberId:'1761300000000000043', memberName:'小李', grantable:true }])
    await card.find('input[aria-label="搜索成员或部门"]').setValue('小李')
    await card.find('.file-member-search').trigger('submit')
    await new Promise(resolve => setTimeout(resolve, 0))
    await card.findAll('button').find(b => b.text() === '添加成员')!.trigger('click')
    const roleSelects = card.findAll('.role-actions select')
    await roleSelects[1].setValue('manage')
    await card.find('[data-testid="save-members"]').trigger('click')
    await new Promise(resolve => setTimeout(resolve, 0))

    expect(fileMemberReplace).toHaveBeenCalledWith('1761000000000000100', [
      { memberType: 'user', memberId: '1761300000000000042', role: 'read' },
      { memberType: 'user', memberId: '1761300000000000043', role: 'manage' },
    ])
  })

  it('重复主体不重复添加', async () => {
    sharedFileList.mockResolvedValue([
      { key: 'a.txt', name: 'a.txt', size: 1, uploadByName: '', fileId: '1761000000000000101' },
    ])
    fileMemberList.mockResolvedValue([
      { memberType: 'user', memberId: '1761300000000000042', role: 'download' },
    ])

    const wrapper = await mountSpaces()
    const card = wrapper.findAll('section').find(s => s.text().includes('文件访问角色'))!
    await card.find('select').setValue('1761000000000000101')
    await new Promise(resolve => setTimeout(resolve, 0))
    fileMemberCandidates.mockResolvedValue([{ memberType:'user', memberId:'1761300000000000042', memberName:'小张', grantable:true }])
    await card.find('input[aria-label="搜索成员或部门"]').setValue('小张')
    await card.find('.file-member-search').trigger('submit')
    await new Promise(resolve => setTimeout(resolve, 0))
    const add = card.findAll('button').find(b => b.text() === '添加成员')!
    expect(add.attributes('disabled')).toBeDefined()
    await add.trigger('click')
    // 既有主体不能重复添加；候选结果不是成员行。
    expect(card.findAll('.file-member-editor .role-actions select')).toHaveLength(1)
    expect(add.attributes('disabled')).toBeDefined()
    expect(card.findAll('.role-actions').length).toBe(1)
  })
})

const deferred = <T,>() => { let resolve!: (value: T) => void; let reject!: (reason: unknown) => void; const promise = new Promise<T>((a, b) => { resolve = a; reject = b }); return { promise, resolve, reject } }
describe('AdminPanel 权限异步护栏', () => {
  it('权限页不混入空间卡，部门范围文案不固定为本部门', async () => {
    const w = await mountPermissions()
    expect(w.find('[aria-label="选择共享文件"]').exists()).toBe(false)
    expect(w.text()).not.toContain('逐账号分配')
  })
  it('身份加载失败不请求成员权限，不展示任何管理表单', async () => {
    currentUser.mockRejectedValueOnce(new Error('身份失效'))
    const w = mount(AdminPanel); await flushPromises()
    expect(w.text()).toContain('身份失效')
    expect(adminPermissionMembers).not.toHaveBeenCalled()
    expect(w.find('.admin-list').exists()).toBe(false)
  })
  it('角色和权限读取失败不展示伪空状态或允许保存', async () => {
    adminPermissionMembers.mockRejectedValue(new Error('成员读取失败'))
    adminPermissionRoles.mockRejectedValue(new Error('角色读取失败'))
    const w = await mountPermissions()
    expect(w.text()).toContain('成员读取失败')
    expect(w.text()).toContain('角色读取失败')
    expect(w.text()).not.toContain('本范围内暂无成员')
    expect(w.text()).not.toContain('还没有角色')
    expect(w.findAll('button').find(b => b.text() === '新建角色')!.attributes('disabled')).toBeDefined()
  })
  it('跨行保存互斥，提交失败保留草稿且恢复操作', async () => {
    adminPermissionMembers.mockResolvedValue([member(), member({ userId: '43', nickName: '小李' })])
    const w = await mountPermissions()
    const rows = w.findAll('.perm-row:not(.perm-head)')
    await rows[0].get('.admin-toggle').trigger('click')
    await rows[1].get('.admin-toggle').trigger('click')
    const pending = deferred<void>(); adminSavePermissions.mockReturnValueOnce(pending.promise)
    await rows[0].findAll('button').find(b => b.text() === '保存')!.trigger('click')
    await rows[1].findAll('button').find(b => b.text() === '保存')!.trigger('click')
    expect(adminSavePermissions).toHaveBeenCalledTimes(1)
    expect(rows[1].get('.admin-toggle').attributes('disabled')).toBeDefined()
    pending.reject(new Error('保存拒绝')); await flushPromises()
    expect(w.text()).toContain('保存拒绝')
    expect(rows[0].findAll('button').some(b => b.text() === '保存')).toBe(true)
    expect(rows[1].get('.admin-toggle').attributes('disabled')).toBeUndefined()
  })
  it('一个成员分配角色后不抹掉其他成员功能草稿', async () => {
    const first = member(), second = member({ userId: '43', nickName: '小李' })
    adminPermissionMembers.mockResolvedValueOnce([first, second]).mockResolvedValueOnce([first, { ...second, roleIds: ['7'], roleNames: ['只读成员'] }])
    adminPermissionRoles.mockResolvedValue([role()])
    const w = await mountPermissions()
    const rows = w.findAll('.perm-row:not(.perm-head)')
    await rows[0].get('.admin-toggle').trigger('click')
    await rows[1].get('.perm-role-trigger').trigger('click')
    await rows[1].get('.perm-role-menu input').setValue(true)
    await rows[1].get('.perm-role-menu button').trigger('click'); await flushPromises()
    const refreshed = w.findAll('.perm-row:not(.perm-head)')
    expect(refreshed[0].get('.admin-toggle').attributes('aria-checked')).toBe('false')
    expect(refreshed[0].findAll('button').some(b => b.text() === '保存')).toBe(true)
    expect(refreshed[1].text()).toContain('由角色决定')
  })
  it('角色管理范围变更要确认，取消保留草稿且不改原角色', async () => {
    const original = role({ adminScope: 'specified', scopeDeptIds: ['10'] })
    adminPermissionRoles.mockResolvedValue([original]); adminListDepts.mockResolvedValue([{ deptId: '10', deptName: '车间' }])
    const w = await mountPermissions()
    await w.get('.role-actions button').trigger('click')
    await w.get('.role-form select').setValue('all')
    confirmAction.mockResolvedValueOnce(false)
    await w.findAll('.role-form button').find(b => b.text() === '保存角色')!.trigger('click'); await flushPromises()
    expect(confirmAction).toHaveBeenCalledWith(expect.objectContaining({ title: '变更角色管理范围' }))
    expect(adminSavePermissionRole).not.toHaveBeenCalled()
    expect(original.adminScope).toBe('specified')
    expect(w.find('.role-form').exists()).toBe(true)
  })
  it('角色保存中禁止切换角色表单和重复提交', async () => {
    adminPermissionRoles.mockResolvedValue([role()])
    const w = await mountPermissions()
    await w.get('.role-actions button').trigger('click')
    const pending = deferred<void>(); adminSavePermissionRole.mockReturnValueOnce(pending.promise)
    const save = w.findAll('.role-form button').find(b => b.text() === '保存角色')!
    await save.trigger('click'); await save.trigger('click')
    expect(adminSavePermissionRole).toHaveBeenCalledTimes(1)
    expect(w.get('.role-form input').attributes('disabled')).toBeDefined()
    expect(w.get('.role-actions button').attributes('disabled')).toBeDefined()
    pending.resolve(); await flushPromises()
  })
  it('提交成功但刷新失败明确待核实，不能继续按旧权限编辑', async () => {
    adminPermissionMembers.mockResolvedValueOnce([member()]).mockRejectedValueOnce(new Error('刷新离线'))
    adminPermissionRoles.mockResolvedValue([role()])
    const w = await mountPermissions()
    await w.get('.perm-role-trigger').trigger('click')
    await w.get('.perm-role-menu input').setValue(true)
    await w.get('.perm-role-menu button').trigger('click'); await flushPromises()
    expect(w.text()).toContain('角色已提交，但实际权限读取失败')
    expect(w.text()).not.toContain('已读取实际权限')
    expect(w.find('.perm-table').exists()).toBe(false)
  })
  it('网盘关闭后共享开关显示关闭，不能显示禁用但仍开启', async () => {
    adminPermissionMembers.mockResolvedValue([member()])
    const w = await mountPermissions()
    const toggles = w.findAll('.perm-row:not(.perm-head) .admin-toggle')
    await toggles[2].trigger('click')
    expect(toggles[3].attributes('aria-checked')).toBe('false')
    expect(toggles[3].attributes('disabled')).toBeDefined()
  })
  it('组件卸载后角色提交完成不再刷新其他账号数据', async () => {
    adminPermissionRoles.mockResolvedValue([role()])
    const w = await mountPermissions(); await w.get('.role-actions button').trigger('click')
    const pending = deferred<void>(); adminSavePermissionRole.mockReturnValueOnce(pending.promise)
    await w.findAll('.role-form button').find(b => b.text() === '保存角色')!.trigger('click')
    expect(adminSavePermissionRole).toHaveBeenCalledTimes(1)
    w.unmount(); const calls = adminPermissionRoles.mock.calls.length
    pending.resolve(); await flushPromises()
    expect(adminPermissionRoles).toHaveBeenCalledTimes(calls)
  })
})

it('移除最后角色显式提交空数组，确认说明保留当前限制', async () => {
  adminPermissionMembers.mockResolvedValueOnce([member({ roleIds: ['7'], roleNames: ['只读成员'], knowledge: false })]).mockResolvedValueOnce([member({ knowledge: false })])
  adminPermissionRoles.mockResolvedValue([role()])
  const w = await mountPermissions()
  await w.get('.perm-role-trigger').trigger('click')
  await w.get('.perm-role-menu input').setValue(false)
  const pending = deferred<boolean>(); confirmAction.mockReturnValueOnce(pending.promise)
  await w.get('.perm-role-menu button').trigger('click')
  expect(adminAssignRoles).not.toHaveBeenCalled()
  expect(confirmAction).toHaveBeenCalledWith(expect.objectContaining({ message: expect.stringContaining('保留当前有效功能限制') }))
  pending.resolve(true); await flushPromises()
  expect(adminAssignRoles).toHaveBeenCalledWith('1761300000000000042', [])
  expect(w.get('.perm-row:not(.perm-head) .admin-toggle').attributes('aria-checked')).toBe('false')
})
it('部门撤权确认期间不会重复请求，取消不改授权', async () => {
  adminSharedMembers.mockResolvedValue([{ memberType: 'dept', memberId: '10', permission: 'write', name: '车间' }])
  const w = await mountSpaces()
  const pending = deferred<boolean>(); confirmAction.mockReturnValueOnce(pending.promise)
  const revoke = w.findAll('button').find(b => b.text() === '撤销')!
  await revoke.trigger('click'); await revoke.trigger('click')
  expect(confirmAction).toHaveBeenCalledTimes(1)
  expect(adminGrantShared).not.toHaveBeenCalled()
  pending.resolve(false); await flushPromises()
  expect(adminGrantShared).not.toHaveBeenCalled()
  expect(revoke.attributes('disabled')).toBeUndefined()
})
it('角色分配菜单支持 Escape 返回触发按钮', async () => {
  adminPermissionMembers.mockResolvedValue([member()]); adminPermissionRoles.mockResolvedValue([role()])
  const w = await mountPermissions()
  await w.get('.perm-role-trigger').trigger('click')
  expect(w.get('.perm-role-trigger').attributes('aria-expanded')).toBe('true')
  await w.get('.perm-role-details').trigger('keydown', { key: 'Escape' })
  expect(w.get('.perm-role-trigger').attributes('aria-expanded')).toBe('false')
  expect(w.find('.perm-role-menu').exists()).toBe(false)
})


describe('AdminPanel 治理集成', () => {
  it('复用管理标签，保留治理草稿，左右键可到达治理', async () => {
    const w = mount(AdminPanel, { attachTo: document.body }); await flushPromises()
    const tabs = w.findAll('.admin-tab')
    const permission = tabs.find(tab => tab.text() === '权限')!
    ;(permission.element as HTMLButtonElement).focus()
    await w.get('[role="tablist"]').trigger('keydown', { key: 'ArrowRight' }); await flushPromises()
    await w.get('[role="tablist"]').trigger('keydown', { key: 'ArrowRight' }); await flushPromises()
    expect(tabs.find(tab => tab.text() === '安全与审计')!.attributes('aria-selected')).toBe('true')
    expect(w.get('.permission-governance').isVisible()).toBe(true)
    await w.get('input[name="knowledge"]').setValue(true)
    await tabs.find(tab => tab.text() === '成员')!.trigger('click')
    expect(w.get('.permission-governance').isVisible()).toBe(false)
    await tabs.find(tab => tab.text() === '安全与审计')!.trigger('click'); await flushPromises()
    expect((w.get('input[name="knowledge"]').element as HTMLInputElement).checked).toBe(true)
    expect(adminPermissionBaseline).toHaveBeenCalledTimes(1)
  })
  it('换号事件清除旧治理数据与草稿，旧响应不能显示到新账号', async () => {
    const old = deferred<{ revision: number; knowledge: boolean; meeting: boolean; drive: boolean; shared: boolean; plugin: boolean }>()
    adminPermissionBaseline.mockReturnValueOnce(old.promise)
    const w = mount(AdminPanel); await flushPromises()
    await w.findAll('.admin-tab').find(tab => tab.text() === '安全与审计')!.trigger('click'); await flushPromises()
    currentUser.mockResolvedValue({ loggedIn: true, isAdmin: true, userId: '2', adminScope: 'all' })
    identityEvents.get('auth:restored')!(); await flushPromises()
    expect(w.find('.permission-governance').exists()).toBe(false)
    old.resolve({ revision: 99, knowledge: true, meeting: true, drive: true, shared: true, plugin: true }); await flushPromises()
    await w.findAll('.admin-tab').find(tab => tab.text() === '安全与审计')!.trigger('click'); await flushPromises()
    expect(w.text()).not.toContain('版本 99')
    expect((w.get('input[name="knowledge"]').element as HTMLInputElement).checked).toBe(false)
  })
  it('范围管理员可进入审计与摘要，登录失效立即卸载治理', async () => {
    currentUser.mockResolvedValue({ loggedIn: true, isAdmin: false, userId: '2', adminScope: 'dept' })
    const w = mount(AdminPanel); await flushPromises()
    expect(w.findAll('.admin-tab').map(tab => tab.text())).toEqual(['权限', '安全与审计'])
    await w.findAll('.admin-tab').find(tab => tab.text() === '安全与审计')!.trigger('click'); await flushPromises()
    expect(w.text()).toContain('只读摘要'); expect(adminPermissionBaseline).not.toHaveBeenCalled()
    identityEvents.get('auth:expired')!(); await flushPromises()
    expect(w.find('.permission-governance').exists()).toBe(false)
    expect(w.text()).toContain('登录已失效')
  })
})

describe('管理菜单在身份刷新后保持当前位置', () => {
  it('同账号资料刷新不会从服务配置跳回概览，也不丢失未保存草稿', async () => {
    const w = mount(AdminPanel); await flushPromises()
    await w.findAll('.admin-tab').find(button => button.text() === '知识与 AI')!.trigger('click')
    await w.get('#aiLlmModel').setValue('尚未保存的模型')
    identityEvents.get('auth:user-updated')!(); await flushPromises()
    expect(w.findAll('.admin-tab').find(button => button.text() === '知识与 AI')!.attributes('aria-selected')).toBe('true')
    expect((w.get('#aiLlmModel').element as HTMLInputElement).value).toBe('尚未保存的模型')
  })

  it('同账号会话恢复不会从治理页跳走或重新挂载清空草稿', async () => {
    const w = mount(AdminPanel); await flushPromises()
    await w.findAll('.admin-tab').find(button => button.text() === '安全与审计')!.trigger('click'); await flushPromises()
    await w.get('input[name="knowledge"]').setValue(true)
    identityEvents.get('auth:restored')!(); await flushPromises()
    expect(w.findAll('.admin-tab').find(button => button.text() === '安全与审计')!.attributes('aria-selected')).toBe('true')
    expect((w.get('input[name="knowledge"]').element as HTMLInputElement).checked).toBe(true)
    expect(adminPermissionBaseline).toHaveBeenCalledTimes(1)
  })

  it('设置空间的慢查询完成后不会覆盖后来选择的菜单', async () => {
    const w = mount(AdminPanel); await flushPromises()
    await w.findAll('.admin-tab').find(button => button.text() === '成员')!.trigger('click')
    const query = deferred<{ total: number; rows: typeof defaultUserRows }>()
    adminQueryUsers.mockReturnValueOnce(query.promise)
    await w.findAll('button').find(button => button.text() === '设置空间')!.trigger('click')
    await w.findAll('.admin-tab').find(button => button.text() === '知识与 AI')!.trigger('click')
    query.resolve({ total: 1, rows: defaultUserRows }); await flushPromises()
    expect(w.findAll('.admin-tab').find(button => button.text() === '知识与 AI')!.attributes('aria-selected')).toBe('true')
  })

  it('同账号被撤销管理权限后仍立即收起所有管理表单', async () => {
    const w = mount(AdminPanel); await flushPromises()
    await w.findAll('.admin-tab').find(button => button.text() === '知识与 AI')!.trigger('click')
    currentUser.mockResolvedValue({ loggedIn: true, isAdmin: false, userId: '1761100000000000001', adminScope: 'none' })
    identityEvents.get('auth:user-updated')!(); await flushPromises()
    expect(w.find('#adminAiHeading').exists()).toBe(false)
    expect(w.text()).toContain('当前账号没有管理权限')
  })

  it('身份确认期间收到失效事件，迟到应答不能重新展示管理页面', async () => {
    const w = mount(AdminPanel); await flushPromises()
    const pending = deferred<{ loggedIn: boolean; isAdmin: boolean; userId: string; adminScope: string }>()
    currentUser.mockReturnValueOnce(pending.promise)
    identityEvents.get('auth:user-updated')!()
    identityEvents.get('auth:expired')!()
    pending.resolve({ loggedIn: true, isAdmin: true, userId: '1761100000000000001', adminScope: 'all' }); await flushPromises()
    expect(w.text()).toContain('登录已失效')
    expect(w.find('#adminAiHeading').exists()).toBe(false)
  })
})
