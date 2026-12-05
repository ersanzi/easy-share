<script setup lang="ts">
// PluginHost：插件页容器。插件 UI 跑在 sandbox iframe（opaque origin）中，
// 经 usePlugins 的 postMessage 桥调宿主能力。本组件只负责挂载与登记。
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { core } from '../services/core'
import { usePlugins } from '../composables/usePlugins'
import { presenceMotion } from '../directives/contentMotion'
import type { PluginInfo } from '../types/core'

const props = defineProps<{ info: PluginInfo }>()
const plugin = usePlugins()

const frame = ref<HTMLIFrameElement | null>(null)
// 插件页必须从 loopback HTTP 源加载：sandbox iframe 是 opaque origin，
// 在 Wails 自定义源下只拿得到入口 HTML，样式与脚本子资源全丢（页面裸奔成纯文本）。
const base = ref('')
type LoadState = { phase: 'loading' } | { phase: 'ready' } | { phase: 'error'; message: string }
const state = ref<LoadState>({ phase: 'loading' })
const loaded = computed(() => state.value.phase === 'ready')
const loadError = computed(() => state.value.phase === 'error' ? state.value.message : '')
let disposed = false
let request = 0
let deadline: ReturnType<typeof setTimeout> | undefined
const clearDeadline = () => { clearTimeout(deadline); deadline = undefined }
// 入口 URL：{base}/plugins/{id}/{entry}；entry 缺省 index.html（目录访问也会回退）。
// key 含版本号：插件原地更新后（目录已原子替换、响应 no-store）iframe 随 key 变化自动重载。
const src = computed(() => {
  const root = base.value || ''
  return `${root}/plugins/${props.info.id}/${props.info.entry || 'index.html'}`
})
const frameKey = computed(() => `${props.info.id}:${props.info.version}`)

const loadHost = async () => {
  const current = ++request
  clearDeadline()
  base.value = ''
  state.value = { phase: 'loading' }
  // 连接或插件脚本无法完成时，结束无限等待；旧请求不能覆盖下一次重试。
  deadline = setTimeout(() => {
    if (disposed || current !== request) return
    ++request
    state.value = { phase: 'error', message: '插件打开超时，请重试' }
  }, 15000)
  try {
    const address = await core.pluginHostBase()
    if (disposed || current !== request) return
    base.value = address
  } catch {
    if (!disposed && current === request) {
      clearDeadline()
      state.value = { phase: 'error', message: '暂时无法打开插件，请重试' }
    }
  }
}
onMounted(() => { void loadHost() })
watch(frameKey, () => { void loadHost() })

// 登记必须赶在插件脚本执行之前：iframe 的 @load 在页面脚本跑完之后才触发，
// 而插件 app.js 初始化即发起能力调用，等 load 再登记，首批调用会被
// usePlugins 的来源校验丢弃（表现为插件页首开时历史/待办为空）。
// contentWindow 取到的是稳定 WindowProxy，元素插入即可获取，导航后身份不变。
watch(frame, (el, prev) => {
  if (prev?.contentWindow) plugin.unregisterFrame(prev.contentWindow)
  if (el?.contentWindow) plugin.registerFrame(el.contentWindow, props.info)
})

const onLoad = (event: Event) => {
  if (disposed || event.target !== frame.value || state.value.phase !== 'loading') return
  clearDeadline()
  state.value = { phase: 'ready' }
  if (frame.value?.contentWindow) plugin.registerFrame(frame.value.contentWindow, props.info)
}
const onError = () => {
  clearDeadline()
  state.value = { phase: 'error', message: '插件页面加载失败，请重试' }
}

onBeforeUnmount(() => {
  disposed = true
  ++request
  clearDeadline()
  if (frame.value?.contentWindow) plugin.unregisterFrame(frame.value.contentWindow)
})
</script>

<template>
  <div class="plugin-host" :aria-busy="!loaded && !loadError">
    <Transition v-bind="presenceMotion" name="es-fade"><div v-if="!loaded" class="plugin-loading" :role="loadError ? 'alert' : 'status'">
      <span>{{ loadError || '正在打开插件…' }}</span>
      <button v-if="loadError" class="secondary-button compact" type="button" @click="loadHost">重试</button>
    </div></Transition>
    <iframe
      v-if="base && !loadError"
      ref="frame"
      :key="frameKey"
      :class="['plugin-frame', { loaded }]"
      :tabindex="loaded ? 0 : -1"
      :aria-hidden="!loaded"
      :src="src"
      sandbox="allow-scripts"
      :title="info.name"
      @load="onLoad"
      @error="onError"
    />
  </div>
</template>
