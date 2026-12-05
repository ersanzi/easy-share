<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import { vContentMotion } from '../directives/contentMotion'
import type { RetryActionState, TransferTask } from '../types/core'
import { taskCanRetry, taskKind, taskStatusLabel } from '../utils/tasks'

const props = defineProps<{ task: TransferTask; state?: RetryActionState }>()
const emit = defineEmits<{ retry: [id: string] }>()
const id = useId()
const root = ref<HTMLElement | null>(null)
const isCloud = computed(() => ['cloud_upload', 'cloud_download'].includes(taskKind(props.task)))
const relevant = computed(() => isCloud.value && (['interrupted', 'failed', 'paused', 'waiting_network', 'queued'].includes(props.task.status) || !!props.state))
const eligible = computed(() => taskCanRetry(props.task))
const locked = computed(() => props.state?.phase === 'pending' || props.state?.phase === 'accepted')
const label = computed(() => props.task.retryMode === 'resume_or_restart' ? '继续上传' : '重新下载')
const explanation = computed(() => {
  if (props.task.retryReason && !eligible.value) return props.task.retryReason
  if (!eligible.value) return '此任务暂不可恢复，请刷新任务状态或重新发起传输。'
  return props.task.retryMode === 'resume_or_restart'
    ? '先核对源文件与云端版本；可用分片继续上传，无法复用时重新上传。'
    : '从头重新下载到临时文件；旧下载片段不会作为续传数据。'
})
const retry = () => { if (eligible.value && !locked.value) emit('retry', props.task.id) }
watch(() => [eligible.value, relevant.value], async () => {
  // 只有当前按钮确实消失时才接住焦点；后台更新不抢走其他位置的焦点。
  const focused = root.value?.contains(document.activeElement)
  await nextTick()
  if (focused && !root.value?.contains(document.activeElement)) root.value?.focus()
}, { flush: 'pre' })
</script>

<template>
  <div ref="root" class="task-recovery" tabindex="-1" :aria-label="task.fileName + '：' + taskStatusLabel(task.status)">
    <template v-if="relevant">
      <p :id="id + '-hint'" class="task-recovery-hint">{{ explanation }}</p>
      <button v-if="eligible" class="secondary-button compact task-retry-button" type="button" :aria-disabled="locked" :aria-describedby="id + '-hint'" @click="retry">{{ state?.phase === 'pending' ? '提交中…' : state?.phase === 'accepted' ? '等待状态更新…' : label }}</button>
    </template>
    <p v-content-motion="state?.message" role="status" aria-live="polite" class="task-recovery-notice">{{ state?.phase !== 'error' ? state?.message : '' }}</p>
    <p v-if="state?.phase === 'error'" role="alert" class="task-recovery-error">{{ state.message }}</p>
  </div>
</template>

