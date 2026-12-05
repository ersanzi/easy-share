import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import ActivityDrawer from '../ActivityDrawer.vue'
import TransferList from '../TransferList.vue'
import KnowledgeDocumentList from '../KnowledgeDocumentList.vue'
import type { KnowledgeDocumentSummary, TransferTask } from '../../types/core'
vi.mock('../../services/core', () => ({ core: { openFile: vi.fn(), showInFolder: vi.fn() } }))
enableAutoUnmount(afterEach)
const task = (id: string, patch: Partial<TransferTask> = {}): TransferTask => ({ id, kind: 'cloud_upload', fileName: id + '.pdf', direction: 'send', peer: '', totalBytes: 100, transferredBytes: 50, speed: 0, status: 'interrupted', createdAt: '', updatedAt: '', retryable: true, retryMode: 'resume_or_restart', ...patch })
const doc = (patch: Partial<KnowledgeDocumentSummary> = {}): KnowledgeDocumentSummary => ({ job_id: 'job-1', file_id: 'file-1', version_id: 'v2', filename: '制度.pdf', status: 'failed', stage: 'embedding', progress: 40, retry_count: 0, can_retry: true, updated_at: '', ready: true, read_version_id: 'v1', chunks: 12, characters: 200, source_bytes: 500, ...patch })
const listProps = { total: 2, query: '制度', loading: false, error: '' }
describe('活动恢复列表', () => {
  it('活动抽屉将中断归待处理，并只锁请求对应的行', async () => {
    const wrapper = mount(ActivityDrawer, { props: { tasks: [task('one'), task('two', { status: 'failed' })], retryStates: { one: { phase: 'pending', message: '提交中' } } } })
    expect(wrapper.get('[data-section="attention"]').text()).toContain('已中断')
    await wrapper.get('[data-task-id="one"] .task-retry-button').trigger('click')
    await wrapper.get('[data-task-id="two"] .task-retry-button').trigger('click')
    expect(wrapper.emitted('retry')).toEqual([['two']])
  })
  it.each([false, true])('任务对象不变时，%s 批次行仍能更新 pending/错误（v-memo）', async batch => {
    const tasks = [task('one', { batchId: batch ? 'batch' : undefined }), task('two', { batchId: batch ? 'batch' : undefined })]
    const wrapper = mount(TransferList, { props: { tasks } })
    if (batch) expect(wrapper.get('.batch-summary').text()).toContain('2 已中断')
    await wrapper.setProps({ retryStates: { one: { phase: 'pending', message: '正在提交恢复请求' } } })
    expect(wrapper.get('[data-task-id="one"] .task-retry-button').attributes('aria-disabled')).toBe('true')
    expect(wrapper.get('[data-task-id="two"] .task-retry-button').attributes('aria-disabled')).toBe('false')
    await wrapper.get('[data-task-id="one"] .task-retry-button').trigger('click')
    expect(wrapper.emitted('retry')).toBeUndefined()
    await wrapper.setProps({ retryStates: { one: { phase: 'error', message: '恢复未启动：版本已变化' } } })
    expect(wrapper.get('[data-task-id="one"] [role="alert"]').text()).toContain('版本已变化')
    await wrapper.get('[data-task-id="one"] .task-retry-button').trigger('click')
    expect(wrapper.emitted('retry')).toEqual([['one']])
  })
})
describe('知识重试列表', () => {
  it('旧成功版本可打开，重试按钮是阅读按钮的同级元素', async () => {
    const document = doc()
    const wrapper = mount(KnowledgeDocumentList, { props: { ...listProps, documents: [document] } })
    expect(wrapper.get('.knowledge-doc-row').find('button').exists()).toBe(false)
    await wrapper.get('.knowledge-doc-row').trigger('click')
    await wrapper.get('.knowledge-retry-button').trigger('click')
    expect(wrapper.emitted('open')).toEqual([[document]])
    expect(wrapper.emitted('retry')).toEqual([[document]])
    expect(wrapper.text()).toContain('已有成功版本仍可阅读')
  })
  it.each([
    { can_retry: false, error_code: 'SourceWithdrawn', reason: '源文件已撤回' },
    { can_retry: false, error_code: 'Superseded', reason: '已有更新版本' },
    { can_retry: undefined, error_code: '', reason: '当前任务不可重试' },
    { retry_count: undefined, error_code: '', reason: '当前任务不可重试' },
  ])('禁止自行推断重试资格：$reason', patch => {
    const wrapper = mount(KnowledgeDocumentList, { props: { ...listProps, documents: [doc(patch)] } })
    expect(wrapper.find('.knowledge-retry-button').exists()).toBe(false)
    expect(wrapper.text()).toContain(patch.reason)
  })
  it('pending 只作用当前文档，行内错误与现有错误上下文共存', async () => {
    const wrapper = mount(KnowledgeDocumentList, { props: { ...listProps, documents: [doc({ error_message: '索引服务离线' }), doc({ job_id: 'job-2', file_id: 'file-2' })], retryStates: { 'job-1': { phase: 'pending', message: '正在提交' } } } })
    await wrapper.get('[data-job-id="job-1"] .knowledge-retry-button').trigger('click')
    await wrapper.get('[data-job-id="job-2"] .knowledge-retry-button').trigger('click')
    expect(wrapper.emitted('retry')).toHaveLength(1)
    expect(wrapper.emitted('retry')![0][0]).toMatchObject({ job_id: 'job-2' })
    await wrapper.setProps({ retryStates: { 'job-1': { phase: 'error', message: '重试未启动：权限已变化' } } })
    expect(wrapper.text()).toContain('索引服务离线')
    expect(wrapper.get('[role="alert"]').text()).toContain('权限已变化')
    expect(wrapper.get('input').element.value).toBe('制度')
  })
  it('按钮消失时保留当前行的键盘位置', async () => {
    const wrapper = mount(KnowledgeDocumentList, { props: { ...listProps, documents: [doc()] }, attachTo: document.body })
    ;(wrapper.get('.knowledge-retry-button').element as HTMLElement).focus()
    await wrapper.setProps({ documents: [doc({ status: 'processing', can_retry: false })] })
    await flushPromises()
    expect(document.activeElement).toBe(wrapper.get('.knowledge-doc-entry').element)
  })
})

