// 真实 Vue + 独立 Wails 替身：验证便捷浏览、键盘与窄窗口，不代替服务端授权验收。
import { createRequire } from 'node:module'
import { mkdir, writeFile } from 'node:fs/promises'
import path from 'node:path'
import os from 'node:os'
import assert from 'node:assert/strict'
const require = createRequire(import.meta.url)
const { chromium } = require(process.env.EASYSHARE_PLAYWRIGHT_MODULE || path.join(os.homedir(), '.cache/codex-runtimes/codex-primary-runtime/dependencies/node/node_modules/playwright'))
const base = 'http://127.0.0.1:5178/?scene=cloud'
const output = path.resolve('build/diag/compact-drive-ui')
await mkdir(output, { recursive: true })
const report = { source: '真实 Vue 与独立 Wails 替身；文件服务权限沿用上轮活栈证据', checks: [], measures: [], accessibility: [], screenshots: [], errors: [] }
const browser = await chromium.launch({ channel: 'chrome', headless: true })
let page
const prepare = async options => {
  const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, locale: 'zh-CN', reducedMotion: 'reduce', ...options })
  await context.route('**/*', route => new URL(route.request().url()).origin === new URL(base).origin ? route.continue() : route.abort())
  return context
}
const capture = async name => {
  await page.evaluate(async () => { await document.fonts.ready; await Promise.allSettled(document.getAnimations().filter(a => a.effect?.getTiming().iterations !== Infinity).map(a => a.finished)) })
  await page.screenshot({ path: path.join(output, name), fullPage: true }); report.screenshots.push(name)
}
const file = name => page.locator('.file-name-button').filter({ hasText: new RegExp(`^${name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}$`) })
const filter = name => page.getByRole('group', { name: '文件筛选', exact: true }).getByRole('button', { name, exact: true })
// 当前 Playwright 的 DOM 角色推导不认识原生 focusgroup；角色用浏览器 AX 树验证。
const uploadMenu = () => page.locator('.drive-upload .drive-menu-popup')
const uploadItem = name => uploadMenu().locator('.drive-menu-items > button').filter({ hasText: name })
const checkMenuAccessibility = async () => {
  const cdp = await page.context().newCDPSession(page)
  const { nodes } = await cdp.send('Accessibility.getFullAXTree')
  const expected = [['menu', '选择上传方式'], ['menuitem', '上传文件'], ['menuitem', '上传文件夹']]
  for (const [role, name] of expected) assert(nodes.some(node => !node.ignored && node.role?.value === role && node.name?.value === name), `浏览器辅助功能树缺少 ${role}:${name}`)
  report.accessibility.push({ nativeFocusgroup: await page.evaluate(() => 'focusGroup' in HTMLElement.prototype), roles: expected })
  await cdp.detach()
}
const switchSpace = async name => {
  if (!await page.locator('.drive-space-nav').first().isVisible()) await page.getByRole('button', { name: '展开空间导航', exact: true }).click()
  await page.locator('.drive-space-nav').filter({ hasText: name }).click()
  await page.getByRole('heading', { name, exact: true }).waitFor()
}
try {
  const context = await prepare()
  page = await context.newPage(); page.setDefaultTimeout(12000)
  page.on('pageerror', error => report.errors.push(error.message))
  await page.goto(base, { waitUntil: 'networkidle' })
  await file('工作记录.md').waitFor()
  for (const [width, height] of [[1280, 800], [900, 800], [860, 640]]) {
    await page.setViewportSize({ width, height })
    await page.waitForFunction(() => document.querySelector('.drive-sidebar-toggle')?.getAttribute('aria-expanded') === (innerWidth > 1000 ? 'true' : 'false'))
    const measure = await page.evaluate(() => ({ width: innerWidth, height: innerHeight,
      filesWidth: Math.round(document.querySelector('.collaboration-file-scroll').getBoundingClientRect().width),
      firstRowTop: Math.round(document.querySelector('.cloud-row').getBoundingClientRect().top),
      overflow: document.documentElement.scrollWidth > innerWidth }))
    assert.equal(measure.overflow, false); report.measures.push(measure)
    await capture(`list-${width}x${height}.png`)
  }
  report.checks.push('1280、900、860×640 文件区与自动收起，无页面横向溢出')
  await page.setViewportSize({ width: 900, height: 800 })
  await page.getByRole('button', { name: '展开空间导航', exact: true }).click()
  await page.locator('.drive-space-nav').first().waitFor({ state: 'visible' })
  await capture('spaces-900.png')
  await page.getByRole('button', { name: '关闭空间导航', exact: true }).click()
  assert(await page.getByRole('button', { name: '展开空间导航', exact: true }).evaluate(element => document.activeElement === element))
  await page.reload({ waitUntil: 'networkidle' })
  assert.equal(await page.locator('.drive-space-nav').first().isVisible(), false)
  report.checks.push('手动开合、关闭焦点返回、刷新读回空间栏偏好')

  await file('技术规范').click(); await file('命名约定.md').waitFor()
  await file('命名约定.md').dblclick()
  await page.getByRole('dialog', { name: '命名约定.md', exact: true }).waitFor()
  await page.getByRole('button', { name: '关闭预览', exact: true }).click()
  await page.locator('.detail-star').click()
  await page.getByRole('button', { name: '后退', exact: true }).click()
  await file('技术规范').waitFor()
  await page.getByRole('button', { name: '前进', exact: true }).click()
  await file('命名约定.md').waitFor()
  await page.keyboard.press('Alt+ArrowUp')
  await file('技术规范').waitFor()
  await file('接口文档').click()
  assert.equal(await page.getByRole('button', { name: '前进', exact: true }).isEnabled(), false)
  await page.getByRole('button', { name: '后退', exact: true }).click()
  await filter('收藏').click()
  await file('命名约定.md').waitFor()
  assert.equal(await page.locator('.cloud-row.has-check').count(), 2)
  await page.locator('.collaboration-file-scroll').focus(); await page.keyboard.press('Control+a')
  assert.match(await page.locator('.batch-count').innerText(), /2/)
  assert.equal(await page.locator('.row-check[aria-checked="true"]').count(), 2)
  await page.getByRole('button', { name: '网格视图', exact: true }).click()
  assert.equal(await page.locator('.cloud-file-tile.checked').count(), 2)
  await page.getByRole('button', { name: '取消选择', exact: true }).click()
  await page.keyboard.press('Control+k')
  assert(await page.getByRole('searchbox').evaluate(element => document.activeElement === element))
  await page.getByRole('searchbox').fill('命名')
  assert.equal(await page.locator('.cloud-file-tile').count(), 1)
  await capture('nested-favorite-search.png')
  await page.getByRole('searchbox').fill('不存在的文件')
  await page.getByRole('button', { name: '清除搜索', exact: true }).click()
  await filter('最近').click(); await file('命名约定.md').waitFor()
  await filter('全部').click()
  await capture('grid-900.png')
  await page.reload({ waitUntil: 'networkidle' })
  assert.equal(await page.getByRole('button', { name: '网格视图', exact: true }).getAttribute('aria-pressed'), 'true')
  report.checks.push('目录往返与分支；嵌套收藏/最近、筛选范围全选、搜索清空、网格保存读回')

  await page.getByRole('button', { name: '列表视图', exact: true }).click()
  const upload = page.getByRole('button', { name: '选择上传方式', exact: true })
  await upload.click()
  await uploadMenu().waitFor({ state: 'visible' }); await checkMenuAccessibility()
  assert(await upload.evaluate(element => document.activeElement === element), '指针打开菜单不应抢走触发按钮焦点')
  await page.keyboard.press('ArrowDown')
  assert(await uploadItem('上传文件').first().evaluate(element => document.activeElement === element))
  await page.keyboard.press('End')
  assert(await uploadItem('上传文件夹').evaluate(element => document.activeElement === element))
  await capture('upload-menu.png')
  await page.keyboard.press('Escape')
  assert(await upload.evaluate(element => document.activeElement === element))
  await page.keyboard.press('Enter'); await uploadMenu().waitFor({ state: 'visible' })
  await page.waitForFunction(() => !!document.activeElement?.closest('.drive-upload .drive-menu-popup'))
  await page.keyboard.press('Tab')
  assert.equal(await uploadMenu().isVisible(), false)
  assert(await page.getByRole('button', { name: '新建文件夹', exact: true }).evaluate(element => document.activeElement === element))
  await file('工作记录.md').click()
  await page.getByRole('button', { name: '新建文件夹', exact: true }).focus(); await page.keyboard.press('Enter')
  const mkdir = page.getByRole('dialog', { name: '新建文件夹', exact: true })
  await mkdir.waitFor()
  await mkdir.getByRole('textbox').fill('键盘创建的目录')
  await page.keyboard.press('Control+k')
  assert(await mkdir.getByRole('textbox').evaluate(element => document.activeElement === element))
  await mkdir.getByRole('button', { name: '创建', exact: true }).click()
  await file('键盘创建的目录').waitFor()
  report.checks.push('上传菜单指针/键盘、Home/End、Escape/Tab；工具 Enter 与新建表单不打开旧文件')

  await file('技术规范').click(); await file('命名约定.md').waitFor()
  await page.evaluate(() => {
    window.__compactUploads = []
    const original = window.go.desktopapp.App.CloudUploadFolderInSpace
    window.go.desktopapp.App.CloudUploadFolderInSpace = (space, directory) => { window.__compactUploads.push({ space, directory }); return original(space, directory) }
  })
  await upload.click(); await uploadItem('上传文件夹').click()
  await file('隔离上传文件夹').waitFor()
  assert.deepEqual(await page.evaluate(() => window.__compactUploads), [{ space: '1876001234567890002', directory: '技术规范' }])
  await switchSpace('客户交付项目')
  assert.equal(await page.getByRole('button', { name: '后退', exact: true }).isEnabled(), false)
  report.checks.push('上传文件夹保留当前空间/目录；切空间清空导航历史')
  await page.getByRole('button', { name: '收起空间导航', exact: true }).click()
  await page.setViewportSize({ width: 390, height: 760 })
  await capture('list-390.png')
  await page.getByRole('button', { name: '展开空间导航', exact: true }).click()
  const drawer = page.getByRole('dialog', { name: '文件空间', exact: true })
  await drawer.waitFor(); await capture('spaces-390.png')
  await page.keyboard.press('Escape')
  await drawer.waitFor({ state: 'hidden' })
  assert(await page.getByRole('button', { name: '展开空间导航', exact: true }).evaluate(element => document.activeElement === element))
  await page.getByRole('button', { name: '展开空间导航', exact: true }).click(); await drawer.waitFor()
  await page.mouse.click(382, 420); await drawer.waitFor({ state: 'hidden' })
  await switchSpace('研发部文档')
  assert.equal(await drawer.count(), 0, '选择空间后导航应关闭')
  assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
  await page.getByRole('button', { name: '网格视图', exact: true }).click(); await capture('grid-390.png')
  report.checks.push('390 浏览器预览：模态空间导航、Escape/背景/选择关闭与焦点恢复，列表/网格可达')
  await context.close()

  const fallback = await prepare({ viewport: { width: 860, height: 640 } })
  await fallback.addInitScript(() => {
    delete HTMLElement.prototype.popover
    delete HTMLButtonElement.prototype.commandForElement
    delete HTMLElement.prototype.focusGroup
    Storage.prototype.setItem = () => { throw new DOMException('隔离偏好存储不可写', 'QuotaExceededError') }
  })
  page = await fallback.newPage(); page.setDefaultTimeout(12000)
  page.on('pageerror', error => report.errors.push(error.message))
  await page.goto(base, { waitUntil: 'networkidle' }); await file('工作记录.md').waitFor()
  const fallbackTrigger = page.getByRole('button', { name: '选择上传方式', exact: true })
  await fallbackTrigger.focus(); await page.keyboard.press('ArrowDown')
  await uploadMenu().waitFor({ state: 'visible' }); await checkMenuAccessibility()
  assert(await uploadItem('上传文件').first().evaluate(element => document.activeElement === element))
  await page.keyboard.press('Escape')
  assert(await fallbackTrigger.evaluate(element => document.activeElement === element))
  await page.getByRole('button', { name: '网格视图', exact: true }).click()
  await page.locator('.cloud-file-grid').waitFor()
  await page.getByRole('button', { name: '展开空间导航', exact: true }).click()
  await page.locator('.drive-space-nav').first().waitFor({ state: 'visible' })
  await capture('fallback-and-storage.png')
  report.checks.push('无 Popover/Invoker/Focusgroup 时菜单回退；偏好不可写仍可切换布局与导航')
  await fallback.close()

  const touch = await prepare({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true })
  page = await touch.newPage(); page.setDefaultTimeout(12000)
  page.on('pageerror', error => report.errors.push(error.message))
  await page.goto(base, { waitUntil: 'networkidle' }); await file('工作记录.md').waitFor()
  assert(await page.evaluate(() => matchMedia('(pointer: coarse)').matches))
  for (const name of ['上传文件', '选择上传方式', '新建文件夹', '网格视图']) {
    const bounds = await page.getByRole('button', { name, exact: true }).boundingBox()
    assert(bounds.height >= 44, `${name}触摸高度不足`)
  }
  await page.locator('.cloud-head-search').tap({ position: { x: 8, y: 22 } })
  assert(await page.getByRole('searchbox').evaluate(element => document.activeElement === element))
  await page.getByRole('button', { name: '网格视图', exact: true }).tap()
  assert(await page.evaluate(() => getComputedStyle(document.querySelector('.cloud-file-grid')).gridTemplateColumns.split(' ').length >= 2))
  const longName = '研发与客户交付项目联合评审会议记录及接口变更确认清单（最终归档版）.md'
  await page.evaluate(name => {
    const original = window.go.desktopapp.App.CloudListInSpace
    window.go.desktopapp.App.CloudListInSpace = async space => {
      const files = await original(space)
      return [...files, { ...files.find(file => file.key === '工作记录.md'), key: name, name, fileId: '1876001234567890999' }]
    }
  }, longName)
  await page.getByRole('button', { name: '刷新文件', exact: true }).tap(); await file(longName).waitFor()
  assert(await file(longName).evaluate(element => element.scrollWidth > element.clientWidth && element.title === element.textContent))
  assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
  await capture('touch-grid-390.png')
  await page.getByRole('button', { name: '列表视图', exact: true }).tap(); await file(longName).waitFor()
  assert(await file(longName).evaluate(element => element.scrollWidth > element.clientWidth && element.title === element.textContent))
  await capture('touch-list-390.png')
  report.checks.push('真实触摸媒体条件：44px 操作目标、整块搜索可点、双列网格；长文件名完整可访问并截断显示')
  await touch.close()
  assert.deepEqual(report.errors, [], '浏览器运行错误')
} catch (error) {
  report.failure = error.stack || String(error)
  if (page && !page.isClosed()) await capture('failure.png').catch(() => {})
  process.exitCode = 1
} finally {
  await browser.close()
  await writeFile(path.join(output, 'report.json'), JSON.stringify(report, null, 2))
  console.log(JSON.stringify({ checks: report.checks, measures: report.measures, errors: report.errors, failure: report.failure, output }, null, 2))
}
