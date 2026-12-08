<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useId } from 'vue'
import { core } from '../services/core'
import type { AdminDept, Space } from '../types/core'
import CollaborationMembersDialog from './CollaborationMembersDialog.vue'

const props = defineProps<{ spaces: Space[]; depts: AdminDept[]; operatorId: string; disabled?: boolean }>()
const emit = defineEmits<{ saved: [] }>()
const uid = useId()
const owned = computed(() => props.spaces.filter(space => space.spaceType === 'department' || space.spaceType === 'team'))
const dialog = ref<HTMLDialogElement | null>(null)
const creating = ref(false)
const manage = ref<Space | null>(null)
const managedSpace = computed(() => props.spaces.find(space => space.spaceId === manage.value?.spaceId) ?? manage.value)
const type = ref<'department' | 'team'>('department')
const deptId = ref('')
const name = ref('')
const description = ref('')
const quota = ref('20')
const busy = ref(false)
const error = ref('')
let disposed = false
onBeforeUnmount(() => { disposed = true; if (dialog.value?.open) dialog.value.close() })
const open = async () => { creating.value = true; error.value = ''; name.value = ''; description.value = ''; deptId.value = ''; await nextTick(); dialog.value?.showModal() }
const selectDept = () => { const dept = props.depts.find(dept => dept.deptId === deptId.value); if (dept) name.value = `${dept.deptName}文档` }
const create = async () => {
  if (busy.value || props.disabled || !name.value.trim() || type.value === 'department' && !deptId.value) return
  const bytes = quota.value.trim() ? Number(quota.value) * 1073741824 : -1
  if (!Number.isSafeInteger(bytes) || bytes === 0 || bytes < -1) { error.value = '请分配有效的容量，留空表示不限'; return }
  const owner = props.operatorId
  busy.value = true; error.value = ''
  try {
    const space = await core.collaborationCreate({ spaceType: type.value, spaceName: name.value.trim(), description: description.value.trim(), quotaBytes: bytes, ...(type.value === 'department' ? { deptId: deptId.value } : {}) })
    if (disposed || owner !== props.operatorId) return
    dialog.value?.close(); emit('saved'); manage.value = space
  } catch (e) { if (!disposed && owner === props.operatorId) error.value = e instanceof Error ? e.message : String(e) }
  finally { if (!disposed && owner === props.operatorId) busy.value = false }
}
const used = (space: Space) => `${(space.usedBytes / 1073741824).toFixed(1)} GB / ${space.quotaBytes === -1 ? '不限' : (space.quotaBytes / 1073741824).toFixed(0) + ' GB'}`
</script>

<template>
  <section class="card collaboration-admin">
    <header class="card-header"><div><h2>部门与团队文档</h2><p class="setting-hint">部门资料一起维护，项目团队跨部门协作。</p></div><button class="primary-button compact" type="button" :disabled="disabled" @click="open">新建空间</button></header>
    <div v-if="owned.length" class="collaboration-space-cards">
      <article v-for="space in owned" :key="space.spaceId" class="collaboration-space-card">
        <span class="collaboration-space-icon" :class="space.spaceType" aria-hidden="true"><svg viewBox="0 0 24 24"><path v-if="space.spaceType === 'department'" d="M4 21V3h12v18M16 9h4v12M8 7h4M8 11h4M8 15h4M8 21v-3h4v3"/><path v-else d="M3 6h7l2 2h9v12H3zM9 13h6M12 10v6"/></svg></span>
        <div class="collaboration-space-card-body"><span>{{ space.spaceType === 'department' ? '部门文档' : '项目团队' }}{{ space.status !== '0' ? ' · 已停用' : '' }}</span><h3>{{ space.spaceName }}</h3><p>{{ space.description || (space.spaceType === 'department' ? '同部门成员自动加入' : '仅受邀成员可访问') }}</p><small>{{ used(space) }}</small></div>
        <button class="secondary-button compact" type="button" :disabled="disabled" :aria-label="'管理' + space.spaceName" @click="manage = space">管理</button>
      </article>
    </div>
    <div v-else class="collaboration-space-empty"><strong>为部门或项目建一个文档空间</strong><p>同事可以集中维护资料，按部门和项目找到文件。</p></div>
  </section>
  <CollaborationMembersDialog :space="managedSpace" :operator-id="operatorId" is-super @close="manage = null" @saved="emit('saved')" />
  <dialog ref="dialog" class="collaboration-dialog collaboration-create-dialog" :aria-labelledby="uid + '-title'" @close="creating = false" @cancel.prevent="() => { if (!busy) dialog?.close() }">
    <template v-if="creating">
    <header class="collaboration-dialog-head"><h2 :id="uid + '-title'">新建协同空间</h2><button class="icon-button" type="button" aria-label="取消新建空间" :disabled="busy" @click="dialog?.close()">×</button></header>
    <form class="collaboration-dialog-body collaboration-settings-form" @submit.prevent="create">
      <label :for="uid + '-type'">空间用途</label><select :id="uid + '-type'" v-model="type" :disabled="busy"><option value="department">部门文档 · 同部门成员自动加入</option><option value="team">项目团队 · 按需邀请成员</option></select>
      <template v-if="type === 'department'"><label :for="uid + '-dept'">所属部门</label><select :id="uid + '-dept'" v-model="deptId" required :disabled="busy" @change="selectDept"><option value="">选择部门</option><option v-for="dept in depts" :key="dept.deptId" :value="dept.deptId" :disabled="owned.some(space => space.deptId === dept.deptId)">{{ dept.deptName }}{{ owned.some(space => space.deptId === dept.deptId) ? ' · 已有空间' : '' }}</option></select></template>
      <label :for="uid + '-name'">空间名称</label><input :id="uid + '-name'" v-model="name" required maxlength="64" :placeholder="type === 'team' ? '例如：客户交付项目' : '例如：研发部文档'" :disabled="busy">
      <label :for="uid + '-description'">用途说明</label><textarea :id="uid + '-description'" v-model="description" maxlength="300" rows="2" placeholder="让同事知道哪些资料放在这里" :disabled="busy" />
      <label :for="uid + '-quota'">容量（GB）</label><input :id="uid + '-quota'" v-model="quota" type="number" min="1" step="0.25" placeholder="留空表示不限" :disabled="busy">
      <p v-if="error" class="collaboration-error" role="alert">{{ error }}</p>
      <div class="collaboration-form-actions"><button type="button" class="secondary-button compact" :disabled="busy" @click="dialog?.close()">取消</button><button type="submit" class="primary-button compact" :disabled="busy || disabled">{{ busy ? '创建中…' : '创建空间' }}</button></div>
    </form>
    </template>
  </dialog>
</template>
