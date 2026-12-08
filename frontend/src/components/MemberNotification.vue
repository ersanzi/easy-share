<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'
import type { DeliveryRecord } from '../types/core'
const props = defineProps<{ text: string; record: DeliveryRecord | null; suppressed: boolean }>()
const emit = defineEmits<{ close: []; history: []; folder: [id: string] }>()
const toast = ref<HTMLElement | null>(null)
const announcement = ref('')
const sync = async () => {
  await nextTick(); const element = toast.value; if (!element) return
  if (!props.text || props.suppressed) { if (element.matches(':popover-open')) element.hidePopover(); return }
  if ('showPopover' in element) element.showPopover()
  const aria = document as Document & { ariaNotify?: (message: string) => void }
  if (aria.ariaNotify) aria.ariaNotify(props.text + '。可查看历史记录。'); else announcement.value = props.text
}
watch(() => [props.text, props.suppressed], sync, { immediate: true })
onBeforeUnmount(() => { if (toast.value?.matches(':popover-open')) toast.value.hidePopover() })
</script>

<template>
  <div role="region" aria-label="文件收发提醒"><span class="sr-only" aria-live="polite">{{ announcement }}</span>
    <div ref="toast" popover="manual" class="member-notification" :class="{ 'member-notification-fallback': text && !suppressed }"><span class="member-notification-mark" aria-hidden="true">↓</span><div><strong>{{ text }}</strong><div class="member-notification-actions"><button class="text-button" type="button" @click="emit('history')">查看历史记录</button><button v-if="record?.localPath" class="text-button" type="button" @click="emit('folder', record.deliveryId)">打开所在位置</button></div></div><button class="icon-button" type="button" aria-label="关闭文件提醒" @click="emit('close')">×</button></div>
  </div>
</template>
