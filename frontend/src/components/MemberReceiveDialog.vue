<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import type { DeliveryRecord } from '../types/core'
import { formatBytes } from '../utils/tasks'
const props = defineProps<{ record: DeliveryRecord; busy: boolean; error: string; saveDir: string }>()
const emit = defineEmits<{ accept: [mode: 'auto' | 'manual']; later: [] }>()
const dialog = ref<HTMLDialogElement | null>(null)
const mode = ref<'manual' | 'auto'>('manual')
onMounted(() => dialog.value?.showModal())
onBeforeUnmount(() => dialog.value?.close())
</script>

<template>
  <dialog ref="dialog" class="member-receive-dialog" aria-labelledby="member-receive-title" closedby="closerequest" @cancel.prevent="!busy && emit('later')">
    <header class="member-dialog-head"><div><span class="member-eyebrow">首次接收</span><h1 id="member-receive-title">{{ record.senderName }}给你发来了文件</h1><p>为这位成员选择接收方式，以后按你的选择处理。</p></div></header>
    <div class="member-receive-file"><span class="member-file-symbol"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M6 3h8l4 4v14H6zM14 3v5h5M9 12h6M9 16h4"/></svg></span><div><strong>{{ record.fileName }}</strong><span>{{ formatBytes(record.fileSize) }} · 来自 {{ record.senderName }}</span></div></div>
    <fieldset class="member-receive-options" :disabled="busy"><legend class="sr-only">接收方式</legend>
      <label :class="['member-receive-option', { selected: mode === 'manual' }]"><input v-model="mode" type="radio" name="member-receive-mode" value="manual" /><span><strong>检查并下载 <small>推荐</small></strong><span>以后先提醒，查看文件信息后再下载。</span></span></label>
      <label :class="['member-receive-option', { selected: mode === 'auto' }]"><input v-model="mode" type="radio" name="member-receive-mode" value="auto" /><span><strong>自动下载</strong><span>以后收到这位成员的文件，自动保存到接收目录。</span></span></label>
    </fieldset>
    <p class="member-save-hint">保存到 <span :title="saveDir">{{ saveDir || '默认接收目录' }}</span>。接收方式和保存位置可在设置中修改。</p>
    <p v-if="error" class="member-inline-error" role="alert">{{ error }}</p>
    <footer class="member-dialog-foot"><button class="secondary-button" type="button" :disabled="busy" @click="emit('later')">稍后处理</button><button class="primary-button" type="button" :disabled="busy" @click="emit('accept', mode)">{{ busy ? '正在接收…' : '保存选择并下载' }}</button></footer>
  </dialog>
</template>
