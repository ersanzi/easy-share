import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import TransferList from '../TransferList.vue'
import type { TransferTask } from '../../types/core'

const coreMocks = vi.hoisted(() => ({ openFile: vi.fn(), showInFolder: vi.fn() }))
vi.mock('../../services/core', () => ({ core: coreMocks }))

const task = (overrides: Partial<TransferTask> = {}): TransferTask => ({
  id: 'task-1',
  kind: 'lan_send',
  fileName: 'demo.zip',
  direction: 'send',
  peer: 'Office PC',
  totalBytes: 100,
  transferredBytes: 40,
  speed: 0,
  status: 'running',
  createdAt: '2026-07-27T00:00:00Z',
  updatedAt: '2026-07-27T00:01:00Z',
  ...overrides,
})

describe('TransferList', () => {
  it('keeps the pending receive actions for legacy tasks without kind', async () => {
    const wrapper = mount(TransferList, {
      props: {
        tasks: [task({
          id: 'legacy-receive',
          kind: undefined,
          direction: 'receive',
          status: 'pending',
        })],
      },
    })

    expect(wrapper.text()).toContain('接收自 Office PC')
    expect(wrapper.text()).toContain('40%')
    const row = wrapper.get('[data-task-id="legacy-receive"]')
    const buttons = row.findAll('button')
    expect(buttons.map(button => button.text())).toEqual(['拒绝', '另存', '接收'])

    await buttons[0].trigger('click')
    await buttons[1].trigger('click')
    await buttons[2].trigger('click')
    expect(wrapper.emitted('reject')).toEqual([['legacy-receive']])
    expect(wrapper.emitted('acceptAs')).toEqual([['legacy-receive']])
    expect(wrapper.emitted('accept')).toEqual([['legacy-receive']])
  })

  it('uses user-facing labels for cloud tasks and every extended state', () => {
    const wrapper = mount(TransferList, {
      props: {
        tasks: [
          task({ id: 'upload', kind: 'cloud_upload', status: 'queued', fileName: 'upload.docx' }),
          task({ id: 'download', kind: 'cloud_download', direction: 'receive', status: 'paused', fileName: 'download.pdf' }),
          task({ id: 'offline', status: 'waiting_network' }),
          task({ id: 'failed', status: 'failed', error: '上传失败' }),
          task({ id: 'cancelled', status: 'cancelled' }),
        ],
      },
    })

    expect(wrapper.text()).toContain('上传到网盘')
    expect(wrapper.text()).toContain('从网盘下载')
    expect(wrapper.text()).toContain('排队中')
    expect(wrapper.text()).toContain('已暂停')
    expect(wrapper.text()).toContain('等待网络')
    expect(wrapper.text()).toContain('失败')
    expect(wrapper.text()).toContain('已取消')
    expect(wrapper.text()).toContain('上传失败')
    expect(wrapper.find('[data-task-id="upload"] .task-kind-marker').classes()).toContain('cloud_upload')
    expect(wrapper.find('[data-task-id="download"] .task-kind-marker').classes()).toContain('cloud_download')
  })

  it('infers legacy send tasks without exposing receive confirmation actions', () => {
    const wrapper = mount(TransferList, {
      props: {
        tasks: [task({ id: 'legacy-send', kind: undefined, direction: 'send', status: 'pending' })],
      },
    })

    const row = wrapper.get('[data-task-id="legacy-send"]')
    expect(row.text()).toContain('发送到 Office PC')
    expect(row.find('.task-kind-marker').classes()).toContain('lan_send')
    expect(row.findAll('button')).toHaveLength(0)
  })

  it('groups batches and orders active work before newer completed tasks', () => {
    const wrapper = mount(TransferList, {
      props: {
        tasks: [
          task({ id: 'done', status: 'completed', transferredBytes: 100, updatedAt: '2026-07-27T00:10:00Z' }),
          task({ id: 'batch-old', batchId: 'batch-a', fileName: 'one.txt', transferredBytes: 100, status: 'completed', updatedAt: '2026-07-27T00:02:00Z' }),
          task({ id: 'batch-active', batchId: 'batch-a', fileName: 'two.txt', transferredBytes: 50, updatedAt: '2026-07-27T00:03:00Z' }),
        ],
      },
    })

    const entries = wrapper.findAll('.transfer-list > *')
    expect(entries[0].classes()).toContain('batch-group')
    expect(entries[0].findAll('.transfer-row').map(row => row.attributes('data-task-id'))).toEqual([
      'batch-active',
      'batch-old',
    ])
    expect(entries[0].text()).toContain('1/2 完成')
    expect(entries[0].text()).toContain('75%')
    expect(entries[1].attributes('data-task-id')).toBe('done')
  })

  it('allows terminal records to be deleted', async () => {
    const wrapper = mount(TransferList, {
      props: { tasks: [task({ id: 'cancelled', status: 'cancelled' })] },
    })

    await wrapper.get('[data-task-id="cancelled"] .delete-btn').trigger('click')
    expect(wrapper.emitted('delete')).toEqual([['cancelled']])
  })

  it('keeps interrupted batch counts and priority ahead of newer recent history', () => {
    const wrapper = mount(TransferList, {
      props: {
        tasks: [
          task({ id: 'newer-history', status: 'completed', updatedAt: '2026-07-27T00:10:00Z' }),
          task({ id: 'batch-done', batchId: 'mixed', status: 'completed', transferredBytes: 100 }),
          task({ id: 'batch-interrupted', batchId: 'mixed', kind: undefined, status: 'interrupted', error: '连接中断' }),
          task({ id: 'batch-rejected', batchId: 'mixed', status: 'rejected' }),
        ],
      },
    })

    const entries = wrapper.findAll('.transfer-list > *')
    expect(entries[0].classes()).toContain('batch-group')
    expect(entries[0].get('.batch-summary').text()).toBe('1/3 完成 · 1 已中断 · 300 B')
    expect(entries[0].findAll('.transfer-row').map(row => row.attributes('data-task-id'))).toEqual([
      'batch-interrupted', 'batch-done', 'batch-rejected',
    ])
    expect(entries[0].text()).toContain('连接中断')
    expect(entries[1].attributes('data-task-id')).toBe('newer-history')
  })

  it('keeps failed, rejected, and cancelled items in the unfinished batch count', () => {
    const wrapper = mount(TransferList, {
      props: {
        tasks: (['completed', 'failed', 'rejected', 'cancelled'] as const).map(status =>
          task({ id: status, batchId: 'finished', status })),
      },
    })

    expect(wrapper.get('.batch-summary').text()).toBe('1 完成 · 3 未完成 · 400 B')
  })

  it('keeps completed zero-byte batches at 100 percent and singleton batches as individual tasks', () => {
    const wrapper = mount(TransferList, {
      props: {
        tasks: [
          task({ id: 'zero-1', batchId: 'empty-files', status: 'completed', totalBytes: 0, transferredBytes: 0 }),
          task({ id: 'zero-2', batchId: 'empty-files', status: 'completed', totalBytes: 0, transferredBytes: 0 }),
          task({ id: 'singleton', batchId: 'one-file', status: 'queued' }),
        ],
      },
    })

    expect(wrapper.get('.batch-summary').text()).toBe('已完成 2 个文件 · 0 B')
    expect(wrapper.get('.batch-percent').text()).toBe('100%')
    expect(wrapper.get('.batch-track').attributes('aria-valuenow')).toBe('100')
    expect(wrapper.findAll('.batch-group')).toHaveLength(1)
    expect(wrapper.get('.transfer-list > .transfer-row').attributes('data-task-id')).toBe('singleton')
  })

  it('opens a finished download from its local path', async () => {
    coreMocks.openFile.mockClear()
    coreMocks.showInFolder.mockClear()
    const wrapper = mount(TransferList, {
      props: {
        tasks: [task({
          id: 'download',
          kind: 'cloud_download',
          direction: 'receive',
          status: 'completed',
          localPath: 'C:\\Users\\demo\\Downloads\\EasyShare\\report.pdf',
        })],
      },
    })

    const actions = wrapper.get('[data-task-id="download"] .row-actions')
    expect(actions.findAll('button').map(button => button.text())).toEqual(['打开文件', '打开所在文件夹'])

    await actions.findAll('button')[0].trigger('click')
    await actions.findAll('button')[1].trigger('click')
    expect(coreMocks.openFile).toHaveBeenCalledWith('C:\\Users\\demo\\Downloads\\EasyShare\\report.pdf')
    expect(coreMocks.showInFolder).toHaveBeenCalledWith('C:\\Users\\demo\\Downloads\\EasyShare\\report.pdf')
  })
})
