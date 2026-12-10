<script setup lang="ts">
defineProps<{ page: number; count: number; loading: boolean; indexing: boolean; previous: boolean; next: boolean; failed?: boolean; legacy?: boolean; notice?: string }>()
defineEmits<{ first: []; previous: []; next: [] }>()
</script>

<template>
  <nav class="drive-pagination" aria-label="文件分页">
    <span class="drive-page-status" role="status" aria-live="polite">{{ failed ? '文件未能读取' : indexing ? '正在整理历史文件…' : loading ? '正在读取文件…' : `第 ${page} 页 · 本页 ${count} 项` }}<small v-if="notice">{{ notice }}</small><small v-else-if="legacy">兼容模式</small></span>
    <div class="drive-page-actions">
      <button class="text-button" type="button" :disabled="loading || page === 1" @click="$emit('first')">第一页</button>
      <button class="secondary-button compact" type="button" :disabled="loading || !previous" @click="$emit('previous')">上一页</button>
      <button class="secondary-button compact" type="button" :disabled="loading || !next" @click="$emit('next')">下一页</button>
    </div>
  </nav>
</template>
