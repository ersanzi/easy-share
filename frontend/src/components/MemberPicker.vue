<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import type { DeliveryMember } from '../types/core'
const props = defineProps<{ files: string[]; members: DeliveryMember[]; loading: boolean; sending: boolean; error: string }>()
const emit = defineEmits<{ pick: [id: string]; cancel: []; search: [keyword: string]; choose: [] }>()
const dialog = ref<HTMLDialogElement | null>(null)
const keyword = ref('')
const featured = computed(() => props.members.slice(0, 6))
const name = (member: DeliveryMember) => member.nickName || member.userName
const fileName = (path: string) => path.replace(/\\/g, '/').split('/').pop() || path
const orbit = (index: number) => {
  const angle = -Math.PI / 2 + index * Math.PI * 2 / Math.max(featured.value.length, 1)
  return { '--orbit-x': `${Math.round(Math.cos(angle) * 108)}px`, '--orbit-y': `${Math.round(Math.sin(angle) * 102)}px` }
}
let searchTimer: ReturnType<typeof setTimeout> | undefined
const search = () => { clearTimeout(searchTimer); searchTimer = setTimeout(() => emit('search', keyword.value), 180) }
const close = () => { if (!props.sending) { dialog.value?.close(); emit('cancel') } }
onMounted(() => dialog.value?.showModal())
onBeforeUnmount(() => { clearTimeout(searchTimer); dialog.value?.close() })
</script>

<template>
  <dialog ref="dialog" class="member-picker" aria-labelledby="member-picker-title" closedby="closerequest" @cancel.prevent="close">
    <header class="member-dialog-head">
      <div><h1 id="member-picker-title">发送给成员</h1><p>{{ files.length ? `已选择 ${files.length} 个文件，点击头像即可发送` : '选择文件，再选择接收成员' }}</p></div>
      <button class="icon-button" type="button" aria-label="关闭成员选择" :disabled="sending" @click="close">×</button>
    </header>
    <div class="member-picker-content">
      <div class="member-picker-orbit-pane">
        <div v-if="featured.length" class="member-orbit" aria-label="快捷成员">
          <div class="member-orbit-center">
            <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M6 3h8l4 4v14H6zM14 3v5h5M9 12h6M9 16h4" /></svg>
            <strong>{{ files.length || '选择' }}</strong><span>{{ files.length ? '个文件' : '文件' }}</span>
          </div>
          <button v-for="(member, index) in featured" :key="member.userId" class="member-orbit-person" type="button" :style="orbit(index)" :data-member-id="member.userId" :disabled="sending || !files.length" :aria-label="`发送给${name(member)}`" @click="emit('pick', member.userId)">
            <span class="member-avatar"><img v-if="member.avatar" :src="member.avatar" alt="" /><span v-else>{{ Array.from(name(member))[0] }}</span></span>
            <span class="member-orbit-name">{{ name(member) }}</span>
          </button>
        </div>
        <div v-else class="member-picker-empty"><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="9" cy="8" r="3"/><path d="M3 20v-2a6 6 0 0 1 12 0v2M17 5a3 3 0 0 1 0 6M18 14a5 5 0 0 1 3 4v2"/></svg><strong>{{ loading ? '正在查找团队成员…' : '暂无可接收的成员' }}</strong><p v-if="!loading">成员需要开通网盘与文件收发权限。</p></div>
        <div class="member-selected-files"><span v-for="path in files.slice(0, 3)" :key="path" :title="fileName(path)">{{ fileName(path) }}</span><span v-if="files.length > 3">还有 {{ files.length - 3 }} 个文件</span></div>
        <button class="secondary-button" type="button" :disabled="sending" @click="emit('choose')">{{ files.length ? '重新选择文件' : '选择文件' }}</button>
      </div>
      <div class="member-directory">
        <label class="member-search"><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="10.5" cy="10.5" r="6.5"/><path d="m16 16 4 4"/></svg><input v-model="keyword" type="search" autofocus autocomplete="off" placeholder="搜索姓名、账号或部门" aria-label="搜索接收成员" :disabled="sending" @input="search" /></label>
        <p v-if="loading" class="member-inline-status" role="status">正在读取成员…</p>
        <p v-if="error" class="member-inline-error" role="alert">{{ error }}</p>
        <div class="member-directory-list">
          <button v-for="member in members" :key="member.userId" class="member-directory-row" type="button" :data-member-id="member.userId" :disabled="sending || !files.length" @click="emit('pick', member.userId)">
            <span class="member-avatar"><img v-if="member.avatar" :src="member.avatar" alt="" /><span v-else>{{ Array.from(name(member))[0] }}</span></span>
            <span class="member-directory-copy"><strong>{{ name(member) }}</strong><span>{{ member.deptName || member.userName }}</span></span>
            <svg class="member-send-arrow" viewBox="0 0 24 24" aria-hidden="true"><path d="m5 12 14 0M13 6l6 6-6 6"/></svg>
          </button>
        </div>
      </div>
    </div>
    <footer class="member-dialog-foot"><span role="status">{{ sending ? '正在准备发送…' : '对方离线也能收到，下载结果可在历史记录中查看。' }}</span><button class="text-button" type="button" :disabled="sending" @click="close">取消</button></footer>
  </dialog>
</template>
