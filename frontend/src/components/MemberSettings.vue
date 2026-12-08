<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { core } from '../services/core'
import { useEasyShare } from '../composables/useEasyShare'
import type { DeliverySettings } from '../types/core'
const app = useEasyShare()
const isMac = /Mac/.test(navigator.platform)
const draft = ref<DeliverySettings>({ ...app.memberSettings.value })
const busy = ref('')
const message = ref('')
const error = ref('')
const dirty = computed(() => JSON.stringify(draft.value) !== JSON.stringify(app.memberSettings.value))
watch(app.memberSettings, (settings, previous) => { if (!draft.value.saveDir || JSON.stringify(draft.value) === JSON.stringify(previous)) draft.value = { ...settings } })
const choose = async () => {
  if (busy.value) return
  busy.value = 'directory'; error.value = ''
  try { const path = await core.memberChooseDirectory(); if (path) draft.value.saveDir = path }
  catch (e) { error.value = e instanceof Error ? e.message : String(e) }
  finally { busy.value = '' }
}
const requestNotifications = async () => {
  busy.value = 'notifications'; message.value = ''; error.value = ''
  try {
    const allowed = await core.memberRequestNotifications()
    await app.loadMemberSettings()
    message.value = allowed ? '桌面消息提醒已开启' : '系统尚未允许桌面提醒，文件仍会显示在历史记录中。'
  } catch (e) { error.value = e instanceof Error ? e.message : String(e) }
  finally { busy.value = '' }
}
const save = async () => {
  busy.value = 'settings'; message.value = ''; error.value = ''
  try { await core.memberSaveSettings(draft.value); await app.loadMemberSettings(true); draft.value = { ...app.memberSettings.value }; message.value = '文件接收设置已保存' }
  catch (e) { error.value = e instanceof Error ? e.message : String(e) }
  finally { busy.value = '' }
}
const preference = async (sender: string, mode: string) => {
  busy.value = sender; message.value = ''; error.value = ''
  try { await core.memberSetPreference(sender, mode); await app.loadMemberSettings(true); await app.refreshMemberInbox(); message.value = '这位成员的接收方式已更新' }
  catch (e) { error.value = e instanceof Error ? e.message : String(e) }
  finally { busy.value = '' }
}
</script>

<template>
  <section v-if="app.currentUser.value.features?.drive" class="card member-settings" aria-labelledby="member-settings-title">
    <header class="card-header"><div><span class="section-label">团队文件</span><h2 id="member-settings-title">文件接收与快捷发送</h2></div><button class="secondary-button" type="submit" form="member-settings-form" :disabled="!!busy || !dirty">{{ busy === 'settings' ? '保存中…' : '保存设置' }}</button></header>
    <form id="member-settings-form" class="member-settings-body" @submit.prevent="save"><div class="member-setting-field"><label for="member-save-dir">默认保存位置</label><div><input id="member-save-dir" v-model="draft.saveDir" class="setting-input" type="text" required :disabled="!!busy" aria-describedby="member-save-dir-hint" spellcheck="false" autocapitalize="none" /><button class="secondary-button" type="button" :disabled="!!busy" @click="choose">选择目录</button></div><span id="member-save-dir-hint" class="setting-hint">成员文件下载后保存到此目录。</span></div>
      <label class="member-setting-field"><span>新成员首次发来文件</span><select v-model="draft.receiveMode" class="setting-input" :disabled="!!busy"><option value="ask">先询问接收方式（推荐）</option><option value="manual">先提醒，检查后下载</option><option value="auto">自动下载所有新成员的文件</option></select></label>
      <div class="member-setting-toggles"><label><input v-model="draft.sound" type="checkbox" :disabled="!!busy" /><span>收到文件时播放提示音</span></label><label><input v-model="draft.notifications" type="checkbox" :disabled="!!busy" /><span>显示桌面消息提醒</span></label><label><input v-model="draft.quickSend" type="checkbox" :disabled="!!busy" /><span>启用按键拖拽快捷发送</span></label></div>
      <div v-if="isMac && draft.notifications && app.memberNotificationAllowed.value === false" class="member-notification-permission"><p class="setting-hint">系统尚未允许桌面消息提醒。</p><button class="secondary-button" type="button" :disabled="!!busy" @click="requestNotifications">允许消息提醒</button></div>
      <label class="member-setting-field"><span>快捷发送按键</span><select v-model="draft.shortcut" class="setting-input" :disabled="!!busy || !draft.quickSend"><option value="Ctrl">Ctrl</option><option value="Alt">{{ isMac ? 'Option ⌥' : 'Alt' }}</option><option value="Shift">Shift</option><option value="Command">{{ isMac ? 'Command ⌘' : 'Windows 键' }}</option></select><span class="setting-hint">按住此键拖动文件，在成员头像上松手即可发送；遇到快捷键冲突时可更换。</span></label>
      <div v-if="app.memberPreferences.value.length" class="member-sender-preferences"><h3>按成员设置接收方式</h3><div v-for="item in app.memberPreferences.value" :key="item.senderId"><span>{{ item.senderName }}</span><select class="setting-input" :value="item.mode" :disabled="!!busy" :aria-label="`${item.senderName}的接收方式`" @change="preference(item.senderId, ($event.target as HTMLSelectElement).value)"><option value="manual">检查后下载</option><option value="auto">自动下载</option><option value="blocked">暂停接收</option></select></div></div>
      <p v-if="message" role="status" class="member-inline-status">{{ message }}</p><p v-if="error" role="alert" class="member-inline-error">{{ error }}</p>
    </form>
  </section>
</template>
