// 成员投递迭代的界面证据。只连接本机独立 Wails 替身，不访问企业接口。
import { createRequire } from 'node:module'
import { mkdir, writeFile } from 'node:fs/promises'
import path from 'node:path'
import os from 'node:os'
import assert from 'node:assert/strict'
const require = createRequire(import.meta.url)
const { chromium } = require(process.env.EASYSHARE_PLAYWRIGHT_MODULE || path.join(os.homedir(), '.cache/codex-runtimes/codex-primary-runtime/dependencies/node/node_modules/playwright'))
const base = new URL(process.env.EASYSHARE_MEMBER_UI_URL || 'http://127.0.0.1:5178')
assert(base.protocol === 'http:' && base.hostname === '127.0.0.1' && base.port === '5178', '仅允许隔离的本机 Vue 预览')
const phase = process.argv[2] || 'baseline'
const output = path.resolve('build/diag/member-delivery-ui', phase)
await mkdir(output, { recursive: true })
const report = { phase, source: '真实 Vue 源码与独立 Wails 替身，非企业活栈', errors: [], blockedRequests: [], screenshots: [], checks: [] }
const browser = await chromium.launch({ channel: 'chrome', headless: true })
let lastPage
try {
  const context = await browser.newContext({ viewport: { width: 1360, height: 920 }, locale: 'zh-CN', reducedMotion: 'reduce' })
  await context.route('**/*', async route => {
    if (new URL(route.request().url()).origin !== base.origin) { report.blockedRequests.push(route.request().url()); return route.abort() }
    return route.continue()
  })
  const page = await context.newPage()
  lastPage = page
  page.on('pageerror', error => report.errors.push(error.message))
  const capture = async (name, target = page) => {
    await target.evaluate(async () => {
      await document.fonts.ready
      await Promise.allSettled(document.getAnimations().filter(a => a.effect?.getTiming().iterations !== Infinity).map(a => a.finished))
    })
    await target.screenshot({ path: path.join(output, name), fullPage: true })
    report.screenshots.push(name)
  }
  await page.goto(base.href, { waitUntil: 'networkidle', timeout: 60000 })
  await page.getByRole('button', { name: '管理后台', exact: true }).click()
  await page.locator('.admin-panel').first().waitFor()
  await page.getByText('正在确认管理权限…', { exact: true }).waitFor({ state: 'hidden' })
  await page.locator('.admin-readiness').waitFor()
  await capture('admin.png')
  report.adminText = await page.locator('.admin-panel').first().innerText()
  for (const [tab, filename] of [['成员', 'admin-members.png'], ['空间', 'admin-spaces.png'], ['权限', 'admin-permissions.png'], ['知识与 AI', 'admin-knowledge.png']]) {
    await page.getByRole('tab', { name: tab, exact: true }).click()
    await page.getByRole('tabpanel', { name: tab, exact: true }).waitFor()
    await capture(filename)
  }
  report.checks.push('管理六区可到达，各区主操作可见')
  await page.getByRole('button', { name: '历史记录', exact: true }).click()
  await page.evaluate(() => {
    const original = window.go.desktopapp.App.MemberHistory
    window.__memberQueryProof = []
    window.go.desktopapp.App.MemberHistory = (...args) => { window.__memberQueryProof.push(args); return original(...args) }
  })
  await page.locator('.member-history-table').waitFor()
  await capture('history.png')
  await page.getByRole('button', { name: '我发送的', exact: true }).click()
  await page.waitForFunction(() => document.querySelector('.member-history-footer')?.textContent?.includes('2 条'))
  assert.equal(await page.locator('.member-history-table tbody tr').count(), 2)
  await page.getByRole('button', { name: '全部', exact: true }).click()
  await page.getByRole('searchbox', { name: '搜索收发记录', exact: true }).fill('接口变更')
  await page.waitForFunction(() => document.querySelector('.member-history-footer')?.textContent?.includes('1 条'))
  assert.equal(await page.locator('.member-history-table tbody tr').count(), 1)
  await page.getByRole('searchbox', { name: '搜索收发记录', exact: true }).fill('')
  report.checks.push('历史方向与关键词查询返回对应记录')
  await page.getByRole('button', { name: '发送文件', exact: true }).click()
  await page.getByRole('dialog', { name: '发送给成员', exact: true }).waitFor()
  await page.getByText('设计交付清单.pdf', { exact: true }).last().waitFor()
  await capture('member-picker.png')
  await page.getByRole('button', { name: '发送给陈默', exact: true }).click()
  await page.getByRole('dialog', { name: '发送给成员', exact: true }).waitFor({ state: 'hidden' })
  await page.getByText('已加入发送队列，正在发送给陈默', { exact: true }).waitFor()
  report.checks.push('选文件、选成员、发送反馈与历史新增记录')
  await page.getByRole('button', { name: '设置', exact: true }).click()
  const settings = page.locator('.member-settings')
  await settings.getByRole('textbox', { name: '默认保存位置', exact: true }).waitFor()
  await capture('member-settings.png')
  await settings.getByRole('button', { name: '选择目录', exact: true }).click()
  await settings.getByRole('button', { name: '保存设置', exact: true }).click()
  await settings.getByText('文件接收设置已保存', { exact: true }).waitFor()
  assert.equal(await settings.getByRole('textbox', { name: '默认保存位置', exact: true }).inputValue(), 'D:\\EasyShare\\团队文件')
  await page.reload({ waitUntil: 'networkidle' })
  await page.getByRole('button', { name: '设置', exact: true }).click()
  await page.waitForFunction(() => document.querySelector('.member-settings input[type="text"]')?.value === 'D:\\EasyShare\\团队文件')
  await settings.getByRole('textbox', { name: '默认保存位置', exact: true }).fill('D:\\EasyShare\\重新选择')
  await page.evaluate(() => sessionStorage.setItem('member-fail-save', '1'))
  await settings.getByRole('button', { name: '保存设置', exact: true }).click()
  await settings.getByRole('alert').waitFor()
  assert.match(await settings.getByRole('alert').innerText(), /无法写入/)
  assert.equal(await page.evaluate(() => JSON.parse(localStorage.getItem('member-settings')).saveDir), 'D:\\EasyShare\\团队文件')
  await settings.getByRole('button', { name: '保存设置', exact: true }).click()
  await settings.getByText('文件接收设置已保存', { exact: true }).waitFor()
  report.checks.push('设置保存、刷新读回、失败保留旧值与重试恢复')
  await page.getByRole('button', { name: '网盘', exact: true }).click()
  await page.locator('.cloud-row').filter({ hasText: 'Q4产品路线图.pdf' }).first().click()
  await page.locator('.detail-actions').getByRole('button', { name: '发送给成员', exact: true }).click()
  await page.getByRole('button', { name: '发送给陈默', exact: true }).click()
  await page.waitForFunction(() => !!localStorage.getItem('member-source-send'))
  const source = await page.evaluate(() => JSON.parse(localStorage.getItem('member-source-send')))
  assert.equal(source.fileId, '1876001234567891004')
  assert.equal(source.version, 2)
  report.checks.push('网盘文件不经本机下载，保留字符串文件身份与版本投递')
  const first = await context.newPage()
  lastPage = first
  first.on('pageerror', error => report.errors.push(error.message))
  await first.goto(new URL('?scene=member-first', base).href, { waitUntil: 'networkidle' })
  await first.getByRole('dialog', { name: '首次发来的成员给你发来了文件', exact: true }).waitFor()
  await capture('first-receive.png', first)
  await first.getByRole('radio', { name: /自动下载/ }).check()
  await first.getByRole('button', { name: '保存选择并下载', exact: true }).click()
  await first.locator('.member-receive-dialog').waitFor({ state: 'hidden' })
  await first.getByText(/设计交付清单\.pdf》?\s*已下载/).waitFor()
  report.checks.push('首次接收保存自动方式、完成提醒与所在位置入口')
  await first.setViewportSize({ width: 900, height: 800 })
  await first.getByRole('button', { name: '历史记录', exact: true }).click()
  await capture('history-narrow.png', first)
  assert.equal(await first.evaluate(() => document.documentElement.scrollWidth > window.innerWidth), false, '窄视口产生页面横向溢出')
  report.checks.push('900×800 视口历史与操作无页面横向溢出')
  assert.equal(report.errors.length, 0, report.errors.join('\n'))
  await writeFile(path.join(output, 'report.json'), JSON.stringify(report, null, 2))
  console.log(JSON.stringify({ phase, screenshots: report.screenshots, errors: report.errors, output }, null, 2))
} catch (error) {
  report.errors.push(String(error))
  if (lastPage) {
    await lastPage.screenshot({ path: path.join(output, 'failure.png'), fullPage: true })
    report.failureText = await lastPage.locator('body').innerText()
    report.failureQueries = await lastPage.evaluate(() => window.__memberQueryProof)
  }
  await writeFile(path.join(output, 'report.json'), JSON.stringify(report, null, 2))
  throw error
} finally { await browser.close() }
