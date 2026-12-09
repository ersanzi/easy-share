<script setup lang="ts">
import { computed } from 'vue'
import { vContentMotion } from '../directives/contentMotion'
import type { RetryActionState, TransferTask } from '../types/core'
import type { BatchTaskSummary } from '../utils/tasks'
import TaskRetryControl from './TaskRetryControl.vue'
import { core } from '../services/core'
import {
  compareTasks,
  formatBytes,
  formatErrorDetail,
  formatTaskDuration,
  taskActionLabel,
  taskAmountLabel,
  taskDirectionPath,
  summarizeBatchTasks,
  taskIsTerminal,
  taskKind,
  taskKindLabel,
  taskPriority,
  taskProgress,
  taskDisplayStatus,
  taskTimestamp,
} from '../utils/tasks'

const props = withDefaults(defineProps<{ tasks: TransferTask[]; retryStates?: Record<string, RetryActionState>; controlStates?: Record<string, RetryActionState> }>(), { retryStates: () => ({}), controlStates: () => ({}) })
defineEmits<{
  accept: [id: string]
  acceptAs: [id: string]
  reject: [id: string]
  clear: []
  delete: [id: string]
  retry: [id: string]
  pause: [id: string]
  cancel: [id: string]
}>()

interface BatchGroup extends BatchTaskSummary {
  type: 'batch'
  id: string
  batchId: string
  tasks: TransferTask[]
}

interface SingleTask {
  type: 'task'
  id: string
  task: TransferTask
  priority: number
  timestamp: number
}

type DisplayEntry = BatchGroup | SingleTask

const displayEntries = computed<DisplayEntry[]>(() => {
  const grouped = new Map<string, TransferTask[]>()
  const singles: TransferTask[] = []

  for (const task of props.tasks) {
    if (!task.batchId) {
      singles.push(task)
      continue
    }
    const items = grouped.get(task.batchId) ?? []
    items.push(task)
    grouped.set(task.batchId, items)
  }

  const entries: DisplayEntry[] = []
  for (const [batchId, batchTasks] of grouped) {
    if (batchTasks.length < 2) {
      singles.push(...batchTasks)
      continue
    }
    const tasks = [...batchTasks].sort(compareTasks)
    entries.push({
      type: 'batch',
      id: `batch:${batchId}`,
      batchId,
      tasks,
      ...summarizeBatchTasks(tasks),
    })
  }

  for (const task of singles) {
    entries.push({
      type: 'task',
      id: `task:${task.id}`,
      task,
      priority: taskPriority(task),
      timestamp: taskTimestamp(task),
    })
  }

  return entries.sort((left, right) =>
    left.priority - right.priority ||
    right.timestamp - left.timestamp ||
    left.id.localeCompare(right.id))
})

const hasHistory = computed(() => props.tasks.some(task => taskIsTerminal(task.status)))

const batchProgress = (group: BatchGroup) => group.totalBytes
  ? Math.max(0, Math.min(100, Math.round(group.transferredBytes / group.totalBytes * 100)))
  : group.completedCount === group.tasks.length ? 100 : 0

const batchLabel = (group: BatchGroup) => {
  const total = group.tasks.length
  if (group.completedCount === total) return `已完成 ${total} 个文件`
  if (group.interruptedCount) return `${group.completedCount}/${total} 完成 · ${group.interruptedCount} 已中断`
  if (group.failedCount > 0 && group.activeCount === 0 && group.completedCount + group.failedCount === total) {
    return `${group.completedCount} 完成 · ${group.failedCount} 未完成`
  }
  return `${group.completedCount}/${total} 完成`
}

const openFile = (task: TransferTask) => {
  if (task.localPath) void core.openFile(task.localPath)
}

const showInFolder = (task: TransferTask) => {
  if (task.localPath) void core.showInFolder(task.localPath)
}

const openFolder = () => {
  void core.openReceiveFolder()
}

const canConfirmReceive = (task: TransferTask) =>
  task.status === 'pending' && taskKind(task) === 'lan_receive'
</script>

<template>
  <section class="card transfer-panel">
    <header class="card-header">
      <div>
        <span class="section-label">活动</span>
        <h2>全部任务</h2>
      </div>
      <div class="header-actions">
        <button class="text-button" type="button" @click="openFolder">打开接收文件夹</button>
        <button v-if="hasHistory" class="text-button" type="button" @click="$emit('clear')">清除历史</button>
        <span class="count-badge">{{ tasks.length }} 项</span>
      </div>
    </header>

    <div v-if="!tasks.length" class="empty-state compact-empty">
      <span class="empty-illustration file-stack">
        <svg viewBox="0 0 24 24"><path d="M7 3h7l4 4v14H7z"/><path d="M14 3v5h5M10 13h5M10 17h5"/></svg>
      </span>
      <strong>暂无任务</strong>
      <p>局域网传输与云端上传下载会统一显示在这里。</p>
    </div>

    <div v-else class="transfer-list">
      <!-- 事件流以新对象替换任务；未变化的行复用 VNode，进度更新不重建整张长表。 -->
      <template v-for="entry in displayEntries" :key="entry.id" v-memo="[entry.type === 'task' ? entry.task : entry, entry.type === 'task' ? retryStates[entry.task.id] : JSON.stringify(entry.tasks.map(item => retryStates[item.id]))]">
        <div v-if="entry.type === 'batch'" class="batch-group">
          <div class="batch-header">
            <div class="batch-info">
              <svg class="batch-icon" viewBox="0 0 24 24"><path d="M4 4h6l2 2h8v14H4z"/><path d="M4 10h16"/></svg>
              <div>
                <strong>{{ taskActionLabel(entry.tasks[0]) }}</strong>
                <span class="batch-summary">{{ batchLabel(entry) }} · {{ formatBytes(entry.totalBytes) }}</span>
              </div>
            </div>
            <span class="batch-percent">{{ batchProgress(entry) }}%</span>
          </div>
          <div class="batch-track" role="progressbar" :aria-valuenow="batchProgress(entry)" aria-valuemin="0" aria-valuemax="100">
            <i :style="{ transform: `scaleX(${batchProgress(entry) / 100})` }" />
          </div>
          <div class="batch-items">
            <article v-for="item in entry.tasks" :key="item.id" v-memo="[item, retryStates[item.id]]" class="transfer-row compact" :data-task-id="item.id">
              <div class="file-icon" aria-hidden="true">
                <svg viewBox="0 0 24 24"><path d="M6 2h8l5 5v15H6z"/><path d="M14 2v6h6"/></svg>
                <span :class="['task-kind-marker', taskKind(item)]"><svg viewBox="0 0 16 16"><path :d="taskDirectionPath(item)"/></svg></span>
              </div>
              <div class="transfer-content">
                <div class="transfer-heading">
                  <div><strong>{{ item.fileName }}</strong><span>{{ taskAmountLabel(item) }}</span></div>
                  <span v-content-motion="item.status" :class="['task-status', item.status]">{{ taskDisplayStatus(item) }}</span>
                </div>
                <div class="transfer-meta">
                  <span>{{ taskProgress(item) }}%</span>
                  <span v-if="item.speed > 0 && item.status === 'running'" class="speed-active">{{ formatBytes(item.speed) }}/s</span>
                  <span v-if="formatTaskDuration(item)" class="duration-text">用时 {{ formatTaskDuration(item) }}</span>
                  <span v-if="item.error" class="inline-error" :title="formatErrorDetail(item)">{{ item.error }}</span>
                  <div v-if="canConfirmReceive(item)" class="row-actions">
                    <button class="secondary-button compact" type="button" @click="$emit('reject', item.id)">拒绝</button>
                    <button class="secondary-button compact" type="button" @click="$emit('acceptAs', item.id)">另存</button>
                    <button class="primary-button compact" type="button" @click="$emit('accept', item.id)">接收</button>
                  </div>
                  <div v-if="item.status === 'completed' && item.localPath" class="row-actions">
                    <button class="secondary-button compact" type="button" @click="openFile(item)">打开</button>
                    <button class="secondary-button compact" type="button" @click="showInFolder(item)">打开所在文件夹</button>
                  </div>
                  <button v-if="taskIsTerminal(item.status)" class="delete-btn" type="button" :aria-label="`删除记录 ${item.fileName}`" @click="$emit('delete', item.id)">×</button>
                </div>
                <TaskRetryControl :task="item" :state="retryStates[item.id]" :control-state="controlStates[item.id]" @retry="$emit('retry', $event)" @pause="$emit('pause', $event)" @cancel="$emit('cancel', $event)" />
              </div>
            </article>
          </div>
        </div>

        <article v-else class="transfer-row" :data-task-id="entry.task.id">
          <div class="file-icon" aria-hidden="true">
            <svg viewBox="0 0 24 24"><path d="M6 2h8l5 5v15H6z"/><path d="M14 2v6h6"/></svg>
            <span :class="['task-kind-marker', taskKind(entry.task)]">
              <svg viewBox="0 0 16 16"><path :d="taskDirectionPath(entry.task)"/></svg>
            </span>
          </div>
          <div class="transfer-content">
            <div class="transfer-heading">
              <div>
                <strong>{{ entry.task.fileName }}</strong>
                <span>{{ taskActionLabel(entry.task) }} · {{ taskAmountLabel(entry.task) }}</span>
              </div>
              <span v-content-motion="entry.task.status" :class="['task-status', entry.task.status]">{{ taskDisplayStatus(entry.task) }}</span>
            </div>
            <div class="progress-track" role="progressbar" :aria-valuenow="taskProgress(entry.task)" aria-valuemin="0" aria-valuemax="100">
              <i :style="{ transform: `scaleX(${taskProgress(entry.task) / 100})` }" />
            </div>
            <div class="transfer-meta">
              <span>{{ taskProgress(entry.task) }}%</span>
              <span v-if="entry.task.speed > 0 && entry.task.status === 'running'" class="speed-active">{{ formatBytes(entry.task.speed) }}/s</span>
              <span v-if="formatTaskDuration(entry.task)" class="duration-text">用时 {{ formatTaskDuration(entry.task) }}</span>
              <span v-if="entry.task.error" class="inline-error">{{ entry.task.error }}</span>
              <div v-if="canConfirmReceive(entry.task)" class="row-actions">
                <button class="secondary-button compact" type="button" @click="$emit('reject', entry.task.id)">拒绝</button>
                <button class="secondary-button compact" type="button" @click="$emit('acceptAs', entry.task.id)">另存</button>
                <button class="primary-button compact" type="button" @click="$emit('accept', entry.task.id)">接收</button>
              </div>
              <div v-if="entry.task.status === 'completed' && entry.task.localPath" class="row-actions">
                <button class="secondary-button compact" type="button" @click="openFile(entry.task)">打开文件</button>
                <button class="secondary-button compact" type="button" @click="showInFolder(entry.task)">打开所在文件夹</button>
              </div>
              <button v-if="taskIsTerminal(entry.task.status)" class="delete-btn" type="button" :aria-label="`删除记录 ${entry.task.fileName}`" @click="$emit('delete', entry.task.id)">×</button>
            </div>
            <TaskRetryControl :task="entry.task" :state="retryStates[entry.task.id]" :control-state="controlStates[entry.task.id]" @retry="$emit('retry', $event)" @pause="$emit('pause', $event)" @cancel="$emit('cancel', $event)" />
          </div>
        </article>
      </template>
    </div>
  </section>
</template>
