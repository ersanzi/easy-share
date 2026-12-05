// 企业治理/恢复的真实 Vue 浏览器验收；只向本机 5178 预览服务器加载代码。
// 先运行既有 docs/design/oil-ui-redesign/preview Vite。无需新增 npm 依赖。
// node scripts/diag/check-enterprise-ui-browser.mjs [build/evidence/<目录>]
// EASYSHARE_PLAYWRIGHT_MODULE 可覆盖已安装 Playwright 的绝对模块路径；EASYSHARE_BROWSER 可指定 Chrome。
import assert from 'node:assert/strict'
import { createRequire } from 'node:module'
import { mkdir, readFile, writeFile } from 'node:fs/promises'
import os from 'node:os'
import path from 'node:path'
import { installEnterpriseFixture } from './fixtures/enterprise-ui.mjs'

const require = createRequire(import.meta.url)
const playwrightModule = process.env.EASYSHARE_PLAYWRIGHT_MODULE || path.join(os.homedir(), '.cache/codex-runtimes/codex-primary-runtime/dependencies/node/node_modules/playwright')
assert(path.isAbsolute(playwrightModule), 'EASYSHARE_PLAYWRIGHT_MODULE 必须为已安装模块的绝对路径')
const { chromium } = require(playwrightModule)
const base = new URL(process.env.EASYSHARE_ENTERPRISE_UI_URL || 'http://127.0.0.1:5178')
assert(base.protocol === 'http:' && ['localhost', '127.0.0.1', '[::1]'].includes(base.hostname) && base.port === '5178', '仅允许本机 5178 mock 预览，禁止连接业务环境')
const output = path.resolve(process.argv[2] || path.join('build/evidence', 'enterprise-ui-' + new Date().toISOString().replace(/[:.]/g, '-')))
await mkdir(output, { recursive: true })
const report = { startedAt: new Date().toISOString(), base: base.origin, playwrightModule, browser: '', source: '真实 Vue 源码 + mock.ts 独立延迟响应 fixture', viewport: { width: 1440, height: 1000 }, checks: [], layouts: [], screenshots: [], downloads: [], calls: {}, errors: [], blockedRequests: [], passed: false }
const browser = await chromium.launch(process.env.EASYSHARE_BROWSER ? { executablePath: process.env.EASYSHARE_BROWSER, headless: true } : { channel: 'chrome', headless: true })
report.browser = await browser.version()
const pages = []
let currentStep = '', activePage
const test = async (name, action) => {
  currentStep = name
  const start = Date.now()
  await action()
  report.checks.push({ name, passed: true, durationMs: Date.now() - start })
  console.log('PASS ' + name)
}
const screenshot = async (page, name) => {
  // 保留真实 motion/reduced-motion 设置，等待有限入场动画结束后截取稳定像素。
  await page.evaluate(async () => {
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))
    const finite = document.getAnimations().filter(animation =>
      animation.playState === 'running' && Number.isFinite(animation.effect?.getComputedTiming().endTime))
    await Promise.allSettled(finite.map(animation => animation.finished))
  })
  await page.screenshot({ path: path.join(output, name + '.png'), fullPage: true })
  report.screenshots.push(name + '.png')
}
const textVisible = (locator, text) => locator.filter({ hasText: text }).first().waitFor({ state: 'visible' })
const disabled = async locator => assert(await locator.isDisabled(), '预期原生按钮已禁用')
const pending = async (page, method) => {
  await page.waitForFunction(method => window.__enterprise.pending.some(call => call.method === method), method)
  return page.evaluate(method => {
    const call = window.__enterprise.pending.find(call => call.method === method)
    return { sequence: call.sequence, method: call.method, args: call.args, actorId: call.actorId }
  }, method)
}
const settle = (page, call, outcome) => page.evaluate(({ sequence, outcome }) => window.__enterprise.settle(sequence, outcome), { sequence: call.sequence, outcome })
const calls = (page, method) => page.evaluate(method => window.__enterprise.calls.filter(call => call.method === method), method)
const createPage = async (name, scene, reducedMotion = 'no-preference') => {
  currentStep = '打开 ' + name + ' 场景'
  const context = await browser.newContext({ viewport: report.viewport, reducedMotion, locale: 'zh-CN', acceptDownloads: true, serviceWorkers: 'block' })
  // 只允许预览静态资源与本机 Vite HMR。接口误调用会阻断并使本次验收失败。
  await context.route('**/*', async route => {
    const url = new URL(route.request().url())
    if (url.origin !== base.origin || /^\/(api|kapi|easyshare)(\/|$)/.test(url.pathname)) {
      report.blockedRequests.push({ scene, url: url.href }); return route.abort('blockedbyclient')
    }
    if (url.pathname === '/favicon.ico') return route.fulfill({ status: 204, body: '' })
    if (url.pathname.endsWith('/mock.ts')) {
      const response = await route.fetch({ maxRedirects: 0 })
      assert(response.ok(), '预览 mock.ts 不可用')
      return route.fulfill({ response, body: (await response.text()) + '\n;(' + installEnterpriseFixture.toString() + ')();\n' })
    }
    return route.continue()
  })
  await context.routeWebSocket('**/*', socket => {
    const url = new URL(socket.url())
    if (url.protocol === 'ws:' && url.hostname === base.hostname && url.port === base.port) socket.connectToServer()
    else { report.blockedRequests.push({ scene, url: url.href }); socket.close() }
  })
  const page = await context.newPage()
  activePage = page; pages.push({ name, page, context, reducedMotion })
  page.setDefaultTimeout(10000)
  page.on('pageerror', error => report.errors.push({ scene, type: 'pageerror', message: error.message }))
  page.on('console', message => { if (message.type() === 'error') report.errors.push({ scene, type: 'console', message: message.text() }) })
  await page.goto(new URL('/?scene=' + scene, base).href)
  await page.waitForFunction(() => !!window.__enterprise)
  await page.locator('.workspace').waitFor()
  await page.evaluate(() => document.fonts.ready)
  return page
}

try {
  const governance = await createPage('governance', 'admin')
  await governance.getByRole('tab', { name: '治理', exact: true }).click()
  const panel = governance.getByRole('tabpanel', { name: '权限治理', exact: true })
  const baseline = panel.getByRole('form', { name: '安全默认基线', exact: true })
  await baseline.waitFor()
  await test('基线显式编辑、pending 与冲突草稿保留', async () => {
    const drive = baseline.getByRole('checkbox', { name: '网盘', exact: true })
    await drive.focus(); await governance.keyboard.press('Space')
    await baseline.getByRole('checkbox', { name: '知识问答', exact: true }).check()
    assert.equal((await calls(governance, 'AdminSavePermissionBaseline')).length, 0, '编辑不应自动保存')
    await baseline.getByRole('button', { name: '保存安全基线', exact: true }).click()
    const request = await pending(governance, 'AdminSavePermissionBaseline')
    assert.deepEqual(request.args, [{ revision: 7, knowledge: true, meeting: false, drive: true, shared: false, plugin: false }])
    await disabled(baseline.getByRole('button', { name: '保存中…', exact: true }))
    await screenshot(governance, '01-baseline-pending')
    await settle(governance, request, { error: '409：安全基线版本已更新，请读取最新版本' })
    await textVisible(panel.getByRole('alert'), '草稿仍保留')
    assert(await drive.isChecked()); assert(await baseline.getByRole('checkbox', { name: '知识问答', exact: true }).isChecked())
    await screenshot(governance, '02-baseline-conflict-draft')
    await governance.evaluate(() => { window.__enterprise.baseline.revision = 8 })
    await panel.getByRole('button', { name: '读取最新版本', exact: true }).click()
    await textVisible(panel.getByRole('status'), '未保存的选择已保留')
    assert(await drive.isChecked()); assert(await baseline.getByRole('checkbox', { name: '知识问答', exact: true }).isChecked())
    await baseline.getByRole('button', { name: '保存安全基线', exact: true }).click()
    const retry = await pending(governance, 'AdminSavePermissionBaseline')
    assert.equal(retry.args[0].revision, 8)
    const saved = { ...retry.args[0], revision: 9 }
    await governance.evaluate(value => { window.__enterprise.baseline = value }, saved)
    await settle(governance, retry, { value: saved })
    await textVisible(panel.getByRole('status'), '安全基线已保存')
    await screenshot(governance, '03-baseline-saved')
  })
  const audit = panel.getByRole('form', { name: '权限审计', exact: true })
  const query = { limit: 50, targetUserId: '1876001234567890124', actorId: '1876001234567890123', action: 'feature.save', fromTime: '2026-11-25T09:30', toTime: '2026-11-27T09:30' }
  await test('审计筛选保留长 ID、分页 pending 与已加载记录', async () => {
    await audit.getByLabel('目标账号编号', { exact: true }).fill(query.targetUserId)
    await audit.getByLabel('操作者账号编号', { exact: true }).fill(query.actorId)
    await audit.getByLabel('操作类型', { exact: true }).selectOption(query.action)
    await audit.getByLabel('开始时间（含）', { exact: true }).fill(query.fromTime)
    await audit.getByLabel('结束时间（不含）', { exact: true }).fill(query.toTime)
    await disabled(audit.getByRole('button', { name: '导出当前查询 CSV', exact: true }))
    await audit.getByRole('button', { name: '查询审计', exact: true }).click()
    await textVisible(panel.locator('caption'), '1 条记录 · 1 页')
    assert.deepEqual((await calls(governance, 'AdminPermissionAudit')).at(-1).args, [query])
    await panel.getByRole('button', { name: '加载下一页', exact: true }).click()
    const request = await pending(governance, 'AdminPermissionAudit')
    assert.deepEqual(request.args, [{ ...query, beforeId: '9002' }])
    await textVisible(panel.getByRole('status'), '正在读取审计记录')
    assert.equal(await panel.locator('tbody tr').count(), 1)
    await screenshot(governance, '04-audit-next-page-pending')
    const lastPage = await governance.evaluate(() => window.__enterprise.auditLastPage)
    await settle(governance, request, { value: lastPage })
    await textVisible(panel.locator('caption'), '2 条记录 · 2 页')
    await textVisible(panel.locator('.setting-hint'), '已到最后一页')
    await screenshot(governance, '05-audit-two-pages')
  })
  const downloaded = []
  governance.on('download', download => downloaded.push(download))
  const csvPage = (last = false) => ({ csv: '\uFEFFaudit_id,action\r\n' + (last ? '9001' : '9003') + ',feature.save\r\n', hasMore: !last, nextBeforeId: last ? null : '9002' })
  await test('CSV 逐页进度、失败不下载、重试只输出一个完整文件', async () => {
    await audit.getByRole('button', { name: '导出当前查询 CSV', exact: true }).click()
    const first = await pending(governance, 'AdminPermissionAuditExport')
    assert.deepEqual(first.args, [query])
    await settle(governance, first, { value: csvPage() })
    const second = await pending(governance, 'AdminPermissionAuditExport')
    assert.deepEqual(second.args, [{ ...query, beforeId: '9002' }])
    await textVisible(panel.getByRole('status'), '已读取 1 页')
    assert.equal(downloaded.length, 0)
    await screenshot(governance, '06-audit-export-progress')
    await settle(governance, second, { error: '第二页暂时不可用' })
    await textVisible(panel.getByRole('alert'), '导出失败，未生成文件')
    assert.equal(downloaded.length, 0)
    await screenshot(governance, '07-audit-export-failure')
    await panel.getByRole('button', { name: '重新导出', exact: true }).click()
    await settle(governance, await pending(governance, 'AdminPermissionAuditExport'), { value: csvPage() })
    const last = await pending(governance, 'AdminPermissionAuditExport')
    const downloadPromise = governance.waitForEvent('download')
    await settle(governance, last, { value: csvPage(true) })
    const download = await downloadPromise
    assert.equal(download.suggestedFilename(), 'permission-audit.csv')
    await download.saveAs(path.join(output, 'permission-audit.csv'))
    const csv = await readFile(path.join(output, 'permission-audit.csv'), 'utf8')
    assert.equal(csv, '\uFEFFaudit_id,action\r\n9003,feature.save\r\n9001,feature.save\r\n')
    await textVisible(panel.getByRole('status'), 'CSV 已生成，共 2 页')
    assert.equal(downloaded.length, 1)
    report.downloads.push({ file: 'permission-audit.csv', pages: 2, headerCount: 1, rows: 2 })
    await screenshot(governance, '08-audit-export-complete')
  })

  const transfers = await createPage('tasks', 'transfers')
  const taskList = transfers.locator('.transfer-list')
  const upload = taskList.locator('[data-task-id="retry-upload"]')
  await upload.waitFor()
  const retryButton = upload.locator('.task-retry-button')
  await test('任务区分中断、失败、等待与续传/重下说明', async () => {
    await textVisible(upload.locator('.task-status'), '已中断')
    await textVisible(upload, '无法复用时重新上传')
    await textVisible(taskList.locator('[data-task-id="retry-download"]'), '旧下载片段不会作为续传数据')
    await textVisible(taskList.locator('[data-task-id="legacy-waiting"]'), '等待网络')
    await textVisible(taskList.locator('[data-task-id="legacy-waiting"]'), '旧任务没有恢复信息')
    assert.equal(await taskList.locator('[data-task-id="legacy-waiting"] .task-retry-button').count(), 0)
  })
  await test('任务 pending 键盘重复点击去重、仅锁当前行、失败可再次提交', async () => {
    await retryButton.focus(); await transfers.keyboard.press('Enter')
    const request = await pending(transfers, 'RetryTask')
    await transfers.keyboard.press('Enter')
    assert.equal((await calls(transfers, 'RetryTask')).length, 1)
    assert.deepEqual(request.args, ['retry-upload'])
    assert.equal(await retryButton.getAttribute('aria-disabled'), 'true')
    assert(await retryButton.evaluate(button => button === document.activeElement))
    assert.equal(await taskList.locator('[data-task-id="retry-download"] .task-retry-button').getAttribute('aria-disabled'), 'false')
    await screenshot(transfers, '09-task-pending-deduplicated')
    await settle(transfers, request, { error: '恢复请求失败：源文件正在占用' })
    await textVisible(upload.getByRole('alert'), '源文件正在占用')
    assert.equal(await retryButton.getAttribute('aria-disabled'), 'false')
    await textVisible(upload, 'A账号_报告.pdf')
    await screenshot(transfers, '10-task-retry-error')
    await retryButton.click()
    await pending(transfers, 'RetryTask')
    assert.equal((await calls(transfers, 'RetryTask')).length, 2)
  })
  await test('换号后旧账号成功响应不能解除新账号 pending 或串入内容', async () => {
    const old = await pending(transfers, 'RetryTask')
    await transfers.evaluate(() => window.__enterprise.switchAccount('B'))
    await textVisible(upload, 'B账号_报告.pdf')
    assert.equal(await retryButton.getAttribute('aria-disabled'), 'false')
    await retryButton.click()
    const current = await transfers.evaluate(() => {
      const call = window.__enterprise.pending.filter(call => call.method === 'RetryTask').at(-1)
      return { sequence: call.sequence, actorId: call.actorId }
    })
    assert.notEqual(old.actorId, current.actorId)
    await settle(transfers, old, {})
    // 跨两个动画帧等待 Promise/渲染完成；不以固定毫秒推断异步完成。
    await transfers.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
    assert.equal(await retryButton.getAttribute('aria-disabled'), 'true')
    await textVisible(upload, 'B账号_报告.pdf')
    assert(!(await transfers.locator('.transfer-list').innerText()).includes('A账号_报告.pdf'))
    assert(!(await upload.innerText()).includes('恢复请求已受理'))
    await screenshot(transfers, '11-account-generation-isolation')
    await settle(transfers, current, { error: 'B账号的本次请求失败' })
    await textVisible(upload.getByRole('alert'), 'B账号的本次请求失败')
    await retryButton.focus(); await transfers.keyboard.press('Enter')
    const latest = await pending(transfers, 'RetryTask')
    await transfers.evaluate(() => window.__enterprise.advanceTask('retry-upload'))
    await settle(transfers, latest, {})
    await textVisible(upload.locator('.task-status'), '进行中')
    await retryButton.waitFor({ state: 'detached' })
    assert(await upload.evaluate(row => row.contains(document.activeElement)), '按钮退出后键盘焦点应留在原任务')
    await screenshot(transfers, '12-task-running-focus-retained')
  })

  const knowledge = await createPage('knowledge', 'knowledge', 'reduce')
  await knowledge.getByRole('tab', { name: '文档', exact: true }).click()
  const documentRow = knowledge.locator('[data-job-id="index-job"]')
  await documentRow.waitFor()
  const indexRetry = documentRow.locator('.knowledge-retry-button')
  const readPrevious = async () => {
    await documentRow.locator('.knowledge-doc-row').click()
    const reader = knowledge.getByRole('dialog', { name: '差旅制度.pdf', exact: true })
    await textVisible(reader, '上一成功版本：差旅报销须提交住宿发票与审批单。')
    assert.deepEqual((await calls(knowledge, 'KnowledgeDocument')).at(-1).args, ['knowledge-file', 'v1'])
    return reader
  }
  await test('知识失败任务仍可阅读上一成功版本', async () => {
    const reader = await readPrevious()
    await screenshot(knowledge, '13-knowledge-previous-version')
    await reader.getByRole('button', { name: '关闭', exact: true }).click()
    await reader.waitFor({ state: 'hidden' })
  })
  await test('知识重试传0计数、pending 去重、失败保留搜索和旧版本', async () => {
    await knowledge.getByRole('searchbox', { name: '搜索文档', exact: true }).fill('制度')
    await indexRetry.focus(); await knowledge.keyboard.press('Enter')
    const request = await pending(knowledge, 'KnowledgeRetryJob')
    await knowledge.keyboard.press('Enter')
    assert.equal((await calls(knowledge, 'KnowledgeRetryJob')).length, 1)
    assert.deepEqual(request.args, ['index-job', 0])
    assert.equal(await indexRetry.getAttribute('aria-disabled'), 'true')
    assert(!(await documentRow.locator('.knowledge-doc-row').isDisabled()))
    await screenshot(knowledge, '14-knowledge-index-pending')
    await settle(knowledge, request, { error: '索引依赖暂时不可用' })
    await textVisible(documentRow.getByRole('alert'), '索引依赖暂时不可用')
    await textVisible(documentRow, '原索引服务暂不可用')
    assert.equal(await knowledge.getByRole('searchbox', { name: '搜索文档', exact: true }).inputValue(), '制度')
    await screenshot(knowledge, '15-knowledge-index-failure')
    await indexRetry.click()
    const retry = await pending(knowledge, 'KnowledgeRetryJob')
    const queued = await knowledge.evaluate(() => { window.__enterprise.queueIndex(); return window.__enterprise.job })
    await settle(knowledge, retry, { value: queued })
    await textVisible(documentRow.locator('.knowledge-doc-status'), '排队中')
    const reader = await readPrevious()
    assert(await knowledge.evaluate(() => matchMedia('(prefers-reduced-motion: reduce)').matches))
    await screenshot(knowledge, '16-knowledge-queued-old-content-reduced-motion')
    await reader.getByRole('button', { name: '关闭', exact: true }).click()
    await reader.waitFor({ state: 'hidden' })
    await knowledge.getByRole('tab', { name: '问答', exact: true }).click()
  })
  // 窄窗只检查页面/卡片/表单不越界，审计表允许在自己的具名滚动区域内横向滚动。
  for (const [index, width] of [1024, 960].entries()) {
    await test('治理 ' + width + 'px 无横向溢出，日期成对排列且内容留有内边距', async () => {
      activePage = governance
      await governance.setViewportSize({ width, height: report.viewport.height })
      await panel.evaluate(element => element.scrollIntoView({ block: 'start', behavior: 'instant' }))
      await screenshot(governance, (17 + index) + '-governance-' + width + '-final')
      const layout = await panel.evaluate(element => {
        const rect = node => {
          const { left, right, top, width, height } = node.getBoundingClientRect()
          return { left, right, top, width, height }
        }
        const nodes = [element, ...element.querySelectorAll('.card, .governance-filter-grid, .admin-field, .governance-table-scroll, input, select, button')]
        const outsideViewport = nodes.filter(node => {
          const box = rect(node)
          return box.width > 0 && box.height > 0 && (box.left < -1 || box.right > innerWidth + 1)
        }).map(node => ({ tag: node.tagName, name: node.getAttribute('name'), className: node.className, ...rect(node) }))
        const containers = [element, ...element.querySelectorAll('.card, .governance-filter-grid, .admin-field')]
        const overflowingContainers = containers.filter(node => node.scrollWidth > node.clientWidth + 1)
          .map(node => ({ className: node.className, clientWidth: node.clientWidth, scrollWidth: node.scrollWidth }))
        const cards = [...element.querySelectorAll(':scope > .card')].map(card => {
          const hint = card.querySelector(':scope > .setting-hint')
          return { ...rect(card), textInset: hint ? rect(hint).left - rect(card).left : null }
        })
        return {
          viewportWidth: innerWidth, documentClientWidth: document.documentElement.clientWidth,
          documentScrollWidth: document.documentElement.scrollWidth,
          outsideViewport, overflowingContainers, cards,
          fontSize: getComputedStyle(element).fontSize,
          fromTime: rect(element.querySelector('[name="fromTime"]')),
          toTime: rect(element.querySelector('[name="toTime"]')),
        }
      })
      report.layouts.push(layout)
      assert.equal(layout.viewportWidth, width)
      assert(layout.documentScrollWidth <= layout.documentClientWidth + 1, '文档出现横向溢出')
      assert.deepEqual(layout.outsideViewport, [], '治理控件越出视口')
      assert.deepEqual(layout.overflowingContainers, [], '治理卡片或筛选容器出现横向溢出')
      assert(layout.cards.every(card => card.textInset === null || card.textInset >= 12), '卡片说明文案缺少内边距')
      assert(Math.abs(layout.fromTime.top - layout.toTime.top) <= 1, '起止时间未成对排列')
      assert(layout.toTime.left - layout.fromTime.right >= 8, '时间字段缺少可读间距')
    })
  }
  assert.deepEqual(report.blockedRequests, [], '出现预览外或业务 API 请求，已阻断')
  assert.deepEqual(report.errors, [], '浏览器存在未处理异常或 console.error')
  report.passed = true
} catch (error) {
  report.failure = { step: currentStep, message: error.message, stack: error.stack }
  if (activePage && !activePage.isClosed()) await screenshot(activePage, 'failure').catch(() => {})
  process.exitCode = 1
  console.error('FAIL ' + currentStep + ': ' + error.message)
} finally {
  for (const { name, page, context, reducedMotion } of pages) {
    report.calls[name] = { reducedMotion, calls: await page.evaluate(() => window.__enterprise?.calls || []).catch(() => []) }
    await context.close()
  }
  report.finishedAt = new Date().toISOString()
  await writeFile(path.join(output, 'report.json'), JSON.stringify(report, null, 2) + '\n')
  await browser.close()
  console.log((report.passed ? 'PASS' : 'FAIL') + ' ' + report.checks.length + ' checks; evidence: ' + output)
}
