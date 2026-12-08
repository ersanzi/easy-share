// 追加到预览 mock.ts 的浏览器专用 fixture。不得导入生产入口或请求业务服务。
// Promise 由验收脚本显式完成，pending/换号断言不依赖网络或固定 sleep。
export function installEnterpriseFixture() {
  const clone = value => structuredClone(value)
  const features = { knowledge: true, meeting: true, drive: true, shared: true, plugin: true }
  const accounts = {
    A: { loggedIn: true, userId: '1876001234567890123', userName: 'fixture-a', nickName: '验收账号 A', avatar: '', isAdmin: true, adminScope: 'all', features },
    B: { loggedIn: true, userId: '1876001234567890124', userName: 'fixture-b', nickName: '验收账号 B', avatar: '', isAdmin: true, adminScope: 'all', features },
  }
  const tasksFor = account => [
    { id: 'retry-upload', ownerId: accounts[account].userId, kind: 'cloud_upload', fileName: account + '账号_报告.pdf', direction: 'send', peer: '', totalBytes: 10000, transferredBytes: 4500, speed: 0, status: 'interrupted', attempt: 1, retryable: true, retryMode: 'resume_or_restart', createdAt: '2026-11-26T00:00:00Z', updatedAt: '2026-11-26T00:00:01Z' },
    { id: 'retry-download', ownerId: accounts[account].userId, kind: 'cloud_download', fileName: account + '账号_附件.zip', direction: 'receive', peer: '', totalBytes: 20000, transferredBytes: 3000, speed: 0, status: 'failed', error: '原下载连接中断', attempt: 1, retryable: true, retryMode: 'restart', createdAt: '2026-11-26T00:00:00Z', updatedAt: '2026-11-26T00:00:00Z' },
    { id: 'legacy-waiting', ownerId: accounts[account].userId, kind: 'cloud_upload', fileName: '等待网络_旧任务.txt', direction: 'send', peer: '', totalBytes: 100, transferredBytes: 0, speed: 0, status: 'waiting_network', retryable: false, retryReason: '旧任务没有恢复信息，请重新发起传输' },
  ]
  const document = { job_id: 'index-job', file_id: 'knowledge-file', version_id: 'v2', filename: '差旅制度.pdf', status: 'failed', stage: 'embedding', progress: 40, retry_count: 0, can_retry: true, error_code: 'IndexUnavailable', error_message: '原索引服务暂不可用', updated_at: '2026-11-26T00:00:00Z', ready: true, read_version_id: 'v1', chunks: 1, characters: 30, source_bytes: 1024 }
  const fixture = {
    account: 'A', calls: [], pending: [], baseline: { revision: 7, knowledge: false, meeting: false, drive: false, shared: false, plugin: false },
    tasks: tasksFor('A'), documents: [document],
  }
  window.__enterprise = fixture
  const record = (method, args) => {
    const call = { sequence: fixture.calls.length + 1, method, args: clone(args), actorId: accounts[fixture.account].userId }
    fixture.calls.push(call)
    return call
  }
  const immediate = (method, produce) => (...args) => { record(method, args); return Promise.resolve(clone(produce(...args))) }
  const deferred = method => (...args) => new Promise((resolve, reject) => {
    const call = record(method, args)
    fixture.pending.push({ ...call, resolve, reject })
  })
  fixture.settle = (sequence, outcome) => {
    const index = fixture.pending.findIndex(call => call.sequence === sequence)
    if (index < 0) throw new Error('找不到待响应 fixture 调用：' + sequence)
    const [call] = fixture.pending.splice(index, 1)
    if (outcome.error !== undefined) call.reject(new Error(outcome.error))
    else call.resolve(clone(outcome.value))
  }
  const handlers = new Map()
  const previousRuntime = window.runtime
  window.runtime = new Proxy({}, { get: (_, key) => {
    if (key === 'EventsOnMultiple') return (name, callback) => {
      const listeners = handlers.get(name) || new Set()
      listeners.add(callback); handlers.set(name, listeners)
      return () => listeners.delete(callback)
    }
    if (key === 'EventsOff') return (...names) => names.flat().forEach(name => handlers.delete(name))
    return previousRuntime[key]
  } })
  fixture.emit = (name, data) => [...(handlers.get(name) || [])].forEach(callback => callback(clone(data)))
  fixture.switchAccount = account => {
    if (!accounts[account]) throw new Error('未知 fixture 账号')
    fixture.account = account; fixture.tasks = tasksFor(account)
    fixture.emit('auth:restored', accounts[account])
  }
  fixture.advanceTask = id => {
    fixture.tasks = fixture.tasks.map(task => task.id === id ? { ...task, status: 'running', retryable: false, retryReason: '正在传输', attempt: task.attempt + 1, updatedAt: '2026-11-26T00:01:00Z' } : task)
    fixture.emit('core-event', JSON.stringify({ type: 'transfer.updated', data: fixture.tasks.find(task => task.id === id) }))
  }
  fixture.job = { id: document.job_id, file_id: document.file_id, version_id: document.version_id, filename: document.filename, status: 'queued', stage: 'queued', progress: 0, retry_count: 1, updated_at: '2026-11-26T00:02:00Z' }
  fixture.queueIndex = () => { fixture.documents = [{ ...document, ...fixture.job, can_retry: false, error_code: null, error_message: null }] }
  const permissions = { knowledge: false, meeting: false, drive: false, shared: false, plugin: false }
  const audit = id => ({ auditId: id, actorId: accounts.A.userId, targetUserId: accounts.B.userId, targetId: accounts.B.userId, action: 'feature.save', beforePermissions: permissions, afterPermissions: { ...permissions, drive: true }, createTime: '2026-11-26 08:00:00' })
  fixture.auditLastPage = { items: [audit('9001')], hasMore: false, nextBeforeId: null }
  const api = window.go.desktopapp.App
  api.CurrentUser = immediate('CurrentUser', () => accounts[fixture.account])
  api.Login = api.CurrentUser
  api.GetSnapshot = immediate('GetSnapshot', () => ({ status: { core: true, discovery: true, receiver: true, webdav: true, cloudEnabled: true }, peers: [], tasks: fixture.tasks }))
  api.MySpaces = immediate('MySpaces', () => [])
  api.CloudUsage = immediate('CloudUsage', () => ({ usedBytes: 1024, quotaBytes: 10485760 }))
  api.RetryTask = deferred('RetryTask')
  api.AdminPermissionBaseline = immediate('AdminPermissionBaseline', () => fixture.baseline)
  api.AdminSavePermissionBaseline = deferred('AdminSavePermissionBaseline')
  api.AdminPermissionMembers = immediate('AdminPermissionMembers', () => [{ userId: accounts.B.userId, userName: 'fixture-b', nickName: '验收员工', deptId: '101', deptName: '验收部门', status: '0', ...features, adminScope: 'none', roleIds: [], roleNames: [] }])
  api.AdminPermissionRoles = immediate('AdminPermissionRoles', () => [])
  api.AdminPermissionAudit = query => query.beforeId ? deferred('AdminPermissionAudit')(query) : immediate('AdminPermissionAudit', () => ({ items: [audit('9003')], hasMore: true, nextBeforeId: '9002' }))(query)
  api.AdminPermissionAuditExport = deferred('AdminPermissionAuditExport')
  api.KnowledgeStatus = immediate('KnowledgeStatus', () => ({ configured: true, loggedIn: true, serverUrl: 'http://knowledge.fixture.invalid', username: accounts[fixture.account].userName, role: 'user', mode: 'sso' }))
  api.KnowledgeHealth = immediate('KnowledgeHealth', () => ({ records: 1, documents: 1, llm: 'absent', watch_dirs: 0 }))
  api.KnowledgeDocuments = immediate('KnowledgeDocuments', () => ({ documents: fixture.documents }))
  api.KnowledgeRetryJob = deferred('KnowledgeRetryJob')
  api.KnowledgeDocument = immediate('KnowledgeDocument', (fileId, versionId) => ({
    manifest: { file_id: fileId, version_id: versionId, filename: document.filename, blocks: 1, source_bytes: 1024, processed_at: '2026-11-25T00:00:00Z', can_download: false },
    document: { filename: document.filename, blocks: [{ id: 'previous-success', type: 'paragraph', text: '上一成功版本：差旅报销须提交住宿发票与审批单。' }] },
  }))
}
