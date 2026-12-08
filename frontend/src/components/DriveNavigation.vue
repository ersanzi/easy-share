<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watchPostEffect } from 'vue'
import { spaceSelector, type Space, type SpaceSelector, type SpaceType } from '../types/core'

const props = defineProps<{ spaces: Space[]; selected: SpaceSelector; loading: boolean; error: string; open: boolean; drawer: boolean; canAdmin: boolean }>()
const emit = defineEmits<{ select: [space: Space]; close: []; refresh: []; manage: []; recycle: []; history: [] }>()
const navigation = ref<HTMLElement | null>(null)
const groups: { type: SpaceType; label: string }[] = [
  { type: 'shared', label: '公司资料' }, { type: 'department', label: '部门文档' },
  { type: 'team', label: '项目团队' }, { type: 'personal', label: '个人文件' },
]
const accessibleSpaces = computed(() => props.spaces.filter(space => space.status === '0' && space.permission))
const grouped = (type: SpaceType) => accessibleSpaces.value.filter(space => space.spaceType === type)

// 窄屏创建独立的原生模态元素；宽屏仍是普通侧栏，不把侧栏误报为对话框。
watchPostEffect(() => {
  const element = navigation.value
  if (!(element instanceof HTMLDialogElement)) return
  if (props.open && !element.open) element.showModal()
  else if (!props.open && element.open) element.close()
})
const dismissBackdrop = (event: MouseEvent) => {
  const element = navigation.value
  if (!props.drawer || !element || event.target !== element) return
  const bounds = element.getBoundingClientRect()
  if (event.clientX < bounds.left || event.clientX > bounds.right || event.clientY < bounds.top || event.clientY > bounds.bottom) emit('close')
}
onBeforeUnmount(() => {
  if (navigation.value instanceof HTMLDialogElement && navigation.value.open) navigation.value.close()
})
</script>

<template>
  <component :is="drawer ? 'dialog' : 'aside'" id="drive-space-navigation" ref="navigation"
    v-show="drawer || open" :class="['context-panel', 'drive-navigation', { 'drive-navigation-dialog': drawer }]"
    aria-label="文件空间" @cancel.prevent="emit('close')" @click="dismissBackdrop">
    <header class="panel-head drive-navigation-head">
      <div><strong>文件空间</strong><span>{{ accessibleSpaces.length }} 个可访问空间</span></div>
      <button class="drive-icon-button drive-nav-dismiss" type="button" aria-label="关闭空间导航" :autofocus="drawer || undefined" @click="emit('close')">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m14 7-5 5 5 5M19 4v16"/></svg>
      </button>
    </header>
    <nav class="panel-nav drive-space-list" aria-label="空间导航">
      <p v-if="loading && !spaces.length" class="drive-nav-hint">正在读取空间…</p>
      <div v-if="error" class="drive-nav-error" role="alert">空间读取失败<button type="button" class="text-button" @click="emit('refresh')">重试</button></div>
      <template v-for="group in groups" :key="group.type">
        <div v-if="grouped(group.type).length" class="drive-nav-group">
          <h2>{{ group.label }}</h2>
          <button v-for="space in grouped(group.type)" :key="space.spaceId || space.spaceType" type="button"
            :class="['nav-item drive-space-nav', { active: selected === spaceSelector(space) }]"
            :aria-current="selected === spaceSelector(space) ? 'page' : undefined" :title="space.spaceName" @click="emit('select', space)">
            <svg viewBox="0 0 24 24" aria-hidden="true"><path v-if="group.type === 'department'" d="M4 21V3h12v18M16 9h4v12M8 7h4M8 11h4M8 15h4"/><path v-else-if="group.type === 'personal'" d="M6 3h8l5 5v13H6zM14 3v5h5"/><path v-else-if="group.type === 'shared'" d="M4 20V8l8-5 8 5v12H4zM8 12h8M8 16h8"/><path v-else d="M3 6h7l2 2h9v12H3zM9 13h6M12 10v6"/></svg>
            <span>{{ group.type === 'personal' ? '我的草稿' : group.type === 'shared' && space.spaceName === '共享空间' ? '公司资料' : space.spaceName }}</span>
            <span v-if="space.permission === 'read'" class="drive-nav-lock" aria-label="只读"><svg viewBox="0 0 24 24" aria-hidden="true"><rect x="5" y="10" width="14" height="11" rx="2"/><path d="M8 10V7a4 4 0 0 1 8 0v3"/></svg></span>
          </button>
        </div>
      </template>
      <button v-if="canAdmin" class="nav-item drive-create-link" type="button" @click="emit('manage')">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 5v14M5 12h14"/></svg>管理协同空间
      </button>
    </nav>
    <div class="drive-navigation-footer">
      <button class="nav-item" type="button" @click="emit('recycle')"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h16M9 7V5h6v2M6 7l1 13h10l1-13M10 11v6M14 11v6"/></svg>回收站</button>
      <button class="nav-item" type="button" @click="emit('history')"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 4h14v16H5zM8 8h8M8 12h8M8 16h5"/></svg>成员收发</button>
    </div>
  </component>
</template>
