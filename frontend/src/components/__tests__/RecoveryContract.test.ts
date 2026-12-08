import { beforeEach, describe, expect, it, vi } from 'vitest'
const bridge = vi.hoisted(() => ({ RetryTask: vi.fn(), KnowledgeRetryJob: vi.fn() }))
vi.mock('../../../wailsjs/go/desktopapp/App', async original => ({ ...await original<object>(), ...bridge }))
import { core } from '../../services/core'
beforeEach(() => vi.clearAllMocks())
describe('恢复 Core 契约', () => {
  it('仅透传任务 ID，不由前端补账号、路径或版本', async () => {
    bridge.RetryTask.mockResolvedValue(undefined)
    await expect(core.retryTask('1761300000000000042')).resolves.toBeUndefined()
    expect(bridge.RetryTask).toHaveBeenCalledExactlyOnceWith('1761300000000000042')
  })
  it('明确传递零次重试计数，并保留幂等响应的真实失败状态和原任务 ID', async () => {
    const job = { id: 'job-1', file_id: 'file-1', version_id: 'v2', status: 'failed', retry_count: 1, error_code: 'SourceWithdrawn', error_message: '源文件已撤回' }
    bridge.KnowledgeRetryJob.mockResolvedValue(job)
    expect(await core.knowledgeRetryJob('job-1', 0)).toBe(job)
    expect(bridge.KnowledgeRetryJob).toHaveBeenCalledExactlyOnceWith('job-1', 0)
  })
  it('权限与版本冲突继续作为失败交给原行显示', async () => {
    bridge.KnowledgeRetryJob.mockRejectedValue(new Error('409：任务版本已变化'))
    await expect(core.knowledgeRetryJob('job-1', 2)).rejects.toThrow('任务版本已变化')
    bridge.RetryTask.mockRejectedValue(new Error('文件已变化'))
    await expect(core.retryTask('task-1')).rejects.toThrow('文件已变化')
  })
})

