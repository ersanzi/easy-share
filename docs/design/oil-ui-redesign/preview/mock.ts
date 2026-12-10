// 预览专用 Wails 打桩：只在浏览器里跑界面时使用，不参与桌面端打包。
// 场景由 ?scene= 选择（overview / devices / transfers / cloud / knowledge / meetings / settings / admin / empty / login），
// 供截图工具切换状态；真实产品里这些数据全部来自 Core。
const scene = new URLSearchParams(location.search).get('scene') || 'overview'

const now = Date.now()
const iso = (minutesAgo: number) => new Date(now - minutesAgo * 60000).toISOString()
const adminDirectoryRows = [
  { userId: '1876001234567890123', userName: 'lifeng', nickName: '李丰', deptId: '101', deptName: '产品部', status: '0', createTime: '2025-03-11', loginDate: iso(2) },
  { userId: '1876001234567890124', userName: 'zhaomin', nickName: '赵敏', deptId: '102', deptName: '设计部', status: '0', createTime: '2025-04-02', loginDate: iso(600) },
  { userId: '1876001234567890125', userName: 'wangqiang', nickName: '王强', deptId: '103', deptName: '研发部', status: '1', createTime: '2025-05-19', loginDate: iso(20000) },
  ...Array.from({ length: 43 }, (_, index) => ({ userId: String(1876001234567890126n + BigInt(index)), userName: `member_${index + 4}`, nickName: `团队成员 ${index + 4}`, deptId: index % 2 ? '101' : '102', deptName: index % 2 ? '产品部' : '设计部', status: '0', createTime: '2025-06-01', loginDate: iso(index + 60) })),
]
for (const row of adminDirectoryRows) Object.assign(row, JSON.parse(localStorage.getItem('company-member-dept:' + row.userId) || '{}'))

/* eslint-disable @typescript-eslint/no-explicit-any */
const users: Record<string, any> = {
  overview: { loggedIn: true, userName: 'lifeng', nickName: '李丰', avatar: '', isAdmin: true },
  admin: { loggedIn: true, userName: 'lifeng', nickName: '李丰', avatar: '', isAdmin: true },
  empty: { loggedIn: true, userName: 'zhaomin', nickName: '赵敏', avatar: '', isAdmin: false },
  login: { loggedIn: false, userName: '', nickName: '', avatar: '', isAdmin: false },
}
const user = users[scene] ?? users.overview
user.userId = '1876001234567890123'
user.features = { knowledge: true, meeting: true, drive: true, shared: true, plugin: true }

const fullPeers = [
  { deviceId: 'd1', deviceName: 'DESIGN-STUDIO', ip: '192.168.1.24', transferPort: 19100, lastSeen: iso(0) },
  { deviceId: 'd2', deviceName: 'MacBook Pro · 陈默', ip: '192.168.1.31', transferPort: 19100, lastSeen: iso(1) },
  { deviceId: 'd3', deviceName: '研发部 NAS', ip: '192.168.1.10', transferPort: 19500, lastSeen: iso(2) },
  { deviceId: 'd4', deviceName: '前台平板', ip: '192.168.1.88', transferPort: 19100, lastSeen: iso(6) },
]

const fullTasks = [
  { id: 't1', kind: 'cloud_upload', fileName: 'Q4产品路线图.pdf', direction: 'send', peer: '', totalBytes: 48234496, transferredBytes: 26843546, speed: 3670016, status: 'running', createdAt: iso(3), updatedAt: iso(0) },
  { id: 't2', kind: 'lan_receive', fileName: '设计稿_终版.fig', direction: 'receive', peer: 'MacBook Pro · 陈默', totalBytes: 1288490188, transferredBytes: 424463564, speed: 41943040, status: 'running', createdAt: iso(2), updatedAt: iso(0) },
  { id: 't3', kind: 'lan_receive', fileName: '会议音频_周三.m4a', direction: 'receive', peer: 'DESIGN-STUDIO', totalBytes: 94371840, transferredBytes: 0, speed: 0, status: 'pending', createdAt: iso(1), updatedAt: iso(1) },
  { id: 't4', kind: 'cloud_download', fileName: '客户验收单.xlsx', direction: 'receive', peer: '', totalBytes: 2097152, transferredBytes: 2097152, speed: 0, status: 'completed', createdAt: iso(95), updatedAt: iso(94) },
  { id: 't5', kind: 'lan_send', fileName: '年度预算汇总.xlsx', direction: 'send', peer: '研发部 NAS', totalBytes: 5242880, transferredBytes: 0, speed: 0, status: 'failed', error: '对方已离线，传输中断', errorCode: 'PEER_OFFLINE', systemCode: 'ECONNRESET', createdAt: iso(180), updatedAt: iso(178) },
  { id: 't6', kind: 'cloud_upload', fileName: '品牌视觉/设计规范.pdf', direction: 'send', peer: '', totalBytes: 33554432, transferredBytes: 33554432, speed: 0, status: 'completed', createdAt: iso(300), updatedAt: iso(296) },
  { id: 't7', kind: 'cloud_upload', fileName: '品牌视觉/LOGO_矢量.svg', direction: 'send', peer: '', totalBytes: 262144, transferredBytes: 262144, speed: 0, status: 'completed', createdAt: iso(305), updatedAt: iso(300) },
]

const emptySnapshot = {
  status: { core: true, discovery: false, receiver: false, webdav: false, cloudEnabled: false },
  peers: [],
  tasks: [],
}
const snapshot = scene === 'empty'
  ? emptySnapshot
  : {
    status: { core: true, discovery: true, receiver: true, webdav: true, cloudEnabled: true },
    peers: scene === 'overview' || scene === 'devices' ? fullPeers : fullPeers,
    tasks: fullTasks,
  }

const cloudFiles = [
  { key: '品牌视觉/', name: '品牌视觉', size: 0, contentType: '', lastModified: iso(305), previewKind: 'unsupported', fileId: 1 },
  { key: '会议纪要/', name: '会议纪要', size: 0, contentType: '', lastModified: iso(1440), previewKind: 'unsupported', fileId: 2 },
  { key: '合同与法务/', name: '合同与法务', size: 0, contentType: '', lastModified: iso(4320), previewKind: 'unsupported', fileId: 3 },
  { key: 'Q4产品路线图.pdf', name: 'Q4产品路线图.pdf', size: 48234496, contentType: 'application/pdf', lastModified: iso(3), previewKind: 'pdf', fileId: '1876001234567891004', versionId: '2', uploadByName: '李丰' },
  { key: '客户验收单.xlsx', name: '客户验收单.xlsx', size: 2097152, contentType: 'application/vnd.ms-excel', lastModified: iso(94), previewKind: 'unsupported', fileId: 5, uploadByName: '赵敏' },
  { key: '年度预算汇总.xlsx', name: '年度预算汇总.xlsx', size: 5242880, contentType: 'application/vnd.ms-excel', lastModified: iso(178), previewKind: 'unsupported', fileId: 6, uploadByName: '王强' },
  { key: '竞品分析.md', name: '竞品分析.md', size: 65536, contentType: 'text/markdown', lastModified: iso(1200), previewKind: 'text', fileId: 7, uploadByName: '李丰' },
  { key: '发布会宣传图.png', name: '发布会宣传图.png', size: 8388608, contentType: 'image/png', lastModified: iso(2600), previewKind: 'image', fileId: 8, uploadByName: '陈默' },
  { key: '团队合影.jpg', name: '团队合影.jpg', size: 4194304, contentType: 'image/jpeg', lastModified: iso(5760), previewKind: 'image', fileId: 9, uploadByName: '赵敏' },
]

// 听记详情样例：发言人区块、章节、待办、问答都需要真实形状的数据才能点验
const meetingDetailMock: any = {
  id: 'm1',
  title: 'Q4 产品规划评审',
  created_at: iso(120),
  owner: '李丰',
  status: 'completed',
  error: null,
  duration_seconds: 3725,
  speaker_count: 4,
  speaker_names: { '0': '李丰', '1': '赵敏', '2': '王强', '3': '陈默' },
  keywords: ['路线图', '定价', '灰度发布', '企业版'],
  template_id: 'meeting-minutes',
  blocks: { transcript: 'ready', keywords: 'ready', summary: 'ready', mindmap: 'ready' },
  block_errors: {},
  summary: {
    minutes: '本次评审确认 Q4 主线是知识库与网盘联动，10 月底完成灰度，11 月进入企业客户试用。',
    key_points: ['Q4 主线锁定知识库与网盘联动', '10 月底完成灰度发布', '企业版定价按席位计价'],
    sections: [
      { title: '路线图与节奏', text: '10 月底完成灰度发布，11 月进入企业客户试用；移动端跟随桌面端之后排期。' },
      { title: '定价与商业化', text: '企业版按席位计价，首批客户给三个月试用期；具体价格由销售在评审后确认。' },
      { title: '风险与依赖', text: '知识服务容量需要在灰度前扩容，依赖运维在本周内完成压测。' },
    ],
    chapters: [
      { title: '开场与目标', start: 0, end: 320, gist: '确认本次评审范围' },
      { title: '路线图排期', start: 320, end: 1500, gist: '灰度与企业版节奏' },
      { title: '定价讨论', start: 1500, end: 2600, gist: '按席位计价' },
      { title: '风险与待办', start: 2600, end: 3725, gist: '容量压测与跟进人' },
    ],
    insights: ['会议对灰度时间有明确共识，但企业版定价仍待销售确认。', '容量压测是当前唯一硬依赖，负责人已明确。'],
    quote_kp: { speaker: '赵敏', points: ['先灰度再放量，避免一次性铺开'], quotes: ['我们先把 10 月底的灰度守住，企业版可以晚两周。'] },
  },
  todos: [
    { id: 't1', task: '完成知识服务容量压测', owner_hint: '王强', due_hint: '本周五', done: false, source: 'ai' },
    { id: 't2', task: '确认企业版席位报价', owner_hint: '赵敏', due_hint: '下周一', done: false, source: 'ai' },
    { id: 't3', task: '输出灰度发布检查单', owner_hint: '陈默', due_hint: '10 月 25 日', done: true, source: 'manual' },
  ],
  segments: [
    { start: 12.4, end: 26.8, speaker: '0', text: '今天主要确认 Q4 的路线图和灰度节奏，先把结论对齐，细节会后跟进。' },
    { start: 27.2, end: 48.6, speaker: '1', text: '我建议 10 月底先完成灰度发布，企业版往后放两周，避免同时开两条战线。' },
    { start: 49.0, end: 71.5, speaker: '2', text: '容量这块需要先压测，知识服务的检索和转写都会吃资源，我本周五前给结果。' },
    { start: 72.1, end: 96.3, speaker: '0', text: '可以，灰度清单谁来出？发布前需要把回滚方案也写进去。' },
    { start: 96.8, end: 121.2, speaker: '3', text: '我来出检查单，包含回滚和监控项，10 月 25 日发群里。' },
    { start: 122.0, end: 149.4, speaker: '1', text: '企业版定价按席位走，首批客户给三个月试用，销售下周确认具体价格。' },
  ],
  mindmap: '# Q4 产品规划\n## 路线图\n### 10 月底灰度\n### 11 月企业试用\n## 定价\n### 按席位计价\n## 风险\n### 容量压测',
}

const ok = (data: unknown) => Promise.resolve(data)
const noop = () => Promise.resolve(undefined)

const memberRecords: any[] = [
  { deliveryId: 'a6b550b4-8bc5-4f4f-846d-000000000001', batchId: 'b1', senderId: '1876001234567890124', recipientId: user.userId, senderName: '陈默', recipientName: user.nickName, fileName: '设计交付清单.pdf', fileSize: 2489408, state: 'pending', receiveMode: 'manual', canDownload: true, createdAt: iso(3), localPath: '', localState: '', localError: '' },
  { deliveryId: 'a6b550b4-8bc5-4f4f-846d-000000000002', batchId: 'b2', senderId: user.userId, recipientId: '1876001234567890125', senderName: user.nickName, recipientName: '林夏', fileName: '第四季度产品路线图.pdf', fileSize: 8756920, state: 'downloaded', receiveMode: '', canDownload: false, createdAt: iso(27), localPath: '', localState: '', localError: '' },
  { deliveryId: 'a6b550b4-8bc5-4f4f-846d-000000000003', batchId: 'b3', senderId: '1876001234567890126', recipientId: user.userId, senderName: '周一', recipientName: user.nickName, fileName: '接口变更说明.docx', fileSize: 193640, state: 'downloaded', receiveMode: 'auto', canDownload: true, createdAt: iso(95), localPath: 'D:\\EasyShare\\接收\\接口变更说明.docx', localState: 'downloaded', localError: '' },
  { deliveryId: 'a6b550b4-8bc5-4f4f-846d-000000000004', batchId: 'b4', senderId: user.userId, recipientId: '1876001234567890127', senderName: user.nickName, recipientName: '赵敏', fileName: '活动方案-旧稿.xlsx', fileSize: 1947432, state: 'revoked', receiveMode: '', canDownload: false, createdAt: iso(180), localPath: '', localState: '', localError: '' },
]
if (scene === 'member-first') { memberRecords[0].receiveMode = ''; memberRecords[0].senderName = '首次发来的成员' }
const memberModes: any[] = JSON.parse(localStorage.getItem('member-modes') || 'null') || [{ senderId: '1876001234567890124', senderName: '陈默', mode: 'manual' }, { senderId: '1876001234567890125', senderName: '林夏', mode: 'auto' }]
const runtimeListeners = new Map<string, Set<(...args: any[]) => void>>()
const fixtureEmit = (name: string, ...args: any[]) => runtimeListeners.get(name)?.forEach(callback => callback(...args))
const fixtureDownload = (id: string) => {
  const record = memberRecords.find(row => row.deliveryId === id)
  if (!record) return Promise.reject(new Error('文件记录不存在'))
  record.state = 'downloaded'; record.localState = 'downloaded'; record.localPath = 'D:\\EasyShare\\接收\\' + record.fileName
  fixtureEmit('delivery:completed', record)
  return ok({ ...record })
}

// 协同空间预览数据与业务实现分开：这里只验证真实 Vue 的操作和请求参数。
const demoSpaces: any[] = [
  { spaceId: '1876001234567890001', spaceType: 'personal', ownerId: user.userId, spaceName: '我的草稿', quotaBytes: 107374182400, usedBytes: 2147483648, status: '0', permission: 'owner', description: '个人工作草稿' },
  { spaceId: '1', spaceType: 'shared', ownerId: '0', spaceName: '公司资料', quotaBytes: 1099511627776, usedBytes: 48633159680, status: '0', permission: 'write', description: '制度、模板与全公司共用资料' },
  { spaceId: '1876001234567890002', spaceType: 'department', ownerId: user.userId, deptId: '103', spaceName: '研发部文档', quotaBytes: 214748364800, usedBytes: 12884901888, status: '0', permission: 'manage', description: '技术规范、接口文档与研发交付资料' },
  { spaceId: '1876001234567890003', spaceType: 'team', ownerId: user.userId, spaceName: '客户交付项目', quotaBytes: 107374182400, usedBytes: 5368709120, status: '0', permission: 'manage', description: '交付计划、会议记录与客户验收材料' },
]
let demoFileId = 1876001234567892000n
const demoFile = (key: string, size: number, ago: number, uploader = '李丰', role = 'manage') => ({
  key, name: key.replace(/\/$/, '').split('/').pop(), size, lastModified: iso(ago), createdAt: iso(ago + 200),
  contentType: key.endsWith('.md') ? 'text/markdown' : '', previewKind: key.endsWith('.md') ? 'text' : 'unsupported',
  fileId: String(demoFileId++), versionId: '1', uploadByName: uploader, effectiveRole: role,
})
const demoFiles: Record<string, any[]> = {
  personal: cloudFiles,
  shared: [demoFile('公司制度/', 0, 50), demoFile('常用模板/', 0, 80), demoFile('员工手册.md', 12288, 90), demoFile('报销与请假流程.md', 6144, 180, '赵敏')],
  '1876001234567890002': [demoFile('技术规范/', 0, 500), demoFile('接口文档/', 0, 600), demoFile('交付归档/', 0, 900), demoFile('工作记录.md', 12288, 6, '赵敏'), demoFile('需求与交付清单.xlsx', 286720, 32), demoFile('接口设计说明.md', 58368, 46, '赵敏'), demoFile('本周研发例会.md', 20480, 75), demoFile('代码评审规范.pdf', 1048576, 140), demoFile('技术规范/命名约定.md', 8192, 500)],
  '1876001234567890003': [demoFile('会议记录/', 0, 300), demoFile('验收材料/', 0, 500), demoFile('工作记录.md', 17408, 10), demoFile('交付计划.xlsx', 294912, 25, '赵敏'), demoFile('客户验收清单.md', 9728, 60)],
}
const demoMembers: Record<string, any[]> = Object.fromEntries(demoSpaces.filter(space => ['team', 'department'].includes(space.spaceType)).map(space => [space.spaceId, [
  { memberType: 'user', memberId: user.userId, name: '李丰', permission: 'manage', source: 'owner' },
  ...(space.deptId ? [{ memberType: 'dept', memberId: space.deptId, name: '研发部', permission: 'write', source: 'department' }] : []),
  { memberType: 'user', memberId: '1876001234567890124', name: '赵敏', permission: 'write', source: 'explicit' },
]]))
const demoStars: Record<string, string[]> = { personal: ['Q4产品路线图.pdf'], '1876001234567890002': ['工作记录.md'] }
const demoRecents: Record<string, string[]> = { personal: ['Q4产品路线图.pdf'], '1876001234567890002': ['工作记录.md', '接口设计说明.md'] }
const demoRecycle: Record<string, any[]> = {}
const storedCompanyDemo = JSON.parse(localStorage.getItem('company-demo') || 'null')
if (storedCompanyDemo) {
  demoSpaces.splice(0, demoSpaces.length, ...storedCompanyDemo.spaces)
  Object.assign(demoFiles, storedCompanyDemo.files); Object.assign(demoMembers, storedCompanyDemo.members)
  Object.assign(demoStars, storedCompanyDemo.stars); Object.assign(demoRecycle, storedCompanyDemo.recycle)
  demoFileId = BigInt(storedCompanyDemo.nextId)
}
const persistCompanyDemo = () => localStorage.setItem('company-demo', JSON.stringify({ spaces: demoSpaces, files: demoFiles, members: demoMembers, stars: demoStars, recycle: demoRecycle, nextId: String(demoFileId) }))
const clone = <T>(value: T): T => structuredClone(value)
// 可重复的大目录界面夹具；仅供本机预览，不是服务端性能结果。
const largeDirectoryCount = Math.min(20000, Math.max(0, Number(new URLSearchParams(location.search).get('large')) || 0))
let nativeFixtureReads = 0
const nativeFixtureNotified = new Set<string>()
if (largeDirectoryCount) {
  demoFiles.personal = [...demoFiles.personal, demoFile('大目录/', 0, 0), ...Array.from({ length: largeDirectoryCount }, (_, index) =>
    demoFile(`大目录/文件_${String(index + 1).padStart(5, '0')}.txt`, index % 50 + 1024, index % 50))]
}
const demoDirectoryPage = (space: string, query: any) => {
  const prefix = query.directory ? query.directory + '/' : ''
  const keyword = (query.query || '').trim().toLowerCase()
  const flat = query.filter !== 'all'
  const folders = new Map<string, any>()
  const files: any[] = []
  const stars = demoStars[space] ?? []
  const recent = demoRecents[space] ?? []
  const rows = demoFiles[space] ?? []
  for (const file of rows) {
    if (flat && (query.filter === 'starred' ? !stars.includes(file.key) : !recent.includes(file.key))) continue
    if (!flat && !file.key.startsWith(prefix)) continue
    const rest = file.key.slice(flat ? 0 : prefix.length)
    if (!flat && !keyword && (file.key.endsWith('/') || rest.includes('/'))) {
      const first = rest.split('/')[0]
      if (first) { const key = prefix + first + '/'; folders.set(key, rows.find(row => row.key === key) ?? { ...file, key, name:first, fileId:'0' }) }
    } else if (!file.key.endsWith('/') && file.name.toLowerCase().includes(keyword)) files.push(file)
  }
  const sign = query.direction === 'asc' ? 1 : -1
  files.sort((a, b) => {
    const order = query.sort === 'size' ? a.size - b.size : query.sort === 'name' ? a.name.toLowerCase().localeCompare(b.name.toLowerCase()) : Date.parse(a.lastModified) - Date.parse(b.lastModified)
    return sign * (order || a.fileId.localeCompare(b.fileId))
  })
  const all = [...[...folders.values()].sort((a,b) => a.key.localeCompare(b.key)), ...(query.kind === 'directories' ? [] : files)]
  const offset = Number(query.cursor || 0), limit = query.limit || 100, items = all.slice(offset, offset + limit)
  return ok({ items:clone(items), nextCursor:offset + limit < all.length ? String(offset + limit) : '', hasMore:offset + limit < all.length,
    indexing:false, legacy:false, starredPaths:items.filter(file => stars.includes(file.key)).map(file => file.key) })
}
const changed = () => { persistCompanyDemo(); runtimeListeners.get('cloud:changed')?.forEach(callback => callback()) }
const demoDelete = (space: string, key: string) => {
  const rows = demoFiles[space] ?? []
  const selected = rows.filter(file => key.endsWith('/') ? file.key.startsWith(key) : file.key === key)
  demoRecycle[space] = [...(demoRecycle[space] ?? []), ...selected.map(file => ({ fileId: file.fileId, path: file.key, originPath: file.key, size: file.size, versionId: 1, deletedAt: iso(0), directory: file.key.endsWith('/') }))]
  demoFiles[space] = rows.filter(file => !selected.includes(file)); changed(); return ok(undefined)
}
const demoMkdir = (space: string, directory: string, name: string) => {
  const key = [directory, name].filter(Boolean).join('/') + '/'
  demoFiles[space] ??= []; demoFiles[space].push(demoFile(key, 0, 0)); changed(); return ok(undefined)
}
const app: Record<string, (...args: any[]) => Promise<any>> = {
  MemberList: (keyword = '') => ok([
    { userId: '1876001234567890124', userName: 'chenmo', nickName: '陈默', deptName: '设计部', avatar: '' },
    { userId: '1876001234567890125', userName: 'linxia', nickName: '林夏', deptName: '产品部', avatar: '' },
    { userId: '1876001234567890126', userName: 'zhouyi', nickName: '周一', deptName: '研发部', avatar: '' },
    { userId: '1876001234567890127', userName: 'zhaomin', nickName: '赵敏', deptName: '运营部', avatar: '' },
    { userId: '1876001234567890128', userName: 'wanghao', nickName: '王昊', deptName: '研发部', avatar: '' },
    { userId: '1876001234567890129', userName: 'wangyue', nickName: '王悦', deptName: '行政部', avatar: '' },
  ].filter(member => `${member.nickName} ${member.userName} ${member.deptName}`.includes(keyword))),
  MemberSettings: () => ok(JSON.parse(localStorage.getItem('member-settings') || 'null') || { saveDir: 'D:\\EasyShare\\接收', receiveMode: 'ask', sound: true, notifications: true, quickSend: true, shortcut: 'Ctrl' }),
  MemberNotificationAllowed: () => ok(true),
  MemberRequestNotifications: () => ok(true),
  MemberOpenLocal: (id, folder) => {
    const row = memberRecords.find(item => item.deliveryId === id)
    if (!row?.localPath || row.recipientId !== user.userId) return Promise.reject(new Error('请先下载这份成员文件'))
    localStorage.setItem('member-open-local', JSON.stringify({ id, folder }))
    return ok(null)
  },
  MemberSaveSettings: (settings) => {
    if (sessionStorage.getItem('member-fail-save')) { sessionStorage.removeItem('member-fail-save'); return Promise.reject(new Error('接收目录无法写入，请选择其它目录')) }
    localStorage.setItem('member-settings', JSON.stringify(settings)); return ok(null)
  },
  MemberInbox: () => ok(scene === 'member-first' ? memberRecords.filter(row => row.state === 'pending') : []),
  MemberPreferences: () => ok([...memberModes]),
  MemberSetPreference: (sender, mode) => {
    const previous = memberModes.find(item => item.senderId === sender)
    if (previous) previous.mode = mode
    else memberModes.push({ senderId: sender, senderName: memberRecords.find(row => row.senderId === sender)?.senderName, mode })
    for (const row of memberRecords) if (row.senderId === sender) { row.receiveMode = mode; row.canDownload = mode !== 'blocked' }
    localStorage.setItem('member-modes', JSON.stringify(memberModes))
    return ok(null)
  },
  MemberDefer: (id) => { const row = memberRecords.find(item => item.deliveryId === id); if (row) row.localState = 'deferred'; return ok(null) },
  MemberDownload: fixtureDownload,
  MemberChooseFiles: () => ok(['D:\\项目资料\\设计交付清单.pdf', 'D:\\项目资料\\新版首页.fig']),
  MemberChooseDirectory: () => ok('D:\\EasyShare\\团队文件'),
  MemberSend: (member, paths) => {
    for (const source of paths) memberRecords.unshift({ deliveryId: crypto.randomUUID(), batchId: 'fixture-send-batch', senderId: user.userId, recipientId: member.userId, senderName: user.nickName, recipientName: member.nickName, fileName: source.split(/[\\/]/).pop(), fileSize: 128, state: 'pending', receiveMode: '', canDownload: false, createdAt: iso(0), localPath: '', localState: '', localError: '' })
    return ok('fixture-send-batch')
  },
  MemberSendSource: (recipient, fileId, version, name, size) => {
    localStorage.setItem('member-source-send', JSON.stringify({ recipient, fileId, version, name, size }))
    return ok('fixture-cloud-batch')
  },
  MemberHistory: (direction = 'all', _cursor = '', keyword = '') => ok({ nextCursor: '', outgoing: [], items: memberRecords.filter(row => (direction === 'all' || (direction === 'sent' ? row.senderId : row.recipientId) === user.userId) && `${row.fileName} ${row.senderName} ${row.recipientName}`.includes(keyword)) }),
  GetSnapshot: () => ok(snapshot),
  CurrentUser: () => ok(user),
  Login: (u: string, p: string) => (p === 'bad' ? Promise.reject(new Error('账号或密码不正确')) : ok(user)),
  Logout: noop,
  GetLogDirectory: () => ok('C:\\Users\\lifeng\\AppData\\Local\\EasyShare\\logs'),
  AppVersion: () => ok('1.2.0'),
  CheckUpdate: () => ok({ currentVersion: '1.2.0', latestVersion: '1.2.0', hasUpdate: false, notes: '', publishedAt: '', installedMode: true, canAutoInstall: false }),
  GetSettings: () => ok({ deviceName: 'DESIGN-STUDIO', receiveDir: 'D:\\EasyShare\\接收', webdavRoot: 'D:\\EasyShare\\共享' }),
  ServiceEndpoints: () => ok({ knowledgeUrl: 'http://192.168.1.10:8000', knowledgeUrlSource: 'registry', platformBaseUrl: 'https://office.example.com' }),
  KnowledgeStatus: () => ok({ configured: true, loggedIn: true, serverUrl: 'http://192.168.1.10:8000', username: 'lifeng', role: 'user' }),
  KnowledgeHealth: () => ok({ records: 1284, llm: 'configured', watch_dirs: 3 }),
  KnowledgeAsk: (q: string) => ok({
    answer: `按照《差旅管理办法（2026 修订）》规定，一线城市住宿标准为每人每晚 600 元，其他城市为 450 元；超标部分需部门负责人审批。报销时须附住宿发票与会务统筹单。\n\n关于「${q}」的补充：出差审批在 EasyShare 任务中心发起后，会同步到 HR 系统。`,
    sources: [
      { doc_id: 'doc-11', score: 0.92, ingested_at: iso(4000) },
      { doc_id: 'doc-27', score: 0.81, ingested_at: iso(9000) },
    ],
    contexts: [
      { doc_id: 'doc-11', filename: '差旅管理办法（2026 修订）.pdf', score: 0.92, ingested_at: iso(4000), text: '第三章 住宿标准：一线城市（北京、上海、广州、深圳）每人每晚不超过 600 元，其他城市不超过 450 元。超标部分须在出差结束后 3 个工作日内提交部门负责人审批单，随报销材料一并提交。', block_ids: ['b1'] },
      { doc_id: 'doc-27', filename: '费用报销操作手册.docx', score: 0.81, ingested_at: iso(9000), text: '报销材料清单：住宿发票原件、会务统筹单、出差审批单。缺少任一项材料将退回补充，退回后 5 个工作日内未补齐的，顺延至下个报销周期。', block_ids: ['b2'] },
    ],
  }),
  KnowledgeLogin: noop,
  KnowledgeLogout: noop,
  MeetingsList: () => ok([
    { id: 'm1', title: 'Q4 产品规划评审', created_at: iso(120), owner: '李丰', status: 'completed', error: null, duration_seconds: 3725, speaker_count: 4, speaker_names: { '0': '李丰', '1': '赵敏', '2': '王强', '3': '陈默' }, segments: [], summary: null, keywords: ['路线图', '定价', '灰度'], todos: [], mindmap: null, template_id: 'minutes', segment_count: 214 },
    { id: 'm2', title: '设计系统周会', created_at: iso(1500), owner: '陈默', status: 'completed', error: null, duration_seconds: 1820, speaker_count: 3, speaker_names: { '0': '陈默', '1': '李丰', '2': '赵敏' }, segments: [], summary: null, keywords: ['组件', 'Token'], todos: [], mindmap: null, template_id: 'minutes', segment_count: 96 },
    { id: 'm3', title: '客户需求恳谈', created_at: iso(4300), owner: '赵敏', status: 'processing', error: null, duration_seconds: 2410, speaker_count: 2, speaker_names: { '0': '赵敏', '1': '客户代表' }, segments: [], summary: null, keywords: [], todos: [], mindmap: null, template_id: 'minutes' },
  ]),
  MeetingDetail: (id: string) => ok(id === 'm1' ? { ...meetingDetailMock } : { ...meetingDetailMock, id, title: '设计系统周会' }),
  MeetingSpeakerRename: (_id: string, speaker: string, name: string) => {
    meetingDetailMock.speaker_names = { ...meetingDetailMock.speaker_names, [speaker]: name }
    return ok({ ...meetingDetailMock })
  },
  MeetingHotwordsGet: () => ok({ words: ['EasyShare', '听记'], max: 100 }),
  MeetingVoiceprintsGet: () => ok([{ name: '赵敏', sample_seconds: 35.1, updated_at: iso(1440) }]),
  MeetingLivePoints: () => ok([]),
  MeetingStreamWarm: noop,
  MySpaces: () => ok(clone(demoSpaces.filter(space => space.status === '0'))),
  RefreshAccountPermissions: () => ok(clone(user)),
  CloudList: () => ok(cloudFiles),
  CloudListInSpace: (space = 'personal') => ok(clone(demoFiles[space] ?? [])),
  CloudDirectoryPage: demoDirectoryPage,
  CloudPreviewInSpace: (space, key) => ok({ key, name: key.split('/').pop(), kind: 'text', contentType: 'text/markdown', size: 12288, text: `# ${key.split('/').pop()}\n\n## 研发工作记录\n\n本周完成接口联调与交付清单核对。\n\n- 确认接口负责人\n- 记录变更与验收结果\n- 将可复用资料加入知识库` }),
  CloudUploadInSpace: (space, dir) => { const key = [dir, '隔离上传样本.txt'].filter(Boolean).join('/'); demoFiles[space].push(demoFile(key, 1024, 0)); changed(); return ok('隔离上传样本.txt') },
  CloudUploadFolderInSpace: (space, dir) => demoMkdir(space, dir, '隔离上传文件夹'),
  CloudUploadPathsInSpace: (_space, _paths, _dir) => ok(undefined),
  CloudMkdirInSpace: demoMkdir,
  CloudDeleteInSpace: demoDelete,
  CloudDownloadInSpace: noop, CloudDownloadAsInSpace: noop,
  CloudRenameInSpace: (space, key, name) => { const file = demoFiles[space].find(file => file.key === key); if (!file) throw new Error('文件不存在'); file.key = key.includes('/') ? key.slice(0, key.lastIndexOf('/') + 1) + name : name; file.name = name; changed(); return ok(undefined) },
  CloudMoveInSpace: (space, key, dir) => { const file = demoFiles[space].find(file => file.key === key); if (!file) throw new Error('文件不存在'); file.key = [dir, file.name].filter(Boolean).join('/'); changed(); return ok(undefined) },
  CloudStarsInSpace: (space) => ok(clone(demoStars[space] ?? [])),
  CloudStarInSpace: (space, key, value) => { demoStars[space] = (demoStars[space] ?? []).filter(path => path !== key); if (value) demoStars[space].push(key); return ok(undefined) },
  CloudRecentsInSpace: (space) => ok(clone(demoRecents[space] ?? [])),
  CloudTouchInSpace: (space, key) => { demoRecents[space] = [key, ...(demoRecents[space] ?? []).filter(path => path !== key)].slice(0, 50); return ok(undefined) },
  CloudVersionsInSpace: () => ok([{ versionId: 1, fileSize: 12288, createdAt: iso(120), createdBy: 1 }]),
  CloudRestoreVersionInSpace: noop,
  CloudRecycleListInSpace: (space) => ok(clone(demoRecycle[space] ?? [])),
  CloudRecycleRestoreInSpace: (space, id) => { const item = demoRecycle[space]?.find(item => item.fileId === id); if (item) { demoFiles[space].push(demoFile(item.originPath, item.size, 0)); demoRecycle[space] = demoRecycle[space].filter(item => item.fileId !== id); changed() } return ok(undefined) },
  CloudRecyclePurgeInSpace: (space, id) => { demoRecycle[space] = demoRecycle[space].filter(item => item.fileId !== id); return ok(undefined) },
  CollaborationMembers: (spaceId) => ok(clone(demoMembers[spaceId] ?? [])),
  CollaborationCandidates: (_spaceId, keyword) => ok(clone(adminDirectoryRows.filter(row => row.status === '0' && `${row.nickName} ${row.userName}`.includes(keyword)).slice(0, 20).map(row => ({ memberType: 'user', memberId: row.userId, name: row.nickName, permission: '' })))),
  CollaborationGrantMember: (spaceId, memberType, memberId, permission) => {
    if (sessionStorage.getItem('company-fail-invite')) { sessionStorage.removeItem('company-fail-invite'); return Promise.reject(new Error('成员权限暂时无法保存，请重试')) }
    const old = demoMembers[spaceId].find(member => member.memberType === memberType && member.memberId === memberId)
    if (!permission) demoMembers[spaceId] = demoMembers[spaceId].filter(member => member !== old)
    else if (old) old.permission = permission
    else demoMembers[spaceId].push({ memberType, memberId, permission, name: adminDirectoryRows.find(row => row.userId === memberId)?.nickName || '受邀成员', source: 'explicit' })
    persistCompanyDemo(); return ok(undefined)
  },
  CollaborationUpdateSpace: (spaceId, body) => { if (sessionStorage.getItem('company-fail-space')) { sessionStorage.removeItem('company-fail-space'); return Promise.reject(new Error('空间设置暂时无法保存，请重试')) }; const space = demoSpaces.find(space => space.spaceId === spaceId); for (const [key, value] of Object.entries(body)) if (value !== undefined && value !== null) space[key] = value; persistCompanyDemo(); return ok(undefined) },
  AdminCreateCollaborationSpace: (body) => { const space = { ...body, spaceId: String(demoFileId++), ownerId: user.userId, usedBytes: 0, permission: 'manage', status: '0' }; demoSpaces.push(space); demoFiles[space.spaceId] = []; demoMembers[space.spaceId] = [{ memberType: 'user', memberId: user.userId, name: '李丰', permission: 'manage', source: 'owner' }]; persistCompanyDemo(); return ok(clone(space)) },
  CloudStars: () => ok(['Q4产品路线图.pdf']),
  CloudRecents: () => ok(['Q4产品路线图.pdf', '客户验收单.xlsx']),
  CloudRecycleList: () => ok([]),
  CloudShares: () => ok([]),
  PluginList: () => ok([
    { id: 'diag', name: '网络诊断', version: '1.0.0', description: '查看局域网探测与端口连通性', icon: '🛰', entry: 'index.html', builtin: true, disabled: false, permissions: ['net.status'] },
    { id: 'notes', name: '速记', version: '0.4.2', description: '随手记，随文件一起同步', icon: 'notes.png', entry: 'index.html', builtin: false, disabled: false, permissions: [] },
  ]),
  PluginMarketList: () => ok([
    { id: 'pdf', name: 'PDF 工具箱', description: '拆分、合并、压缩与加水印，处理结果直接进网盘', icon: '📄', author: 'EasyShare 团队', version: '2.1.0', notes: '新增批量压缩', publishedAt: iso(3000), updateAvailable: false },
    { id: 'ocr', name: '扫描件识别', description: '把扫描件转成可检索的文字，进入知识库自动建索引', icon: '🔍', author: '北岸工作室', version: '1.3.2', notes: '识别速度提升', publishedAt: iso(7000), updateAvailable: true },
  ]),
  CfapiMountPath: () => ok('D:\\EasyShare\\网盘'),
  CloudNativeWorkspace: async (space: string) => {
    const target = demoSpaces.find(item => (['personal', 'shared'].includes(item.spaceType) ? item.spaceType : item.spaceId) === space)
    const mode = new URLSearchParams(location.search).get('native') || 'ready'
    const state = mode === 'connecting' && ++nativeFixtureReads < 3 ? 'connecting' : ['paused', 'error', 'unsupported'].includes(mode) ? mode : 'ready'
    const readOnly = target?.permission === 'read' || mode === 'readonly' || mode === 'late' && target?.spaceType === 'department'
    const result = { space, spaceName: target?.spaceName ?? '', state, readOnly,
      canOpen: !!target && state !== 'connecting' && state !== 'unsupported', canCache: !!target && ['ready', 'error'].includes(state),
      localContentRetained: state === 'paused', message: state === 'paused' ? '空间权限已变化，本机副本与未提交修改保留' : state === 'connecting' ? '正在连接原生工作区' : state === 'error' ? '部分修改尚未同步，本机内容保留' : readOnly ? '只读工作区，本地新增与修改不会上传' : '原生工作区已连接' }
    if (state === 'paused' && target && !nativeFixtureNotified.has(space)) {
      nativeFixtureNotified.add(space)
      setTimeout(() => runtimeListeners.get('cloud:native-space-retained')?.forEach(callback => callback({ ownerId: user.userId, space, spaceName: target.spaceName, message: '空间权限已变化，本机副本与未提交修改保留' })), 500)
    }
    if (mode === 'late' && target?.spaceType === 'department') await new Promise(resolve => setTimeout(resolve, 1200))
    return result
  },
  CloudOpenNativeWorkspace: (space: string) => { document.body.dataset.nativeOpenedSpace = space; return ok(undefined) },
  CloudKeepOnDeviceInSpace: (space: string, key: string) => { document.body.dataset.nativeCacheSpace = space; document.body.dataset.nativeCacheKey = key; document.body.dataset.nativeCacheAction = 'keep'; return ok(undefined) },
  CloudFreeUpSpaceInSpace: (space: string, key: string) => { document.body.dataset.nativeCacheSpace = space; document.body.dataset.nativeCacheKey = key; document.body.dataset.nativeCacheAction = 'release'; return ok(undefined) },
  AdminListUsers: (pageNum = 1, pageSize = 30) => ok({ total: adminDirectoryRows.length, rows: adminDirectoryRows.slice((pageNum - 1) * pageSize, pageNum * pageSize) }),
  AdminQueryUsers: (query) => {
    const term = String(query.keyword || '').toLowerCase()
    const matching = adminDirectoryRows.filter(row => (!query.status || row.status === query.status) && `${row.nickName} ${row.userName}`.toLowerCase().includes(term))
    const size = query.pageSize || 30, start = ((query.pageNum || 1) - 1) * size
    return ok({ total: matching.length, rows: matching.slice(start, start + size) })
  },
  AdminSetUserDepartment: (userId, deptId) => {
    if (sessionStorage.getItem('company-fail-department')) { sessionStorage.removeItem('company-fail-department'); return Promise.reject(new Error('部门暂时无法保存，请重试')) }
    const row = adminDirectoryRows.find(member => member.userId === userId)
    const deptName = ({ '101': '产品部', '102': '设计部', '103': '研发部' })[deptId] || ''
    Object.assign(row, { deptId, deptName }); localStorage.setItem('company-member-dept:' + userId, JSON.stringify({ deptId, deptName })); return ok(undefined)
  },
  AdminCapacity: () => ok({ enabled: true, usableBytes: 2199023255552, poolBytes: 2199023255552, reservedBytes: 0, committedBytes: 1099511627776, usedBytes: 489626271744, unlimitedCount: 0 }),
  AdminListSpaces: () => ok(clone(demoSpaces)),
  AdminSharedMembers: () => ok([{ memberType: 'dept', memberId: '101', permission: 'write', name: '产品部' }]),
  AdminRegisterEnabled: () => ok(false),
  AdminAiConfigGet: () => ok({ llmBaseUrl: 'https://api.example.com/v1', llmModel: 'deepseek-chat', apiKeySet: true, apiKeyMasked: 'sk-••••••••3f2a', asrEnabled: true, asrSpeakerEnabled: true, pushed: true, pushError: '' }),
  AdminKnowledgeStats: () => ok({ days: 30, total_queries: 1864, recent_queries: 312, blind_spot_count: 41, generation: { total: 1743, avg_faithfulness: 0.89, avg_unsupported_ratio: 0.07 }, most_cited_docs: [{ file_id: '11', count: 87 }, { file_id: '27', count: 54 }], documents: 1284, llm: 'configured' }),
  AdminListDepts: () => ok([{ deptId: '101', deptName: '产品部' }, { deptId: '102', deptName: '设计部' }, { deptId: '103', deptName: '研发部' }]),
}

window.go = { desktopapp: { App: new Proxy(app, { get: (target, key: string) => target[key] ?? noop }) } }
window.runtime = new Proxy({}, {
  get: (_t, key: string) => {
    if (key === 'EventsOnMultiple') return (name: string, callback: (...args: any[]) => void) => { if (!runtimeListeners.has(name)) runtimeListeners.set(name, new Set()); runtimeListeners.get(name)!.add(callback); return () => runtimeListeners.get(name)?.delete(callback) }
    if (key === 'EventsOff') return (name: string) => runtimeListeners.delete(name)
    if (key === 'EventsEmit') return (name: string, ...args: any[]) => runtimeListeners.get(name)?.forEach(callback => callback(...args))
    if (key === 'WindowIsMaximised') return () => Promise.resolve(false)
    if (key === 'Environment') return () => Promise.resolve({ platform: 'windows', buildType: 'dev' })
    return () => undefined
  },
}) as any
