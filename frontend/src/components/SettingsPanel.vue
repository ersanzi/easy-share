<script setup lang="ts">
import { presenceMotion, vContentMotion } from '../directives/contentMotion'
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { core } from '../services/core'
import MemberSettings from './MemberSettings.vue'
import { QUOTA_UNSET } from '../types/core'
import type { AuthUser, McpConnection, Space, UpdateCheckResult, UpdateProgress } from '../types/core'
import { usePlugins } from '../composables/usePlugins'
import { useConfirm } from '../composables/useConfirm'
import { EventsOn } from '../../wailsjs/runtime/runtime'

const { confirm } = useConfirm()

// 登出走 App.vue 绑定的 app.logout：只有那条路径会清 composable 的登录态并切回登录页
const emit = defineEmits<{ logout: [] }>()

interface SettingsForm {
  deviceName: string
  receiveDir: string
  webdavRoot: string
}

const form = ref<SettingsForm>({ deviceName: '', receiveDir: '', webdavRoot: '' })
const saving = ref(false)
const saved = ref(false)
let savedTimer: ReturnType<typeof setTimeout> | undefined
let copyTimer: ReturnType<typeof setTimeout> | undefined
let disposed = false
const stopEvents: Array<() => void> = []
const loadError = ref('')

// ─── 插件管理 ───
const pluginSys = usePlugins()
const pluginError = ref('')
const pluginBusy = ref('')
// 图标：含 / 或扩展名的按包内文件处理
const isIconPath = (icon: string) => !!icon && /[/.]/.test(icon)

const installFromZip = async () => {
  pluginError.value = ''
  try {
    const path = await core.selectFile()
    if (!path) return
    pluginBusy.value = 'install'
    const info = await pluginSys.installFromPath(path)
    pluginBusy.value = ''
    // 安装成功提示挂在行内（列表即刷新），这里静默即可
    void info
  } catch (e) {
    pluginBusy.value = ''
    pluginError.value = e instanceof Error ? e.message : String(e)
  }
}

const togglePlugin = async (id: string, disabled: boolean, builtin: boolean) => {
  if (builtin) return // 内置插件不可禁用（开关渲染为禁用态）
  pluginError.value = ''
  try {
    pluginBusy.value = id
    await pluginSys.setDisabled(id, disabled)
  } catch (e) {
    pluginError.value = e instanceof Error ? e.message : String(e)
  } finally {
    pluginBusy.value = ''
  }
}

const removePlugin = async (id: string) => {
  if (!await confirm({ title: '卸载插件', message: '确定卸载该插件？其私有数据将被清除。', confirmText: '卸载', danger: true })) return
  pluginError.value = ''
  try {
    pluginBusy.value = id
    await pluginSys.uninstall(id)
  } catch (e) {
    pluginError.value = e instanceof Error ? e.message : String(e)
  } finally {
    pluginBusy.value = ''
  }
}


// ─── 账号资料 ───
const user = ref<AuthUser | null>(null)
const spaces = ref<Space[]>([])
const spacesError = ref('')

const accountInitial = computed(() => {
  const name = user.value?.nickName || user.value?.userName || ''
  return name ? Array.from(name)[0] : '我'
})
// 未加载完按全开渲染，避免设置页首帧把整块卡片抖没
const features = computed(() => user.value?.features ?? {
  knowledge: true, meeting: true, drive: true, shared: true, plugin: true,
})
const personalSpace = computed(() => spaces.value.find(s => s.spaceType === 'personal') ?? null)
const sharedSpace = computed(() => spaces.value.find(s => s.spaceType === 'shared') ?? null)
const personalUsage = computed(() => {
  const s = personalSpace.value
  if (!s) return ''
  if (s.quotaBytes === QUOTA_UNSET) return '待开通：尚未分配容量，请联系管理员'
  const quota = s.quotaBytes < 0 ? '不限' : formatBytes(s.quotaBytes)
  return `已用 ${formatBytes(s.usedBytes)} / ${quota}`
})
const sharedUsage = computed(() => {
  const s = sharedSpace.value
  if (!s) return ''
  const perm = s.permission === 'owner' ? '所有者' : s.permission === 'write' ? '可写' : s.permission === 'read' ? '只读' : '未授权'
  return `已用 ${formatBytes(s.usedBytes)} · ${perm}`
})

// ─── 资料编辑：昵称 / 头像 / 密码 ───
const nickName = ref('')
const profileBusy = ref<'' | 'nick' | 'avatar' | 'password'>('')
const profileNotice = ref('')
const profileError = ref('')
const passwordOpen = ref(false)
const passwordForm = ref({ oldPassword: '', newPassword: '', confirmPassword: '' })

const errorText = (value: unknown) => value instanceof Error ? value.message : String(value)
const applyUser = (next: AuthUser) => {
  user.value = next
  nickName.value = next.nickName || ''
}
const clearProfileFeedback = () => {
  profileError.value = ''
  profileNotice.value = ''
}

const saveNickName = async () => {
  const value = nickName.value.trim()
  if (!value) { profileError.value = '昵称不能为空'; return }
  if (value === (user.value?.nickName || '')) { profileNotice.value = '昵称未发生变化'; return }
  clearProfileFeedback()
  profileBusy.value = 'nick'
  try {
    applyUser(await core.updateNickName(value))
    profileNotice.value = '昵称已更新'
  } catch (e) {
    profileError.value = errorText(e)
  } finally {
    profileBusy.value = ''
  }
}

const changeAvatar = async () => {
  clearProfileFeedback()
  const before = user.value?.avatar || ''
  profileBusy.value = 'avatar'
  try {
    const next = await core.uploadAvatar()
    applyUser(next)
    // 取消选择时 Go 端原样返回当前登录态，不能提示「已更新」
    if ((next.avatar || '') !== before) profileNotice.value = '头像已更新'
  } catch (e) {
    profileError.value = errorText(e)
  } finally {
    profileBusy.value = ''
  }
}

const removeAvatar = async () => {
  if (!await confirm({ title: '移除头像', message: '移除后显示昵称首字，可随时重新上传。', confirmText: '移除' })) return
  clearProfileFeedback()
  profileBusy.value = 'avatar'
  try {
    applyUser(await core.removeAvatar())
    profileNotice.value = '头像已移除'
  } catch (e) {
    profileError.value = errorText(e)
  } finally {
    profileBusy.value = ''
  }
}

const openPassword = () => {
  clearProfileFeedback()
  passwordForm.value = { oldPassword: '', newPassword: '', confirmPassword: '' }
  passwordOpen.value = true
}
const closePassword = () => { passwordOpen.value = false }

const submitPassword = async () => {
  const { oldPassword, newPassword, confirmPassword } = passwordForm.value
  if (!oldPassword || !newPassword) { profileError.value = '请填写当前密码与新密码'; return }
  if (newPassword.length < 5 || newPassword.length > 20) { profileError.value = '新密码长度需为 5–20 位'; return }
  if (newPassword !== confirmPassword) { profileError.value = '两次输入的新密码不一致'; return }
  clearProfileFeedback()
  profileBusy.value = 'password'
  try {
    await core.changePassword(oldPassword, newPassword)
    passwordOpen.value = false
    passwordForm.value = { oldPassword: '', newPassword: '', confirmPassword: '' }
    profileNotice.value = '密码已修改，下次登录请使用新密码'
  } catch (e) {
    profileError.value = errorText(e)
  } finally {
    profileBusy.value = ''
  }
}

const load = async () => {
  try {
    const settings = await core.getSettings()
    form.value = { ...settings }
  } catch (e) {
    loadError.value = e instanceof Error ? e.message : String(e)
  }
}

const pickReceiveDir = async () => {
  const path = await core.selectReceiveDirectory()
  if (path) form.value.receiveDir = path
}

const pickShareDir = async () => {
  const path = await core.selectShareDirectory()
  if (path) form.value.webdavRoot = path
}

const save = async () => {
  if (saving.value) return
  saving.value = true
  clearTimeout(savedTimer)
  saved.value = false
  loadError.value = ''
  try {
    await core.saveSettings(form.value.deviceName, form.value.receiveDir, form.value.webdavRoot)
    if (disposed) return
    saved.value = true
    savedTimer = setTimeout(() => { saved.value = false }, 2500)
  } catch (e) {
    loadError.value = e instanceof Error ? e.message : String(e)
  } finally {
    saving.value = false
  }
}

// ─── 在线升级 ───
// 状态机：check →（有新版本）download（进度事件）→ downloaded → apply
const appVersion = ref('')
const checking = ref(false)
const checkResult = ref<UpdateCheckResult | null>(null)
const updateError = ref('')
const downloadState = ref<'idle' | 'downloading' | 'downloaded'>('idle')
const progress = ref<UpdateProgress | null>(null)
const applying = ref(false)
const applyError = ref('')

const onProgress = (payload: UpdateProgress) => { progress.value = payload }
const onDownloaded = () => { downloadState.value = 'downloaded' }
const onUpdateError = (payload: { message?: string }) => {
  downloadState.value = 'idle'
  updateError.value = payload?.message || '下载失败'
}

const check = async () => {
  if (checking.value) return
  checking.value = true
  updateError.value = ''
  applyError.value = ''
  checkResult.value = null
  downloadState.value = 'idle'
  progress.value = null
  try {
    checkResult.value = await core.checkUpdate()
  } catch (e) {
    updateError.value = e instanceof Error ? e.message : String(e)
  } finally {
    checking.value = false
  }
}

const download = async () => {
  if (downloadState.value === 'downloading') return
  downloadState.value = 'downloading'
  progress.value = null
  updateError.value = ''
  try {
    await core.startUpdateDownload()
  } catch (e) {
    downloadState.value = 'idle'
    updateError.value = e instanceof Error ? e.message : String(e)
  }
}

const apply = async () => {
  if (applying.value) return
  applying.value = true
  applyError.value = ''
  try {
    await core.applyUpdate()
  } catch (e) {
    applyError.value = e instanceof Error ? e.message : String(e)
  } finally {
    applying.value = false
  }
}

const openUpdatesFolder = () => { void core.openUpdatesFolder() }

const progressPercent = computed(() => {
  const p = progress.value
  if (!p || p.total <= 0) return null
  return Math.min(100, Math.round((p.received / p.total) * 100))
})

const formatBytes = (bytes?: number) => {
  if (!bytes || bytes <= 0) return '—'
  const units = ['B', 'KB', 'MB', 'GB']
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) { value /= 1024; unit++ }
  return `${value.toFixed(value >= 100 || unit === 0 ? 0 : 1)} ${units[unit]}`
}

const formatSpeed = (bytesPerSecond?: number) => {
  if (!bytesPerSecond || bytesPerSecond <= 0) return ''
  return `${formatBytes(bytesPerSecond)}/s`
}

// ─── AI 工具连接（知识与听记 MCP，只读） ───
const mcpInfo = ref<McpConnection | null>(null)
const mcpCopied = ref('')
const confirmingMcpRegen = ref(false)

const loadMcp = async () => {
  try {
    mcpInfo.value = await core.mcpInfo()
  } catch {
    mcpInfo.value = null
  }
}

const copyMcp = async (field: 'url' | 'token') => {
  if (!mcpInfo.value) return
  try {
    await navigator.clipboard.writeText(mcpInfo.value[field])
    if (disposed) return
    clearTimeout(copyTimer)
    mcpCopied.value = field
    copyTimer = setTimeout(() => { mcpCopied.value = '' }, 2000)
  } catch (e) {
    if (!disposed) loadError.value = errorText(e)
  }
}

const regenerateMcp = async () => {
  if (!confirmingMcpRegen.value) {
    confirmingMcpRegen.value = true
    return
  }
  confirmingMcpRegen.value = false
  try {
    mcpInfo.value = await core.mcpRegenerate()
  } catch (e) {
    loadError.value = e instanceof Error ? e.message : String(e)
  }
}

onMounted(async () => {
  stopEvents.push(EventsOn('update:progress', onProgress))
  stopEvents.push(EventsOn('update:downloaded', onDownloaded))
  stopEvents.push(EventsOn('update:error', onUpdateError))
  load()
  try { appVersion.value = await core.appVersion() } catch { appVersion.value = '' }
  try {
    user.value = await core.currentUser()
    nickName.value = user.value?.nickName || ''
  } catch { user.value = null }
  // 控制面可能在别处改过资料/权限：后台拉一次最新态，失败保持本地缓存
  void core.refreshProfile()
    .then(next => applyUser(next))
    .catch(() => undefined)
  try {
    spaces.value = await core.mySpaces()
  } catch (e) {
    spacesError.value = e instanceof Error ? e.message : String(e)
  }
  loadMcp()
})
onBeforeUnmount(() => {
  disposed = true
  clearTimeout(savedTimer)
  clearTimeout(copyTimer)
  stopEvents.forEach(stop => stop())
})
</script>

<template>
  <div class="settings-panel">
    <header class="workspace-header">
      <div>
        <span class="section-label">偏好</span>
        <h1>设置</h1>
        <p>管理设备名称、文件目录与共享空间配置。</p>
      </div>
    </header>

    <Transition v-bind="presenceMotion" name="es-fade">
    <div v-if="loadError" class="alert" role="alert">
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 9v4m0 4h.01M10 3.8 2.6 17a2 2 0 0 0 1.8 3h15.2a2 2 0 0 0 1.8-3L14 3.8a2.3 2.3 0 0 0-4 0Z"/></svg>
      <span class="alert-copy"><b>{{ loadError }}</b></span>
      <button type="button" aria-label="关闭" @click="loadError = ''">×</button>
    </div>
    </Transition>

    <div class="settings-columns">
      <div class="settings-column">
      <!-- 通用设置 -->
      <div class="card settings-card">
        <div class="card-header">
          <h2>通用</h2>
        </div>
        <div class="settings-body">
          <div class="setting-row">
            <label class="setting-label" for="deviceName">设备名称</label>
            <p class="setting-hint">局域网中其他设备看到的名称</p>
            <input
              id="deviceName"
              v-model="form.deviceName"
              class="setting-input"
              type="text"
              maxlength="32"
              placeholder="我的电脑"
            />
          </div>
          <div class="setting-row">
            <label class="setting-label">接收与下载目录</label>
            <p class="setting-hint">他人发送的文件与网盘下载都保存到此目录</p>
            <div class="setting-path">
              <span class="path-display">{{ form.receiveDir || '未选择' }}</span>
              <button class="secondary-button compact" type="button" @click="pickReceiveDir">浏览…</button>
            </div>
          </div>
        </div>
      </div>

      <!-- 共享空间（由控制面权限控制，关掉网盘时一并隐藏） -->
      <div v-if="features.drive && features.shared" class="card settings-card">
        <div class="card-header">
          <h2>共享空间</h2>
        </div>
        <div class="settings-body">
          <div class="setting-row">
            <label class="setting-label">共享目录</label>
            <p class="setting-hint">在“此电脑”的 EasyShare 共享中显示的根目录</p>
            <div class="setting-path">
              <span class="path-display">{{ form.webdavRoot || '未选择' }}</span>
              <button class="secondary-button compact" type="button" @click="pickShareDir">浏览…</button>
            </div>
          </div>
        </div>
      </div>

      <!-- 插件（插件中心被关闭时整块隐藏） -->
      <div v-if="features.plugin" class="card settings-card">
        <div class="card-header">
          <h2>插件</h2>
          <button class="secondary-button compact" type="button" :disabled="pluginBusy === 'install'" @click="installFromZip">
            {{ pluginBusy === 'install' ? '安装中…' : '从 zip 安装…' }}
          </button>
        </div>
        <div class="settings-body">
          <Transition v-bind="presenceMotion" name="es-fade">
          <p v-if="pluginError" class="update-error">{{ pluginError }}</p>
          </Transition>
          <p v-if="!pluginSys.plugins.value.length" class="setting-hint">
            暂无插件。可从插件包（zip）安装，内置插件会随程序自动提供。
          </p>
          <div v-for="p in pluginSys.plugins.value" :key="p.id" class="plugin-row">
            <span class="plugin-row-icon" aria-hidden="true">
              <img v-if="isIconPath(p.icon)" :src="`/plugins/${p.id}/${p.icon}`" alt="">
              <template v-else>{{ p.icon || '🧩' }}</template>
            </span>
            <div class="plugin-row-body">
              <strong>{{ p.name }} <span class="plugin-tag">v{{ p.version }}</span> <span v-if="p.builtin" class="plugin-tag">内置</span></strong>
              <small>{{ p.description }}</small>
            </div>
            <div class="plugin-row-actions">
              <button
                :class="['plugin-switch', !p.disabled ? 'on' : '', p.builtin ? 'disabled' : '']"
                type="button"
                :aria-label="p.disabled ? '启用插件' : '禁用插件'"
                :disabled="p.builtin"
                @click="togglePlugin(p.id, !p.disabled, p.builtin)"
              />
              <button
                v-if="!p.builtin"
                class="secondary-button danger compact"
                type="button"
                :disabled="pluginBusy === p.id"
                @click="removePlugin(p.id)"
              >
                卸载
              </button>
            </div>
          </div>
        </div>
      </div>

      </div>

      <div class="settings-column settings-column-side">
      <MemberSettings />
      <!-- 账号资料 -->
      <div class="card settings-card">
        <div class="card-header">
          <h2>账号</h2>
        </div>
        <div class="settings-body">
          <div class="settings-account">
            <span class="settings-account-avatar" aria-hidden="true">
              <img v-if="user?.avatar" :src="user.avatar" alt="">
              <template v-else>{{ accountInitial }}</template>
            </span>
            <div class="settings-account-meta">
              <strong>{{ user?.nickName || user?.userName || '…' }}</strong>
              <span class="setting-hint">@{{ user?.userName || '…' }}<template v-if="user?.isAdmin"> · 管理员</template></span>
            </div>
            <button class="secondary-button danger compact" type="button" @click="emit('logout')">退出登录</button>
          </div>

          <div class="setting-row">
            <label class="setting-label" for="profileNickName">昵称</label>
            <p class="setting-hint">同事在共享空间与成员列表里看到的名字</p>
            <div class="setting-path">
              <input
                id="profileNickName"
                v-model="nickName"
                class="setting-input"
                type="text"
                maxlength="30"
                placeholder="请输入昵称"
                @keyup.enter="saveNickName"
              />
              <button class="secondary-button compact" type="button" :disabled="profileBusy === 'nick'" @click="saveNickName">
                {{ profileBusy === 'nick' ? '保存中…' : '保存' }}
              </button>
            </div>
          </div>

          <div class="setting-row">
            <label class="setting-label">头像</label>
            <p class="setting-hint">PNG / JPG / GIF / WebP，不超过 2MB</p>
            <div class="profile-actions">
              <button class="secondary-button compact" type="button" :disabled="profileBusy === 'avatar'" @click="changeAvatar">
                {{ profileBusy === 'avatar' ? '处理中…' : '更换头像' }}
              </button>
              <button v-if="user?.avatar" class="text-button" type="button" :disabled="profileBusy === 'avatar'" @click="removeAvatar">移除</button>
            </div>
          </div>

          <div class="setting-row">
            <label class="setting-label">登录密码</label>
            <p class="setting-hint">修改后请用新密码重新登录其他设备</p>
            <Transition v-bind="presenceMotion" name="es-disclosure">
            <button v-if="!passwordOpen" class="secondary-button compact" type="button" @click="openPassword">修改密码</button>
            <div v-else class="password-form">
              <label class="visually-hidden" for="profileOldPassword">当前密码</label>
              <input id="profileOldPassword" v-model="passwordForm.oldPassword" class="setting-input" type="password" placeholder="当前密码" autocomplete="current-password" />
              <label class="visually-hidden" for="profileNewPassword">新密码</label>
              <input id="profileNewPassword" v-model="passwordForm.newPassword" class="setting-input" type="password" placeholder="新密码（5–20 位）" autocomplete="new-password" />
              <label class="visually-hidden" for="profileConfirmPassword">再次输入新密码</label>
              <input id="profileConfirmPassword" v-model="passwordForm.confirmPassword" class="setting-input" type="password" placeholder="再次输入新密码" autocomplete="new-password" @keyup.enter="submitPassword" />
              <div class="profile-actions">
                <button class="primary-button compact" type="button" :disabled="profileBusy === 'password'" @click="submitPassword">
                  {{ profileBusy === 'password' ? '提交中…' : '确认修改' }}
                </button>
                <button class="secondary-button compact" type="button" :disabled="profileBusy === 'password'" @click="closePassword">取消</button>
              </div>
            </div>
            </Transition>
          </div>

          <Transition v-bind="presenceMotion" name="es-fade">
          <p v-if="profileError" class="update-error profile-feedback" role="alert">{{ profileError }}</p>
          <p v-else-if="profileNotice" class="profile-notice" role="status">{{ profileNotice }}</p>
          </Transition>

          <div v-if="spacesError" class="setting-row">
            <p class="update-error">空间信息读取失败：{{ spacesError }}</p>
          </div>
          <div v-if="features.drive && personalSpace" class="setting-row">
            <label class="setting-label">个人网盘</label>
            <p class="setting-hint">{{ personalUsage }} · 挂载在「此电脑」</p>
          </div>
          <div v-if="features.drive && features.shared && sharedSpace" class="setting-row">
            <label class="setting-label">共享空间</label>
            <p class="setting-hint">{{ sharedUsage }}</p>
          </div>
        </div>
      </div>

      <!-- AI 工具连接（知识与听记 MCP，只读） -->
      <div class="card settings-card">
        <div class="card-header">
          <h2>AI 工具连接</h2>
        </div>
        <div class="settings-body">
          <p class="setting-hint">
            把地址与令牌填进支持 MCP 的 AI 客户端（Cherry Studio、Claude Desktop 等），AI
            就能检索企业知识、读取会议纪要与待办，并向知识库或听记提问。数据范围与当前登录账号一致，操作均为只读。
          </p>
          <template v-if="mcpInfo">
            <div class="setting-row mcp-row">
              <label class="setting-label">服务地址</label>
              <code class="mcp-value">{{ mcpInfo.url }}</code>
              <button v-content-motion="mcpCopied" class="text-button" type="button" @click="copyMcp('url')">{{ mcpCopied === 'url' ? '已复制' : '复制' }}</button>
            </div>
            <div class="setting-row mcp-row">
              <label class="setting-label">配对令牌</label>
              <code class="mcp-value">{{ mcpInfo.token }}</code>
              <button v-content-motion="mcpCopied" class="text-button" type="button" @click="copyMcp('token')">{{ mcpCopied === 'token' ? '已复制' : '复制' }}</button>
            </div>
            <p class="setting-hint">
              客户端鉴权选 Bearer Token（即请求头 Authorization: Bearer + 令牌）；使用前需在「知识」页登录。
              重新生成令牌后，已接入的客户端立即失效。
            </p>
            <button :class="['text-button', 'mcp-regen', { 'meeting-danger': confirmingMcpRegen }]" type="button" @click="regenerateMcp">
              {{ confirmingMcpRegen ? '再点一次确认重新生成' : '重新生成令牌' }}
            </button>
          </template>
          <p v-else class="setting-hint">暂时无法获取连接信息，请确认后台服务已启动后重试。</p>
        </div>
      </div>

      <!-- 关于与更新 -->
      <div class="card settings-card">
        <div class="card-header">
          <h2>关于与更新</h2>
        </div>
        <div class="settings-body">
          <div class="setting-row">
            <label class="setting-label">当前版本</label>
            <p class="setting-hint">EasyShare {{ appVersion || '…' }}</p>
            <div class="update-actions">
              <button class="secondary-button compact" type="button" :disabled="checking" @click="check">
                {{ checking ? '检查中…' : '检查更新' }}
              </button>
            </div>
          </div>

          <Transition v-bind="presenceMotion" name="es-fade">
          <div v-if="updateError" class="setting-row">
            <p class="update-error">{{ updateError }}</p>
          </div>
          </Transition>

          <div v-if="checkResult && !checkResult.hasUpdate" class="setting-row">
            <p class="setting-hint">已是最新版本（{{ checkResult.latestVersion }}）</p>
          </div>

          <template v-if="checkResult?.hasUpdate">
            <div class="setting-row">
              <label class="setting-label">新版本 {{ checkResult.latestVersion }}</label>
              <p class="setting-hint">
                发布于 {{ checkResult.publishedAt || '—' }}
                <template v-if="checkResult.asset"> · 安装包约 {{ formatBytes(checkResult.asset.size) }}</template>
              </p>
              <pre v-if="checkResult.notes" class="update-notes">{{ checkResult.notes }}</pre>
            </div>
            <div class="setting-row">
              <Transition v-bind="presenceMotion" name="es-content">
              <div v-if="downloadState === 'idle'" class="update-actions">
                <button class="primary-button compact" type="button" @click="download">下载更新</button>
              </div>
              <div v-else-if="downloadState === 'downloading'" class="update-progress">
                <div class="progress-track">
                  <div class="progress-fill" :style="{ transform: `scaleX(${Math.max(0, Math.min(100, progressPercent ?? 0)) / 100})` }"></div>
                </div>
                <span class="setting-hint">
                  {{ progressPercent !== null ? `${progressPercent}%` : '下载中…' }}{{ formatSpeed(progress?.speed) ? ` · ${formatSpeed(progress?.speed)}` : '' }}
                </span>
              </div>
              <div v-else class="update-actions">
                <button v-if="checkResult.canAutoInstall" class="primary-button compact" type="button" :disabled="applying" @click="apply">
                  {{ applying ? '正在重启…' : '重启并更新' }}
                </button>
                <button v-else class="primary-button compact" type="button" :disabled="applying" @click="apply">
                  前往下载
                </button>
                <button class="secondary-button compact" type="button" @click="openUpdatesFolder">打开下载目录</button>
              </div>
              </Transition>
              <p v-if="downloadState === 'downloaded' && !checkResult.canAutoInstall" class="setting-hint">
                {{ checkResult.installedMode ? '当前版本不支持自动安装，可从下载目录手动运行安装包' : 'macOS / 绿色版请手动安装：下载目录中双击安装包，或从浏览器下载后替换' }}
              </p>
              <Transition v-bind="presenceMotion" name="es-fade">
              <p v-if="applyError" class="update-error">{{ applyError }}</p>
              </Transition>
            </div>
          </template>
        </div>
      </div>
      </div>
    </div>

    <div class="settings-footer">
        <Transition v-bind="presenceMotion" name="es-fade">
        <span v-if="saved" class="save-success">已保存</span>
        </Transition>
      <button v-content-motion="saving" class="primary-button" type="button" :disabled="saving" @click="save">
        {{ saving ? '保存中…' : '保存设置' }}
      </button>
    </div>
  </div>
</template>
