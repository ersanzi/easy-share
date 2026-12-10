import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import CloudPanel from '../CloudPanel.vue'
import type { CloudFile } from '../../types/core'
import { buildDriveView } from '../../utils/driveFolder'

const api = vi.hoisted(() => ({ list: vi.fn(), stars: vi.fn(), recents: vi.fn(), preview: vi.fn(), cfapi: vi.fn() }))
vi.mock('../../services/core', () => ({ core: {
  cloudListInSpace: api.list, cloudStars: api.stars, cloudStarsInSpace: api.stars,
  cloudDirectoryPage: async (_space: string, query: { directory: string; query: string; sort: 'name' | 'size' | 'lastModified'; direction: 'asc' | 'desc'; filter: string; kind: string }) => {
    let files = await api.list() as CloudFile[]
    const starredPaths = await api.stars() as string[]
    if (query.filter === 'starred') files = files.filter(file => starredPaths.includes(file.key))
    if (query.filter === 'recent') { const recent = await api.recents() as string[]; files = files.filter(file => recent.includes(file.key)) }
    const view = buildDriveView(files, { path: query.directory, query: query.query, sortKey: query.sort, sortDir: query.direction, flat: query.filter !== 'all' })
    return { items: [...view.folders.map(folder => ({ ...files[0], key: folder.path + '/', name: folder.name })), ...(query.kind === 'directories' ? [] : view.files)], nextCursor: '', hasMore: false, indexing: false, legacy: false, starredPaths }
  },
  cloudRecents: api.recents, cloudRecentsInSpace: api.recents,
  cloudPreview: api.preview, cloudPreviewInSpace: api.preview,
  cloudTouch: vi.fn().mockResolvedValue(undefined), cloudTouchInSpace: vi.fn().mockResolvedValue(undefined),
  mySpaces: vi.fn().mockResolvedValue([]), cfapiMountPath: api.cfapi,
  cloudNativeWorkspace: async (space: string) => { const path = await api.cfapi(); return { space, spaceName: '', state: path ? 'ready' : 'unavailable', canOpen: !!path, canCache: !!path, readOnly: false, message: '', localContentRetained: false } },
} }))
vi.mock('../../../wailsjs/runtime/runtime', () => ({ EventsOn: vi.fn(() => () => {}) }))
vi.mock('../RecyclePanel.vue', () => ({ default: { template: '<div />' } }))
enableAutoUnmount(afterEach)

const file = (key: string): CloudFile => ({ key, name: key.split('/').pop()!, fileId: key, size: 32,
  contentType: 'text/plain', previewKind: 'text', lastModified: '2026-12-08T02:00:00Z', effectiveRole: 'manage' })
beforeEach(() => {
  vi.clearAllMocks()
  api.list.mockResolvedValue([file('root.md'), file('other.md'), file('one/sub/deep.md'), file('two/second.md')])
  api.stars.mockResolvedValue(['one/sub/deep.md'])
  api.recents.mockResolvedValue(['root.md', 'one/sub/deep.md'])
  api.cfapi.mockReset().mockResolvedValue('')
})
const start = async () => { const wrapper = mount(CloudPanel, { props: { enabled: true }, attachTo: document.body }); await flushPromises(); return wrapper }
const names = (wrapper: ReturnType<typeof mount>) => wrapper.findAll('.file-name-button').map(button => button.text())
const clickName = async (wrapper: ReturnType<typeof mount>, name: string) => {
  await wrapper.findAll('.file-name-button').find(button => button.text() === name)!.trigger('click')
  await flushPromises()
}
const filter = async (wrapper: ReturnType<typeof mount>, label: string) => {
  await wrapper.findAll('.drive-file-filters button').find(button => button.text() === label)!.trigger('click')
  await flushPromises()
}

describe('网盘便捷浏览', () => {
  it('菜单打开后迟到的本地入口仍有菜单语义，保留当前键盘焦点', async () => {
    let resolvePath!: (path: string) => void
    api.cfapi.mockReturnValueOnce(new Promise<string>(resolve => { resolvePath = resolve }))
    const wrapper = await start()
    await wrapper.get('button[aria-label="空间操作"]').trigger('click')
    const popup = wrapper.get('.header-actions .drive-menu-popup')
    const first = popup.findAll('button')[0]!
    ;(first.element as HTMLButtonElement).focus()
    resolvePath('C:\\cloud'); await flushPromises()
    const local = popup.findAll('button').find(button => button.text() === '在资源管理器中打开')!
    expect(local.attributes('role')).toBe('menuitem')
    expect(local.attributes('tabindex')).toBe('-1')
    expect(document.activeElement).toBe(first.element)
  })

  it('收藏与最近包含嵌套目录，只渲染本次筛选结果', async () => {
    const wrapper = await start()
    await filter(wrapper, '收藏')
    expect(names(wrapper)).toEqual(['deep.md'])
    expect(wrapper.get('.cloud-info small').text()).toBe('one/sub/')
    await filter(wrapper, '最近')
    expect(names(wrapper).sort()).toEqual(['deep.md', 'root.md'])
    await wrapper.get('input[type="search"]').setValue('deep')
    await vi.waitFor(() => expect(names(wrapper)).toEqual(['deep.md']))
  })

  it('全选只选择可见收藏；布局切换保留选择，搜索隐藏后清除', async () => {
    const wrapper = await start()
    await filter(wrapper, '收藏')
    await wrapper.get('.collaboration-file-scroll').trigger('keydown', { key: 'a', ctrlKey: true })
    expect(wrapper.get('.batch-count').text()).toBe('已选 1 项')
    expect(wrapper.findAll('.row-check[aria-checked="true"]')).toHaveLength(1)
    await wrapper.get('[aria-label="网格视图"]').trigger('click')
    expect(wrapper.emitted('layoutChange')?.[0]).toEqual(['grid'])
    await wrapper.setProps({ fileLayout: 'grid' })
    expect(names(wrapper)).toEqual(['deep.md'])
    expect(wrapper.get('.cloud-file-tile .row-check').attributes('aria-checked')).toBe('true')
    await wrapper.get('input[type="search"]').setValue('不存在')
    expect(wrapper.find('.cloud-batch-bar').exists()).toBe(false)
    await vi.waitFor(() => expect(wrapper.text()).toContain('没有匹配的文件'))
  })

  it('目录往返保留正确分支，换空间后历史失效', async () => {
    const wrapper = await start()
    await clickName(wrapper, 'one'); await clickName(wrapper, 'sub')
    expect(names(wrapper)).toEqual(['deep.md'])
    await wrapper.get('[aria-label="后退"]').trigger('click')
    await flushPromises()
    expect(names(wrapper)).toEqual(['sub'])
    await wrapper.get('[aria-label="前进"]').trigger('click')
    await flushPromises()
    expect(names(wrapper)).toEqual(['deep.md'])
    await wrapper.get('[aria-label="后退"]').trigger('click')
    await flushPromises()
    await wrapper.get('.drive-breadcrumbs .crumb').trigger('click')
    await flushPromises()
    await clickName(wrapper, 'two')
    expect(wrapper.get('[aria-label="前进"]').attributes('disabled')).toBeDefined()
    expect(names(wrapper)).toEqual(['second.md'])
    await wrapper.setProps({ selectedSpace: 'another-space' })
    await flushPromises()
    expect(wrapper.get('[aria-label="后退"]').attributes('disabled')).toBeDefined()
    expect(wrapper.emitted('directoryChange')?.at(-1)).toEqual([''])
  })

  it('工具按钮的 Enter 不预览旧选择；快捷搜索不抢表单键盘', async () => {
    const wrapper = await start()
    await clickName(wrapper, 'root.md')
    const create = wrapper.findAll('button').find(button => button.text() === '新建文件夹')!
    await create.trigger('keydown', { key: 'Enter' })
    expect(api.preview).not.toHaveBeenCalled()
    await wrapper.get('.cloud-row.on .file-name-button').trigger('keydown', { key: 'k', ctrlKey: true })
    expect(document.activeElement).toBe(wrapper.get('input[type="search"]').element)
    await create.trigger('click'); await flushPromises()
    const focused = document.activeElement
    await wrapper.get('input[type="search"]').trigger('keydown', { key: 'k', ctrlKey: true })
    expect(document.activeElement).toBe(focused)
  })
})
