import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import TaskRetryControl from '../TaskRetryControl.vue'
import type { TransferTask } from '../../types/core'
import { taskCanRetry, taskSection, taskStatusLabel } from '../../utils/tasks'
enableAutoUnmount(afterEach)
const task = (patch: Partial<TransferTask> = {}): TransferTask => ({ id: 'one', kind: 'cloud_upload', fileName: '报告.pdf', direction: 'send', peer: '', totalBytes: 100, transferredBytes: 50, speed: 0, status: 'interrupted', createdAt: '', updatedAt: '', retryable: true, retryMode: 'resume_or_restart', ...patch })
describe('TaskRetryControl', () => {
  it('中断归入待处理，失败与等待保持独立状态', () => {
    expect(taskSection(task())).toBe('attention')
    expect(['interrupted', 'failed', 'waiting_network', 'queued'].map(taskStatusLabel)).toEqual(['已中断', '失败', '等待网络', '排队中'])
  })
  it('上传解释核验与分片复用；下载明确从头开始', async () => {
    const wrapper = mount(TaskRetryControl, { props: { task: task() } })
    expect(wrapper.text()).toContain('无法复用时重新上传')
    expect(wrapper.get('button').text()).toBe('继续上传')
    await wrapper.get('button').trigger('click')
    expect(wrapper.emitted('retry')).toEqual([['one']])
    await wrapper.setProps({ task: task({ kind: 'cloud_download', retryMode: 'restart' }) })
    expect(wrapper.get('button').text()).toBe('重新下载')
    expect(wrapper.text()).toContain('旧下载片段不会作为续传数据')
  })
  it.each(['pending', 'accepted'] as const)('%s 保持键盘焦点且阻止重复请求', async phase => {
    const wrapper = mount(TaskRetryControl, { props: { task: task(), state: { phase, message: '恢复请求处理中' } }, attachTo: document.body })
    const button = wrapper.get('button')
    ;(button.element as HTMLElement).focus()
    expect(button.attributes('aria-disabled')).toBe('true')
    expect(button.attributes('disabled')).toBeUndefined()
    await button.trigger('click')
    expect(wrapper.emitted('retry')).toBeUndefined()
    expect(document.activeElement).toBe(button.element)
    expect(wrapper.get('[role="status"]').text()).toBe('恢复请求处理中')
  })
  it('不可恢复显示服务端原因；未知模式和旧任务不猜测恢复能力', () => {
    const wrapper = mount(TaskRetryControl, { props: { task: task({ retryable: false, retryReason: '旧任务没有恢复信息' }) } })
    expect(wrapper.find('button').exists()).toBe(false)
    expect(wrapper.text()).toContain('旧任务没有恢复信息')
    expect(taskCanRetry(task({ retryMode: undefined }))).toBe(false)
    expect(taskCanRetry(task({ retryable: undefined }))).toBe(false)
    expect(taskCanRetry(task({ status: 'running' }))).toBe(false)
    expect(taskCanRetry(task({ kind: 'lan_send' }))).toBe(false)
  })
  it('后台执行使按钮消失时接住焦点，其他位置的焦点不被抢走', async () => {
    const wrapper = mount(TaskRetryControl, { props: { task: task() }, attachTo: document.body })
    ;(wrapper.get('button').element as HTMLElement).focus()
    await wrapper.setProps({ task: task({ status: 'running', retryable: false }) })
    await flushPromises()
    expect(document.activeElement).toBe(wrapper.element)
    const external = document.createElement('button'); document.body.append(external); external.focus()
    await wrapper.setProps({ task: task({ status: 'completed', retryable: false }) })
    await flushPromises()
    expect(document.activeElement).toBe(external)
    external.remove()
  })
  it('失败上下文不替换原任务，并允许重新尝试', async () => {
    const wrapper = mount(TaskRetryControl, { props: { task: task(), state: { phase: 'error', message: '恢复未启动：源文件已变化' } } })
    expect(wrapper.get('[role="alert"]').text()).toContain('源文件已变化')
    await wrapper.get('button').trigger('click')
    expect(wrapper.emitted('retry')).toEqual([['one']])
  })
})

