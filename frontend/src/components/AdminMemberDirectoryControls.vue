<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import type { ManagedUserQuery } from '../types/core'

const props = defineProps<{ query: ManagedUserQuery; total: number; busy: boolean }>()
const emit = defineEmits<{ query: [value: ManagedUserQuery] }>()
const id = useId()
const keyword = ref(props.query.keyword)
const status = ref(props.query.status)
const pages = computed(() => Math.max(1, Math.ceil(props.total / props.query.pageSize)))
watch(() => props.query, query => { keyword.value = query.keyword; status.value = query.status })
const submitSearch = () => {
  if (!props.busy) emit('query', { ...props.query, pageNum: 1, keyword: keyword.value.trim(), status: status.value })
}
const clear = () => {
  if (props.busy) return
  keyword.value = ''; status.value = ''
  submitSearch()
}
const page = (pageNum: number) => {
  if (!props.busy && pageNum >= 1 && pageNum <= pages.value) emit('query', { ...props.query, pageNum })
}
</script>

<template>
  <div class="admin-member-controls">
    <search class="admin-member-search">
      <form action="#" method="get" :aria-labelledby="`${id}-label`" @submit.prevent="submitSearch">
        <label :for="`${id}-keyword`"><span :id="`${id}-label`">查找成员</span>
          <input :id="`${id}-keyword`" v-model="keyword" class="setting-input" type="search" name="keyword" maxlength="100" placeholder="输入姓名或账号" enterkeyhint="search" autocomplete="off" autocorrect="off" autocapitalize="none" :spellcheck="false" :readonly="busy" />
        </label>
        <label :for="`${id}-status`">账号状态
          <select :id="`${id}-status`" v-model="status" class="setting-input" name="status" :disabled="busy"><option value="">全部</option><option value="0">正常</option><option value="1">已停用</option></select>
        </label>
        <button class="secondary-button compact" type="submit" :aria-disabled="busy">查找</button>
        <button v-if="keyword || status || query.keyword || query.status" class="text-button" type="button" :aria-disabled="busy" @click="clear">清除筛选</button>
      </form>
    </search>
    <nav class="admin-user-pagination" aria-label="成员分页">
      <span role="status" aria-atomic="true">共 {{ total }} 位 · 第 {{ query.pageNum }} / {{ pages }} 页</span>
      <button class="secondary-button compact" type="button" :aria-disabled="busy || query.pageNum <= 1" @click="page(query.pageNum - 1)">上一页</button>
      <button class="secondary-button compact" type="button" :aria-disabled="busy || query.pageNum >= pages" @click="page(query.pageNum + 1)">下一页</button>
    </nav>
  </div>
</template>
