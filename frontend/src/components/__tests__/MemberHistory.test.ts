import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import MemberHistory from '../MemberHistory.vue'

describe('成员收发历史', () => {
  it('打开文件与所在位置使用投递身份，不传任意本机路径', async () => {
    const wrapper = mount(MemberHistory, { props: {
      page: { items: [{ deliveryId: 'received-1', batchId: 'batch', senderId: '2', recipientId: '1', senderName: '小李', recipientName: '我', fileName: '交付.pdf', fileSize: 128, contentMd5: '', state: 'downloaded', localState: 'downloaded', localPath: 'private-local-path', canDownload: true, receiveMode: 'manual', createdAt: '', notifiedAt: '', completedAt: '', localError: '' }], outgoing: [], nextCursor: '' },
      loading: false, error: '', direction: 'all', userId: '1', busy: '', progress: {},
    } })
    await wrapper.findAll('button').find(button => button.text() === '打开')!.trigger('click')
    await wrapper.findAll('button').find(button => button.text() === '所在位置')!.trigger('click')
    expect(wrapper.emitted('open')).toEqual([['received-1']])
    expect(wrapper.emitted('folder')).toEqual([['received-1']])
    wrapper.unmount()
  })
  it('离线提示与待发送队列同时可见，并保留重试入口', async () => {
    const wrapper = mount(MemberHistory, { props: {
      page: { items: [], nextCursor: '', offlineMessage: '连接暂不可用，正在显示本机已有的收发记录。', outgoing: [{ requestId: 'queued', batchId: 'one', recipientId: '2', recipientName: '小李', fileName: '待交付.pdf', localPath: '', size: 128, state: 'waiting_network', error: '', createdAt: '', attempts: 1 }] },
      loading: false, error: '', direction: 'all', userId: '1', busy: '', progress: {},
    } })
    expect(wrapper.text()).toContain('连接暂不可用')
    expect(wrapper.text()).toContain('待交付.pdf')
    const retry = wrapper.findAll('button').find(button => button.text() === '重试')!
    await retry.trigger('click')
    expect(wrapper.emitted('retry')).toEqual([['queued']])
    wrapper.unmount()
  })
})
