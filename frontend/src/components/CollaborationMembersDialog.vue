<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useId, watch } from 'vue'
import { core } from '../services/core'
import type { AdminSharedMember, CollaborationMember, Space } from '../types/core'

const props = defineProps<{ space: Space | null; operatorId: string; isSuper?: boolean }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const uid = useId()
const dialog = ref<HTMLDialogElement | null>(null)
const members = ref<CollaborationMember[]>([])
const candidates = ref<AdminSharedMember[]>([])
const keyword = ref('')
const role = ref('write')
const selected = ref('')
const name = ref('')
const description = ref('')
const quota = ref('')
const status = ref('0')
const searched = ref(false)
const loading = ref(false)
const ready = ref(false)
const searching = ref(false)
const busy = ref(false)
const error = ref('')
const notice = ref('')
const tab = ref<'members' | 'settings'>('members')
const pendingRemoval = ref<CollaborationMember | null>(null)
const cancelRemoval = ref<HTMLButtonElement | null>(null)
let generation = 0, searchRevision = 0
let disposed = false
const current = (request: number) => !disposed && request === generation && !!props.space && !!props.operatorId
const candidateKey = (candidate: AdminSharedMember) => `${candidate.memberType}:${candidate.memberId}`
const available = computed(() => candidates.value.filter(candidate => !members.value.some(member => candidateKey(member) === candidateKey(candidate))))
const label = (permission: string) => ({ read: '可查看下载', write: '可维护文档', manage: '空间管理员' }[permission] ?? permission)

const load = async (request = generation) => {
  if (!props.space || busy.value) return false
  loading.value = true; ready.value = false; error.value = ''
  try {
    const result = await core.collaborationMembers(props.space.spaceId)
    if (!current(request)) return false
    members.value = result ?? []; ready.value = true
    return true
  } catch (e) { if (current(request)) error.value = e instanceof Error ? e.message : String(e); return false }
  finally { if (current(request)) loading.value = false }
}
watch(() => `${props.operatorId}:${props.space?.spaceId ?? ''}`, async () => {
  const request = ++generation; ++searchRevision
  ready.value = false; members.value = []; candidates.value = []; keyword.value = ''; selected.value = ''; error.value = ''; notice.value = ''; busy.value = false; tab.value = 'members'
  loading.value = false; searching.value = false
  searched.value = false
  pendingRemoval.value = null
  name.value = props.space?.spaceName ?? ''; description.value = props.space?.description ?? ''
  quota.value = props.space?.quotaBytes === -1 ? '' : String((props.space?.quotaBytes ?? 0) / 1073741824)
  status.value = props.space?.status ?? '0'
  await nextTick()
  if (!props.space) { if (dialog.value?.open) dialog.value.close(); return }
  if (!dialog.value?.open) dialog.value?.showModal()
  if (current(request)) void load(request)
}, { immediate: true })
onBeforeUnmount(() => { disposed = true; ++generation; ++searchRevision; if (dialog.value?.open) dialog.value.close() })

const search = async () => {
  if (!props.space || searching.value || !keyword.value.trim()) return
  const request = generation, sequence = ++searchRevision, query = keyword.value.trim()
  searching.value = true; candidates.value = []; selected.value = ''; error.value = ''
  try {
    const result = await core.collaborationCandidates(props.space.spaceId, query)
    if (current(request) && sequence === searchRevision && query === keyword.value.trim()) { candidates.value = result ?? []; searched.value = true }
  } catch (e) { if (current(request) && sequence === searchRevision) error.value = e instanceof Error ? e.message : String(e) }
  finally { if (current(request) && sequence === searchRevision) searching.value = false }
}
watch(keyword, () => { ++searchRevision; candidates.value = []; selected.value = ''; searching.value = false; searched.value = false })

const grant = async (member: { memberType: string; memberId: string }, permission: string) => {
  if (!props.space || !ready.value || busy.value) return
  const request = generation, id = props.space.spaceId
  busy.value = true; error.value = ''; notice.value = ''
  try {
    await core.collaborationGrant(id, member.memberType, member.memberId, permission)
    if (!current(request)) return
    busy.value = false
    const refreshed = await load(request)
    if (!current(request)) return
    notice.value = refreshed ? (permission ? '成员权限已保存' : '已移除显式授权') : '已提交，成员列表刷新失败，请重试核对'
    selected.value = ''; candidates.value = []; searched.value = false; emit('saved')
  } catch (e) { if (current(request)) error.value = e instanceof Error ? e.message : String(e) }
  finally { if (current(request)) busy.value = false }
}
const invite = () => { const target = available.value.find(candidate => candidateKey(candidate) === selected.value); if (target) void grant(target, role.value) }
const remove = async (member: CollaborationMember) => {
  if (busy.value || !props.space) return
  pendingRemoval.value = member
  await nextTick(); cancelRemoval.value?.focus()
}
const confirmRemoval = () => { const member = pendingRemoval.value; pendingRemoval.value = null; if (member) void grant(member, '') }
const save = async () => {
  if (!props.space || busy.value || !name.value.trim()) return
  const request = generation
  const bytes = quota.value.trim() ? Number(quota.value) * 1073741824 : -1
  if (props.isSuper && (!Number.isSafeInteger(bytes) || bytes < -1)) { error.value = '请填写有效容量'; return }
  busy.value = true; error.value = ''; notice.value = ''
  try {
    await core.collaborationUpdate(props.space.spaceId, { spaceName: name.value.trim(), description: description.value.trim(), ...(props.isSuper ? { quotaBytes: bytes, status: status.value } : {}) })
    if (current(request)) { notice.value = '空间设置已保存'; emit('saved') }
  } catch (e) { if (current(request)) error.value = e instanceof Error ? e.message : String(e) }
  finally { if (current(request)) busy.value = false }
}
const close = () => { if (!busy.value) emit('close') }
</script>

<template>
  <dialog ref="dialog" class="collaboration-dialog" :aria-labelledby="uid + '-title'" @cancel.prevent="close" @click="(event) => { if (event.target === dialog) close() }">
    <template v-if="space">
    <header class="collaboration-dialog-head">
      <div><span class="section-label">空间管理</span><h2 :id="uid + '-title'">{{ space?.spaceName }}</h2></div>
      <button type="button" class="icon-button" aria-label="关闭空间管理" :disabled="busy" @click="close"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="m6 6 12 12M18 6 6 18"/></svg></button>
    </header>
    <nav class="collaboration-dialog-tabs" aria-label="空间管理分区">
      <button type="button" :aria-pressed="tab === 'members'" :disabled="busy || !!pendingRemoval" @click="tab = 'members'">成员与权限</button>
      <button type="button" :aria-pressed="tab === 'settings'" :disabled="busy || !!pendingRemoval" @click="tab = 'settings'">空间设置</button>
    </nav>
    <p v-if="error" class="collaboration-error" role="alert">{{ error }} <button v-if="!ready && tab === 'members'" class="text-button" type="button" :disabled="busy" @click="load()">重试</button></p>
    <p v-if="notice" class="collaboration-notice" role="status">{{ notice }}</p>
    <section v-if="pendingRemoval" class="collaboration-dialog-body collaboration-remove-confirm" role="alert">
      <h3>移除{{ pendingRemoval.name || '这位成员' }}？</h3><p>将撤销此空间的显式授权。通过部门获得的权限仍然有效。</p>
      <div class="collaboration-form-actions"><button ref="cancelRemoval" type="button" class="secondary-button compact" @click="pendingRemoval = null">取消</button><button type="button" class="primary-button compact danger-button" @click="confirmRemoval">确认移除</button></div>
    </section>
    <section v-else-if="tab === 'members'" class="collaboration-dialog-body" :aria-busy="loading">
      <p v-if="space?.spaceType === 'department'" class="setting-hint">同部门成员自动加入，共同维护部门文档。调离或停用后，自动权限立即失效。</p>
      <p v-if="loading" class="setting-hint">正在读取成员…</p>
      <div v-if="ready" class="collaboration-table-scroll" tabindex="0" role="region" :aria-label="space?.spaceName + '成员'">
        <table class="collaboration-members-table"><caption class="visually-hidden">空间成员与权限</caption>
          <thead><tr><th scope="col">成员</th><th scope="col">权限</th><th scope="col">操作</th></tr></thead>
          <tbody><tr v-for="member in members" :key="member.memberType + member.memberId">
            <th scope="row"><span class="collaboration-avatar" aria-hidden="true">{{ member.memberType === 'dept' ? '部' : (member.name || '成').slice(0, 1) }}</span><span>{{ member.name || '成员' }}<small>{{ member.source === 'owner' ? '空间负责人' : member.source === 'department' ? '所属部门 · 自动加入' : member.memberType === 'dept' ? '部门授权' : '受邀成员' }}</small></span></th>
            <td><select v-if="member.source === 'explicit' && member.memberId !== operatorId" :aria-label="member.name + '的空间权限'" :value="member.permission" :disabled="busy || loading" @change="grant(member, ($event.target as HTMLSelectElement).value)"><option value="read">可查看下载</option><option value="write">可维护文档</option><option value="manage">空间管理员</option></select><span v-else>{{ label(member.permission) }}</span></td>
            <td><button v-if="member.source === 'explicit' && member.memberId !== operatorId" type="button" class="text-button destructive-text" :disabled="busy || loading" @click="remove(member)">移除</button><span v-else class="collaboration-fixed">自动</span></td>
          </tr></tbody>
        </table>
      </div>
      <form class="collaboration-invite" @submit.prevent="search">
        <label :for="uid + '-keyword'">邀请成员或部门</label>
        <div class="collaboration-search-line"><input :id="uid + '-keyword'" v-model="keyword" type="search" placeholder="输入姓名、账号或部门名称" maxlength="64" :disabled="busy || !ready"><button class="secondary-button compact" type="submit" :disabled="searching || busy || !ready || !keyword.trim()">{{ searching ? '查找中…' : '查找' }}</button></div>
      </form>
      <p v-if="searched && !candidates.length" class="setting-hint" role="status">没有找到可邀请的成员或部门，请换个关键词。</p>
      <div v-if="candidates.length" class="collaboration-invite-result">
        <label :for="uid + '-candidate'">选择邀请对象</label><select :id="uid + '-candidate'" v-model="selected" :disabled="busy"><option value="">请选择成员</option><option v-for="candidate in available" :key="candidateKey(candidate)" :value="candidateKey(candidate)">{{ candidate.name }}{{ candidate.memberType === 'dept' ? ' · 部门' : '' }}</option></select>
        <label :for="uid + '-role'">加入后的权限</label><select :id="uid + '-role'" v-model="role" :disabled="busy"><option value="read">可查看下载</option><option value="write">可维护文档</option><option value="manage">空间管理员</option></select>
        <button class="primary-button compact" type="button" :disabled="busy || !selected" @click="invite">邀请加入</button>
        <p v-if="!available.length" class="setting-hint">这些成员已经加入此空间。</p>
      </div>
    </section>
    <form v-else class="collaboration-dialog-body collaboration-settings-form" @submit.prevent="save">
      <label :for="uid + '-name'">空间名称</label><input :id="uid + '-name'" v-model="name" required maxlength="64" :disabled="busy">
      <label :for="uid + '-description'">用途说明</label><textarea :id="uid + '-description'" v-model="description" maxlength="300" rows="3" :disabled="busy" />
      <template v-if="isSuper"><label :for="uid + '-quota'">容量（GB）</label><input :id="uid + '-quota'" v-model="quota" type="number" min="0" step="0.25" placeholder="留空表示不限" :disabled="busy"><label :for="uid + '-status'">空间状态</label><select :id="uid + '-status'" v-model="status" :disabled="busy"><option value="0">使用中</option><option value="1">暂停访问</option></select><p class="setting-hint">暂停后成员不能访问，文件与历史记录保留；可在管理后台重新启用。</p></template>
      <div class="collaboration-form-actions"><button class="primary-button compact" type="submit" :disabled="busy || !name.trim()">{{ busy ? '保存中…' : '保存设置' }}</button></div>
    </form>
    </template>
  </dialog>
</template>
