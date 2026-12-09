<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { CloudTransferBatch, DriveBatchOperation } from '../types/core'

const props = defineProps<{ operation?: DriveBatchOperation | null; download?: CloudTransferBatch | null; preparing?: boolean }>()
const emit = defineEmits<{ stop: []; retry: []; close: []; closeDownload: [] }>()
const limit = ref(20)
watch(() => [props.operation?.id, props.download?.batchId], () => { limit.value = 20 })
const processed = computed(() => props.operation ? props.operation.succeededCount + props.operation.failedCount + props.operation.stoppedCount : 0)
const verb = computed(() => props.operation?.action === 'delete' ? '删除' : '移动')
const issues = computed(() => props.operation?.issues.slice(0, limit.value) ?? [])
</script>

<template>
  <section v-if="operation" class="drive-operation-result" aria-label="批量文件操作结果">
    <header class="drive-operation-head">
      <div role="status" aria-live="polite">
        <strong>{{ operation.preparing ? '正在整理所选文件…' : operation.running ? `正在${verb}` : `${verb}结果` }}</strong>
        <span>{{ operation.succeededCount }} 项成功<template v-if="operation.failedCount">，{{ operation.failedCount }} 项失败</template><template v-if="operation.stoppedCount">，{{ operation.stoppedCount }} 项未执行</template></span>
      </div>
      <button v-if="operation.running" class="secondary-button compact" type="button" :disabled="operation.stopRequested" @click="emit('stop')">{{ operation.stopRequested ? '正在停止…' : '停止后续操作' }}</button>
      <template v-else>
        <button v-if="operation.failedCount + operation.stoppedCount" class="secondary-button compact" type="button" @click="emit('retry')">重试未完成项</button>
        <button class="text-button" type="button" aria-label="关闭批量操作结果" @click="emit('close')">关闭</button>
      </template>
    </header>
    <progress v-if="operation.running && !operation.preparing" class="drive-operation-progress" :max="Math.max(1, operation.items.length)" :value="processed" aria-label="批量文件处理进度" />
    <p v-if="operation.running && !operation.preparing" class="drive-operation-hint">{{ processed }} / {{ operation.items.length }} 项已处理。停止后，当前请求会先完成。</p>
    <details v-if="operation.issues.length" class="drive-operation-details">
      <summary>查看 {{ operation.issues.length }} 项未完成的文件和原因</summary>
      <ul class="drive-operation-issues" tabindex="0" aria-label="未完成的文件与原因">
        <li v-for="item in issues" :key="item.operationId"><strong>{{ item.key }}</strong><span>{{ item.error }}</span></li>
      </ul>
      <button v-if="operation.issues.length > limit" class="text-button" type="button" @click="limit += 100">显示更多（剩余 {{ operation.issues.length - limit }} 项）</button>
    </details>
  </section>

  <section v-if="preparing || download" class="drive-operation-result" aria-label="批量下载准备结果">
    <p v-if="preparing" role="status">正在准备下载目录和文件任务…</p>
    <template v-else-if="download">
      <header class="drive-operation-head">
        <div role="status"><strong>{{ download.queuedFiles ? '已加入下载队列' : '目录准备完成' }}</strong><span>{{ download.queuedFiles }} 个文件，{{ download.directoryCount }} 个文件夹</span></div>
        <button class="text-button" type="button" aria-label="关闭下载准备结果" @click="emit('closeDownload')">关闭</button>
      </header>
      <p class="drive-operation-destination">保存到 <code>{{ download.targetPath }}</code></p>
      <p v-if="download.queuedFiles" class="drive-operation-hint">每个文件的进度、暂停和重试可在「活动」与「传输」中查看。</p>
      <details v-if="download.failures.length" class="drive-operation-details">
        <summary>{{ download.failures.length }} 项未能加入下载</summary>
        <ul class="drive-operation-issues" tabindex="0" aria-label="未能下载的文件与原因"><li v-for="item in download.failures.slice(0, limit)" :key="item.key"><strong>{{ item.key }}</strong><span>{{ item.error }}</span></li></ul>
        <button v-if="download.failures.length > limit" class="text-button" type="button" @click="limit += 100">显示更多</button>
      </details>
    </template>
  </section>
</template>
