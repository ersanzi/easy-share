<script setup lang="ts">
import { presenceMotion, vContentMotion } from '../directives/contentMotion'
import { computed, nextTick, watch } from 'vue'
import type { KnowledgeDocumentSummary, RetryActionState } from '../types/core'

const props = withDefaults(defineProps<{
  documents: KnowledgeDocumentSummary[]
  total: number
  query: string
  loading: boolean
  error: string
  retryStates?: Record<string, RetryActionState>
}>(), { retryStates: () => ({}) })
const emit = defineEmits<{
  'update:query': [value: string]
  refresh: []
  open: [doc: KnowledgeDocumentSummary]
  'clear-error': []
  retry: [doc: KnowledgeDocumentSummary]
}>()

const hasQuery = computed(() => props.query.trim().length > 0)
const formatDate = (value?: string | null) => value ? value.replace('T', ' ').slice(0, 16) : ''

const documentMeta = (doc: KnowledgeDocumentSummary) => {
  const parts: string[] = []
  if (doc.chunks) parts.push(`${doc.chunks} 块`)
  const date = doc.processed_at || doc.updated_at
  if (date) parts.push(formatDate(date))
  if (doc.owner) parts.push(doc.owner)
  return parts.join(' · ')
}

const documentStatusLabel = (doc: KnowledgeDocumentSummary) => {
  if (doc.status === 'queued') return '排队中'
  if (doc.status === 'processing') return doc.progress > 0 ? `处理中 ${doc.progress}%` : '处理中'
  if (doc.status === 'failed') return doc.ready ? '更新失败' : '入库失败'
  return '已入库'
}

const documentStatusClass = (doc: KnowledgeDocumentSummary) => {
  if (doc.status === 'completed') return 'is-ready'
  if (doc.status === 'failed') return doc.ready ? 'is-warn' : 'is-failed'
  return 'is-busy'
}

const onQuery = (event: Event) => {
  emit('update:query', (event.target as HTMLInputElement).value)
}

const retryable = (doc: KnowledgeDocumentSummary) => doc.status === 'failed' && doc.can_retry === true && Number.isInteger(doc.retry_count) && doc.retry_count! >= 0
const retryLocked = (doc: KnowledgeDocumentSummary) => ['pending', 'accepted'].includes(props.retryStates[doc.job_id]?.phase ?? '')
const retryReason = (doc: KnowledgeDocumentSummary) => {
  if (doc.error_code === 'SourceWithdrawn') return '源文件已撤回，请核对网盘文件后重新发起入库。'
  if (doc.error_code === 'Superseded') return '已有更新版本，请查看最新文档任务。'
  if (doc.status === 'queued' || doc.status === 'processing') return '正在等待或处理索引；已有成功版本仍可阅读。'
  if (doc.status === 'completed') return '索引已完成，请刷新文档清单。'
  if (!retryable(doc)) return '当前任务不可重试，请刷新权限与任务状态，或联系管理员。'
  return '重新处理当前版本并更新索引；已有成功版本仍可阅读。'
}
const retry = (doc: KnowledgeDocumentSummary) => { if (retryable(doc) && !retryLocked(doc)) emit('retry', doc) }

watch(() => [props.documents, props.retryStates], async () => {
  const focused = document.activeElement as HTMLElement | null
  const row = focused?.closest<HTMLElement>('.knowledge-doc-entry')
  await nextTick()
  if (row?.isConnected && focused && !focused.isConnected) row.focus()
}, { deep: true, flush: 'pre' })
</script>

<template>
  <div v-content-motion="loading && !documents.length ? 'loading' : error ? 'error' : documents.length ? 'ready' : 'empty'" :aria-busy="loading" class="card knowledge-doc-card">
    <div class="knowledge-doc-toolbar">
      <div>
        <h2>知识文档</h2>
        <p>共 {{ total }} 份；有成功版本的文档可打开原文。</p>
      </div>
      <div class="knowledge-doc-actions">
        <input
          :value="query"
          class="knowledge-doc-search"
          type="search"
          placeholder="搜索文件名"
          aria-label="搜索文档"
          @input="onQuery"
        />
        <button class="text-button" type="button" :disabled="loading" @click="emit('refresh')">
          {{ loading ? '正在刷新…' : '刷新' }}
        </button>
      </div>
    </div>

    <Transition v-bind="presenceMotion" name="es-fade">
    <div v-if="error" class="alert" role="alert">
      <span class="alert-copy"><b>{{ error }}</b></span>
      <button type="button" aria-label="关闭" @click="emit('clear-error')">×</button>
    </div>
    </Transition>

    <div v-if="loading && !documents.length" class="knowledge-loading">正在读取文档清单…</div>
    <div v-else-if="error && !documents.length" class="knowledge-doc-empty">
      <strong>文档清单暂不可用</strong>
      <p>请重试后再查看知识库内容。</p>
    </div>
    <div v-else-if="!documents.length" class="knowledge-doc-empty">
      <strong>{{ hasQuery ? '没有匹配的文档' : '知识库还没有文档' }}</strong>
      <p>{{ hasQuery ? '换个关键词试试。' : '管理员把文件放入知识库后，这里会出现。' }}</p>
    </div>
    <ul v-else class="knowledge-doc-list">
      <li v-for="doc in documents" :key="doc.file_id" class="knowledge-doc-entry" tabindex="-1" :aria-label="doc.filename" :data-job-id="doc.job_id">
        <button
          class="knowledge-doc-row"
          type="button"
          :disabled="!doc.ready || !doc.read_version_id"
          :title="doc.ready ? '打开原文' : '文档还没有可读版本'"
          @click="emit('open', doc)"
        >
          <span class="knowledge-doc-main">
            <span class="knowledge-doc-title">{{ doc.filename }}</span>
            <span class="knowledge-doc-meta">{{ documentMeta(doc) }}</span>
            <span v-if="doc.status === 'failed' && doc.error_message" class="knowledge-doc-error">{{ doc.error_message }}</span>
            <span v-else-if="doc.status === 'failed' && doc.ready" class="knowledge-doc-error">最近一次更新失败，当前可读上一版。</span>
          </span>
          <span v-content-motion="doc.status" :class="['knowledge-doc-status', documentStatusClass(doc)]">{{ documentStatusLabel(doc) }}</span>
        </button>
        <div v-if="doc.status === 'failed' || retryStates[doc.job_id]" class="knowledge-doc-recovery">
          <p class="task-recovery-hint">{{ retryReason(doc) }}</p>
          <button v-if="retryable(doc) || ['pending', 'accepted'].includes(retryStates[doc.job_id]?.phase ?? '')" class="secondary-button compact knowledge-retry-button" type="button" :aria-disabled="retryLocked(doc) || !retryable(doc)" @click="retry(doc)">{{ retryStates[doc.job_id]?.phase === 'pending' ? '提交中…' : retryStates[doc.job_id]?.phase === 'accepted' ? '等待任务更新…' : '重试索引' }}</button>
          <p v-if="retryStates[doc.job_id]?.phase === 'error'" class="knowledge-retry-error" role="alert">{{ retryStates[doc.job_id]?.message }}</p>
        </div>
        <p v-content-motion="retryStates[doc.job_id]?.message" role="status" aria-live="polite" class="knowledge-retry-notice">{{ retryStates[doc.job_id]?.phase !== 'error' ? retryStates[doc.job_id]?.message : '' }}</p>
      </li>
    </ul>
  </div>
</template>
