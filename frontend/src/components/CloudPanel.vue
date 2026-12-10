<script setup lang="ts">
import { presenceMotion, vContentMotion } from '../directives/contentMotion'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { CloudFile, CloudPreview as CloudPreviewData, ShareLink, VersionEntry, AuthUser, Space, SpaceSelector, CloudTransferBatch, DriveBatchOperation } from '../types/core'
import CollaborationMembersDialog from './CollaborationMembersDialog.vue'
import DriveMenu from './DriveMenu.vue'
import DriveBatchResults from './DriveBatchResults.vue'
import DrivePagination from './DrivePagination.vue'
import FileMemberEditor from './FileMemberEditor.vue'
import { spaceSelector, spaceTypeLabel } from '../types/core'
import CloudPreviewView from './CloudPreview.vue'
import RecyclePanel from './RecyclePanel.vue'
import { breadcrumbsFor, relativeDir } from '../utils/driveFolder'
import type { DriveSortDir, DriveSortKey } from '../utils/driveFolder'
import { useDriveDirectoryPages, useNativeWorkspace } from '../composables/useEasyShare'
import { core } from '../services/core'
import { EventsOn } from '../../wailsjs/runtime/runtime'


const props = defineProps<{ enabled: boolean; user?: AuthUser; spaces?: Space[]; selectedSpace?: SpaceSelector; spacesLoading?: boolean; spacesError?: string; sidebarCollapsed?: boolean; fileLayout?: 'list' | 'grid'; batchOperation?: DriveBatchOperation | null; downloadResult?: CloudTransferBatch | null; downloadPreparing?: boolean }>()
const emit = defineEmits<{ upload: [targetDir: string]; uploadFolder: [targetDir: string]; download: [key: string]; downloadBatch: [keys: string[]]; downloadAs: [key: string]; delete: [key: string, subCount?: number, subDirCount?: number, source?: CloudFile]; batchDelete: [files: CloudFile[]]; batchMove: [files: CloudFile[], targetDir: string]; batchStop: []; batchRetry: []; batchDismiss: []; downloadDismiss: []; share: [key: string]; memberSend: [file: CloudFile]; directoryChange: [path: string]; refreshSpaces: []; toggleSidebar: []; layoutChange: [layout: 'list' | 'grid'] }>()
const fileLayout = computed(() => props.fileLayout ?? 'list')
const searchInput = ref<HTMLInputElement | null>(null)
const navigationToggle = ref<HTMLButtonElement | null>(null)
const searchShortcut = /Mac/.test(navigator.platform) ? '⌘ K' : 'Ctrl K'

const selectedSpace = computed(() => props.selectedSpace ?? 'personal')
const activeSpace = computed(() => props.spaces?.find(space => spaceSelector(space) === selectedSpace.value))
const spaceAccessible = computed(() => props.enabled && (props.spaces === undefined || !!activeSpace.value?.permission && activeSpace.value.status === '0'))
const personalSelected = computed(() => selectedSpace.value === 'personal')
const spaceTitle = computed(() => activeSpace.value?.spaceType === 'personal' ? '我的草稿'
  : activeSpace.value?.spaceType === 'shared' && activeSpace.value.spaceName === '共享空间' ? '公司资料' : activeSpace.value?.spaceName || '协同网盘')
const spaceCaption = computed(() => activeSpace.value ? spaceTypeLabel(activeSpace.value.spaceType) : '文件工作区')
const canWrite = computed(() => spaceAccessible.value && (!activeSpace.value || activeSpace.value.quotaBytes !== 0 && ['owner', 'manage', 'write'].includes(activeSpace.value.permission ?? '')))
const canManageSpace = computed(() => !!activeSpace.value && ['department', 'team'].includes(activeSpace.value.spaceType) && activeSpace.value.permission === 'manage')
const managingSpace = ref<Space | null>(null)
const fileMembersOpen = ref(false)
const fileMembersBusy = ref(false)
let spaceGeneration = 0
const currentSpaceRequest = (generation: number) => !disposed && generation === spaceGeneration
const roleRank = (file: CloudFile) => personalSelected.value ? 4 : ({ manage: 4, edit: 3, download: 2, read: 1 }[file.effectiveRole ?? 'read'] ?? 0)
const canDownload = (file: CloudFile) => spaceAccessible.value && roleRank(file) >= 2
const canEdit = (file: CloudFile) => canWrite.value && roleRank(file) >= 3
const canDelete = (file: CloudFile) => canWrite.value && roleRank(file) >= 4
const roleLabel = (file: CloudFile) => ({ manage: '可管理', edit: '可编辑', download: '可查看下载', read: '仅可查看' }[file.effectiveRole ?? (personalSelected.value ? 'manage' : 'read')])
// 个人别名保留旧 API 兼容；协同空间每一个动作都显式传递空间身份。
const spaceApi = {
  rename: (key: string, name: string) => personalSelected.value ? core.cloudRename(key, name) : core.cloudRenameInSpace(selectedSpace.value, key, name),
  mkdir: (dir: string, name: string) => personalSelected.value ? core.cloudMkdir(dir, name) : core.cloudMkdirInSpace(selectedSpace.value, dir, name),
  star: (key: string, starred: boolean) => personalSelected.value ? core.cloudStar(key, starred) : core.cloudStarInSpace(selectedSpace.value, key, starred),
  stars: () => personalSelected.value ? core.cloudStars() : core.cloudStarsInSpace(selectedSpace.value),
  touch: (key: string) => personalSelected.value ? core.cloudTouch(key) : core.cloudTouchInSpace(selectedSpace.value, key),
  preview: (key: string) => personalSelected.value ? core.cloudPreview(key) : core.cloudPreviewInSpace(selectedSpace.value, key),
  versions: (key: string) => personalSelected.value ? core.cloudVersions(key) : core.cloudVersionsInSpace(selectedSpace.value, key),
  restoreVersion: (key: string, version: number) => personalSelected.value ? core.cloudRestoreVersion(key, version) : core.cloudRestoreVersionInSpace(selectedSpace.value, key, version),
}

let disposed = false
let previewRequest = 0
let versionsRequest = 0
let sharesRequest = 0
let usageRequest = 0
const shareUrl = ref('')
const shareExpires = ref('')
const shareId = ref('')
const shareKey = ref('')
const previewOpen = ref(false)
const previewLoading = ref(false)
const previewError = ref('')
const previewData = ref<CloudPreviewData | null>(null)
// 回收站视图开关（P1）：打开时以覆盖层展示回收站面板
const recycleOpen = ref(false)
// 空间用量（对标 WPS 的侧栏常驻用量条）：网盘页直接可见「还剩多少」，
// 不必跳去设置页。0/-1 分别表示未分配与不限，展示时分别处理。
const spaceUsage = ref<{ usedBytes: number; quotaBytes: number } | null>(null)

const loadSpaceUsage = async () => {
  const request = ++usageRequest
  try {
    const spaces = await core.mySpaces()
    if (disposed || request !== usageRequest) return
    const personal = spaces.find((s) => spaceSelector(s) === selectedSpace.value)
    if (personal) {
      spaceUsage.value = { usedBytes: personal.usedBytes, quotaBytes: personal.quotaBytes }
    }
  } catch {
    if (!disposed && request === usageRequest) spaceUsage.value = null
  }
}

// 用量占比（0–100）；未分配或不限返回 null（不画进度条）
const usagePercent = computed(() => {
  const usage = spaceUsage.value
  if (!usage || usage.quotaBytes <= 0) return null
  return Math.min(100, Math.round(usage.usedBytes / usage.quotaBytes * 100))
})

// 用量文案：对标 WPS 的「86.87G / 3.92T」形态
const usageLabel = computed(() => {
  const usage = spaceUsage.value
  if (!usage) return ''
  if (usage.quotaBytes === -1) return `已用 ${formatSize(usage.usedBytes)} / 不限`
  if (usage.quotaBytes === 0) return '尚未分配容量'
  return `已用 ${formatSize(usage.usedBytes)} / ${formatSize(usage.quotaBytes)}`
})

const openNativeFolder = async () => {
  const generation = spaceGeneration, space = selectedSpace.value
  try { await core.cloudOpenNativeWorkspace(space) }
  catch (error) { if (currentSpaceRequest(generation)) showNotice(error instanceof Error ? error.message : '原生工作区暂时无法打开') }
}

// 目录导航状态：currentPath 为相对根的目录（'' = 根）；搜索跨当前目录全部后代
const currentPath = ref('')
const directoryHistory = ref([''])
const directoryCursor = ref(0)
const canGoBack = computed(() => directoryCursor.value > 0)
const canGoForward = computed(() => directoryCursor.value < directoryHistory.value.length - 1)
const searchQuery = ref('')
const onlyRecent = ref(false)
const onlyStarred = ref(false)
const starredKeys = ref<Set<string>>(new Set())
const sortKey = ref<DriveSortKey>('lastModified')
const sortDir = ref<DriveSortDir>('desc')

const directoryIdentity = computed(() => `${props.user?.userId ?? ''}:${activeSpace.value?.permission ?? ''}`)
const nativeWorkspace = useNativeWorkspace(computed(() => props.enabled ? {
  identity: `${directoryIdentity.value}:${activeSpace.value?.status ?? ''}`, space: selectedSpace.value,
} : null))
const nativeInfo = nativeWorkspace.info
const directoryPager = useDriveDirectoryPages(computed(() => spaceAccessible.value ? {
  identity: directoryIdentity.value, space: selectedSpace.value,
  query: { directory: currentPath.value, query: searchQuery.value, sort: sortKey.value, direction: sortDir.value,
    filter: onlyStarred.value ? 'starred' as const : onlyRecent.value ? 'recent' as const : 'all' as const,
    kind: 'all' as const, cursor: '', limit: 100 },
} : null))
const { files, loading, error: filesError } = directoryPager
// 服务端已完成全局筛选和排序；客户端不把当前页重新排序或当成完整空间。
const view = computed(() => ({
  breadcrumbs: breadcrumbsFor(currentPath.value), searching: searchQuery.value.trim().length > 0,
  folders: files.value.filter(file => file.key.endsWith('/')).map(file => ({ name: file.name, path: file.key.replace(/\/+$/, '') })),
  files: files.value.filter(file => !file.key.endsWith('/')),
}))
const loadFiles = () => directoryPager.refresh()
watch(() => directoryPager.page.value?.starredPaths, paths => { starredKeys.value = new Set(paths ?? []) })

const formatSize = (value: number) => value < 1024
  ? `${value} B`
  : value < 1048576
    ? `${(value / 1024).toFixed(1)} KB`
    : value < 1073741824
      ? `${(value / 1048576).toFixed(1)} MB`
      : `${(value / 1073741824).toFixed(1)} GB`


const formatDate = (value: string) => {
  if (!value) return ''
  const d = new Date(value)
  return `${d.getMonth() + 1}/${d.getDate()} ${d.getHours().toString().padStart(2, '0')}:${d.getMinutes().toString().padStart(2, '0')}`
}

/**
 * 文件类型 → 图标配色档位（对标 WPS 列表的彩色类型图标）。
 *
 * 纯视觉分组，不参与预览/下载判断（那些仍走 previewKind）；
 * 认不出的扩展名一律回落 generic，绝不影响行为。
 * 配色在 style.css 的 .cloud-icon.ftype-* 里，按 WPS 语义色取第 6 阶。
 */
const fileKind = (name: string) => {
  const dot = name.lastIndexOf('.')
  const ext = dot > 0 ? name.slice(dot + 1).toLowerCase() : ''
  if (/^(docx?|rtf|odt|pages)$/.test(ext)) return 'doc'
  if (/^(xlsx?|csv|ods|numbers)$/.test(ext)) return 'xls'
  if (/^(pptx?|odp|key)$/.test(ext)) return 'ppt'
  if (ext === 'pdf') return 'pdf'
  if (/^(png|jpe?g|gif|webp|bmp|svg|ico|heic)$/.test(ext)) return 'img'
  if (/^(zip|rar|7z|tar|gz|bz2|xz)$/.test(ext)) return 'zip'
  if (/^(mp3|wav|flac|aac|m4a|ogg)$/.test(ext)) return 'audio'
  if (/^(mp4|mov|mkv|avi|webm|wmv)$/.test(ext)) return 'video'
  if (/^(md|txt|json|ya?ml|xml|html?|css|js|ts|jsx|tsx|go|py|java|sql|sh|log)$/.test(ext)) return 'code'
  return 'generic'
}

// 类型档位 → 中文名（详情面板「类型」一行）
const FILE_KIND_LABEL: Record<string, string> = {
  doc: 'Word 文档', xls: 'Excel 表格', ppt: '演示文稿', pdf: 'PDF 文档',
  img: '图片', zip: '压缩包', audio: '音频', video: '视频',
  code: '文本 / 代码', generic: '文件',
}
const fileTypeLabel = (name: string) => FILE_KIND_LABEL[fileKind(name)] ?? '文件'

/** 详情面板用的完整时间（列表里为了紧凑只显示 M/D HH:mm） */
const formatDateTime = (value?: string) => {
  if (!value) return ''
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return ''
  const p = (n: number) => n.toString().padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

// ─── 详情面板（对标 WPS 右侧「研发资料存放」属性卡 / 钉钉右侧详情）───
// 点行展开、再点同一行收起；关闭按钮直接收起。默认不占位，列表保持满宽。
const selectedFile = ref<CloudFile | null>(null)
const detailOpen = computed(() => selectedFile.value !== null)
// 模板里 v-if 已保证非空；这个 computed 只是把「可能为 null」从模板里赶走，
// 避免每个属性访问都写可选链。
const detail = computed(() => selectedFile.value as CloudFile)
const selectFile = (file: CloudFile) => {
  selectedFile.value = selectedFile.value?.key === file.key ? null : file
}
const closeDetail = () => { selectedFile.value = null }

// ─── 重命名（详情面板内联编辑）───
// 只改同目录末段名，跨目录移动不在这里做（Go 侧 CloudRename 会拒绝路径分隔符）。
const renaming = ref(false)
const renameDraft = ref('')
const renameBusy = ref(false)
const renameError = ref('')
const renameInput = ref<HTMLInputElement | null>(null)

const startRename = () => {
  if (!selectedFile.value || !canEdit(selectedFile.value)) return
  renameDraft.value = selectedFile.value.name
  renameError.value = ''
  renaming.value = true
  // 聚焦并预选主文件名（不含扩展名）：改「叫什么」时通常不想连后缀一起删
  void nextTick(() => {
    const el = renameInput.value
    if (!el) return
    el.focus()
    const dot = renameDraft.value.lastIndexOf('.')
    el.setSelectionRange(0, dot > 0 ? dot : renameDraft.value.length)
  })
}

const cancelRename = () => {
  renaming.value = false
  renameError.value = ''
}

const commitRename = async () => {
  const current = selectedFile.value
  if (!current || renameBusy.value || !canEdit(current)) return
  const generation = spaceGeneration
  const next = renameDraft.value.trim()
  // 没改动或清空 → 当作取消，不打扰服务端
  if (!next || next === current.name) {
    cancelRename()
    return
  }
  renameBusy.value = true
  try {
    await spaceApi.rename(current.key, next)
    if (!currentSpaceRequest(generation)) return
    await loadFiles()
    if (!currentSpaceRequest(generation)) return
    // 路径变了，旧的 key 已失效：按新名字重新定位选中项
    selectedFile.value = files.value.find(f => f.name === next) ?? null
    renaming.value = false
  } catch (e) {
    if (currentSpaceRequest(generation)) renameError.value = e instanceof Error ? e.message : String(e)
  } finally {
    if (currentSpaceRequest(generation)) renameBusy.value = false
  }
}

// ─── 移动（详情面板 → 目录选择浮层）───
// 目录清单从扁平文件列表推导：/objects 不返回目录实体，但每条 key 的
// 前几段就是目录，顺路把中间层级补齐即可，不必再加一个「列目录」接口。
const moveOpen = ref(false)
const moveTarget = ref('')

const movePager = useDriveDirectoryPages(computed(() => moveOpen.value && spaceAccessible.value ? {
  identity: directoryIdentity.value, space: selectedSpace.value,
  query: { directory: moveTarget.value, query: '', sort: 'name' as const, direction: 'asc' as const,
    filter: 'all' as const, kind: 'directories' as const, cursor: '', limit: 100 },
} : null))
const moveFolders = computed(() => movePager.files.value.map(file => ({ name: file.name, path: file.key.replace(/\/+$/, '') })))
const moveParent = () => { const slash = moveTarget.value.lastIndexOf('/'); moveTarget.value = slash < 0 ? '' : moveTarget.value.slice(0, slash) }

// 文件所在目录：从 key 推导，而不是用当前浏览路径。
// 搜索结果里的文件可能在子目录，用面包屑会把「位置」指错，
// 移动时判断「是否原地不动」也会跟着错。
const detailDir = computed(() => {
  const key = selectedFile.value?.key ?? ''
  const cut = key.lastIndexOf('/')
  return cut >= 0 ? key.slice(0, cut) : ''
})

const openMove = () => {
  moveTarget.value = ''
  moveMode.value = 'single'
  moveOpen.value = true
}

// ─── 新建文件夹（名称输入浮层）───
// 目录在服务端是「键以 / 结尾的 0 字节标记对象」：建完列表立即可见，
// 点进去能继续上传。重复创建同名幂等成功，与本地文件系统行为对齐。
const mkdirOpen = ref(false)
const mkdirName = ref('')
const mkdirBusy = ref(false)
const mkdirInput = ref<HTMLInputElement | null>(null)

const openMkdir = () => {
  if (!canWrite.value) return
  mkdirName.value = ''
  mkdirOpen.value = true
  // 打开即聚焦输入框：这个对话框的唯一目的就是打字，少一次点击
  void nextTick(() => mkdirInput.value?.focus())
}

const commitMkdir = async () => {
  if (mkdirBusy.value || !canWrite.value) return
  const generation = spaceGeneration
  const name = mkdirName.value.trim()
  if (!name) {
    showNotice('文件夹名不能为空')
    return
  }
  mkdirBusy.value = true
  try {
    await spaceApi.mkdir(currentPath.value, name)
    if (!currentSpaceRequest(generation)) return
    mkdirOpen.value = false
    await loadFiles()
  } catch (err) {
    // 服务端拒掉的路径（分隔符 / .. 等）原样透出，用户知道该怎么改
    if (currentSpaceRequest(generation)) showNotice(err instanceof Error ? err.message : '新建文件夹失败')
  } finally {
    if (currentSpaceRequest(generation)) mkdirBusy.value = false
  }
}

// 当前页不包含完整子树，删除确认不能用本页条目推断「空文件夹」或子项数量。
const requestDeleteFolder = (folder: { path: string }) => {
  const prefix = `${folder.path}/`
  if (batchBusy.value) return
  const directory = files.value.find(file => file.key === prefix)
  if (!directory) { showNotice('无法确认文件夹信息，请刷新后重新选择'); return }
  if (!/^[1-9]\d*$/.test(String(directory.fileId))) { showNotice('请进入文件夹处理其中的文件'); return }
  if (!canDelete(directory)) { showNotice('没有管理此文件夹的权限'); return }
  emit('delete', prefix, undefined, undefined, { ...directory })
}

const requestDeleteFile = (file: CloudFile) => {
  if (canDelete(file) && !batchBusy.value) emit('delete', file.key, undefined, undefined, { ...file })
}

// ─── 批量选择 ───
// 只对文件生效：目录的移动/删除后端仍是单路径操作，递归搬子树的事务边界
// 没解决之前，不给用户一个「看起来能用、实际会留半截状态」的入口。
const checkedKeys = ref<Set<string>>(new Set())
const checkedCount = computed(() => checkedKeys.value.size)
const checkedHas = (key: string) => checkedKeys.value.has(key)

const toggleCheck = (key: string) => {
  const next = new Set(checkedKeys.value)
  if (next.has(key)) next.delete(key)
  else next.add(key)
  checkedKeys.value = next
}
const clearChecked = () => { checkedKeys.value = new Set() }

// 换目录就作废勾选：否则「已选 3 项」里可能混着看不见的文件，
// 后续批量操作会作用到用户当前根本看不到的对象上。
const allFileKeys = computed(() => displayedFiles.value.map(f => f.key))
const allChecked = computed(() =>
  allFileKeys.value.length > 0 && allFileKeys.value.every(k => checkedKeys.value.has(k)))
const toggleCheckAll = () => {
  checkedKeys.value = allChecked.value ? new Set() : new Set(allFileKeys.value)
}

// 批量移动复用同一个目录选择浮层，用 moveMode 区分单条/多条
const moveMode = ref<'single' | 'batch'>('single')
const openBatchMove = () => {
  if (!checkedCount.value) return
  moveTarget.value = ''
  moveMode.value = 'batch'
  moveOpen.value = true
}

const batchConfirmOpen = ref(false)
const batchBusy = computed(() => props.batchOperation?.running === true)
const batchProgress = computed(() => props.batchOperation?.running
  ? `${props.batchOperation.succeededCount + props.batchOperation.failedCount + props.batchOperation.stoppedCount}/${props.batchOperation.items.length}` : '')

// 批量操作里单条失败不会中断整批，但结果必须让用户看见——
// 否则「点了删除、列表里还剩两个」会被当成 bug。
const notice = ref('')
let noticeTimer: number | undefined
const showNotice = (message: string) => {
  if (disposed) return
  notice.value = message
  window.clearTimeout(noticeTimer)
  noticeTimer = window.setTimeout(() => { notice.value = '' }, 4000)
}

const doBatchDelete = () => {
  const keys = [...checkedKeys.value]
  if (!keys.length || batchBusy.value || !canBatchDelete.value) return
  batchConfirmOpen.value = false
  // 选择快照交给集中状态；结果与重试不再依赖后续列表或勾选的变化。
  emit('batchDelete', files.value.filter(file => checkedKeys.value.has(file.key)).map(file => ({ ...file })))
  clearChecked()
  selectedFile.value = null
}

// ─── 星标 ───
// 星标挂在「用户 × 路径」上（控制面 es_file_mark），不跟 fileId 走：
// 同名文件删掉重建会换 fileId，但用户认知里星标的还是那个位置。
const starBusy = ref<Set<string>>(new Set())

const isStarred = (key: string) => starredKeys.value.has(key)

const toggleStar = async (file: CloudFile) => {
  if (!spaceAccessible.value || starBusy.value.has(file.key)) return
  const generation = spaceGeneration
  starBusy.value = new Set([...starBusy.value, file.key])
  const next = !isStarred(file.key)
  // 先改本地再发请求：星星是即时反馈，等一个往返会让点击显得迟钝
  const optimistic = new Set(starredKeys.value)
  if (next) optimistic.add(file.key)
  else optimistic.delete(file.key)
  starredKeys.value = optimistic
  try {
    await spaceApi.star(file.key, next)
    if (currentSpaceRequest(generation) && onlyStarred.value) await loadFiles()
  } catch {
    if (!currentSpaceRequest(generation)) return
    // 写失败就回滚，不能让界面停在一个没存下来的状态
    const rollback = new Set(starredKeys.value)
    if (next) rollback.delete(file.key)
    else rollback.add(file.key)
    starredKeys.value = rollback
    showNotice('星标保存失败，请稍后重试')
  } finally {
    if (currentSpaceRequest(generation)) { const next = new Set(starBusy.value); next.delete(file.key); starBusy.value = next }
  }
}

// 「只看星标」时文件夹一并隐藏：文件夹没有星标概念，留着会让筛选结果自相矛盾
const displayedFiles = computed(() => view.value.files)
const displayedFolders = computed(() => (onlyStarred.value || onlyRecent.value ? [] : view.value.folders))
const visibleCount = computed(() => displayedFolders.value.length + displayedFiles.value.length)
const visibleSize = computed(() => displayedFiles.value.reduce((total, file) => total + file.size, 0))
// 筛选和搜索后的隐藏对象必须退出选择；换布局仍保留同一批可见文件。
watch([currentPath, searchQuery, onlyRecent, onlyStarred], clearChecked)
watch(displayedFiles, list => {
  const keys = new Set(list.map(file => file.key))
  checkedKeys.value = new Set([...checkedKeys.value].filter(key => keys.has(key)))
  if (selectedFile.value) selectedFile.value = list.find(file => file.key === selectedFile.value?.key) ?? null
})
const setFileFilter = (filter: 'all' | 'recent' | 'starred') => {
  // 空间级快捷入口明确落在根目录，上传目标不会暗中指向之前浏览的子目录。
  if (filter !== 'all') enterFolder('')
  onlyStarred.value = filter === 'starred'
  onlyRecent.value = filter === 'recent'
  clearChecked(); closeDetail(); searchQuery.value = ''
}
const canBatchEdit = computed(() => [...checkedKeys.value].every(key => { const file = files.value.find(file => file.key === key); return !!file && canEdit(file) }))
const canBatchDelete = computed(() => [...checkedKeys.value].every(key => { const file = files.value.find(file => file.key === key); return !!file && canDelete(file) }))
const canBatchDownload = computed(() => checkedCount.value > 0 && [...checkedKeys.value].every(key => { const file = files.value.find(file => file.key === key); return !!file && canDownload(file) }))
const downloadChecked = () => { if (canBatchDownload.value && !props.downloadPreparing) emit('downloadBatch', [...checkedKeys.value]) }
const downloadFolder = (folderPath: string) => { if (spaceAccessible.value && !props.downloadPreparing) { closeCtxMenu(); emit('downloadBatch', [`${folderPath}/`]) } }

// 最近访问埋点：失败静默，记录「最近」不该阻断用户正在做的事
const touchRecent = (key: string) => { void spaceApi.touch(key) }

// ─── 打开文件（双击 / Enter）───
// 可预览的直接开预览；其余类型不做隐式下载——下载会弹保存对话框，
// 误触的代价比「没反应」高，所以改成明确告知。
const openFile = (file: CloudFile) => {
  // 双击前浏览器会先触发两次 click，而 selectFile 是「同 key 反选」——
  // 第二次点击已经把它取消了，这里纠回选中态，否则打开后详情面板会莫名收起。
  selectedFile.value = file
  if (!canDownload(file)) { showNotice('当前权限仅可查看文档信息，可在知识库阅读已入库的内容'); return }
  touchRecent(file.key)
  if (file.previewKind !== 'unsupported') {
    openPreview(file)
    return
  }
  showNotice('该类型暂不支持预览，请先下载')
}

// ─── 右键菜单 ───
// Web 应用的操作靠悬停浮出的按钮，桌面用户的第一反应却是右键。
// 菜单里的动作与行尾按钮同源，只是入口不同。
const ctxMenu = ref<{ x: number; y: number; file: CloudFile } | null>(null)
const folderMenu = ref<{ x: number; y: number; folder: { path: string; name: string } } | null>(null)
let menuTrigger: HTMLElement | null = null

const openCtxMenu = (event: MouseEvent, file: CloudFile) => {
  event.preventDefault()
  event.stopPropagation()
  folderMenu.value = null
  menuTrigger = event.currentTarget instanceof HTMLElement ? event.currentTarget : null
  // 右键即选中：菜单里的操作都针对「我刚点的那一个」
  selectedFile.value = file
  // 贴边翻转，避免菜单被窗口边缘裁掉
  const width = 184
  const height = nativeInfo.value?.canCache ? 332 : 268
  ctxMenu.value = {
    x: Math.min(event.clientX, window.innerWidth - width - 8),
    y: Math.min(event.clientY, window.innerHeight - height - 8),
    file,
  }
}
const closeCtxMenu = () => { ctxMenu.value = null; folderMenu.value = null }
const openFileMenu = async (event: MouseEvent, file: CloudFile) => {
  const trigger = event.currentTarget as HTMLElement
  const target = (event.currentTarget as HTMLElement).getBoundingClientRect()
  openCtxMenu({ clientX: target.right - 180, clientY: target.bottom + 4, preventDefault() {}, stopPropagation() {} } as MouseEvent, file)
  menuTrigger = trigger
  await nextTick(); document.querySelector<HTMLButtonElement>('.ctx-menu button')?.focus()
}
const openFolderMenu = async (event: MouseEvent, folder: { path: string; name: string }) => {
  event.preventDefault(); event.stopPropagation(); ctxMenu.value = null
  menuTrigger = event.currentTarget as HTMLElement
  const rect = menuTrigger.getBoundingClientRect()
  folderMenu.value = { x: Math.min(rect.right - 180, window.innerWidth - 192), y: Math.min(rect.bottom + 4, window.innerHeight - 144), folder }
  await nextTick(); document.querySelector<HTMLButtonElement>('.ctx-menu button')?.focus()
}
const menuKey = (event: KeyboardEvent) => {
  if (event.key === 'Tab') { closeCtxMenu(); menuTrigger?.focus(); return }
  if (!['ArrowDown', 'ArrowUp', 'Home', 'End', 'Escape'].includes(event.key)) return
  event.preventDefault(); event.stopPropagation()
  if (event.key === 'Escape') { closeCtxMenu(); menuTrigger?.focus(); return }
  const buttons = Array.from((event.currentTarget as HTMLElement).querySelectorAll<HTMLButtonElement>('button:not(:disabled)'))
  const index = buttons.indexOf(document.activeElement as HTMLButtonElement)
  const next = event.key === 'Home' ? 0 : event.key === 'End' ? buttons.length - 1 : (index + (event.key === 'ArrowDown' ? 1 : -1) + buttons.length) % buttons.length
  buttons[next]?.focus()
}
// 菜单动作统一从「当前右键对象」取，避免模板里到处写非空断言
const runCtx = (action: (file: CloudFile) => void) => {
  const file = ctxMenu.value?.file
  closeCtxMenu()
  if (file) action(file)
}

const knowledgeBusy = ref(false)
// 个人文件同样显式入库；只接受Go下发的字符串身份，不把已舍入数字转回字符串。
const processKnowledge = async (file: CloudFile) => {
  if (knowledgeBusy.value || !canDownload(file) || typeof file.fileId !== 'string' || typeof file.versionId !== 'string') return
  const generation = spaceGeneration
  knowledgeBusy.value = true
  try {
    await core.knowledgeProcessDriveFile(file.fileId, file.versionId)
    if (!currentSpaceRequest(generation)) return
    showNotice('已提交加入知识库，可在「知识 → 文档」查看处理进度')
  } catch (e) { if (currentSpaceRequest(generation)) showNotice(e instanceof Error ? e.message : String(e)) }
  finally { if (currentSpaceRequest(generation)) knowledgeBusy.value = false }
}
const ctxKnowledge = () => runCtx(file => { void processKnowledge(file) })

const ctxPreview = () => runCtx(file => openFile(file))
// 下载走应用内任务：默认落接收目录，进度出现在「活动」；另存为只换落点。
const requestDownload = (key: string) => {
  const file = files.value.find(file => file.key === key)
  if (!file || !canDownload(file)) return
  emit('download', key)
  showNotice('正在准备下载，可在「活动」中查看进度')
}
const ctxDownload = () => runCtx(file => requestDownload(file.key))
const ctxDownloadAs = () => runCtx(file => emit('downloadAs', file.key))
const ctxShare = () => runCtx(file => { void requestShare(file.key) })
const ctxMemberSend = () => runCtx(file => emit('memberSend', file))
const ctxStar = () => runCtx(file => { void toggleStar(file) })
const ctxRename = () => runCtx(() => startRename())
const ctxMove = () => runCtx(() => {
  moveMode.value = 'single'
  moveTarget.value = ''
  moveOpen.value = true
})
const ctxDelete = () => runCtx(file => requestDeleteFile(file))

// ─── 本地保留（占位符专属）───
// 对标 WPS / 钉盘的桌面标配：「始终保留在这台电脑上」与「释放空间」
// （WPS 取证 §3.5 的 freeUpPlaceholder 同族动作）。两项只在占位符目录挂载时出现——
// 没挂载就没有「本地副本」这个概念，藏起来比点了报错好。
// 「释放空间」只退回空壳，云上的文件不受影响，重新点开会自动拉回来。
const runPlaceholderOp = async (
  label: string,
  op: (key: string) => Promise<void>,
  key: string,
) => {
  const generation = spaceGeneration
  try {
    await op(key)
    if (currentSpaceRequest(generation)) showNotice(`${label}：已对「${key.split('/').pop() || key}」生效`)
  } catch (err) {
    if (currentSpaceRequest(generation)) showNotice(err instanceof Error ? err.message : `${label}失败`)
  }
}
const ctxKeepOnDevice = () =>
  runCtx(file => { const space = selectedSpace.value; void runPlaceholderOp('始终保留在这台电脑上', key => core.cloudKeepOnDeviceInSpace(space, key), file.key) })
const ctxFreeUpSpace = () =>
  runCtx(file => { const space = selectedSpace.value; void runPlaceholderOp('释放空间', key => core.cloudFreeUpSpaceInSpace(space, key), file.key) })

// ─── 键盘导航 ───
// 只遍历文件：文件夹没有详情面板，选中它没有可展示的内容。
const selectByOffset = (delta: number) => {
  const list = displayedFiles.value
  if (!list.length) return
  const current = list.findIndex(f => f.key === selectedFile.value?.key)
  const next = current < 0 ? delta > 0 ? 0 : list.length - 1 : Math.min(list.length - 1, Math.max(0, current + delta))
  selectedFile.value = list[next]
  void nextTick(() => {
    const row = document.querySelector('.cloud-row.on, .cloud-file-tile.on')
    row?.scrollIntoView({ block: 'nearest' })
    row?.querySelector<HTMLButtonElement>('.file-name-button')?.focus({ preventScroll: true })
  })
}

const onGlobalKeydown = (event: KeyboardEvent) => {
  if (event.defaultPrevented) return
  const target = event.target as HTMLElement | null
  if (document.querySelector('dialog[open]') || target?.closest('[role="dialog"], [focusgroup~="menu"]') || fileMembersBusy.value || fileMembersOpen.value) return
  // 搜索快捷键也能从文件按钮进入，但模态表单与菜单仍拥有自己的键盘。
  if (!moveOpen.value && !batchConfirmOpen.value && !previewOpen.value && !recycleOpen.value && !mkdirOpen.value
    && (event.ctrlKey || event.metaKey) && ['f', 'k'].includes(event.key.toLowerCase())) {
    event.preventDefault(); searchInput.value?.focus(); searchInput.value?.select(); return
  }
  // 输入框 / 可编辑区内的按键不归列表管
  if (target && (/^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName) || target.isContentEditable)) return
  // 有浮层时让浮层优先
  if (moveOpen.value || batchConfirmOpen.value || previewOpen.value || recycleOpen.value || mkdirOpen.value) return

  // 右键菜单打开时只接 Esc：此时方向键属于菜单，不该同时把列表选中项挪走
  if (ctxMenu.value || folderMenu.value) {
    if (event.key === 'Escape') {
      event.preventDefault()
      closeCtxMenu()
    }
    return
  }

  if (event.altKey && ['ArrowLeft', 'ArrowRight', 'ArrowUp'].includes(event.key)) {
    event.preventDefault()
    if (event.key === 'ArrowUp') goParent()
    else goDirectoryHistory(event.key === 'ArrowLeft' ? -1 : 1)
    return
  }
  if ((event.ctrlKey || event.metaKey) && event.shiftKey && event.key.toLowerCase() === 'n') {
    event.preventDefault(); openMkdir(); return
  }

  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'a') {
    event.preventDefault()
    toggleCheckAll()
    return
  }

  // 普通工具按钮的 Enter / 方向键属于按钮本身，不能打开先前选中的文件。
  if (target?.closest('button, a') && !target.closest('.file-name-button')) return

  let rowStep = 1
  if (fileLayout.value === 'grid') {
    const grid = document.querySelector('.cloud-file-grid')
    if (grid) rowStep = getComputedStyle(grid).gridTemplateColumns.split(' ').filter(Boolean).length || 1
  }

  switch (event.key) {
    case 'ArrowDown':
      event.preventDefault()
      selectByOffset(rowStep)
      break
    case 'ArrowUp':
      event.preventDefault()
      selectByOffset(-rowStep)
      break
    case 'ArrowRight':
    case 'ArrowLeft':
      if (fileLayout.value !== 'grid') return
      event.preventDefault(); selectByOffset(event.key === 'ArrowRight' ? 1 : -1)
      break
    case 'Enter': {
      const file = selectedFile.value
      if (!file) return
      event.preventDefault()
      openFile(file)
      break
    }
    case 'F2':
      if (!selectedFile.value) return
      event.preventDefault()
      startRename()
      break
    case 'Delete': {
      const file = selectedFile.value
      if (!file || !canDelete(file)) return
      event.preventDefault()
      requestDeleteFile(file)
      break
    }
    case 'Escape':
      closeCtxMenu()
      closeDetail()
      break
    default:
      break
  }
}

const commitMove = () => {
  if (batchBusy.value || movePager.loading.value || movePager.error.value) return
  const keys = moveMode.value === 'batch'
    ? [...checkedKeys.value]
    : (selectedFile.value ? [selectedFile.value.key] : [])
  if (!keys.length) return
  if (!keys.every(key => { const file = files.value.find(file => file.key === key); return !!file && canEdit(file) })) return
  // 单条时「目标 = 源目录」直接收场；批量下各文件源目录不同，这个判断不成立
  if (moveMode.value === 'single' && moveTarget.value === detailDir.value) {
    moveOpen.value = false
    return
  }
  const selected = new Set(keys)
  emit('batchMove', files.value.filter(file => selected.has(file.key)).map(file => ({ ...file })), moveTarget.value)
  moveOpen.value = false
  selectedFile.value = null
  clearChecked()
}
// 切目录 / 刷新后原选中项可能已不在当前列表里，避免面板挂着过期对象
watch([() => currentPath.value, files], () => {
  if (!selectedFile.value) return
  const still = files.value.some(f => f.key === selectedFile.value!.key)
  if (!still) selectedFile.value = null
})


const requestShare = async (key: string) => {
  if (!personalSelected.value) return
  const generation = spaceGeneration
  try {
    // 走长效分享（落库、可撤销），不是 10 分钟的预签名地址——
    // 后者发出去就收不回，只适合「马上下一份」的场景
    const link = await core.cloudShareLink(key, 24 * 7)
    if (!currentSpaceRequest(generation)) return
    shareUrl.value = link.url
    shareExpires.value = link.expiresAt ?? ''
    shareId.value = link.shareId
    shareKey.value = key
  } catch {
    if (currentSpaceRequest(generation)) shareUrl.value = ''
  }
}

// 撤销刚生成的那条链接。撤销立即生效，不等自然过期——这是分享层相对预签名
// 唯一真正的增量能力，入口必须给出来，否则「可撤销」只是接口里的一个字段。
const revokeShare = async () => {
  if (!shareId.value) return
  try {
    await core.cloudRevokeShare(shareId.value)
    shareUrl.value = ''
    shareId.value = ''
    showNotice('分享链接已撤销')
  } catch {
    showNotice('撤销失败，请稍后重试')
  }
}

// ─── 我的分享（列表 / 撤销 / 复制）───
// 列表里保留已撤销与已过期的记录：用户需要看到「我分享过什么、哪些已经失效」，
// 直接隐藏会让「我明明分享过」变成悬案。
const sharesOpen = ref(false)
const shares = ref<ShareLink[]>([])
const sharesLoading = ref(false)

const loadShares = async () => {
  const request = ++sharesRequest
  sharesLoading.value = true
  try {
    const result = await core.cloudShares()
    if (!disposed && request === sharesRequest) shares.value = result
  } catch {
    if (disposed || request !== sharesRequest) return
    shares.value = []
    showNotice('分享列表加载失败')
  } finally {
    if (!disposed && request === sharesRequest) sharesLoading.value = false
  }
}

const openShares = () => {
  sharesOpen.value = true
  void loadShares()
}

/** 三种状态由控制面两个字段推导：撤销优先于过期（撤过的即使没到期也不再可用） */
const shareState = (item: ShareLink): { text: string; cls: string } => {
  if (item.revoked) return { text: '已撤销', cls: 'revoked' }
  const expires = item.expiresAt ? new Date(item.expiresAt).getTime() : 0
  if (expires && expires < Date.now()) return { text: '已过期', cls: 'expired' }
  return { text: '有效', cls: 'active' }
}

const revokeFromList = async (item: ShareLink) => {
  try {
    await core.cloudRevokeShare(item.shareId)
    await loadShares()
    // 详情面板那条如果正是这一个，一并清掉，避免界面还挂着失效链接
    if (shareId.value === item.shareId) {
      shareUrl.value = ''
      shareId.value = ''
    }
  } catch {
    showNotice('撤销失败，请稍后重试')
  }
}

const copyShareUrl = async (url: string) => {
  try {
    await navigator.clipboard.writeText(url)
    showNotice('链接已复制')
  } catch {
    showNotice('复制失败，请手动选择链接')
  }
}

// ─── 版本历史 ───
// 留档发生在 presign-put：只有被覆盖过的文件才有历史，首次上传返回空数组。
const versionsOpen = ref(false)
const versions = ref<VersionEntry[]>([])
const versionsLoading = ref(false)

const openVersions = async () => {
  const file = selectedFile.value
  if (!file) return
  const request = ++versionsRequest
  versionsOpen.value = true
  versionsLoading.value = true
  versions.value = []
  try {
    const result = await spaceApi.versions(file.key)
    if (!disposed && request === versionsRequest) versions.value = result
  } catch {
    if (disposed || request !== versionsRequest) return
    versions.value = []
    showNotice('版本历史加载失败')
  } finally {
    if (!disposed && request === versionsRequest) versionsLoading.value = false
  }
}

const restoreVersion = async (version: VersionEntry) => {
  const file = selectedFile.value
  if (!file || !canEdit(file)) return
  const generation = spaceGeneration
  try {
    await spaceApi.restoreVersion(file.key, version.versionId)
    if (!currentSpaceRequest(generation)) return
    versionsOpen.value = false
    await loadFiles()
    showNotice(`已恢复到 v${version.versionId}`)
  } catch (e) {
    // 控制面的说明更具体（并发冲突 / 版本不存在），直接透出
    if (currentSpaceRequest(generation)) showNotice(e instanceof Error ? e.message : '恢复失败')
  }
}
watch(() => selectedFile.value?.key, () => {
  ++versionsRequest
  versionsOpen.value = false
  versionsLoading.value = false
})

// 分享条上的有效期：只显示到日，不必精确到分钟
const shareExpiryLabel = computed(() => {
  if (!shareExpires.value) return '有效'
  const d = new Date(shareExpires.value)
  if (Number.isNaN(d.getTime())) return '有效'
  return `至 ${d.getMonth() + 1}/${d.getDate()}`
})
const closePreview = () => {
  ++previewRequest
  previewOpen.value = false
  // 退出期间保留当前画面；下次打开再重置内容。
}

const openPreview = async (file: CloudFile) => {
  if (!canDownload(file)) return
  const request = ++previewRequest
  // 预览也算一次访问：从行内按钮进来时不经过 openFile，这里补埋点
  touchRecent(file.key)
  previewOpen.value = true
  previewLoading.value = true
  previewError.value = ''
  previewData.value = null
  try {
    const result = await spaceApi.preview(file.key)
    if (disposed || request !== previewRequest) return
    previewData.value = result
    if (result.kind === 'unsupported') {
      previewError.value = '此格式暂不支持在线预览，请下载后打开。'
    }
  } catch (error) {
    if (disposed || request !== previewRequest) return
    previewError.value = error instanceof Error ? error.message : '预览服务暂不可用，请稍后重试。'
  } finally {
    if (!disposed && request === previewRequest) previewLoading.value = false
  }
}

const copyShare = () => {
  if (shareUrl.value) {
    navigator.clipboard.writeText(shareUrl.value)
    shareUrl.value = ''
    shareKey.value = ''
  }
}

// sortBy 点列头排序（对标 WPS：排序控件就是列头本身）。
//
// 交互约定与桌面文件管理器一致：
//   - 点**同一列** → 切换升/降序；
//   - 点**不同列** → 换列并给该列的默认方向（时间/大小默认降序=大到小、新到旧；
//     名称默认升序=字典序），而不是沿用上一列的方向——那会让用户困惑。
const sortBy = (key: DriveSortKey) => {
  if (sortKey.value === key) {
    sortDir.value = sortDir.value === 'asc' ? 'desc' : 'asc'
    return
  }
  sortKey.value = key
  sortDir.value = key === 'name' ? 'asc' : 'desc'
}
const onSearchInput = (event: Event) => {
  searchQuery.value = (event.target as HTMLInputElement).value
}
const enterFolder = (path: string) => {
  if (path !== currentPath.value) {
    directoryHistory.value = [...directoryHistory.value.slice(0, directoryCursor.value + 1), path]
    directoryCursor.value = directoryHistory.value.length - 1
  }
  currentPath.value = path
  searchQuery.value = ''; onlyRecent.value = false; onlyStarred.value = false
  closeDetail(); clearChecked(); closeCtxMenu()
}
const goDirectoryHistory = (offset: -1 | 1) => {
  const cursor = directoryCursor.value + offset
  if (cursor < 0 || cursor >= directoryHistory.value.length) return
  directoryCursor.value = cursor
  currentPath.value = directoryHistory.value[cursor]
  searchQuery.value = ''; onlyRecent.value = false; onlyStarred.value = false
  closeDetail(); clearChecked(); closeCtxMenu()
}
const goParent = () => {
  if (!currentPath.value) return
  const end = currentPath.value.lastIndexOf('/')
  enterFolder(end < 0 ? '' : currentPath.value.slice(0, end))
}
const setSortOption = (event: Event) => {
  const [key, direction] = (event.target as HTMLSelectElement).value.split(':')
  sortKey.value = key as DriveSortKey
  sortDir.value = direction as DriveSortDir
}

watch(currentPath, value => emit('directoryChange', value))
watch(() => `${props.user?.userId ?? ''}:${selectedSpace.value}:${spaceAccessible.value}:${activeSpace.value?.permission ?? ''}`, () => {
  ++spaceGeneration; ++previewRequest; ++versionsRequest; ++usageRequest
  files.value = []; currentPath.value = ''; searchQuery.value = ''; selectedFile.value = null; checkedKeys.value = new Set(); starredKeys.value = new Set(); onlyStarred.value = false; onlyRecent.value = false
  directoryHistory.value = ['']; directoryCursor.value = 0
  closeCtxMenu(); previewOpen.value = false; previewData.value = null; versionsOpen.value = false; recycleOpen.value = false; sharesOpen.value = false
  mkdirOpen.value = false; moveOpen.value = false; batchConfirmOpen.value = false; renaming.value = false; fileMembersOpen.value = false; fileMembersBusy.value = false
  managingSpace.value = null; notice.value = ''; shareUrl.value = ''; shareId.value = ''; spaceUsage.value = null
  renameBusy.value = false; mkdirBusy.value = false; knowledgeBusy.value = false; starBusy.value = new Set()
  emit('directoryChange', '')
  if (spaceAccessible.value) { void loadSpaceUsage() }
  else { loading.value = false; filesError.value = props.spacesError || '当前空间访问权限已变更，请选择其它空间或刷新重试' }
})

let stopCloudChanged: (() => void) | undefined
let cloudRefreshTimer: ReturnType<typeof setTimeout> | undefined
onMounted(() => {
  stopCloudChanged = EventsOn('cloud:changed', () => {
    const generation = spaceGeneration
    clearTimeout(cloudRefreshTimer)
    cloudRefreshTimer = setTimeout(() => { if (currentSpaceRequest(generation)) { void loadFiles(); void loadSpaceUsage() } }, 150)
  })
  loadSpaceUsage()
  emit('directoryChange', '')
  document.addEventListener('keydown', onGlobalKeydown)
  document.addEventListener('click', closeCtxMenu)
  window.addEventListener('resize', closeCtxMenu)
  // capture=true：列表自身滚动时也要关掉菜单，否则菜单会飘在原地不动
  window.addEventListener('scroll', closeCtxMenu, true)
})
onBeforeUnmount(() => {
  disposed = true
  ++previewRequest
  window.clearTimeout(noticeTimer)
  clearTimeout(cloudRefreshTimer)
  stopCloudChanged?.()
  document.removeEventListener('keydown', onGlobalKeydown)
  document.removeEventListener('click', closeCtxMenu)
  window.removeEventListener('resize', closeCtxMenu)
  window.removeEventListener('scroll', closeCtxMenu, true)
})
// openRecycle：供外壳的「网盘」面板当一等入口（状态仍是本组件的 recycleOpen，不复制一份）
defineExpose({ refresh: loadFiles, openRecycle: () => { if (spaceAccessible.value) recycleOpen.value = true }, goToRoot: () => enterFolder(''), focusNavigationToggle: () => navigationToggle.value?.focus() })
</script>

<template>
  <section class="card cloud-panel collaboration-workspace" :class="{ 'detail-open': detailOpen }">
    <!-- 文件详情覆盖展开，文件名称在连续点击期间保持同一位置。 -->
    <div v-content-motion="!enabled ? 'disabled' : loading ? 'loading' : filesError ? 'error' : currentPath + ':' + onlyStarred + ':' + onlyRecent + ':' + (visibleCount ? 'ready' : 'empty')" :aria-busy="loading" class="cloud-browser">
    <header class="card-header">
      <button ref="navigationToggle" class="drive-icon-button drive-sidebar-toggle" type="button" :aria-label="sidebarCollapsed ? '展开空间导航' : '收起空间导航'"
        :title="sidebarCollapsed ? '展开空间导航' : '收起空间导航'" aria-controls="drive-space-navigation" :aria-expanded="!sidebarCollapsed" @click="emit('toggleSidebar')">
        <svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2"/><path d="M9 4v16M6 8v1M6 12v1"/></svg>
      </button>
      <div class="collaboration-title">
        <span class="collaboration-space-icon" :class="activeSpace?.spaceType" aria-hidden="true"><svg viewBox="0 0 24 24"><path v-if="activeSpace?.spaceType === 'department'" d="M4 21V3h12v18M16 9h4v12M8 7h4M8 11h4M8 15h4"/><path v-else d="M3 6h7l2 2h9v12H3zM9 13h6M12 10v6"/></svg></span>
        <div><h1 :title="spaceTitle">{{ spaceTitle }}</h1><p :title="activeSpace?.description || spaceCaption">{{ activeSpace?.description || spaceCaption }}</p></div>
      </div>
      <label v-if="spaceAccessible" class="cloud-search cloud-head-search" :title="onlyStarred ? '搜索当前空间的收藏文件' : onlyRecent ? '搜索当前空间最近访问的文件' : '搜索当前文件夹及其子文件夹，Ctrl+K / Ctrl+F'">
        <svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/></svg>
        <input ref="searchInput" :value="searchQuery" type="search" :aria-label="'搜索' + spaceTitle" :placeholder="onlyStarred ? '搜索收藏文件' : onlyRecent ? '搜索最近访问' : '搜索当前文件夹'"
          :aria-description="onlyStarred || onlyRecent ? '包含当前空间所有目录' : '包含当前文件夹的子文件夹'" autocomplete="off" spellcheck="false" @input="onSearchInput">
        <kbd v-if="!searchQuery" aria-hidden="true">{{ searchShortcut }}</kbd>
      </label>
      <div class="header-actions">
        <button v-if="canManageSpace" class="drive-members-button" type="button" aria-label="成员与设置" title="成员与设置" @click="managingSpace = activeSpace ?? null">
          <svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="9" cy="8" r="3"/><path d="M3 20v-2a6 6 0 0 1 12 0v2M16 5a3 3 0 0 1 0 6M17 15a4 4 0 0 1 4 4v1"/></svg><span>成员</span>
        </button>
        <button class="drive-icon-button" type="button" aria-label="刷新文件" title="刷新文件" @click="loadFiles(); loadSpaceUsage()"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M20 11a8 8 0 1 0-2 6M20 4v7h-7"/></svg></button>
        <DriveMenu v-if="spaceAccessible" label="空间操作" align="end">
          <template #trigger><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/></svg></template>
          <button type="button" @click="recycleOpen = true"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h16M9 7V5h6v2M6 7l1 13h10l1-13M10 11v6M14 11v6"/></svg>回收站</button>
          <button v-if="personalSelected" type="button" @click="openShares"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="m9 12 6-4m-6 4 6 4"/><circle cx="6" cy="12" r="3"/><circle cx="18" cy="6" r="3"/><circle cx="18" cy="18" r="3"/></svg>我的分享</button>
          <button v-if="nativeInfo?.canOpen" type="button" @click="openNativeFolder"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 6h7l2 2h9v12H3z"/></svg>{{ nativeInfo.localContentRetained && !nativeInfo.canCache ? '打开本机副本' : '在资源管理器中打开' }}</button>
        </DriveMenu>
      </div>
    </header>

    <div v-if="nativeInfo && (nativeInfo.readOnly || ['connecting', 'paused', 'error'].includes(nativeInfo.state))" class="drive-native-status" role="status">
      <span>{{ nativeInfo.message }}</span>
      <button v-if="nativeInfo.localContentRetained && nativeInfo.canOpen" class="text-button" type="button" @click="openNativeFolder">打开本机副本</button>
    </div>

    <div v-if="!enabled" class="empty-state">
      <span class="empty-illustration cloud-off">
        <svg viewBox="0 0 24 24"><path d="M6 19a4 4 0 0 1-.78-7.93A7 7 0 0 1 18.78 11 4 4 0 0 1 18 19H6z"/><path d="M3 3l18 18"/></svg>
      </span>
      <strong>文件服务暂不可用</strong>
      <p>连接恢复后可以继续使用公司文件空间。</p>
    </div>

    <div v-else-if="spacesLoading && !spaceAccessible" class="empty-state"><strong>正在读取文件空间…</strong></div>
    <div v-else-if="!spaceAccessible" class="empty-state"><strong>还没有可访问的文档空间</strong><p>{{ spacesError || '请展开文件空间选择其它空间，或联系管理员开通部门与团队文档。' }}</p><button class="secondary-button compact" type="button" @click="emit('refreshSpaces')">刷新空间</button></div>

    <template v-else>
      <!-- 工具条保持同一节点：选择改变操作，浏览方式始终可达，焦点不被离场动画带走。 -->
      <div class="cloud-toolbar" :class="{ 'cloud-batch-bar': checkedCount > 0 }">
      <template v-if="checkedCount">
        <button class="batch-clear" type="button" title="取消选择" @click="clearChecked">
          <svg viewBox="0 0 24 24"><path d="M6 6l12 12M18 6 6 18"/></svg>
        </button>
        <span class="batch-count">已选 <b>{{ checkedCount }}</b> 项</span>
        <span v-if="batchProgress" class="batch-progress">{{ batchProgress }}</span>
        <span class="batch-spacer"></span>
        <button class="secondary-button compact" type="button" :disabled="downloadPreparing || !canBatchDownload" @click="downloadChecked">{{ downloadPreparing ? '准备下载…' : '下载' }}</button>
        <button class="secondary-button compact" type="button" :disabled="batchBusy || !canBatchEdit" @click="openBatchMove">移动</button>
        <button class="secondary-button compact destructive-text" type="button" :disabled="batchBusy || !canBatchDelete" @click="batchConfirmOpen = true">删除</button>
      </template>

      <template v-else>
        <div class="drive-upload">
          <button class="primary-button compact" type="button" aria-label="上传文件" :disabled="!canWrite || loading" @click="$emit('upload', currentPath)">
            <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 16V4m0 0L8 8m4-4 4 4M5 14v5h14v-5"/></svg>上传
          </button>
          <DriveMenu label="选择上传方式" :disabled="!canWrite || loading">
            <template #trigger><svg viewBox="0 0 24 24" aria-hidden="true"><path d="m7 10 5 5 5-5"/></svg></template>
            <button type="button" :disabled="!canWrite || loading" @click="$emit('upload', currentPath)"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 16V4m0 0L8 8m4-4 4 4M5 14v5h14v-5"/></svg>上传文件</button>
            <button type="button" :disabled="!canWrite || loading" @click="$emit('uploadFolder', currentPath)"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 6h7l2 2h9v12H3z"/></svg>上传文件夹</button>
          </DriveMenu>
        </div>
        <button class="secondary-button compact" type="button" :disabled="!canWrite || loading" @click="openMkdir">
          <svg viewBox="0 0 24 24"><path d="M3 6a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/><path d="M12 11v5m-2.5-2.5h5"/></svg>
          新建文件夹
        </button>
        <div class="drive-file-filters" role="group" aria-label="文件筛选">
          <button type="button" :aria-pressed="!onlyRecent && !onlyStarred" @click="setFileFilter('all')">全部</button>
          <button type="button" :aria-pressed="onlyRecent" @click="setFileFilter('recent')"><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/></svg>最近</button>
          <button type="button" :aria-pressed="onlyStarred" @click="setFileFilter('starred')"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="m12 3.5 2.6 5.4 5.9.8-4.3 4.2 1 5.9-5.2-2.8-5.2 2.8 1-5.9-4.3-4.2 5.9-.8Z"/></svg>收藏</button>
        </div>
      </template>
        <div class="drive-layout-toggle" role="group" aria-label="浏览方式">
          <button class="drive-icon-button" type="button" aria-label="列表视图" title="列表视图" :aria-pressed="fileLayout === 'list'" @click="emit('layoutChange', 'list')"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 6h12M9 12h12M9 18h12M3 6h1M3 12h1M3 18h1"/></svg></button>
          <button class="drive-icon-button" type="button" aria-label="网格视图" title="网格视图" :aria-pressed="fileLayout === 'grid'" @click="emit('layoutChange', 'grid')"><svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/></svg></button>
        </div>
      </div>

      <DriveBatchResults :operation="batchOperation" :download="downloadResult" :preparing="downloadPreparing" @stop="emit('batchStop')" @retry="emit('batchRetry')" @close="emit('batchDismiss')" @close-download="emit('downloadDismiss')" />

      <Transition v-bind="presenceMotion" name="es-fade">
      <div v-if="notice" class="cloud-notice">{{ notice }}</div>
      </Transition>

      <div class="cloud-crumbs">
        <div class="drive-directory-actions" role="group" aria-label="目录导航">
          <button class="drive-icon-button" type="button" aria-label="后退" title="后退（Alt+←）" :disabled="!canGoBack" @click="goDirectoryHistory(-1)"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="m14 6-6 6 6 6"/></svg></button>
          <button class="drive-icon-button" type="button" aria-label="前进" title="前进（Alt+→）" :disabled="!canGoForward" @click="goDirectoryHistory(1)"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="m10 6 6 6-6 6"/></svg></button>
          <button class="drive-icon-button" type="button" aria-label="上一级" title="上一级（Alt+↑）" :disabled="!currentPath" @click="goParent"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 20V4m-6 6 6-6 6 6"/></svg></button>
        </div>
        <nav class="drive-breadcrumbs" aria-label="目录路径">
          <template v-for="(crumb, index) in view.breadcrumbs" :key="crumb.path || '__root__'">
            <span v-if="index > 0" class="crumb-sep" aria-hidden="true">/</span>
            <button class="crumb" type="button" :class="{ on: index === view.breadcrumbs.length - 1 && !onlyRecent && !onlyStarred }"
              :aria-current="index === view.breadcrumbs.length - 1 && !onlyRecent && !onlyStarred ? 'location' : undefined"
              :title="index === 0 ? spaceTitle + '根目录' : crumb.name" @click="enterFolder(crumb.path)">{{ index === 0 ? '全部文件' : crumb.name }}</button>
          </template>
          <template v-if="onlyRecent || onlyStarred"><span class="crumb-sep" aria-hidden="true">/</span><span class="drive-filter-location">{{ onlyRecent ? '最近访问' : '收藏' }}</span></template>
        </nav>
        <select v-if="fileLayout === 'grid'" class="drive-grid-sort" aria-label="文件排序" :value="sortKey + ':' + sortDir" @change="setSortOption">
          <option value="lastModified:desc">最新修改</option><option value="lastModified:asc">最早修改</option><option value="name:asc">名称升序</option><option value="name:desc">名称降序</option><option value="size:desc">从大到小</option><option value="size:asc">从小到大</option>
        </select>
      </div>

      <div v-if="loading" class="empty-state compact-empty">
        <strong>{{ directoryPager.indexing.value ? '正在整理历史文件…' : '正在读取文件…' }}</strong>
      </div>

      <div v-else-if="filesError" class="empty-state compact-empty" role="alert">
        <strong>文件列表加载失败</strong>
        <p>{{ filesError }}</p>
        <button class="text-button" type="button" @click="loadFiles">重试</button>
      </div>

      <div v-else-if="!visibleCount" class="empty-state compact-empty">
        <span class="empty-illustration cloud-empty">
          <svg viewBox="0 0 24 24"><path d="M6 19a4 4 0 0 1-.78-7.93A7 7 0 0 1 18.78 11 4 4 0 0 1 18 19H6z"/></svg>
        </span>
        <strong>{{ view.searching ? '没有匹配的文件' : onlyStarred ? '还没有收藏文件' : onlyRecent ? '还没有最近访问的文件' : '此文件夹为空' }}</strong>
        <p>{{ view.searching ? '换个关键词，或清除搜索查看文件。' : onlyStarred ? '在文件菜单或详情中点星星，即可加入收藏。' : onlyRecent ? '打开或下载过的文件会显示在这里。' : canWrite ? '上传文件，或直接把文件拖入窗口。' : '这里的文件会由有编辑权限的同事维护。' }}</p>
        <button v-if="view.searching" class="secondary-button compact" type="button" @click="searchQuery = ''; searchInput?.focus()">清除搜索</button>
        <button v-else-if="canWrite && !onlyRecent && !onlyStarred" class="primary-button compact" type="button" aria-label="选择文件上传" @click="$emit('upload', currentPath)">上传文件</button>
      </div>

      <div v-else-if="fileLayout === 'grid'" class="collaboration-file-scroll cloud-grid-scroll" tabindex="0" role="region" :aria-label="spaceTitle + '文件网格'">
        <ul class="cloud-file-grid">
          <li v-for="folder in displayedFolders" :key="folder.path" class="cloud-file-tile folder" @click="enterFolder(folder.path)" @contextmenu="openFolderMenu($event, folder)">
            <span class="cloud-tile-visual cloud-icon folder-icon" aria-hidden="true"><svg viewBox="0 0 24 24"><path d="M3 6a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/></svg></span>
            <button class="file-name-button" type="button" :title="folder.name" @click.stop="enterFolder(folder.path)">{{ folder.name }}</button><span class="cloud-tile-meta">文件夹</span>
            <button class="file-more-button" type="button" :aria-label="'更多操作：' + folder.name" @click.stop="openFolderMenu($event, folder)"><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/></svg></button>
          </li>
          <li v-for="file in displayedFiles" :key="file.key" class="cloud-file-tile has-check" :class="{ on: selectedFile?.key === file.key, checked: checkedHas(file.key) }"
            @click="selectFile(file)" @dblclick="openFile(file)" @contextmenu.prevent="openCtxMenu($event, file)">
            <span class="cloud-tile-visual cloud-icon" :class="'ftype-' + fileKind(file.name)" aria-hidden="true"><svg class="icon-glyph" viewBox="0 0 24 24"><path d="M6 2h8l5 5v15H6z"/><path d="M14 2v6h6"/></svg><svg v-if="isStarred(file.key)" class="star-badge" viewBox="0 0 24 24"><path d="m12 3.5 2.6 5.4 5.9.8-4.3 4.2 1 5.9-5.2-2.8-5.2 2.8 1-5.9-4.3-4.2 5.9-.8Z"/></svg></span>
            <button class="row-check" type="button" role="checkbox" :aria-checked="checkedHas(file.key)" :aria-label="(checkedHas(file.key) ? '取消选择' : '选择') + file.name" @click.stop="toggleCheck(file.key)"><i></i></button>
            <button class="file-name-button" type="button" :title="file.name" @click.stop="selectFile(file)" @dblclick.stop="openFile(file)" @keydown.enter.stop.prevent="openFile(file)">{{ file.name }}</button>
            <span class="cloud-tile-meta"><span>{{ formatSize(file.size) }}</span><span>{{ formatDate(file.lastModified) }}</span></span>
            <small v-if="(view.searching || onlyRecent || onlyStarred) && relativeDir(file, currentPath)" class="cloud-tile-location" :title="relativeDir(file, currentPath)">{{ relativeDir(file, currentPath) }}/</small>
            <small v-else-if="!personalSelected && roleRank(file) < 3" class="cloud-tile-location">{{ roleLabel(file) }}</small>
            <small v-else-if="file.uploadByName" class="cloud-tile-location" :aria-label="'上传者：' + file.uploadByName">{{ file.uploadByName }}</small>
            <button class="file-more-button" type="button" :aria-label="'更多操作：' + file.name" @click.stop="openFileMenu($event, file)"><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/></svg></button>
          </li>
        </ul>
        <div class="cloud-list-end">{{ directoryPager.hasMore.value ? '本页已显示，继续翻页查看更多' : '已到最后一页' }}</div>
      </div>
      <div v-else class="collaboration-file-scroll" tabindex="0" role="region" :aria-label="spaceTitle + '文件列表'">
        <table class="collaboration-file-table">
          <caption class="visually-hidden">{{ spaceTitle }}文件列表</caption>
          <thead><tr>
            <th scope="col" class="file-col-icon"><button class="view-check" type="button" role="checkbox" :aria-checked="allChecked" :aria-label="allChecked ? '取消全选文件' : '全选文件'" :class="{ on: allChecked }" @click="toggleCheckAll"><i></i></button></th>
            <th scope="col" :aria-sort="sortKey === 'name' ? sortDir === 'asc' ? 'ascending' : 'descending' : 'none'"><button class="file-sort" type="button" @click="sortBy('name')">名称<span v-if="sortKey === 'name'" aria-hidden="true">{{ sortDir === 'asc' ? '↑' : '↓' }}</span></button></th>
            <th scope="col" class="file-col-uploader">上传者</th>
            <th scope="col" class="file-col-modified" :aria-sort="sortKey === 'lastModified' ? sortDir === 'asc' ? 'ascending' : 'descending' : 'none'"><button class="file-sort" type="button" @click="sortBy('lastModified')">最近修改<span v-if="sortKey === 'lastModified'" aria-hidden="true">{{ sortDir === 'asc' ? '↑' : '↓' }}</span></button></th>
            <th scope="col" class="file-col-size" :aria-sort="sortKey === 'size' ? sortDir === 'asc' ? 'ascending' : 'descending' : 'none'"><button class="file-sort" type="button" @click="sortBy('size')">大小<span v-if="sortKey === 'size'" aria-hidden="true">{{ sortDir === 'asc' ? '↑' : '↓' }}</span></button></th>
            <th scope="col" class="file-col-actions"><span class="visually-hidden">操作</span></th>
          </tr></thead>
          <tbody>
            <tr v-for="folder in displayedFolders" :key="folder.path" class="cloud-row folder" @click="enterFolder(folder.path)" @contextmenu="openFolderMenu($event, folder)">
              <td><div class="cloud-icon folder-icon" aria-hidden="true"><svg viewBox="0 0 24 24"><path d="M3 6a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/></svg></div></td>
              <td class="cloud-info"><button class="file-name-button" type="button" @click.stop="enterFolder(folder.path)">{{ folder.name }}</button><small>文件夹</small></td>
              <td class="file-col-uploader"></td><td class="file-col-modified"></td><td class="file-col-size"></td>
              <td><button class="file-more-button" type="button" :aria-label="'更多操作：' + folder.name" @click.stop="openFolderMenu($event, folder)"><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/></svg></button></td>
            </tr>
            <tr v-for="file in displayedFiles" :key="file.key" class="cloud-row has-check" :class="{ on: selectedFile?.key === file.key, checked: checkedHas(file.key) }" @click="selectFile(file)" @contextmenu.prevent="openCtxMenu($event, file)" @dblclick="openFile(file)">
              <td><div class="cloud-icon" :class="'ftype-' + fileKind(file.name)">
                <svg class="icon-glyph" aria-hidden="true" viewBox="0 0 24 24"><path d="M6 2h8l5 5v15H6z"/><path d="M14 2v6h6"/></svg>
                <button class="row-check" type="button" role="checkbox" :aria-checked="checkedHas(file.key)" :aria-label="(checkedHas(file.key) ? '取消选择' : '选择') + file.name" @click.stop="toggleCheck(file.key)"><i></i></button>
                <svg v-if="isStarred(file.key)" class="star-badge" aria-hidden="true" viewBox="0 0 24 24"><path d="m12 3.5 2.6 5.4 5.9.8-4.3 4.2 1 5.9-5.2-2.8-5.2 2.8 1-5.9-4.3-4.2 5.9-.8Z"/></svg>
              </div></td>
              <td class="cloud-info"><button class="file-name-button" type="button" :title="file.name" @click.stop="selectFile(file)" @dblclick.stop="openFile(file)" @keydown.enter.stop.prevent="openFile(file)">{{ file.name }}</button><small v-if="(view.searching || onlyRecent || onlyStarred) && relativeDir(file, currentPath)">{{ relativeDir(file, currentPath) }}/</small><small v-else-if="!personalSelected && roleRank(file) < 3">{{ roleLabel(file) }}</small></td>
              <td class="file-col-uploader"><span v-if="file.uploadByName" class="file-uploader">{{ file.uploadByName }}</span></td>
              <td class="file-col-modified">{{ formatDate(file.lastModified) }}</td>
              <td class="file-col-size">{{ formatSize(file.size) }}</td>
              <td><button class="file-more-button" type="button" :aria-label="'更多操作：' + file.name" @click.stop="openFileMenu($event, file)"><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/></svg></button></td>
            </tr>
          </tbody>
        </table>
        <div class="cloud-list-end">{{ directoryPager.hasMore.value ? '本页已显示，继续翻页查看更多' : '已到最后一页' }}</div>
      </div>
      <Transition v-bind="presenceMotion" name="es-disclosure">
      <div v-if="shareUrl" class="share-bar">
        <span class="share-label">{{ shareKey }} 分享链接（{{ shareExpiryLabel }} 有效，可撤销）：</span>
        <code class="share-url">{{ shareUrl }}</code>
        <button class="primary-button compact" type="button" @click="copyShare">复制</button>
        <button class="text-button" type="button" @click="revokeShare">撤销</button>
      </div>
      </Transition>
      <footer class="cloud-statusbar">
        <DrivePagination :page="directoryPager.pageNumber.value" :count="visibleCount" :loading="loading" :indexing="directoryPager.indexing.value"
          :failed="!!filesError"
          :previous="directoryPager.canPrevious.value" :next="directoryPager.hasMore.value" :legacy="directoryPager.page.value?.legacy" :notice="directoryPager.notice.value"
          @first="loadFiles" @previous="directoryPager.previous" @next="directoryPager.next" />
        <span v-if="visibleSize" class="drive-page-size">本页 {{ formatSize(visibleSize) }}<span v-if="activeSpace && !canWrite && activeSpace.quotaBytes !== 0" class="cloud-readonly">只读</span></span>
        <div v-if="spaceUsage" class="cloud-usage" :title="usageLabel"><span class="usage-text">{{ usageLabel }}</span><span v-if="usagePercent !== null" class="usage-bar"><i :style="{ transform: `scaleX(${Math.max(0, usagePercent) / 100})` }" :class="{ warn: usagePercent >= 90 }"></i></span></div>
      </footer>
    </template>
    </div>

    <!-- 右栏：文件详情（对标 WPS 右侧属性卡 / 钉钉右侧详情）。
         点行展开、再点收起；字段缺失就整行不渲染，不用占位符充数。 -->
    <Transition v-bind="presenceMotion" name="es-disclosure">
    <aside v-content-motion="selectedFile?.key" v-if="detailOpen" class="cloud-detail">
      <header class="detail-head">
        <b>文件详情</b>
        <button type="button" title="关闭" aria-label="关闭文件详情" @click="closeDetail">
          <svg viewBox="0 0 24 24"><path d="M6 6l12 12M18 6 6 18"/></svg>
        </button>
      </header>

      <div class="detail-body">
        <div class="detail-thumb" :class="`ftype-${fileKind(detail.name)}`">
          <svg viewBox="0 0 24 24"><path d="M6 2h8l5 5v15H6z"/><path d="M14 2v6h6"/></svg>
        </div>

        <div v-content-motion="renaming" class="detail-title">
          <template v-if="!renaming">
            <h2 class="detail-name" :title="detail.name">{{ detail.name }}</h2>
            <button
              class="detail-star"
              :class="{ on: isStarred(detail.key) }"
              type="button"
              :title="isStarred(detail.key) ? '取消星标' : '添加星标'"
              @click="toggleStar(detail)"
            ><svg viewBox="0 0 24 24"><path d="m12 3.5 2.6 5.4 5.9.8-4.3 4.2 1 5.9-5.2-2.8-5.2 2.8 1-5.9-4.3-4.2 5.9-.8Z"/></svg></button>
            <button v-if="canEdit(detail)" class="detail-rename" type="button" title="重命名" @click="startRename">
              <svg viewBox="0 0 24 24"><path d="M4 19.5h4L19 8.5a2.1 2.1 0 0 0-3-3L5 16.5Z"/></svg>
            </button>
          </template>
          <input
            v-else
            ref="renameInput"
            v-model="renameDraft"
            class="detail-rename-input"
            type="text"
            :disabled="renameBusy"
            @keydown.enter.prevent="commitRename"
            @keydown.esc.prevent="cancelRename"
            @blur="commitRename"
          >
        </div>
        <Transition v-bind="presenceMotion" name="es-fade">
        <p v-if="renameError" class="detail-rename-error">{{ renameError }}</p>
        </Transition>
        <p class="detail-sub">{{ fileTypeLabel(detail.name) }} · {{ formatSize(detail.size) }}</p>

        <div class="detail-actions">
          <button v-if="detail.previewKind !== 'unsupported' && canDownload(detail)" class="secondary-button compact" type="button" @click="openPreview(detail)">预览</button>
          <button v-if="canDownload(detail)" class="secondary-button compact" type="button" title="下载到接收目录，可在「活动」中查看进度" @click="requestDownload(detail.key)">下载</button>
          <button v-if="personalSelected" class="secondary-button compact" type="button" @click="requestShare(detail.key)">分享</button>
          <button v-if="typeof detail.fileId === 'string' && canDownload(detail)" class="secondary-button compact" type="button" @click="emit('memberSend', detail)">发送给成员</button>
          <button v-if="user?.features.knowledge && canDownload(detail)" class="secondary-button compact" type="button" :disabled="knowledgeBusy" @click="processKnowledge(detail)">加入知识库</button>
          <button v-if="canEdit(detail)" class="secondary-button compact" type="button" @click="openMove">移动</button>
          <button v-if="!personalSelected && roleRank(detail) >= 4 && typeof detail.fileId === 'string'" class="secondary-button compact" type="button" :disabled="fileMembersBusy" @click="fileMembersOpen = !fileMembersOpen">文件成员权限</button>
        </div>
        <FileMemberEditor v-if="fileMembersOpen && typeof detail.fileId === 'string'" :file-id="detail.fileId" :file-name="detail.name" :operator-id="user?.userId ?? ''" @busy-change="fileMembersBusy = $event" @saved="showNotice('文件成员权限已保存'); loadFiles()" />

        <dl class="detail-meta">
          <div><dt>类型</dt><dd>{{ fileTypeLabel(detail.name) }}</dd></div>
          <div><dt>空间</dt><dd>{{ spaceTitle }}</dd></div>
          <div v-if="!personalSelected"><dt>我的权限</dt><dd>{{ roleLabel(detail) }}</dd></div>
          <div><dt>大小</dt><dd>{{ formatSize(detail.size) }}</dd></div>
          <div><dt>位置</dt><dd :title="detailDir || '根目录'">{{ detailDir || '根目录' }}</dd></div>
          <div><dt>修改时间</dt><dd>{{ formatDateTime(detail.lastModified) }}</dd></div>
          <div v-if="detail.createdAt"><dt>创建时间</dt><dd>{{ formatDateTime(detail.createdAt) }}</dd></div>
          <div v-if="detail.uploadByName"><dt>上传者</dt><dd>{{ detail.uploadByName }}</dd></div>
          <div v-if="detail.versionId"><dt>版本</dt><dd>v{{ detail.versionId }}<button class="link-button" type="button" @click="openVersions">历史</button></dd></div>
        </dl>

        <button v-if="canDelete(detail)" class="detail-danger" type="button" :disabled="batchBusy" @click="requestDeleteFile(detail)">删除此文件</button>
      </div>
    </aside>
    </Transition>
  </section>

  <!-- 右键菜单：位置贴鼠标，动作与行尾按钮同源，只是入口不同 -->
  <Transition v-bind="presenceMotion" name="es-popover">
  <div
    v-if="ctxMenu"
    class="ctx-menu"
    role="menu" aria-label="文件操作" @keydown="menuKey"
    :style="{ left: `${ctxMenu.x}px`, top: `${ctxMenu.y}px` }"
    @contextmenu.prevent
    @click.stop
  >
    <button v-if="ctxMenu.file.previewKind !== 'unsupported' && canDownload(ctxMenu.file)" class="ctx-item" role="menuitem" type="button" @click="ctxPreview">预览</button>
    <button v-if="canDownload(ctxMenu.file)" class="ctx-item" role="menuitem" type="button" @click="ctxDownload">下载到接收目录</button>
    <button v-if="canDownload(ctxMenu.file)" class="ctx-item" role="menuitem" type="button" @click="ctxDownloadAs">另存为…</button>
    <button v-if="user?.features.knowledge && canDownload(ctxMenu.file)" class="ctx-item" role="menuitem" type="button" :disabled="knowledgeBusy" @click="ctxKnowledge">加入知识库</button>
    <button v-if="personalSelected" class="ctx-item" role="menuitem" type="button" @click="ctxShare">分享链接</button>
    <button v-if="typeof ctxMenu.file.fileId === 'string' && canDownload(ctxMenu.file)" class="ctx-item" role="menuitem" type="button" @click="ctxMemberSend">发送给成员</button>
    <button v-if="!personalSelected && roleRank(ctxMenu.file) >= 4" class="ctx-item" role="menuitem" type="button" @click="runCtx(() => { fileMembersOpen = true })">文件成员权限</button>
    <button class="ctx-item" role="menuitem" type="button" :disabled="starBusy.has(ctxMenu.file.key)" @click="ctxStar">{{ ctxMenu.file && isStarred(ctxMenu.file.key) ? '取消收藏' : '收藏' }}</button>
    <div class="ctx-sep"></div>
    <button v-if="canEdit(ctxMenu.file)" class="ctx-item" role="menuitem" type="button" @click="ctxRename">重命名</button>
    <button v-if="canEdit(ctxMenu.file)" class="ctx-item" role="menuitem" type="button" @click="ctxMove">移动到…</button>
    <div class="ctx-sep"></div>
    <template v-if="nativeInfo?.canCache && canDownload(ctxMenu.file)">
      <button class="ctx-item" role="menuitem" type="button" title="占位符会下载并留在本机，之后断网也能打开" @click="ctxKeepOnDevice">始终保留在这台电脑上</button>
      <button class="ctx-item" role="menuitem" type="button" title="只退回本地内容，云上的文件不受影响" @click="ctxFreeUpSpace">释放空间</button>
      <div class="ctx-sep"></div>
    </template>
    <button v-if="canDelete(ctxMenu.file)" class="ctx-item danger" role="menuitem" type="button" @click="ctxDelete">删除</button>
  </div>
  </Transition>

  <!-- 版本历史：留档发生在 presign-put，只有被覆盖过的文件才有记录 -->
  <div v-if="folderMenu" class="ctx-menu" role="menu" aria-label="文件夹操作" :style="{ left: `${folderMenu.x}px`, top: `${folderMenu.y}px` }" @keydown="menuKey" @click.stop>
    <button class="ctx-item" role="menuitem" type="button" @click="() => { const folder = folderMenu?.folder; closeCtxMenu(); if (folder) enterFolder(folder.path) }">打开文件夹</button>
    <button class="ctx-item" role="menuitem" type="button" :disabled="downloadPreparing" @click="downloadFolder(folderMenu.folder.path)">下载文件夹</button>
    <button v-if="canWrite" class="ctx-item danger" role="menuitem" type="button" @click="() => { const folder = folderMenu?.folder; closeCtxMenu(); if (folder) requestDeleteFolder(folder) }">删除文件夹</button>
  </div>
  <Transition v-bind="presenceMotion" name="es-dialog">
  <div v-if="versionsOpen" class="move-overlay" @click.self="versionsOpen = false">
    <div class="share-dialog" role="dialog" aria-label="历史版本">
      <header class="move-head">
        <b>历史版本</b>
        <button type="button" title="关闭" @click="versionsOpen = false">
          <svg viewBox="0 0 24 24"><path d="M6 6l12 12M18 6 6 18"/></svg>
        </button>
      </header>
      <div v-content-motion="versionsLoading ? 'loading' : versions.length ? 'ready' : 'empty'" class="share-body">
        <p v-if="versionsLoading" class="share-empty">加载中…</p>
        <p v-else-if="!versions.length" class="share-empty">
          这个文件还没有历史版本。每次覆盖上传前会保留一份旧内容，届时这里会出现记录。
        </p>
        <template v-else>
          <article v-for="item in versions" :key="item.versionId" class="share-item">
            <div class="share-item-main">
              <b>v{{ item.versionId }}</b>
              <span>{{ formatDateTime(item.createdAt) }} 留档 · {{ formatSize(item.fileSize) }}</span>
            </div>
            <button class="text-button" type="button" @click="restoreVersion(item)">恢复此版本</button>
          </article>
        </template>
      </div>
    </div>
  </div>
  </Transition>

  <!-- 我的分享：保留已撤销与已过期的记录，否则「我明明分享过」会变成悬案 -->
  <Transition v-bind="presenceMotion" name="es-dialog">
  <div v-if="sharesOpen" class="move-overlay" @click.self="sharesOpen = false">
    <div class="share-dialog" role="dialog" aria-label="我的分享">
      <header class="move-head">
        <b>我的分享</b>
        <button type="button" title="关闭" @click="sharesOpen = false">
          <svg viewBox="0 0 24 24"><path d="M6 6l12 12M18 6 6 18"/></svg>
        </button>
      </header>

      <div v-content-motion="sharesLoading ? 'loading' : shares.length ? 'ready' : 'empty'" class="share-body">
        <p v-if="sharesLoading" class="share-empty">加载中…</p>
        <p v-else-if="!shares.length" class="share-empty">还没有分享过文件。在文件上右键选「分享链接」即可创建。</p>
        <template v-else>
          <article v-for="item in shares" :key="item.shareId" class="share-item">
            <div class="share-item-main">
              <b :title="item.fileName">{{ item.fileName }}</b>
              <span>{{ formatDateTime(item.createdAt) }} 创建 · {{ item.visitCount }} 次访问 · {{ formatSize(item.fileSize) }}</span>
            </div>
            <span class="share-state" :class="shareState(item).cls">{{ shareState(item).text }}</span>
            <div class="share-item-acts">
              <button class="text-button" type="button" @click="copyShareUrl(item.url)">复制</button>
              <button
                v-if="shareState(item).cls === 'active'"
                class="text-button destructive-text"
                type="button"
                @click="revokeFromList(item)"
              >撤销</button>
            </div>
          </article>
        </template>
      </div>
    </div>
  </div>
  </Transition>

  <!-- 移动到：目录选择浮层。目录清单由文件 key 前缀推导，不额外请求后端 -->
  <Transition v-bind="presenceMotion" name="es-dialog">
  <div v-if="moveOpen" class="move-overlay" @click.self="moveOpen = false">
    <div class="move-dialog" role="dialog" aria-label="移动文件">
      <header class="move-head">
        <b>{{ moveMode === 'batch' ? `移动 ${checkedCount} 个文件` : '移动到' }}</b>
        <button type="button" title="关闭" @click="moveOpen = false">
          <svg viewBox="0 0 24 24"><path d="M6 6l12 12M18 6 6 18"/></svg>
        </button>
      </header>

      <div class="move-target">
        <span class="move-file" :title="moveMode === 'batch' ? '' : selectedFile?.name">
          {{ moveMode === 'batch' ? `${checkedCount} 个文件` : selectedFile?.name }}
        </span>
        <span class="move-arrow">→</span>
        <code class="move-dest">{{ moveTarget || '根目录' }}</code>
      </div>

      <div class="move-list">
        <div class="move-directory-navigation"><button class="text-button" type="button" :disabled="!moveTarget" @click="moveTarget = ''">根目录</button><button class="text-button" type="button" :disabled="!moveTarget" @click="moveParent">上一级</button></div>
        <p v-if="movePager.loading.value" class="setting-hint">{{ movePager.indexing.value ? '正在整理历史文件…' : '正在读取文件夹…' }}</p>
        <div v-else-if="movePager.error.value" class="setting-hint" role="alert">{{ movePager.error.value }}<button class="text-button" type="button" @click="movePager.refresh">重试</button></div>
        <p v-else-if="!moveFolders.length" class="setting-hint">这里没有子文件夹，可以选择当前目录。</p>
        <button v-for="dir in moveFolders" :key="dir.path" class="move-item" type="button" @click="moveTarget = dir.path">{{ dir.name }}<span aria-hidden="true">›</span></button>
      </div>
      <DrivePagination :page="movePager.pageNumber.value" :count="moveFolders.length" :loading="movePager.loading.value" :indexing="movePager.indexing.value"
        :failed="!!movePager.error.value"
        :previous="movePager.canPrevious.value" :next="movePager.hasMore.value" :legacy="movePager.page.value?.legacy"
        @first="movePager.refresh" @previous="movePager.previous" @next="movePager.next" />

      <footer class="move-foot">
        <button class="secondary-button compact" type="button" @click="moveOpen = false">取消</button>
        <button
          class="primary-button compact"
          type="button"
          :disabled="batchBusy || movePager.loading.value || !!movePager.error.value || (moveMode === 'single' && moveTarget === detailDir)"
          @click="commitMove"
        >{{ moveMode === 'single' && moveTarget === detailDir ? '已在目标目录' : '移动到这里' }}</button>
      </footer>
    </div>
  </div>
  </Transition>

  <!-- 新建文件夹：名称输入浮层。Enter 直接提交——唯一动作就是打字后确认 -->
  <Transition v-bind="presenceMotion" name="es-dialog">
  <div v-if="mkdirOpen" class="move-overlay" @click.self="mkdirOpen = false">
    <div class="move-dialog" role="dialog" aria-label="新建文件夹">
      <header class="move-head">
        <b>新建文件夹</b>
        <button type="button" title="关闭" @click="mkdirOpen = false">
          <svg viewBox="0 0 24 24"><path d="M6 6l12 12M18 6 6 18"/></svg>
        </button>
      </header>

      <div class="mkdir-form">
        <span class="move-arrow">位置</span>
        <code class="move-dest">{{ currentPath || '根目录' }}</code>
      </div>
      <input
        ref="mkdirInput"
        v-model="mkdirName"
        class="mkdir-input"
        type="text"
        placeholder="文件夹名称"
        autocomplete="off"
        spellcheck="false"
        @keydown.enter="commitMkdir"
      >

      <footer class="move-foot">
        <button class="secondary-button compact" type="button" @click="mkdirOpen = false">取消</button>
        <button
          class="primary-button compact"
          type="button"
          :disabled="mkdirBusy"
          @click="commitMkdir"
        >{{ mkdirBusy ? '创建中…' : '创建' }}</button>
      </footer>
    </div>
  </div>
  </Transition>

  <!-- 批量删除确认：走自己的浮层，不用 window.confirm（原生弹窗在 WebView 里样式与产品割裂） -->
  <Transition v-bind="presenceMotion" name="es-dialog">
  <div v-if="batchConfirmOpen" class="move-overlay" @click.self="batchConfirmOpen = false">
    <div class="move-dialog confirm-dialog" role="dialog" aria-label="删除文件">
      <header class="move-head"><b>删除 {{ checkedCount }} 个文件</b></header>
      <p class="confirm-text">删除后可在回收站还原。是否继续？</p>
      <footer class="move-foot">
        <button class="secondary-button compact" type="button" @click="batchConfirmOpen = false">取消</button>
        <button class="primary-button compact danger-button" type="button" @click="doBatchDelete">删除</button>
      </footer>
    </div>
  </div>
  </Transition>

  <Transition v-bind="presenceMotion" name="es-dialog">
  <CloudPreviewView v-if="previewOpen" :preview="previewData" :loading="previewLoading" :error="previewError" @close="closePreview" />
  </Transition>
  <!-- 回收站覆盖网盘区；返回时刷新主列表确认还原落点 -->
  <Transition v-bind="presenceMotion" name="es-content">
  <RecyclePanel v-if="recycleOpen" class="recycle-overlay" :space="selectedSpace" :space-name="spaceTitle" @back="recycleOpen = false; loadFiles()" />
  </Transition>
  <CollaborationMembersDialog :space="managingSpace ? (spaces?.find(space => space.spaceId === managingSpace?.spaceId) ?? managingSpace) : null" :operator-id="user?.userId ?? ''" :is-super="user?.isAdmin" @close="managingSpace = null" @saved="emit('refreshSpaces'); loadSpaceUsage()" />
</template>
