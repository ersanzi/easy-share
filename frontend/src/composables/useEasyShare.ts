import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import type { ComputedRef } from 'vue'
import type { DriveDirectoryPage, DriveDirectoryQuery, DriveFileEntry, NativeWorkspaceInfo } from '../types/core'
import { core } from '../services/core'
import { useConfirm } from './useConfirm'
import { taskCanRetry } from '../utils/tasks'
import { driveOperationId, selectedFileIdentity, yieldDriveOperation } from '../utils/driveOperations'
import type { AuthUser, CoreSnapshot, TransferTask, Space, SpaceSelector, AdminSection, RetryActionState, DeliveryMember, DeliveryPage, DeliveryRecord, DeliverySettings, DeliveryPreference, DeliveryProgress, CloudFile, CloudTransferBatch, DriveBatchItem, DriveBatchOperation } from '../types/core'
import { spaceSelector } from '../types/core'
import { EventsOff, EventsOn, OnFileDrop, OnFileDropOff } from '../../wailsjs/runtime/runtime'

const emptySnapshot = (): CoreSnapshot => ({
  status: {
    core: false,
    discovery: false,
    receiver: false,
    webdav: false,
    cloudEnabled: false,
  },
  peers: [],
  tasks: [],
})

const errorMessage = (value: unknown) => value instanceof Error ? value.message : String(value)
const reportError = (operation: string, value: unknown) => {
  const runtimeError = value instanceof Error ? value : new Error(String(value))
  try {
    void Promise.resolve(core.reportError(`${operation}: ${runtimeError.message}`, runtimeError.stack ?? ''))
      .catch(() => undefined)
  } catch {
    // Diagnostics must never interrupt the user action that raised the error.
  }
}

type ErrorSource = 'refresh' | 'operation' | ''

/** 两个目录浏览器共用有界状态与迟到请求保护，不缓存跨账号的列表或权限。 */
export function useDriveDirectoryPages(source: ComputedRef<{ identity: string; space: string; query: DriveDirectoryQuery } | null>) {
  const files = shallowRef<DriveFileEntry[]>([])
  const page = shallowRef<DriveDirectoryPage | null>(null)
  const loading = ref(false), error = ref(''), indexing = ref(false), pageNumber = ref(1)
  const cursors = ref<string[]>([''])
  const notice = ref('')
  let revision = 0, disposed = false
  let timer: ReturnType<typeof setTimeout> | undefined
  let debounceTimer: ReturnType<typeof setTimeout> | undefined
  const hasMore = computed(() => !!page.value?.hasMore)
  const canPrevious = computed(() => pageNumber.value > 1 && !loading.value)
  const current = (request: number) => !disposed && request === revision
  const clearTimers = () => { clearTimeout(timer); clearTimeout(debounceTimer) }

  const read = async (cursor: string, number: number, resetRetry = false): Promise<void> => {
    const request = ++revision
    clearTimers()
    const options = source.value
    files.value = []; page.value = null; error.value = ''; indexing.value = false
    if (!options || disposed) { loading.value = false; return }
    loading.value = true
    try {
      const result = await core.cloudDirectoryPage(options.space, { ...options.query, cursor })
      if (!current(request)) return
      if (!result || !Array.isArray(result.items) || result.items.length > options.query.limit
        || result.hasMore && !result.nextCursor || !result.hasMore && result.nextCursor) throw new Error('目录分页结果不完整，请刷新重试')
      if (result.indexing) {
        if (result.items.length || result.hasMore) throw new Error('历史文件整理结果不完整，请刷新重试')
        indexing.value = true
        timer = setTimeout(() => { if (current(request)) void read('', 1, resetRetry) }, 250)
        return
      }
      page.value = result; files.value = result.items; pageNumber.value = number
      cursors.value = cursors.value.slice(0, number)
      cursors.value[number - 1] = cursor
      if (result.hasMore) cursors.value[number] = result.nextCursor
    } catch (value) {
      if (!current(request)) return
      const message = errorMessage(value)
      if (message.includes('DRIVE_DIRECTORY_RESET_REQUIRED') && !resetRetry) {
        cursors.value = ['']; pageNumber.value = 1; notice.value = '目录已更新，已回到第一页'
        await read('', 1, true)
        return
      }
      error.value = message
    } finally {
      if (current(request) && !indexing.value) loading.value = false
    }
  }
  const refresh = () => { cursors.value = ['']; pageNumber.value = 1; return read('', 1) }
  const next = () => { if (!loading.value && page.value?.hasMore) return read(page.value.nextCursor, pageNumber.value + 1) }
  const previous = () => { if (canPrevious.value) return read(cursors.value[pageNumber.value - 2] ?? '', pageNumber.value - 1) }
  watch(source, (options, before) => {
    ++revision; clearTimers(); files.value = []; page.value = null; error.value = ''; indexing.value = false
    const request = revision
    cursors.value = ['']; pageNumber.value = 1; notice.value = ''
    if (!options) { loading.value = false; return }
    const changingQuery = !!before && options.identity === before.identity && options.space === before.space
      && options.query.directory === before.query.directory && options.query.filter === before.query.filter
      && options.query.kind === before.query.kind && options.query.sort === before.query.sort
      && options.query.direction === before.query.direction && options.query.query !== before.query.query
    loading.value = true
    if (changingQuery) debounceTimer = setTimeout(() => { if (current(request)) void refresh() }, 180)
    else queueMicrotask(() => { if (current(request)) void refresh() })
  }, { immediate: true, flush: 'sync' })
  onBeforeUnmount(() => { disposed = true; ++revision; clearTimers() })
  return { files, page, loading, error, indexing, pageNumber, hasMore, canPrevious, notice, refresh, next, previous }
}

/** 原生状态按账号/空间失效；事件合并，只有连接过程中短暂补查本机状态。 */
export function useNativeWorkspace(source: ComputedRef<{ identity: string; space: string } | null>) {
  const info = shallowRef<NativeWorkspaceInfo | null>(null)
  let revision = 0, disposed = false
  let timer: ReturnType<typeof setTimeout> | undefined
  let stop: (() => void) | undefined
  const refresh = async () => {
    const request = ++revision, options = source.value
    clearTimeout(timer)
    if (!options || disposed) { info.value = null; return }
    try {
      const result = await core.cloudNativeWorkspace(options.space)
      if (disposed || request !== revision || result.space !== options.space) return
      info.value = result
      if (result.state === 'connecting' && document.visibilityState !== 'hidden') {
        timer = setTimeout(() => { if (!disposed && request === revision) void refresh() }, 1000)
      }
    } catch {
      if (!disposed && request === revision) info.value = null
    }
  }
  const schedule = () => {
    ++revision; clearTimeout(timer)
    if (!disposed && source.value && document.visibilityState !== 'hidden') timer = setTimeout(() => void refresh(), 100)
  }
  watch(source, () => { ++revision; clearTimeout(timer); info.value = null; void refresh() }, { immediate: true, flush: 'sync' })
  const visible = () => { if (document.visibilityState !== 'hidden') schedule(); else { ++revision; clearTimeout(timer) } }
  onMounted(() => { stop = EventsOn('cloud:native-spaces-changed', schedule); document.addEventListener('visibilitychange', visible) })
  onBeforeUnmount(() => { disposed = true; ++revision; clearTimeout(timer); stop?.(); document.removeEventListener('visibilitychange', visible) })
  return { info, refresh }
}

type DrivePreferences = { sidebar: 'auto' | 'expanded' | 'collapsed'; layout: 'list' | 'grid' }
const drivePreferenceKey = 'easyshare.drive.preferences.v1'
const readDrivePreferences = (): DrivePreferences => {
  const defaults: DrivePreferences = { sidebar: 'auto', layout: 'list' }
  try {
    const saved = JSON.parse(window.localStorage.getItem(drivePreferenceKey) ?? 'null')
    return { sidebar: ['auto', 'expanded', 'collapsed'].includes(saved?.sidebar) ? saved.sidebar : defaults.sidebar,
      layout: saved?.layout === 'grid' ? 'grid' : defaults.layout }
  } catch {
    // 隐私模式或损坏的本地偏好不能阻断文件操作。
    return defaults
  }
}

const deviceTask = (task: TransferTask) => !task.ownerId && (!task.kind || task.kind === 'lan_send' || task.kind === 'lan_receive')

// 轮询与事件共用稳定行身份；未变任务不触发整表 VNode 重建。
const retainTaskRows = (previous: TransferTask[], incoming: TransferTask[]) => {
  const byId = new Map(previous.map(task => [task.id, task]))
  const tasks = incoming.map(task => {
    const old = byId.get(task.id)
    if (!old) return task
    const keys = Object.keys(task) as Array<keyof TransferTask>
    return keys.length === Object.keys(old).length && keys.every(key => Object.is(old[key], task[key])) ? old : task
  })
  return tasks.length === previous.length && tasks.every((task, index) => task === previous[index]) ? previous : tasks
}

// 页面共用主窗口状态与监听；知识/听记切页不能重复注册拖放和重置账号态。
let sharedState: ReturnType<typeof createEasyShare> | undefined
export function useEasyShare() { return sharedState ??= createEasyShare() }
function createEasyShare() {
  // Core 快照以不可变行替换；避免每次进度事件递归追踪整张任务表。
  const snapshot = shallowRef<CoreSnapshot>(emptySnapshot())
  const loading = ref(true)
  const error = ref('')
  const shuttingDown = ref(false)
  const stopped = ref(false)
  const logDirectory = ref('%LOCALAPPDATA%\\EasyShare\\logs')
  const droppedFiles = ref<string[]>([])
  const droppedDirs = ref<string[]>([])
  const dropSending = ref(false)
  const activeView = ref('overview')
  const taskRetryStates = ref<Record<string, RetryActionState>>({})
  const taskControlStates = ref<Record<string, RetryActionState>>({})
  let retryGeneration = 0
  const retryOrigins = new Map<string, string>()
  const controlOrigins = new Map<string, string>()
  const retryStamp = (task: TransferTask) => [task.attempt ?? 0, task.status, task.updatedAt ?? '', task.retryable].join(':')
  const controlStamp = (task: TransferTask) => [retryStamp(task), task.controlRequested ?? ''].join(':')
  const reconcileRetries = () => {
    for (const [id, state] of Object.entries(taskRetryStates.value)) {
      const task = snapshot.value.tasks.find(item => item.id === id)
      if (state.phase !== 'pending' && (!task || retryOrigins.get(id) !== retryStamp(task))) {
        delete taskRetryStates.value[id]; retryOrigins.delete(id)
      }
    }
    for (const [id, state] of Object.entries(taskControlStates.value)) {
      const task = snapshot.value.tasks.find(item => item.id === id)
      if (state.phase !== 'pending' && (!task || controlOrigins.get(id) !== controlStamp(task))) {
        delete taskControlStates.value[id]; controlOrigins.delete(id)
      }
    }
  }
  watch(() => snapshot.value.tasks, reconcileRetries)
  // 账号登录态（P1）。未登录一律 isAdmin=false，登出后必须回到此值以收起「管理」入口。
  const emptyUser: AuthUser = {
    loggedIn: false,
    userId: '',
    userName: '',
    nickName: '',
    avatar: '',
    isAdmin: false,
    adminScope: '',
    features: { knowledge: false, meeting: false, drive: false, shared: false, plugin: false },
  }
  const currentUser = ref<AuthUser>({ ...emptyUser })
  const nativeRetainedNotices = ref<Array<{ ownerId: string; space: string; spaceName: string; message: string }>>([])
  watch(() => currentUser.value.userId, () => { nativeRetainedNotices.value = [] }, { flush: 'sync' })
  const openNativeRetained = async (space: string) => {
    const owner = currentUser.value.userId
    if (!nativeRetainedNotices.value.some(notice => notice.space === space && notice.ownerId === owner)) return
    try { await core.cloudOpenNativeWorkspace(space) }
    catch (value) { if (!disposed && currentUser.value.userId === owner) setError('operation', value) }
  }
  const dismissNativeRetained = (space: string) => { nativeRetainedNotices.value = nativeRetainedNotices.value.filter(notice => notice.space !== space) }
  const adminSection = ref<AdminSection>('overview')
  const permissionChecking = ref(false)
  const permissionError = ref('')
  const recheckPermissions = async () => {
    if (permissionChecking.value || disposed) return
    const owner = currentUser.value.userId
    permissionChecking.value = true; permissionError.value = ''
    try {
      const user = await core.refreshAccountPermissions()
      if (!disposed && currentUser.value.userId === owner) { currentUser.value = user; await refreshDriveSpaces() }
    } catch (e) {
      if (!disposed && currentUser.value.userId === owner) {
        permissionError.value = errorMessage(e)
        currentUser.value = { ...currentUser.value, isAdmin: false, adminScope: 'none', features: { knowledge: false, meeting: false, drive: false, shared: false, plugin: false } }
      }
    }
    finally { if (!disposed && currentUser.value.userId === owner) permissionChecking.value = false }
  }
  // 网盘空间独立于挂载开关；仅显示控制面mine返回且功能已开通的空间。
  const driveSpaces = ref<Space[]>([])
  const selectedDriveSpace = ref<SpaceSelector>('personal')
  const currentDriveDirectory = ref('')
  const driveBatchOperation = ref<DriveBatchOperation | null>(null)
  const driveDownloadPreparing = ref(false)
  const driveDownloadResult = ref<CloudTransferBatch | null>(null)
  let driveOperationGeneration = 0
  watch([() => currentUser.value.userId, () => currentUser.value.loggedIn, selectedDriveSpace, () => currentUser.value.features?.drive,
    () => driveSpaces.value.find(space => spaceSelector(space) === selectedDriveSpace.value)?.permission,
    () => driveSpaces.value.find(space => spaceSelector(space) === selectedDriveSpace.value)?.status], () => {
    driveOperationGeneration++
    if (driveBatchOperation.value) driveBatchOperation.value.stopRequested = true
    driveBatchOperation.value = null
    driveDownloadResult.value = null
    driveDownloadPreparing.value = false
  }, { flush: 'sync' })
  // 只记住用户主动选择的布局；默认随窗口宽度收起空间栏。
  const drivePreferences = ref(readDrivePreferences())
  const driveCompactViewport = ref(window.innerWidth <= 1000)
  const driveNavigationDrawer = ref(window.innerWidth <= 720)
  const syncDriveViewport = () => {
    driveCompactViewport.value = window.innerWidth <= 1000
    driveNavigationDrawer.value = window.innerWidth <= 720
  }
  const driveSidebarCollapsed = computed(() => drivePreferences.value.sidebar === 'collapsed'
    || drivePreferences.value.sidebar === 'auto' && driveCompactViewport.value)
  const driveFileLayout = computed(() => drivePreferences.value.layout)
  const saveDrivePreferences = () => {
    try { window.localStorage.setItem(drivePreferenceKey, JSON.stringify(drivePreferences.value)) }
    catch { /* 布局立即生效，存储不可用时仅不跨重启记忆。 */ }
  }
  const toggleDriveSidebar = () => {
    drivePreferences.value.sidebar = driveSidebarCollapsed.value ? 'expanded' : 'collapsed'
    saveDrivePreferences()
  }
  const closeDriveSidebar = () => {
    drivePreferences.value.sidebar = 'collapsed'
    saveDrivePreferences()
  }
  const setDriveFileLayout = (layout: 'list' | 'grid') => {
    drivePreferences.value.layout = layout
    saveDrivePreferences()
  }
  const driveSpacesLoading = ref(false)
  const driveSpacesError = ref('')
  let spaceAccount = ''
  let spaceRevision = 0
  const sharedDriveAvailable = computed(() => currentUser.value.features?.drive && currentUser.value.features?.shared
    && driveSpaces.value.some(space => space.spaceType === 'shared' && !!space.permission))
  const refreshDriveSpaces = async () => {
    const revision = ++spaceRevision
    const owner = currentUser.value.userId
    if (!currentUser.value.loggedIn || !currentUser.value.features?.drive) {
      driveSpaces.value = []
      driveSpacesLoading.value = false; driveSpacesError.value = ''
      return
    }
    driveSpacesLoading.value = true; driveSpacesError.value = ''
    try {
      const spaces = await core.mySpaces()
      if (disposed || revision !== spaceRevision || owner !== currentUser.value.userId) return
      driveSpaces.value = spaces ?? []
      if (spaceAccount !== owner) {
        const available = driveSpaces.value.filter(space => space.status === '0' && space.permission && space.quotaBytes !== 0)
        const first = available.find(space => space.spaceType === 'department') ?? available.find(space => space.spaceType === 'team')
          ?? available.find(space => space.spaceType === 'shared') ?? available.find(space => space.spaceType === 'personal')
        selectedDriveSpace.value = first ? spaceSelector(first) : 'personal'
        spaceAccount = owner
      }
    } catch (e) {
      if (!disposed && revision === spaceRevision) { driveSpaces.value = []; driveSpacesError.value = errorMessage(e) }
    } finally {
      if (!disposed && revision === spaceRevision) driveSpacesLoading.value = false
    }
  }
  const selectDriveSpace = (space: Space) => { selectedDriveSpace.value = spaceSelector(space); currentDriveDirectory.value = '' }
  // 头像/昵称更新不触发空间清空；身份或功能变化才重新裁决。
  watch([() => currentUser.value.userId, () => currentUser.value.loggedIn,
    () => currentUser.value.features?.drive, () => currentUser.value.features?.shared],
  ([id], previous) => {
    if (id !== previous?.[0]) { spaceAccount = ''; selectedDriveSpace.value = 'personal'; currentDriveDirectory.value = ''; adminSection.value = 'overview'; permissionChecking.value = false; permissionError.value = '' }
    driveSpaces.value = []; void refreshDriveSpaces()
  })
  const loggingIn = ref(false)
  // 在线升级：启动自动检查（Go 侧 24h 节流）发现新版本时记录版本号，
  // 设置入口据此打红点；用户检查/下载后由设置页自身状态接管。
  const updateAvailable = ref('')
  let timer: number | undefined
  let permissionTimer: number | undefined
  let disposed = false
  let errorSource: ErrorSource = ''
  let loginRevision = 0
  let authRevision = 0
  let snapshotRevision = 0
  let refreshing: Promise<boolean> | null = null

  const inactive = () => disposed || shuttingDown.value || stopped.value

  const stopPolling = () => {
    if (timer !== undefined) {
      window.clearInterval(timer)
      timer = undefined
    }
  }

  const clearError = () => {
    error.value = ''
    errorSource = ''
  }

  const setError = (source: ErrorSource, value: unknown) => {
    error.value = errorMessage(value)
    errorSource = source
  }

  const refresh = (): Promise<boolean> => {
    if (inactive()) return Promise.resolve(false)
    if (refreshing) return refreshing
    const revision = snapshotRevision
    refreshing = Promise.resolve().then(() => core.snapshot()).then(next => {
      if (inactive()) return false
      // 轮询开始后收到的实时任务更近，旧快照不能把完成状态退回运行中。
      if (revision === snapshotRevision) {
        snapshot.value = { ...next, tasks: retainTaskRows(snapshot.value.tasks, next.tasks ?? []) }
      }
      if (errorSource === 'refresh') clearError()
      return true
    }).catch(value => {
      reportError('刷新状态', value)
      if (!inactive() && revision === snapshotRevision) setError('refresh', value)
      return false
    }).finally(() => {
      refreshing = null
      if (!disposed) loading.value = false
    })
    return refreshing
  }

  // 换号/撤权立即清掉已经画出的账号历史，迟到快照不能重新填回。
  watch([() => currentUser.value.userId || '', () => currentUser.value.loggedIn, () => currentUser.value.features?.drive === true], () => {
    ++retryGeneration; taskRetryStates.value = {}; retryOrigins.clear(); taskControlStates.value = {}; controlOrigins.clear()
    snapshotRevision++
    snapshot.value = { ...snapshot.value, tasks: snapshot.value.tasks.filter(deviceTask) }
    const current = snapshotRevision
    void (refreshing ?? Promise.resolve()).then(() => {
      if (!inactive() && current === snapshotRevision) void refresh()
    })
  }, { flush: 'sync' })

  const retryTask = async (id: string) => {
    const task = snapshot.value.tasks.find(item => item.id === id)
    const state = taskRetryStates.value[id]
    if (inactive() || !currentUser.value.loggedIn || !currentUser.value.features?.drive || !task || !taskCanRetry(task)
      || state?.phase === 'pending' || state?.phase === 'accepted') return
    const generation = retryGeneration
    retryOrigins.set(id, retryStamp(task))
    taskRetryStates.value[id] = { phase: 'pending', message: '正在提交恢复请求…' }
    // 作废重试前发出的旧快照；继续使用现有事件流与刷新兜底。
    snapshotRevision++
    try {
      await core.retryTask(id)
      if (inactive() || generation !== retryGeneration) return
      taskRetryStates.value[id] = { phase: 'accepted', message: '恢复请求已受理，等待任务状态更新。' }
      reconcileRetries()
      await refresh()
    } catch (value) {
      if (inactive() || generation !== retryGeneration) return
      taskRetryStates.value[id] = { phase: 'error', message: '恢复请求失败：' + errorMessage(value) }
      reconcileRetries()
    }
  }

  const controlTask = async (id: string, action: 'pause' | 'cancel') => {
    const task = snapshot.value.tasks.find(item => item.id === id)
    const state = taskControlStates.value[id]
    if (inactive() || !currentUser.value.loggedIn || !currentUser.value.features?.drive || !task?.controllable
      || task.controlRequested || state?.phase === 'pending' || state?.phase === 'accepted') return
    const generation = retryGeneration
    const verb = action === 'pause' ? '暂停' : '取消'
    controlOrigins.set(id, controlStamp(task))
    taskControlStates.value[id] = { phase: 'pending', message: `正在提交${verb}请求…` }
    snapshotRevision++
    try {
      await (action === 'pause' ? core.pauseTask(id) : core.cancelTask(id))
      if (inactive() || generation !== retryGeneration) return
      taskControlStates.value[id] = { phase: 'accepted', message: `${verb}请求已受理，等待传输停止。` }
      reconcileRetries()
      await refresh()
    } catch (value) {
      if (inactive() || generation !== retryGeneration) return
      taskControlStates.value[id] = { phase: 'error', message: `${verb}请求失败：${errorMessage(value)}` }
      reconcileRetries()
    }
  }

  const act = async (operation: string, action: () => Promise<unknown>) => {
    if (inactive()) return false
    try {
      await action()
      if (inactive()) return false
      clearError()
      await refresh()
      return true
    } catch (value) {
      reportError(operation, value)
      if (!inactive()) setError('operation', value)
      return false
    }
  }

  const currentDriveOperation = (operation: DriveBatchOperation, generation: number) => !inactive()
    && generation === driveOperationGeneration && operation.ownerId === currentUser.value.userId
    && operation.space === selectedDriveSpace.value && currentUser.value.features?.drive === true

  const executeDriveBatch = async (operation: DriveBatchOperation, items: DriveBatchItem[], generation: number, resetStop = true) => {
    operation.running = true
    operation.preparing = true
    if (resetStop) operation.stopRequested = false
    let deadline = performance.now() + 50
    try {
      // 重试沿用原身份、版本、操作编号；只撤下本次重新处理的失败/停止结果。
      for (const item of items) {
        if (!currentDriveOperation(operation, generation)) return
        if (item.status === 'failed') operation.failedCount--
        if (item.status === 'stopped') operation.stoppedCount--
        item.status = 'pending'; item.error = ''
        if (performance.now() >= deadline) { await yieldDriveOperation(); deadline = performance.now() + 50 }
      }
      operation.issues = operation.issues.filter(item => item.status === 'failed' || item.status === 'stopped')
      operation.preparing = false
      for (const item of items) {
        if (!currentDriveOperation(operation, generation)) return
        if (operation.stopRequested) {
          item.status = 'stopped'; item.error = '已停止，尚未执行'
          operation.stoppedCount++; operation.issues.push(item)
        } else {
          item.status = 'running'
          try {
            const input = { space: operation.space, key: item.key, fileId: item.fileId, versionId: item.versionId,
              expectedUserId: operation.ownerId, targetDir: operation.targetDir, operationId: item.operationId, recursive: item.key.endsWith('/') }
            if (!item.fileId || !item.versionId) throw new Error('文件信息不完整，请刷新后重新选择')
            await (operation.action === 'delete' ? core.cloudDeleteSelected(input) : core.cloudMoveSelected(input))
            if (!currentDriveOperation(operation, generation)) return
            item.status = 'succeeded'; operation.succeededCount++
          } catch (value) {
            if (!currentDriveOperation(operation, generation)) return
            item.status = 'failed'; item.error = errorMessage(value)
            operation.failedCount++; operation.issues.push(item)
          }
        }
        if (performance.now() >= deadline) { await yieldDriveOperation(); deadline = performance.now() + 50 }
      }
    } finally {
      operation.running = false
      operation.preparing = false
    }
    if (currentDriveOperation(operation, generation)) await refresh()
  }

  const runDriveBatchOperation = async (action: 'move' | 'delete', space: SpaceSelector, files: CloudFile[], targetDir = '') => {
    if (inactive() || !currentUser.value.loggedIn || !currentUser.value.features?.drive || selectedDriveSpace.value !== space
      || driveBatchOperation.value?.running || !files.length) return
    const seen = new Set<string>()
    const items: DriveBatchItem[] = []
    driveBatchOperation.value = { id: driveOperationId(), ownerId: currentUser.value.userId, space, action, targetDir,
      running: true, preparing: true, stopRequested: false, succeededCount: 0, failedCount: 0, stoppedCount: 0, items: [], issues: [] }
    const operation = driveBatchOperation.value
    const generation = driveOperationGeneration
    let deadline = performance.now() + 50
    try {
      for (const file of files) {
        if (!currentDriveOperation(operation, generation)) return
        if (seen.has(file.key)) continue
        seen.add(file.key)
        items.push({ key: file.key, name: file.name, fileId: selectedFileIdentity(file.fileId), versionId: selectedFileIdentity(file.versionId),
          operationId: driveOperationId(), status: 'pending', error: '' })
        if (performance.now() >= deadline) { await yieldDriveOperation(); deadline = performance.now() + 50 }
      }
      operation.items = items
      // 准备阶段收到的停止请求不能在开始执行时被复位。
      await executeDriveBatch(operation, operation.items, generation, false)
    } finally {
      operation.running = false; operation.preparing = false
    }
  }

  const retryDriveBatchOperation = async () => {
    const operation = driveBatchOperation.value
    if (!operation || operation.running || !currentDriveOperation(operation, driveOperationGeneration)) return
    const pending = operation.items.filter(item => item.status === 'failed' || item.status === 'stopped')
    if (pending.length) await executeDriveBatch(operation, pending, driveOperationGeneration)
  }

  const stopDriveBatchOperation = () => { if (driveBatchOperation.value?.running) driveBatchOperation.value.stopRequested = true }
  const dismissDriveBatchOperation = () => { if (!driveBatchOperation.value?.running) driveBatchOperation.value = null }
  const dismissDriveDownloadResult = () => { if (!driveDownloadPreparing.value) driveDownloadResult.value = null }

  const cloudDownloadBatch = async (keys: string[], space = selectedDriveSpace.value) => {
    if (inactive() || driveDownloadPreparing.value || selectedDriveSpace.value !== space || !currentUser.value.features?.drive) return null
    const generation = driveOperationGeneration
    driveDownloadPreparing.value = true; driveDownloadResult.value = null
    try {
      const result = await core.cloudDownloadBatchInSpace(space, [...keys])
      if (inactive() || generation !== driveOperationGeneration) return null
      driveDownloadResult.value = result
      clearError(); await refresh()
      return result
    } catch (value) {
      if (!inactive() && generation === driveOperationGeneration) setError('operation', value)
      return null
    } finally {
      if (generation === driveOperationGeneration) driveDownloadPreparing.value = false
    }
  }

  const initialize = async () => {
    // Wails can mount the frontend just before App.Startup has installed the
    // Core client. Wait for the first successful snapshot before proceeding.
    while (!inactive()) {
      const refreshed = await refresh()
      if (refreshed) return
      await new Promise(resolve => window.setTimeout(resolve, 1000))
    }
  }

  const { confirm } = useConfirm()

  const shutdown = async () => {
    if (inactive()) return
    const confirmed = await confirm({
      title: '退出 EasyShare',
      message: '确定退出 EasyShare 的全部后台服务吗？正在进行的传输将会停止。',
      confirmText: '退出',
      danger: true,
    })
    if (!confirmed) return

    // Stop polling before ShutdownAll. Once shutdown begins, no code path is
    // allowed to contact a Core process that may already have exited.
    shuttingDown.value = true
    stopPolling()
    clearError()
    try {
      await core.shutdown()
    } catch (value) {
      reportError('退出全部服务', value)
      if (!disposed) setError('operation', `服务已停止响应：${errorMessage(value)}`)
    } finally {
      if (!disposed) {
        snapshot.value = emptySnapshot()
        stopped.value = true
        shuttingDown.value = false
        loading.value = false
      }
    }
  }

  const startPolling = (intervalMs: number) => {
    stopPolling()
    timer = window.setInterval(() => void refresh(), intervalMs)
  }

  const handleVisibility = () => {
    if (inactive()) return
    if (!document.hidden) {
      // 窗口恢复：立即刷新一次补齐隐藏期间可能遗漏的状态
      void refresh()
      void syncAuth()
      if (currentUser.value.loggedIn) void recheckPermissions()
    }
  }

  const handleFilesDropped = async (_x: number, _y: number, paths: string[]) => {
    if (inactive() || !paths || !paths.length) return
    if (currentUser.value.features?.drive && (memberPickerOpen.value || memberDragArmed.value || activeView.value === 'history')) {
      const element = document.elementFromPoint?.(_x, _y)?.closest<HTMLElement>('[data-member-id]')
      memberFiles.value = paths
      if (element?.dataset.memberId && memberDirectory.value.some(member => member.userId === element.dataset.memberId)) {
        await sendMemberFiles(element.dataset.memberId)
      } else await openMemberPicker(paths)
      memberDragArmed.value = false
      return
    }
    // 网盘页：拖入直接上传到云端
    if (activeView.value === 'cloud') {
      try {
        await core.cloudUploadPathsInSpace(selectedDriveSpace.value, paths, currentDriveDirectory.value)
        clearError()
      } catch (value) {
        reportError('上传到网盘', value)
        if (!inactive()) setError('operation', value)
      }
      return
    }
    // 其他页面：弹设备选择浮层走局域网发送
    try {
      const result = await core.processDroppedFiles(paths)
      if (inactive()) return
      if (!result.files.length && !result.dirs.length) return
      droppedFiles.value = result.files
      droppedDirs.value = result.dirs
    } catch (value) {
      reportError('处理拖入文件', value)
    }
  }

  const cancelDrop = () => {
    droppedFiles.value = []
    droppedDirs.value = []
    dropSending.value = false
  }

  const sendDropped = async (peerId: string) => {
    if (inactive() || dropSending.value) return
    const items = [...droppedDirs.value, ...droppedFiles.value]
    if (!items.length) return
    dropSending.value = true
    try {
      if (items.length === 1) {
        await core.send(peerId, items[0])
      } else {
        await core.sendBatch(peerId, items)
      }
      clearError()
      await refresh()
    } catch (value) {
      reportError('发送拖入文件', value)
      if (!inactive()) setError('operation', value)
    } finally {
      if (!inactive()) {
        dropSending.value = false
        cancelDrop()
      }
    }
  }

  // --- 实时事件处理 ---
  // Go 桌面端通过 WebSocket 订阅 Core 事件流，转发为 Wails "core-event"。
  // 前端按 type 分发：transfer.updated 原地更新任务，其余触发全量刷新。
  const handleCoreEvent = (raw: string) => {
    if (inactive()) return
    try {
      const event = JSON.parse(raw) as { type: string; data: unknown }
      switch (event.type) {
        case 'transfer.updated': {
          const task = event.data as TransferTask
          if (!deviceTask(task) && (!currentUser.value.loggedIn || !currentUser.value.features?.drive)) break
          snapshotRevision++
          const tasks = [...snapshot.value.tasks]
          const index = tasks.findIndex(t => t.id === task.id)
          if (index >= 0) {
            tasks[index] = task
          } else {
            tasks.unshift(task)
          }
          snapshot.value = { ...snapshot.value, tasks }
          break
        }
        case 'status.changed':
        case 'drive.status.changed':
          void refresh()
          break
        case 'error': {
          const errData = event.data as { message?: string }
          if (errData?.message) setError('operation', errData.message)
          break
        }
        default:
          // peer.changed 等未知事件：全量刷新保证一致性
          void refresh()
          break
      }
    } catch {
      // 解析失败忽略，等下次轮询兜底
    }
  }

  // 启动自动检查发现新版本（Go 侧 emit，24h 节流）
  const handleUpdateAvailable = (data: { latestVersion?: string }) => {
    if (inactive()) return
    updateAvailable.value = data?.latestVersion ?? ''
  }

  // 后台会话恢复可能晚于前端首次查询，按事件更新且不让早到请求的迟到结果覆盖。
  const handleAuthRestored = (user: AuthUser) => {
    if (disposed || !user) return
    authRevision++
    currentUser.value = user
  }

  // 启动恢复的账号令牌被控制面判定失效：清空登录态，App 自动回到登录页。
  const handleAuthExpired = () => {
    if (disposed) return
    authRevision++
    currentUser.value = { ...emptyUser }
    error.value = '登录已过期，请重新登录'
    errorSource = 'operation'
  }

  // 拉取当前登录态。Go 侧 Startup 要等 EnsureCore 返回后才恢复落盘会话，
  // 冷启动时前端可能先挂载——首次调用拿到的是未登录，必须等 Core 就绪后再取一次，
  // 否则有效会话会被显示成登录页、逼用户重登。
  const syncAuth = () => {
    const revision = ++authRevision
    return Promise.resolve(core.currentUser())
      .then(user => { if (!disposed && user && authRevision === revision) currentUser.value = user })
      .catch(value => {
        if (disposed || authRevision !== revision) return
        // 身份可保留，无法确认的管理权/功能权必须收起，恢复窗口时可重新核验。
        currentUser.value = { ...currentUser.value, isAdmin: false, adminScope: '', features: { ...emptyUser.features! } }
        setError('operation', '暂时无法确认访问权限，请恢复连接后重试')
        reportError('刷新访问权限', value)
      })
  }

  // 桌面端后台刷新了账号态（资料修改、启动校验拿到新权限）：重新取一次。
  const handleUserUpdated = () => {
    void syncAuth().then(() => { if (!disposed) void refreshDriveSpaces() })
  }

  // 成员收发状态集中在此处；后台 Go 服务负责传输与隐藏窗口时的提醒。
  const memberDirectory = shallowRef<DeliveryMember[]>([])
  const memberPickerOpen = ref(false)
  const memberFiles = ref<string[]>([])
  const memberSource = shallowRef<CloudFile | null>(null)
  const memberDirectoryLoading = ref(false)
  const memberSending = ref(false)
  const memberError = ref('')
  const memberHistory = shallowRef<DeliveryPage>({ items: [], nextCursor: '', outgoing: [] })
  const memberHistoryLoading = ref(false)
  const memberDirection = ref('all')
  const memberKeyword = ref('')
  const memberInbox = shallowRef<DeliveryRecord[]>([])
  const memberPreferences = shallowRef<DeliveryPreference[]>([])
  const memberSettings = ref<DeliverySettings>({ saveDir: '', receiveMode: 'ask', sound: true, notifications: true, quickSend: true, shortcut: /Mac/.test(navigator.platform) ? 'Alt' : 'Ctrl' })
  const memberNotificationAllowed = ref<boolean | null>(null)
  const memberProgress = shallowRef<Record<string, DeliveryProgress>>({})
  const memberNotice = ref<DeliveryRecord | null>(null)
  const memberNoticeText = ref('')
  const memberBusy = ref('')
  const memberDragArmed = ref(false)
  let memberGeneration = 0, directoryRequest = 0, historyRequest = 0
  const firstMemberReceipt = computed(() => memberSettings.value.receiveMode === 'ask' ? memberInbox.value.find(row => row.state === 'pending' && row.canDownload && !row.receiveMode && !['deferred', 'downloading', 'failed', 'saved', 'downloaded'].includes(row.localState)) ?? null : null)
  const pendingMemberCount = computed(() => memberInbox.value.filter(row => row.state === 'pending' && row.canDownload).length)
  const loadMemberDirectory = async (keyword = '') => {
    const request = ++directoryRequest, generation = memberGeneration
    memberDirectoryLoading.value = true; memberError.value = ''
    try { const list = await core.memberList(keyword); if (!disposed && generation === memberGeneration && request === directoryRequest) memberDirectory.value = list ?? [] }
    catch (e) { if (!disposed && generation === memberGeneration && request === directoryRequest) memberError.value = errorMessage(e) }
    finally { if (!disposed && request === directoryRequest) memberDirectoryLoading.value = false }
  }
  const openMemberPicker = async (paths: string[] = []) => {
    if (!currentUser.value.features?.drive) return
    memberSource.value = null
    memberFiles.value = paths; memberPickerOpen.value = true; memberError.value = ''
    await loadMemberDirectory()
  }
  const openCloudMemberPicker = async (file: CloudFile) => {
    if (!currentUser.value.features?.drive || typeof file.fileId !== 'string' || !/^\d+$/.test(file.fileId)) return
    const version = Number(file.versionId ?? 0)
    if (!Number.isSafeInteger(version) || version < 0) return
    memberSource.value = file
    memberFiles.value = [file.name]; memberPickerOpen.value = true; memberError.value = ''
    await loadMemberDirectory()
  }
  const chooseMemberFiles = async () => {
    try { const paths = await core.memberChooseFiles(); if (paths?.length) await openMemberPicker(paths) }
    catch (e) { memberError.value = errorMessage(e) }
  }
  const sendMemberFiles = async (id: string) => {
    const member = memberDirectory.value.find(item => item.userId === id)
    if (!member || memberSending.value || !memberFiles.value.length) return
    const generation = memberGeneration; memberSending.value = true; memberError.value = ''
    try {
      if (memberSource.value) {
        const file = memberSource.value
        await core.memberSendSource(member.userId, String(file.fileId), Number(file.versionId ?? 0), file.name, file.size)
      } else await core.memberSend(member, memberFiles.value)
      if (generation !== memberGeneration || disposed) return
      memberNoticeText.value = `已加入发送队列，正在发送给${member.nickName || member.userName}`
      memberPickerOpen.value = false; memberFiles.value = []; memberSource.value = null; void loadMemberHistory()
    } catch (e) { if (generation === memberGeneration) memberError.value = errorMessage(e) }
    finally { if (generation === memberGeneration) memberSending.value = false }
  }
  const loadMemberHistory = async (more = false) => {
    if (!currentUser.value.features?.drive || typeof core.memberHistory !== 'function') return
    const request = ++historyRequest, generation = memberGeneration
    memberHistoryLoading.value = true; memberError.value = ''
    try {
      const page = await core.memberHistory(memberDirection.value, more ? memberHistory.value.nextCursor : '', memberKeyword.value)
      if (disposed || generation !== memberGeneration || request !== historyRequest) return
      memberHistory.value = { items: more ? [...memberHistory.value.items, ...(page.items ?? [])] : page.items ?? [], nextCursor: page.nextCursor ?? '', outgoing: page.outgoing ?? [], offlineMessage: page.offlineMessage ?? '' }
    } catch (e) { if (generation === memberGeneration && request === historyRequest) memberError.value = errorMessage(e) }
    finally { if (!disposed && request === historyRequest) memberHistoryLoading.value = false }
  }
  const refreshMemberInbox = async () => {
    if (!currentUser.value.features?.drive || typeof core.memberInbox !== 'function') return
    const generation = memberGeneration
    try { const rows = await core.memberInbox(); if (!disposed && generation === memberGeneration) memberInbox.value = rows ?? [] }
    catch (e) { if (generation === memberGeneration && activeView.value === 'history') memberError.value = errorMessage(e) }
  }
  const loadMemberSettings = async (raise = false) => {
    if (!currentUser.value.features?.drive || typeof core.memberSettings !== 'function') return
    const generation = memberGeneration
    try {
      const [settings, preferences, authorization] = await Promise.allSettled([core.memberSettings(), core.memberPreferences(), typeof core.memberNotificationAllowed === 'function' ? core.memberNotificationAllowed() : Promise.resolve(null)])
      if (disposed || generation !== memberGeneration) return
      if (settings.status === 'fulfilled') memberSettings.value = settings.value
      if (preferences.status === 'fulfilled') memberPreferences.value = preferences.value ?? []
      memberNotificationAllowed.value = authorization.status === 'fulfilled' ? authorization.value : null
      if (settings.status === 'rejected') throw settings.reason
      if (preferences.status === 'rejected') throw preferences.reason
    } catch (e) { if (generation === memberGeneration) { memberError.value = errorMessage(e); if (raise) throw e } }
  }
  const memberOperation = async (id: string, operation: () => Promise<unknown>) => {
    if (memberBusy.value) return false
    const generation = memberGeneration; memberBusy.value = id; memberError.value = ''
    try { await operation(); if (generation !== memberGeneration || disposed) return false; await Promise.all([refreshMemberInbox(), loadMemberHistory()]); return true }
    catch (e) { if (generation === memberGeneration) memberError.value = errorMessage(e); return false }
    finally { if (generation === memberGeneration) memberBusy.value = '' }
  }
  const downloadMemberFile = (id: string) => memberOperation(id, () => core.memberDownload(id))
  const acceptFirstMember = async (row: DeliveryRecord, mode: 'manual' | 'auto') => {
    await memberOperation(row.deliveryId, async () => { await core.memberSetPreference(row.senderId, mode); await core.memberDownload(row.deliveryId); await loadMemberSettings() })
  }
  const deferMemberFile = (id: string) => memberOperation(id, () => core.memberDefer(id))
  const changeMemberRecord = (id: string, action: 'reject' | 'revoke') => memberOperation(id, () => core.memberAction(id, action))
  const retryMemberSend = (id: string) => memberOperation(id, () => core.memberRetry(id))
  const cancelMemberSend = (id: string) => memberOperation(id, () => core.memberCancel(id))
  const filterMemberHistory = (direction: string) => { memberDirection.value = direction; void loadMemberHistory() }
  const searchMemberHistory = (keyword: string) => { memberKeyword.value = keyword; void loadMemberHistory() }
  const resetMemberState = () => {
    ++memberGeneration; ++historyRequest; ++directoryRequest
    memberDirectory.value = []; memberFiles.value = []; memberSource.value = null; memberPickerOpen.value = false; memberSending.value = false
    memberInbox.value = []; memberHistory.value = { items: [], outgoing: [], nextCursor: '' }; memberPreferences.value = []
    memberNotice.value = null; memberNoticeText.value = ''; memberError.value = ''; memberBusy.value = ''; memberProgress.value = {}
    memberNotificationAllowed.value = null
  }
  watch(() => `${currentUser.value.loggedIn}:${currentUser.value.userId}:${currentUser.value.features?.drive}`, () => {
    resetMemberState(); void loadMemberSettings(); void refreshMemberInbox()
  })
  const onMemberChanged = () => { void refreshMemberInbox(); if (activeView.value === 'history') void loadMemberHistory() }
  const onMemberReceived = (row: DeliveryRecord) => { if (!currentUser.value.loggedIn || row.recipientId !== currentUser.value.userId) return; memberNotice.value = row; memberNoticeText.value = `${row.senderName}向你发送了《${row.fileName}》`; onMemberChanged() }
  const onMemberCompleted = (row: DeliveryRecord) => { if (!currentUser.value.loggedIn || row.recipientId !== currentUser.value.userId) return; memberNotice.value = row; memberNoticeText.value = `《${row.fileName}》已下载`; onMemberChanged() }
  const onMemberDrag = (event: DragEvent) => { const key = memberSettings.value.shortcut; memberDragArmed.value = memberSettings.value.quickSend && (key === 'Ctrl' ? event.ctrlKey : key === 'Alt' ? event.altKey : key === 'Shift' ? event.shiftKey : event.metaKey) }
  const onMemberDragEnd = () => { memberDragArmed.value = false }
  onMounted(() => {
    syncDriveViewport()
    window.addEventListener('resize', syncDriveViewport)
    disposed = false
    document.addEventListener('visibilitychange', handleVisibility)
    // 可见窗口定期重读组织与空间权限；保留当前导航，旧部门与项目权限由服务端即时撤回。
    permissionTimer = window.setInterval(() => {
      if (!document.hidden && currentUser.value.loggedIn && !inactive()) void recheckPermissions()
    }, 30000)
    // useDropTarget=false: the whole window accepts drops, no CSS marker needed.
    OnFileDrop(handleFilesDropped, false)
    // 订阅 Go 端转发的 Core 实时事件
    EventsOn('core-event', handleCoreEvent)
    // 订阅升级可用通知（update:available）
    EventsOn('update:available', handleUpdateAvailable)
    EventsOn('auth:expired', handleAuthExpired)
    EventsOn('auth:user-updated', handleUserUpdated)
    EventsOn('auth:restored', handleAuthRestored)
    EventsOn('cloud:transfer-error', (input: { ownerId: string; message: string }) => {
      if (!inactive() && input.ownerId === currentUser.value.userId) setError('operation', input.message)
    })
    EventsOn('cloud:native-space-retained', (input: { ownerId: string; space: string; spaceName: string; message: string }) => {
      if (disposed || !currentUser.value.loggedIn || input?.ownerId !== currentUser.value.userId || !input.space || !input.message) return
      nativeRetainedNotices.value = [...nativeRetainedNotices.value.filter(notice => notice.space !== input.space), input].slice(-8)
    })
    EventsOn('delivery:changed', onMemberChanged)
    EventsOn('delivery:received', onMemberReceived)
    EventsOn('delivery:completed', onMemberCompleted)
    EventsOn('delivery:open-picker', (input: { ownerId: string; paths: string[] }) => { if (input.ownerId === currentUser.value.userId) void openMemberPicker(input.paths) })
    EventsOn('delivery:queued', (input: { ownerId: string; recipientName: string; fileCount: number }) => { if (input.ownerId === currentUser.value.userId) memberNoticeText.value = `正在发送 ${input.fileCount} 个文件给${input.recipientName}` })
    EventsOn('delivery:progress', (progress: DeliveryProgress) => { memberProgress.value = { ...memberProgress.value, [progress.id]: progress } })
    document.addEventListener('dragover', onMemberDrag)
    document.addEventListener('dragend', onMemberDragEnd)

    void core.logDirectory()
      .then(path => { if (!disposed && path) logDirectory.value = path })
      .catch(value => reportError('resolve log directory', value))

    // 拉取当前登录态（进程内若已登录，重开窗口后恢复头像）；revision 守卫防止
    // 早到请求的迟到结果覆盖 auth:restored 事件恢复的登录态。
    const initialAuthRevision = authRevision
    void Promise.resolve(core.currentUser())
      .then(user => { if (!disposed && user && authRevision === initialAuthRevision) currentUser.value = user })
      .catch(() => undefined)

    void initialize().finally(() => {
      void syncAuth()
      if (!inactive() && timer === undefined) {
        // 轮询降为 5s fallback：实时事件覆盖快速路径
        startPolling(5000)
      }
    })
  })
  onBeforeUnmount(() => {
    window.removeEventListener('resize', syncDriveViewport)
    disposed = true
    sharedState = undefined; resetMemberState()
    for (const event of ['delivery:changed', 'delivery:received', 'delivery:completed', 'delivery:open-picker', 'delivery:progress', 'delivery:queued']) EventsOff(event)
    document.removeEventListener('dragover', onMemberDrag)
    document.removeEventListener('dragend', onMemberDragEnd)
    ++retryGeneration
    stopPolling()
    if (permissionTimer !== undefined) window.clearInterval(permissionTimer)
    EventsOff('core-event')
    EventsOff('update:available')
    EventsOff('auth:expired')
    EventsOff('auth:user-updated')
    EventsOff('auth:restored')
    EventsOff('cloud:transfer-error')
    EventsOff('cloud:native-space-retained')
    document.removeEventListener('visibilitychange', handleVisibility)
    OnFileDropOff()
  })

  const activeTasks = computed(() =>
    snapshot.value.tasks.filter(t =>
      ['pending', 'accepted', 'running', 'queued', 'paused', 'waiting_network'].includes(t.status)))

  return {
    nativeRetainedNotices, openNativeRetained, dismissNativeRetained,
    memberDirectory, memberPickerOpen, memberFiles, memberDirectoryLoading, memberSending, memberError, memberHistory,
    memberHistoryLoading, memberDirection, memberInbox, memberSettings, memberPreferences, memberProgress, memberNotice, memberNotificationAllowed,
    memberNoticeText, memberBusy, firstMemberReceipt, pendingMemberCount,
    loadMemberDirectory, openMemberPicker, openCloudMemberPicker, chooseMemberFiles, sendMemberFiles, loadMemberHistory, refreshMemberInbox,
    loadMemberSettings, downloadMemberFile, acceptFirstMember, deferMemberFile, changeMemberRecord, retryMemberSend,
    cancelMemberSend, filterMemberHistory, searchMemberHistory,
    snapshot,
    loading,
    error,
    shuttingDown,
    stopped,
    logDirectory,
    droppedFiles,
    droppedDirs,
    dropSending,
    activeView,
    activeTasks,
    taskRetryStates,
    retryTask,
    controlTask,
    taskControlStates,
    currentUser,
    adminSection,
    permissionChecking,
    permissionError,
    recheckPermissions,
    driveSpaces,
    driveSpacesLoading,
    driveSpacesError,
    refreshDriveSpaces,
    selectDriveSpace,
    currentDriveDirectory,
    driveSidebarCollapsed,
    driveNavigationDrawer,
    driveFileLayout,
    toggleDriveSidebar,
    closeDriveSidebar,
    setDriveFileLayout,
    selectedDriveSpace,
    driveBatchOperation,
    driveDownloadPreparing,
    driveDownloadResult,
    runDriveBatchOperation,
    retryDriveBatchOperation,
    stopDriveBatchOperation,
    dismissDriveBatchOperation,
    dismissDriveDownloadResult,
    cloudDownloadBatch,
    sharedDriveAvailable,
    loggingIn,
    updateAvailable,
    login: async (username: string, password: string): Promise<boolean> => {
      if (disposed || loggingIn.value) return false
      const attempt = ++loginRevision
      const revision = ++authRevision
      loggingIn.value = true
      try {
        const user = await core.login(username, password)
        if (disposed || authRevision !== revision) return false
        currentUser.value = user
        clearError()
        return true
      } catch (value) {
        if (!disposed && authRevision === revision) setError('operation', value)
        return false
      } finally {
        if (!disposed && loginRevision === attempt) loggingIn.value = false
      }
    },
    logout: async () => {
      authRevision++
      loginRevision++
      loggingIn.value = false
      // 先撤去界面权限与旧数据；迟到的退出响应不能覆盖后来登录的账号。
      currentUser.value = { ...emptyUser }
      driveSpaces.value = []
      spaceRevision++
      try { await core.logout() } catch { /* 本地清除即可 */ }
    },
    openAdminConsole: async () => {
      try {
        await core.openAdminConsole()
      } catch (value) {
        error.value = errorMessage(value)
        errorSource = 'operation'
      }
    },
    clearError,
    refresh,
    sendDropped,
    cancelDrop,
    send: async (peerId: string) => {
      if (inactive()) return
      const paths = await core.selectFiles()
      if (paths && paths.length) {
        if (paths.length === 1) {
          await act('发送文件', () => core.send(peerId, paths[0]))
        } else {
          await act('发送文件', () => core.sendBatch(peerId, paths))
        }
      }
    },
    accept: (id: string) => act('接受传输', () => core.accept(id)),
    acceptAs: (id: string) => act('另存传输', () => core.acceptAs(id)),
    reject: (id: string) => act('拒绝传输', () => core.reject(id)),
    clearHistory: () => act('清除记录', core.clearHistory),
    deleteTask: (id: string) => act('删除记录', () => core.deleteTask(id)),
    cloudUpload: async (targetDir = '') => {
      if (inactive()) return
      try {
        const space = selectedDriveSpace.value
        await (space === 'personal' ? core.cloudUpload(targetDir) : core.cloudUploadInSpace(space, targetDir))
        clearError()
      } catch (value) {
        reportError('上传文件', value)
        if (!inactive()) setError('operation', value)
      }
    },
    cloudUploadFolder: async (targetDir = '') => {
      if (inactive()) return
      try {
        const space = selectedDriveSpace.value
        await (space === 'personal' ? core.cloudUploadFolder(targetDir) : core.cloudUploadFolderInSpace(space, targetDir))
        clearError()
      } catch (value) {
        reportError('上传文件夹', value)
        if (!inactive()) setError('operation', value)
      }
    },
    cloudDownload: (key: string, space = selectedDriveSpace.value) => act('下载文件', () => space === 'personal' ? core.cloudDownload(key) : core.cloudDownloadInSpace(space, key)),
    cloudDownloadAs: (key: string, space = selectedDriveSpace.value) => act('另存云端文件', () => space === 'personal' ? core.cloudDownloadAs(key) : core.cloudDownloadAsInSpace(space, key)),
    cloudDelete: (key: string, space = selectedDriveSpace.value) => act('删除文件', () => space === 'personal' ? core.cloudDelete(key) : core.cloudDeleteInSpace(space, key)),
    cloudShare: (key: string, hours: number) => core.cloudShare(key, hours),
    startDrive: () => act('启动 WebDAV', core.startDrive),
    stopDrive: () => act('停止 WebDAV', core.stopDrive),
    shutdown,
  }
}
