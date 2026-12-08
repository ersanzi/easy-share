import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import AdminMemberDirectoryControls from '../AdminMemberDirectoryControls.vue'

enableAutoUnmount(afterEach)
const initial = { pageNum: 1, pageSize: 30, keyword: '', status: '' as const }

describe('成员目录查询控件', () => {
  it('渲染和忙碌状态变化不发起查询，也不把原生搜索标签当作组件', async () => {
    const warning = vi.fn()
    const wrapper = mount(AdminMemberDirectoryControls, { props: { query: initial, total: 105, busy: false }, global: { config: { warnHandler: warning } } })
    expect(wrapper.get('search').element.tagName).toBe('SEARCH')
    await wrapper.setProps({ busy: true }); await wrapper.setProps({ busy: false })
    expect(wrapper.emitted('query')).toBeUndefined()
    expect(warning).not.toHaveBeenCalled()
  })

  it('修改姓名和状态后由原生表单明确提交，查找从第一页开始', async () => {
    const wrapper = mount(AdminMemberDirectoryControls, { props: { query: { ...initial, pageNum: 4 }, total: 105, busy: false } })
    await wrapper.get('input[name="keyword"]').setValue(' 王_强 ')
    await wrapper.get('select[name="status"]').setValue('0')
    expect(wrapper.emitted('query')).toBeUndefined()
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('query')).toEqual([[{ pageNum: 1, pageSize: 30, keyword: '王_强', status: '0' }]])
  })

  it('分页保留可聚焦按钮，同时拒绝越界和忙碌期间的重复操作', async () => {
    const wrapper = mount(AdminMemberDirectoryControls, { props: { query: initial, total: 105, busy: false }, attachTo: document.body })
    const [previous, next] = wrapper.findAll('.admin-user-pagination button')
    await previous.trigger('click')
    expect(wrapper.emitted('query')).toBeUndefined()
    await next.trigger('click')
    expect(wrapper.emitted('query')).toEqual([[{ ...initial, pageNum: 2 }]])
    const nextButton = next.element as HTMLButtonElement
    nextButton.focus(); await wrapper.setProps({ busy: true }); await next.trigger('click')
    expect((next.element as HTMLButtonElement).disabled).toBe(false)
    expect(document.activeElement).toBe(next.element)
    expect(wrapper.emitted('query')).toHaveLength(1)
  })
})
