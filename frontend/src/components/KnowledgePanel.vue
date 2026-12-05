<script setup lang="ts">
import { presenceMotion, vContentMotion } from '../directives/contentMotion'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { EventsOn } from '../../wailsjs/runtime/runtime'
import { core } from '../services/core'
import { useEasyShare } from '../composables/useEasyShare'
import { isLoopbackURL } from '../utils/net'
import KnowledgeDocumentList from './KnowledgeDocumentList.vue'
import KnowledgeReader from './KnowledgeReader.vue'
import type {
  KnowledgeContext,
  KnowledgeDocumentSummary,
  KnowledgeDocumentView,
  KnowledgeHealth,
  KnowledgeStatus,

  RetryActionState,
} from '../types/core'

// 知识问答面板：Core 作网关，令牌不进前端。
// 状态自包含（同 SettingsPanel 模式）：登录态/健康度/会话消息均为本视图私有。

const app = useEasyShare()
let disposed = false
let statusRequest = 0
let healthRequest = 0
let documentsRequest = 0
let askRequest = 0
let retryGeneration = 0

const stopEvents: Array<() => void> = []

interface ChatMessage {
  role: 'user' | 'assistant'
  text: string
  contexts?: KnowledgeContext[]
  pending?: boolean
  failed?: boolean
}

const status = ref<KnowledgeStatus>({ configured: false, loggedIn: false, serverUrl: '', username: '', role: '', mode: '' })
const health = ref<KnowledgeHealth | null>(null)
const statusLoading = ref(true)

const serverUrl = ref('')
const username = ref('')
const password = ref('')
const loginBusy = ref(false)
const loginError = ref('')

const messages = ref<ChatMessage[]>([])
const draft = ref('')
const asking = ref(false)
const listRef = ref<HTMLElement | null>(null)
const inputRef = ref<HTMLInputElement | null>(null)

// 阅读页：引用点击后按 file_id/version_id 取结构化正文，命中块用 block_ids 高亮
const readerOpen = ref(false)
const readerLoading = ref(false)
const readerError = ref('')
const readerView = ref<KnowledgeDocumentView | null>(null)
const readerFocus = ref<string[]>([])
const readerDownloading = ref(false)
const readerNotice = ref('')
// 连续点两条引用时，只让最后一次请求的结果落地
let readerRequest = 0

// 知识库清单：问答与文档两个视图共用同一个登录态
type KnowledgeTab = 'chat' | 'documents'
const activeTab = ref<KnowledgeTab>('chat')
const documents = ref<KnowledgeDocumentSummary[]>([])
const documentsLoading = ref(false)
const documentsError = ref('')
const documentsQuery = ref('')
const documentRetryStates = ref<Record<string, RetryActionState>>({})
const documentRetryCounts = new Map<string, number>()

let documentsTimer: ReturnType<typeof setTimeout> | null = null
const filteredDocuments = computed(() => {
  const query = documentsQuery.value.trim().toLowerCase()
  return query ? documents.value.filter(doc => doc.filename.toLowerCase().includes(query)) : documents.value
})

const suggestions = [
  '出差住宿标准是多少？',
  '报销需要哪些材料？',
  '知识库支持哪些文件格式？',
]
const useSuggestion = (question: string) => {
  draft.value = question
  void nextTick(() => inputRef.value?.focus())
}

const llmLabel = computed(() => health.value?.llm === 'configured' ? 'AI 生成已启用' : health.value?.llm === 'absent' ? '未配置 AI（仅检索）' : '')
// 公司部署下本机地址一定是残留配置：标注出来，别让员工以为自己连着公司知识库
const serverIsLoopback = computed(() => isLoopbackURL(status.value.serverUrl))
// 统一登录：知识会话随客户端账号走，不提供「退出知识服务」（退出客户端账号即失效）
const ssoSession = computed(() => status.value.mode === 'sso')
const accountLoggedIn = computed(() => Boolean(app.currentUser.value.userName))

const refreshStatus = async () => {
  if (disposed) return
  const request = ++statusRequest
  try {
    const result = await core.knowledgeStatus()
    if (!disposed && request === statusRequest) status.value = result
  } catch (e) {
    if (!disposed && request === statusRequest) loginError.value = e instanceof Error ? e.message : String(e)
  } finally {
    if (!disposed && request === statusRequest) statusLoading.value = false
  }
}

// 控制面下发的地址变了 → 宿主已失效旧会话，立刻回登录表单并说明原因
const onTargetChanged = () => {
  resetSessionContent()
  loginError.value = '知识服务地址已由管理员更新，请重新登录'
  void refreshStatus()
}

const probeHealth = async () => {
  const request = ++healthRequest
  if (disposed || !status.value.loggedIn) {
    health.value = null
    return
  }

  try {
    const result = await core.knowledgeHealth()
    if (!disposed && request === healthRequest) health.value = result
  } catch {
    if (!disposed && request === healthRequest) health.value = null
  }
}

// 宿主用客户端账号自动登录知识服务（或随账号登出清掉会话）后广播此事件：
// 无需员工再输密码，页面自己切到已登录态。
const onSessionChanged = async () => {
  resetSessionContent()
  const generation = retryGeneration
  const wasLoggedIn = status.value.loggedIn
  await refreshStatus()
  if (disposed || generation !== retryGeneration) return
  if (status.value.loggedIn) {
    loginError.value = ''
    if (wasLoggedIn && activeTab.value === 'documents') void loadDocuments()
  }
  await probeHealth()
}

// 已配置过服务器地址时回填登录表单
watch(() => status.value.serverUrl, value => {
  if (value && !serverUrl.value) serverUrl.value = value
}, { immediate: true })

// 同步失效旧代际，避免延后清理把换号后刚发起的状态请求一并作废。
// 登录态被 Core 清掉（令牌失效/主动退出）时清空会话消息。
watch(() => status.value.loggedIn, value => {
  if (!value) {
    resetSessionContent()
  } else if (activeTab.value === 'documents') {
    void loadDocuments()
  }
}, { flush: 'sync' })

const submitLogin = async () => {
  if (loginBusy.value) return
  loginError.value = ''
  if (!serverUrl.value.trim() || !username.value.trim() || !password.value) {
    loginError.value = '请填写服务器地址、账号与密码'
    return
  }
  loginBusy.value = true
  const request = ++statusRequest
  try {
    const result = await core.knowledgeLogin(serverUrl.value.trim(), username.value.trim(), password.value)
    if (disposed || request !== statusRequest) return
    status.value = result
    password.value = ''
    await probeHealth()
  } catch (e) {
    if (!disposed && request === statusRequest) loginError.value = e instanceof Error ? e.message : String(e)
  } finally {
    if (!disposed && request === statusRequest) loginBusy.value = false
  }
}

const logout = async () => {
  try {
    await core.knowledgeLogout()
  } catch (e) {
    loginError.value = e instanceof Error ? e.message : String(e)
  }
  await refreshStatus()
}

const scrollToBottom = async () => {
  await nextTick()
  if (listRef.value) listRef.value.scrollTop = listRef.value.scrollHeight
}

const ask = async () => {
  const question = draft.value.trim()
  if (!question || asking.value || !status.value.loggedIn) return
  draft.value = ''
  messages.value.push({ role: 'user', text: question })
  messages.value.push({ role: 'assistant', text: '', pending: true })
  const last = messages.value[messages.value.length - 1]
  const request = ++askRequest
  asking.value = true
  await scrollToBottom()
  let answer = null
  let failMessage = ''
  try {
    answer = await core.knowledgeAsk(question)
  } catch (e) {
    // Core 网关返回的错误信息（如"登录已失效""无法连接知识服务器"）可直接展示
    failMessage = e instanceof Error && e.message ? e.message : ''
  }
  if (disposed || request !== askRequest) return
  if (answer) {
    last.text = answer.answer
    last.contexts = answer.contexts
  } else {
    last.failed = true
    last.text = failMessage || '回答失败，请稍后重试。'
  }
  last.pending = false
  asking.value = false
  // 令牌失效时 Core 已清会话：刷新登录态回到登录页
  await refreshStatus()
  await scrollToBottom()
}

const openReader = async (fileID: string, versionID: string, blockIds: string[] = []) => {
  readerOpen.value = true
  readerLoading.value = true
  readerError.value = ''
  readerView.value = null
  readerFocus.value = blockIds
  readerNotice.value = ''
  readerDownloading.value = false
  const requestId = ++readerRequest
  try {
    const result = await core.knowledgeDocument(fileID, versionID)
    if (disposed || requestId !== readerRequest) return
    readerView.value = result
  } catch (e) {
    if (disposed || requestId !== readerRequest) return
    readerError.value = e instanceof Error ? e.message : '读取原文失败，请稍后重试。'
    // 令牌失效时 Core 已清会话；刷新登录态会关闭阅读页并回到登录表单
    void refreshStatus()
  } finally {
    if (requestId === readerRequest) readerLoading.value = false
  }
}

const openSource = (context: KnowledgeContext) => {
  if (!context.file_id || !context.version_id) return
  void openReader(context.file_id, context.version_id, context.block_ids ?? [])
}

const closeReader = () => {
  readerRequest += 1
  readerOpen.value = false
  readerDownloading.value = false
  // 保留关闭时的正文，让退出过渡完整结束。
}

const downloadSource = async () => {
  const view = readerView.value
  if (!view || readerDownloading.value) return
  const request = readerRequest
  const fileID = view.manifest.file_id || view.document.file_id
  const versionID = view.manifest.version_id || view.document.version_id
  if (!fileID || !versionID) return
  readerDownloading.value = true
  readerNotice.value = ''
  try {
    const saved = await core.knowledgeDownload(
      fileID,
      versionID,
      view.manifest.filename || view.document.filename || '文档',
    )
    if (disposed || request !== readerRequest) return
    if (saved) readerNotice.value = `已保存到 ${saved}`
  } catch (e) {
    if (disposed || request !== readerRequest) return
    readerNotice.value = e instanceof Error ? e.message : '保存失败，请稍后重试。'
  } finally {
    if (!disposed && request === readerRequest) readerDownloading.value = false
  }
}

const formatDate = (value?: string | null) => {
  if (!value) return ''
  return value.replace('T', ' ').slice(0, 16)
}

const snippet = (text: string) => (text.length > 160 ? text.slice(0, 160) + '…' : text)

const scorePercent = (score?: number | null) => (score == null ? '' : `${Math.round(score * 100)}%`)

function clearDocumentPoll() {
  if (documentsTimer !== null) {
    clearTimeout(documentsTimer)
    documentsTimer = null
  }
}

async function loadDocuments(quiet = false) {
  if (disposed || !status.value.loggedIn) return
  const request = ++documentsRequest
  clearDocumentPoll()
  if (!quiet) {
    documentsLoading.value = true
    documentsError.value = ''
  }
  try {
    const result = await core.knowledgeDocuments(200)
    if (disposed || request !== documentsRequest) return
    documentsError.value = ''
    documents.value = result.documents
    for (const [jobId, state] of Object.entries(documentRetryStates.value)) {
      const doc = documents.value.find(item => item.job_id === jobId)
      if (state.phase !== 'pending' && (!doc || doc.status !== 'failed' || (doc.retry_count ?? -1) > (documentRetryCounts.get(jobId) ?? -1))) {
        delete documentRetryStates.value[jobId]; documentRetryCounts.delete(jobId)
      }
    }
    scheduleDocumentPoll()
  } catch (e) {
    if (disposed || request !== documentsRequest) return
    documentsError.value = (quiet ? '状态更新失败，保留上次结果：' : '') + (e instanceof Error ? e.message : '读取文档清单失败，请稍后重试。')
    clearDocumentPoll()
    void refreshStatus()
  } finally {
    if (!disposed && request === documentsRequest) documentsLoading.value = false
  }
}

function scheduleDocumentPoll() {
  clearDocumentPoll()
  if (disposed || activeTab.value !== 'documents' || !status.value.loggedIn) return
  if (!documents.value.some(doc => doc.status === 'queued' || doc.status === 'processing')) return
  documentsTimer = setTimeout(() => { void loadDocuments(true) }, 3000)
}

const switchTab = (tab: KnowledgeTab) => {
  if (activeTab.value === tab) return
  activeTab.value = tab
  if (tab === 'documents') {
    void loadDocuments()
  } else {
    clearDocumentPoll()
  }
}

const openDocument = (doc: KnowledgeDocumentSummary) => {
  if (!doc.ready || !doc.read_version_id) return
  void openReader(doc.file_id, doc.read_version_id)
}

const retryDocument = async (selected: KnowledgeDocumentSummary) => {
  const doc = documents.value.find(item => item.job_id === selected.job_id && item.version_id === selected.version_id)
  const state = documentRetryStates.value[selected.job_id]
  if (disposed || !status.value.loggedIn || !doc || doc.status !== 'failed' || doc.can_retry !== true
    || !Number.isInteger(doc.retry_count) || doc.retry_count! < 0
    || state?.phase === 'pending' || state?.phase === 'accepted') return
  const generation = retryGeneration, jobId = doc.job_id
  documentRetryCounts.set(jobId, doc.retry_count!)
  ++documentsRequest; clearDocumentPoll(); documentsLoading.value = false
  documentRetryStates.value[jobId] = { phase: 'pending', message: '正在提交索引重试…' }
  try {
    const job = await core.knowledgeRetryJob(jobId, doc.retry_count!)
    if (disposed || generation !== retryGeneration) return
    if (!job || job.id !== jobId || job.file_id !== doc.file_id || job.version_id !== doc.version_id) throw new Error('重试响应与当前文档不匹配，请刷新后核对')
    documentRetryStates.value[jobId] = job.status === 'failed'
      ? { phase: 'error', message: '本次索引仍失败：' + (job.error_message || '请刷新任务状态后重试。') }
      : { phase: 'accepted', message: job.status === 'completed' ? '索引已完成，正在刷新文档。' : '索引重试已受理，等待任务状态更新。' }
    // 保留上一成功版本的阅读能力，只更新最新任务进度；重新读取服务端裁决。
    documents.value = documents.value.map(item => item.job_id !== jobId ? item : { ...item,
      status: job.status, stage: job.stage, progress: job.progress, retry_count: job.retry_count,
      error_code: job.error_code, error_message: job.error_message, can_retry: false, updated_at: job.updated_at })
    await loadDocuments(true)
  } catch (e) {
    if (!disposed && generation === retryGeneration) documentRetryStates.value[jobId] = { phase: 'error', message: '索引重试请求失败：' + (e instanceof Error ? e.message : String(e)) }
  } finally { if (!disposed && generation === retryGeneration && !documentsError.value) scheduleDocumentPoll() }
}

watch([() => app.currentUser.value.userId, () => app.currentUser.value.loggedIn, () => app.currentUser.value.features?.knowledge], () => {
  resetSessionContent()
  status.value = { ...status.value, loggedIn: false }
  if (app.currentUser.value.loggedIn && app.currentUser.value.features?.knowledge !== false) void onSessionChanged()
}, { flush: 'sync' })

function resetSessionContent() {
  ++retryGeneration
  documentRetryStates.value = {}; documentRetryCounts.clear()
  ++statusRequest
  loginBusy.value = false
  ++askRequest
  ++documentsRequest
  ++healthRequest
  asking.value = false
  messages.value = []
  health.value = null
  closeReader()
  documents.value = []
  documentsError.value = ''
  documentsLoading.value = false
  clearDocumentPoll()
}

onBeforeUnmount(() => {
  disposed = true
  ++statusRequest
  resetSessionContent()
  stopEvents.forEach(stop => stop())
})

const onMountedPrefill = async () => {
  stopEvents.push(EventsOn('knowledge:target-changed', onTargetChanged))
  stopEvents.push(EventsOn('knowledge:session-changed', onSessionChanged))
  await refreshStatus()
  await probeHealth()
  if (disposed) return
  // 未配置过服务器时自动填好：服务地址来自登录后下发的服务拓扑（控制面登记，
  // 未登记则同主机推导），账号预填当前登录名——员工只差输一次密码。
  if (status.value.configured || status.value.loggedIn) return
  try {
    const endpoints = await core.serviceEndpoints()
    if (endpoints.knowledgeUrl && !serverUrl.value) serverUrl.value = endpoints.knowledgeUrl
  } catch {
    // 未登录（理论上进不到这里）/拉取失败：保持手填，不阻塞登录表单
  }
  if (!username.value && app.currentUser.value.userName) username.value = app.currentUser.value.userName
}

onMounted(onMountedPrefill)
</script>

<template>
  <div v-content-motion="statusLoading ? 'loading' : status.loggedIn ? activeTab : 'login'" class="knowledge-panel">
    <header class="workspace-header">
      <div>
        <span class="section-label">知识</span>
        <h1>知识库</h1>
        <p>向公司知识库提问，或浏览已入库文档与引用原文。</p>
      </div>
    </header>

    <Transition v-bind="presenceMotion" name="es-fade">
    <div v-if="loginError" class="alert" role="alert">
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 9v4m0 4h.01M10 3.8 2.6 17a2 2 0 0 0 1.8 3h15.2a2 2 0 0 0 1.8-3L14 3.8a2.3 2.3 0 0 0-4 0Z"/></svg>
      <span class="alert-copy"><b>{{ loginError }}</b></span>
      <button type="button" aria-label="关闭" @click="loginError = ''">×</button>
    </div>
    </Transition>

    <!-- 登录表单：未配置或未登录 -->
    <div v-if="!statusLoading && !status.loggedIn" class="card knowledge-login-card">
      <div class="card-header">
        <h2>连接公司知识服务器</h2>
      </div>
      <p v-if="accountLoggedIn" class="knowledge-login-hint">
        会先用客户端账号自动登录知识服务；仍要求输密码，可能是知识服务未接入统一登录，或客户端登录已过期（退出后重新登录即可）。
      </p>
      <form class="knowledge-login-form" @submit.prevent="submitLogin">
        <div class="setting-row">
          <label class="setting-label" for="knowledgeServer">服务器地址</label>
          <p class="setting-hint">已自动填写公司服务器；如有出入请联系管理员</p>
          <input
            id="knowledgeServer"
            v-model="serverUrl"
            class="setting-input"
            type="text"
            autocomplete="url"
            placeholder="http://192.168.1.10:8000"
          />
        </div>
        <div class="setting-row">
          <label class="setting-label" for="knowledgeUser">账号</label>
          <input
            id="knowledgeUser"
            v-model="username"
            class="setting-input"
            type="text"
            autocomplete="username"
            placeholder="你的账号"
          />
        </div>
        <div class="setting-row">
          <label class="setting-label" for="knowledgePassword">密码</label>
          <input
            id="knowledgePassword"
            v-model="password"
            class="setting-input"
            type="password"
            autocomplete="current-password"
            placeholder="你的密码"
          />
        </div>
        <button v-content-motion="loginBusy" class="primary-button knowledge-login-submit" type="submit" :disabled="loginBusy">
          {{ loginBusy ? '正在连接…' : '登录' }}
        </button>
      </form>
    </div>

    <!-- 已登录：问答 / 文档 -->
    <template v-else-if="status.loggedIn">
      <div class="knowledge-session-bar">
        <div class="knowledge-chat-meta">
          <strong>{{ status.username }}</strong>
          <span class="knowledge-chat-server">{{ status.serverUrl }}</span>
        </div>
        <div class="knowledge-chat-badges">
          <span
            v-if="ssoSession"
            class="knowledge-badge"
            title="已随客户端账号自动登录；退出客户端账号后知识会话一并失效"
          >统一登录</span>
          <span
            v-if="serverIsLoopback"
            class="knowledge-badge"
            title="当前连的是本机回环地址，公司部署下连不到知识服务：请联系管理员获取公司地址后重新登录"
          >本机地址</span>
          <span v-if="health" class="knowledge-badge" :title="health.records == null ? '索引数量暂未统计' : `${health.records} 个索引块`">{{ health.documents == null ? '文档数量待统计' : `${health.documents} 份文档` }}</span>
          <span v-if="llmLabel" class="knowledge-badge">{{ llmLabel }}</span>
          <button v-if="!ssoSession" class="text-button" type="button" @click="logout">退出登录</button>
        </div>
      </div>

      <div class="knowledge-tabs" role="tablist" aria-label="知识库视图">
        <button
          :class="{ active: activeTab === 'chat' }"
          type="button"
          role="tab"
          :aria-selected="activeTab === 'chat'"
          @click="switchTab('chat')"
        >问答</button>
        <button
          :class="{ active: activeTab === 'documents' }"
          type="button"
          role="tab"
          :aria-selected="activeTab === 'documents'"
          @click="switchTab('documents')"
        >文档</button>
      </div>

      <div v-if="activeTab === 'chat'" class="card knowledge-chat-card">
      <div ref="listRef" class="knowledge-message-list" role="log" aria-live="polite">
        <div v-if="!messages.length" class="knowledge-empty">
          <span class="knowledge-empty-glyph" aria-hidden="true">
            <svg viewBox="0 0 24 24"><path d="M12 4.5C10.5 3.5 8.5 3 6 3v15c2.5 0 4.5.5 6 1.5 1.5-1 3.5-1.5 6-1.5V3c-2.5 0-4.5.5-6 1.5Z"/><path d="M12 4.5v15"/></svg>
          </span>
          <strong>问一个问题，答案会带引用来源</strong>
          <p>从公司知识库里检索，回答下方会列出引用的文档。</p>
          <div class="knowledge-suggestions">
            <button v-for="question in suggestions" :key="question" type="button" @click="useSuggestion(question)">{{ question }}</button>
          </div>
        </div>
        <div v-for="(message, index) in messages" :key="index" :class="['knowledge-message', message.role]">
          <div v-if="message.role === 'user'" class="knowledge-bubble">{{ message.text }}</div>
          <div v-content-motion="message.pending ? 'pending' : message.failed ? 'error' : 'ready'" v-else class="knowledge-answer">
            <p v-if="message.pending" class="knowledge-pending">
              <span class="knowledge-spinner" aria-hidden="true" />正在检索知识库…
            </p>
            <template v-else>
              <p :class="['knowledge-answer-text', { failed: message.failed }]">{{ message.text }}</p>
              <details v-if="message.contexts?.length" class="knowledge-sources">
                <summary>引用 {{ message.contexts.length }} 条来源</summary>
                <ul>
                  <li v-for="(context, i) in message.contexts" :key="i">
                    <button
                      class="knowledge-source"
                      type="button"
                      :disabled="!context.file_id || !context.version_id"
                      :title="context.file_id && context.version_id ? '打开原文并定位到引用位置' : '这条引用没有关联原文件'"
                      @click="openSource(context)"
                    >
                      <span class="knowledge-source-head">
                        <strong>{{ context.filename || context.doc_id || '未命名文档' }}</strong>
                        <span v-if="scorePercent(context.score)" class="knowledge-source-score">{{ scorePercent(context.score) }}</span>
                        <span v-if="formatDate(context.ingested_at)" class="knowledge-source-date">{{ formatDate(context.ingested_at) }}</span>
                      </span>
                      <span class="knowledge-source-snippet">{{ snippet(context.text) }}</span>
                      <span v-if="context.file_id && context.version_id" class="knowledge-source-open">查看原文 →</span>
                    </button>
                  </li>
                </ul>
              </details>
            </template>
          </div>
        </div>
      </div>

      <form class="knowledge-composer" @submit.prevent="ask">
        <input
          v-model="draft"
          class="knowledge-input"
          type="text"
          maxlength="500"
          placeholder="输入问题，回车发送"
          :disabled="asking"
          ref="inputRef"
          @keydown.enter.exact.prevent="ask"
        />
        <button class="primary-button" type="submit" :disabled="asking || !draft.trim()">
          {{ asking ? '思考中…' : '提问' }}
        </button>
      </form>
      </div>

      <KnowledgeDocumentList
        v-else
        :documents="filteredDocuments"
        :total="documents.length"
        :query="documentsQuery"
        :loading="documentsLoading"
        :error="documentsError"
        :retry-states="documentRetryStates"
        @retry="retryDocument"
        @update:query="documentsQuery = $event"
        @refresh="loadDocuments()"
        @open="openDocument"
        @clear-error="documentsError = ''"
      />
    </template>

    <!-- 状态加载中 -->
    <div v-else class="knowledge-loading">正在获取登录状态…</div>

    <Teleport to="body">
      <Transition v-bind="presenceMotion" name="es-dialog">
      <KnowledgeReader
        v-if="readerOpen"
        :view="readerView"
        :loading="readerLoading"
        :error="readerError"
        :focus-block-ids="readerFocus"
        :downloading="readerDownloading"
        :notice="readerNotice"
        @close="closeReader"
        @download="downloadSource"
      />
      </Transition>
    </Teleport>
  </div>
</template>
