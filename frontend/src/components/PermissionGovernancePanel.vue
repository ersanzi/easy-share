<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useId, watch } from 'vue'
import { core } from '../services/core'
import { vContentMotion } from '../directives/contentMotion'
import { ADMIN_SCOPE_LABELS, type AdminMember, type PermissionAuditItem, type PermissionAuditQuery, type PermissionBaseline, type PermissionFlags, type PermissionHandoverSummary } from '../types/core'

const props = defineProps<{ operatorId: string; isSuper: boolean }>()
const emit = defineEmits<{ 'busy-change': [busy: boolean] }>()
const uid = useId()
const fieldId = (name: string) => uid + '-' + name
const errorText = (e: unknown) => e instanceof Error ? e.message : String(e)
const features: { key: keyof PermissionFlags; label: string }[] = [
  { key: 'knowledge', label: '知识问答' }, { key: 'meeting', label: '会议听记' },
  { key: 'drive', label: '网盘' }, { key: 'shared', label: '共享空间' }, { key: 'plugin', label: '插件中心' },
]
const actions = [
  ['feature.save', '修改功能权限'], ['role.assign', '分配权限组'], ['baseline.initialize', '初始化账号权限'],
  ['baseline.save', '修改安全基线'], ['role.save', '保存权限组'], ['role.delete', '删除权限组'],
  ['space.grant', '授权空间'], ['space.revoke', '撤销空间授权'], ['file.members.replace', '替换文件成员'],
  ['file.member.remove', '移除文件成员'], ['file.visibility', '修改文件可见范围'],
  ['space.create', '开通协同空间'], ['space.update', '修改空间设置'], ['member.department', '调整成员部门'],
]
const availableActions = computed(() => props.isSuper ? actions : actions.slice(0, 3))
const actionLabel = (action: string) => actions.find(([value]) => value === action)?.[1] ?? '其他权限事件'
const validId = (value: string) => /^[1-9]\d{0,18}$/.test(value) && BigInt(value) <= 9223372036854775807n
let generation = 0, auditGeneration = 0, summaryGeneration = 0, exportGeneration = 0
const current = (request: number) => request === generation && !!props.operatorId

const baseline = ref<PermissionBaseline | null>(null)
const baselineDraft = ref<PermissionBaseline | null>(null)
const baselineLoading = ref(false)
const baselineSaving = ref(false)
const baselineError = ref('')
const baselineNotice = ref('')
const baselineInvalid = ref(false)
const baselineDirty = computed(() => !!baselineDraft.value && features.some(({ key }) => baselineDraft.value?.[key] !== baseline.value?.[key]))
const checkBaseline = (value: PermissionBaseline) => {
  if (!value || !Number.isSafeInteger(value.revision) || value.revision < 1 || features.some(({ key }) => typeof value[key] !== 'boolean')) throw new Error('安全基线响应不完整，请重试')
  return value
}
const loadBaseline = async () => {
  if (!props.isSuper || !props.operatorId || baselineSaving.value || baselineLoading.value) return
  const request = generation
  baselineLoading.value = true; baselineError.value = ''; baselineNotice.value = ''
  const keepDraft = baselineDirty.value
  try {
    const result = await core.adminPermissionBaseline()
    if (!current(request)) return
    baseline.value = { ...checkBaseline(result) }
    baselineDraft.value = keepDraft && baselineDraft.value ? { ...baselineDraft.value, revision: result.revision } : { ...result }
    if (keepDraft) baselineNotice.value = '已读取最新版本，未保存的选择已保留。请核对后再保存。'
  } catch (e) { if (current(request)) baselineError.value = errorText(e) }
  finally { if (current(request)) baselineLoading.value = false }
}
const saveBaseline = async () => {
  if (!props.isSuper || !baselineDraft.value || baselineLoading.value || baselineSaving.value) return
  baselineError.value = ''; baselineNotice.value = ''
  baselineInvalid.value = baselineDraft.value.shared && !baselineDraft.value.drive
  if (baselineInvalid.value) { await nextTick(); document.getElementById(fieldId('drive'))?.focus(); return }
  const request = generation
  const submitted = { ...baselineDraft.value }
  baselineSaving.value = true
  try {
    const result = await core.adminSavePermissionBaseline(submitted)
    if (!current(request)) return
    baseline.value = { ...checkBaseline(result) }; baselineDraft.value = { ...result }
    baselineNotice.value = '安全基线已保存，仅影响尚未初始化权限的账号。'
  } catch (e) { if (current(request)) baselineError.value = errorText(e) }
  finally { if (current(request)) baselineSaving.value = false }
}

const emptyFilters = () => ({ targetUserId: '', actorId: '', action: '', fromTime: '', toTime: '' })
const filters = ref(emptyFilters())
const appliedFilters = ref(emptyFilters())
const appliedQuery = ref<PermissionAuditQuery>({ limit: 50 })
const filterErrors = ref<Partial<Record<keyof ReturnType<typeof emptyFilters>, string>>>({})
const filtersDirty = computed(() => JSON.stringify(filters.value) !== JSON.stringify(appliedFilters.value))
const auditItems = ref<PermissionAuditItem[]>([])
const auditLoading = ref(false)
const auditReady = ref(false)
const auditError = ref('')
const nextBeforeId = ref<string | null>(null)
const hasMore = ref(false)
const auditPageCount = ref(0)
const exportBusy = ref(false)
const exportPages = ref(0)
const exportError = ref('')
const exportNotice = ref('')
// 游标必须严格递减，防止缺失/循环游标把导出挂成无穷请求。
const checkCursor = (more: boolean, next: string | null, before?: string) => {
  if (typeof more !== 'boolean' || (more && (!next || !validId(next) || (before && BigInt(next) >= BigInt(before))))) throw new Error('审计分页信息异常，请重新查询')
}
const queryFromForm = async (): Promise<PermissionAuditQuery | null> => {
  const value = filters.value
  const errors: typeof filterErrors.value = {}
  for (const key of ['targetUserId', 'actorId'] as const) if (value[key].trim() && !validId(value[key].trim())) errors[key] = '请填写有效的正整数账号编号'
  if (!props.isSuper && value.actorId.trim() && value.actorId.trim() !== props.operatorId) errors.actorId = '当前管理范围只能按本人筛选操作者'
  if (value.fromTime && value.toTime && value.fromTime >= value.toTime) errors.toTime = '结束时间必须晚于开始时间'
  filterErrors.value = errors
  if (Object.keys(errors).length) { await nextTick(); document.getElementById(fieldId(Object.keys(errors)[0]))?.focus(); return null }
  const query: PermissionAuditQuery = { limit: 50 }
  for (const key of Object.keys(value) as (keyof typeof value)[]) if (value[key].trim()) query[key] = value[key].trim()
  return query
}
const loadAudit = async (append = false) => {
  if (!props.operatorId || auditLoading.value || exportBusy.value || (append && (filtersDirty.value || !hasMore.value || !nextBeforeId.value))) return
  const owner = generation
  const query = append ? { ...appliedQuery.value, beforeId: nextBeforeId.value! } : await queryFromForm()
  if (!query || !current(owner)) return
  const request = ++auditGeneration
  if (!append) {
    appliedQuery.value = { ...query }; appliedFilters.value = { ...filters.value }
    auditItems.value = []; auditReady.value = false; hasMore.value = false; nextBeforeId.value = null; auditPageCount.value = 0
  }
  auditLoading.value = true; auditError.value = ''; exportError.value = ''; exportNotice.value = ''
  try {
    const page = await core.adminPermissionAudit(query)
    if (!current(owner) || request !== auditGeneration) return
    if (!page || !Array.isArray(page.items)) throw new Error('审计响应不完整，请重试')
    checkCursor(page.hasMore, page.nextBeforeId, query.beforeId)
    const known = new Set(auditItems.value.map(item => item.auditId))
    auditItems.value = [...(append ? auditItems.value : []), ...page.items.filter(item => !known.has(item.auditId))]
    nextBeforeId.value = page.nextBeforeId; hasMore.value = page.hasMore
    auditReady.value = true; auditPageCount.value++
  } catch (e) { if (current(owner) && request === auditGeneration) auditError.value = errorText(e) }
  finally { if (current(owner) && request === auditGeneration) auditLoading.value = false }
}
const exportAudit = async () => {
  if (exportBusy.value || auditLoading.value || !auditReady.value || filtersDirty.value || !props.operatorId) return
  const owner = generation, request = ++exportGeneration
  const query = { ...appliedQuery.value }
  exportBusy.value = true; exportPages.value = 0; exportError.value = ''; exportNotice.value = ''
  const parts: string[] = []
  let beforeId: string | undefined, header = ''
  try {
    for (;;) {
      const page = await core.adminPermissionAuditExport({ ...query, ...(beforeId ? { beforeId } : {}) })
      if (!current(owner) || request !== exportGeneration) return
      if (!page || typeof page.csv !== 'string') throw new Error('导出响应不完整')
      checkCursor(page.hasMore, page.nextBeforeId, beforeId)
      const csv = page.csv.replace(/^\uFEFF/, '')
      const end = csv.indexOf('\n')
      if (end < 0) throw new Error('CSV 表头不完整')
      const pageHeader = csv.slice(0, end).replace(/\r$/, '')
      if (!header) { header = pageHeader; parts.push('\uFEFF' + csv) }
      else {
        if (pageHeader !== header) throw new Error('CSV 分页表头不一致，请重试')
        parts.push(csv.slice(end + 1))
      }
      exportPages.value++
      if (!page.hasMore) break
      beforeId = page.nextBeforeId!
    }
    // 所有页成功后才下载；失败、取消、换号均不交付不完整文件。
    const url = URL.createObjectURL(new Blob(parts, { type: 'text/csv;charset=utf-8' }))
    const anchor = document.createElement('a')
    anchor.href = url; anchor.download = 'permission-audit.csv'; anchor.hidden = true
    document.body.appendChild(anchor)
    try { anchor.click() } finally { anchor.remove(); setTimeout(() => URL.revokeObjectURL(url), 1000) }
    exportNotice.value = 'CSV 已生成，共 ' + exportPages.value + ' 页。'
  } catch (e) { if (current(owner) && request === exportGeneration) exportError.value = '导出失败，未生成文件：' + errorText(e) }
  finally { if (current(owner) && request === exportGeneration) exportBusy.value = false }
}
const cancelExport = () => { ++exportGeneration; exportBusy.value = false; exportNotice.value = '已取消导出，未生成文件。' }
const flagLabel = (value: boolean | null | undefined) => value === true ? '开启' : value === false ? '关闭' : '未记录'

const members = ref<AdminMember[]>([])
const membersLoading = ref(false)
const membersReady = ref(false)
const membersError = ref('')
const targetUserId = ref('')
const summary = ref<PermissionHandoverSummary | null>(null)
const summaryLoading = ref(false)
const summaryError = ref('')
const summaryInvalid = ref(false)
const loadMembers = async () => {
  if (!props.operatorId || membersLoading.value) return
  const request = generation
  membersLoading.value = true; membersError.value = ''; membersReady.value = false
  try {
    const result = await core.adminPermissionMembers()
    if (!current(request)) return
    if (!Array.isArray(result)) throw new Error('成员列表响应不完整')
    members.value = result; membersReady.value = true
    if (!result.some(member => member.userId === targetUserId.value)) targetUserId.value = ''
  } catch (e) { if (current(request)) membersError.value = errorText(e) }
  finally { if (current(request)) membersLoading.value = false }
}
watch(targetUserId, () => { ++summaryGeneration; summary.value = null; summaryError.value = ''; summaryInvalid.value = false; summaryLoading.value = false }, { flush: 'sync' })
const loadSummary = async () => {
  if (!membersReady.value || summaryLoading.value || !props.operatorId) return
  summaryInvalid.value = !members.value.some(member => member.userId === targetUserId.value)
  if (summaryInvalid.value) { await nextTick(); document.getElementById(fieldId('employee'))?.focus(); return }
  const owner = generation, request = ++summaryGeneration, userId = targetUserId.value
  summaryLoading.value = true; summaryError.value = ''; summary.value = null
  try {
    const result = await core.adminPermissionHandoverSummary(userId)
    if (!current(owner) || request !== summaryGeneration) return
    if (!result || result.userId !== userId || !result.permission?.permissions || !result.assets || result.assetCoverage !== 'registered_metadata_only' || result.transferSupported !== false) throw new Error('交接摘要响应不完整或版本不匹配，请重试')
    summary.value = result
  } catch (e) { if (current(owner) && request === summaryGeneration) summaryError.value = errorText(e) }
  finally { if (current(owner) && request === summaryGeneration) summaryLoading.value = false }
}
const sourceLabel = (source: string) => ({ explicit: '账号单独授权', role: '权限组', initial_baseline: '初始基线快照', baseline_pending: '基线预览（尚未初始化）', inactive: '账号未启用', invalid_binding: '权限组绑定异常' }[source] ?? '未知来源')
const formatCount = (value: number | undefined) => value == null || !Number.isFinite(value) ? '未返回' : value.toLocaleString('zh-CN')
const busy = computed(() => baselineSaving.value || baselineLoading.value || auditLoading.value || exportBusy.value || summaryLoading.value)
watch(busy, value => emit('busy-change', value))
watch(() => [props.operatorId, props.isSuper], () => {
  // 身份变化先作废所有请求，再清除前一账号数据；旧 finally 也不能解锁新请求。
  ++generation; ++auditGeneration; ++summaryGeneration; ++exportGeneration
  baseline.value = null; baselineDraft.value = null; baselineLoading.value = false; baselineSaving.value = false
  baselineError.value = ''; baselineNotice.value = ''; baselineInvalid.value = false
  filters.value = emptyFilters(); appliedFilters.value = emptyFilters(); filterErrors.value = {}; appliedQuery.value = { limit: 50 }
  auditItems.value = []; auditLoading.value = false; auditReady.value = false; auditError.value = ''; hasMore.value = false; nextBeforeId.value = null; auditPageCount.value = 0
  exportBusy.value = false; exportPages.value = 0; exportError.value = ''; exportNotice.value = ''
  members.value = []; membersLoading.value = false; membersReady.value = false; membersError.value = ''; targetUserId.value = ''
  summary.value = null; summaryLoading.value = false; summaryError.value = ''; summaryInvalid.value = false
  if (props.operatorId) { void loadBaseline(); void loadAudit(); void loadMembers() }
}, { immediate: true, flush: 'sync' })
onBeforeUnmount(() => { ++generation; ++exportGeneration; emit('busy-change', false) })
</script>

<template>
  <div class="admin-panel permission-governance" role="tabpanel" aria-label="权限治理">
    <section v-if="isSuper" class="card" :aria-busy="baselineLoading || baselineSaving">
      <header class="card-header"><div><span class="section-label">新账号</span><h2 :id="fieldId('baseline-title')">安全默认基线</h2></div></header>
      <p class="setting-hint">仅决定尚未初始化权限的账号。已有单独授权、权限组及初始快照不会随基线更新而改变；勾选后保存才生效。</p>
      <p v-if="baselineLoading" role="status">正在读取安全基线…</p>
      <form v-if="baselineDraft" :aria-labelledby="fieldId('baseline-title')" @submit.prevent="saveBaseline">
        <fieldset class="governance-fields" :disabled="baselineLoading || baselineSaving">
          <legend>允许新账号使用的功能</legend>
          <div class="governance-flags"><div v-for="feature in features" :key="feature.key" class="governance-check">
            <input :id="fieldId(feature.key)" v-model="baselineDraft[feature.key]" :name="feature.key" type="checkbox" :aria-invalid="feature.key === 'drive' && baselineInvalid" :aria-describedby="feature.key === 'drive' && baselineInvalid ? fieldId('baseline-invalid') : undefined" @change="baselineInvalid = false; baselineNotice = ''">
            <label :for="fieldId(feature.key)">{{ feature.label }}</label>
          </div></div>
          <p v-if="baselineInvalid" :id="fieldId('baseline-invalid')" class="governance-error">开启共享空间时，也需要开启网盘。</p>
          <div class="governance-actions"><button class="primary-button compact" type="submit" :disabled="!baselineDirty">{{ baselineSaving ? '保存中…' : '保存安全基线' }}</button><span class="setting-hint">版本 {{ baselineDraft.revision }} · {{ baselineDirty ? '有未保存的修改' : '与服务器一致' }}</span></div>
        </fieldset>
      </form>
      <p v-if="baselineError" class="governance-error" role="alert">{{ baselineError }}{{ baselineDraft ? '；草稿仍保留。' : '；尚未取得安全基线。' }}<button class="text-button" type="button" :disabled="baselineLoading || baselineSaving" @click="loadBaseline">读取最新版本</button></p>
      <p v-else-if="!baselineDraft && !baselineLoading" class="setting-hint">尚未读取安全基线。<button class="text-button" type="button" @click="loadBaseline">读取基线</button></p>
      <p role="status" v-content-motion="baselineNotice">{{ baselineNotice }}</p>
    </section>

    <section class="card">
      <header class="card-header"><div><span class="section-label">变更记录</span><h2 :id="fieldId('audit-title')">权限审计</h2></div></header>
      <p class="setting-hint">仅显示管理范围内的脱敏记录；权限变化只展示五项功能开关。时间按控制面本地时间筛选，包含开始、不包含结束。</p>
      <!-- 本项目 Vue 编译器尚未识别 search 标签，通过原生动态元素保留语义。 -->
      <component is="search"><form :aria-labelledby="fieldId('audit-title')" novalidate @submit.prevent="loadAudit(false)">
        <fieldset class="governance-fields" :disabled="auditLoading || exportBusy">
          <legend>筛选审计记录</legend>
          <div class="governance-filter-grid">
            <div v-for="field in (['targetUserId', 'actorId'] as const)" :key="field" class="admin-field">
              <label :for="fieldId(field)">{{ field === 'targetUserId' ? '目标账号编号' : '操作者账号编号' }}</label>
              <input :id="fieldId(field)" v-model="filters[field]" class="setting-input" :name="field" type="text" inputmode="numeric" :aria-invalid="!!filterErrors[field]" :aria-describedby="filterErrors[field] ? fieldId(field + '-error') : undefined" @input="delete filterErrors[field]">
              <span v-if="filterErrors[field]" :id="fieldId(field + '-error')" class="governance-error">{{ filterErrors[field] }}</span>
            </div>
            <div class="admin-field"><label :for="fieldId('action')">操作类型</label><select :id="fieldId('action')" v-model="filters.action" name="action" class="setting-input"><option value="">全部可见类型</option><option v-for="[value, label] in availableActions" :key="value" :value="value">{{ label }}</option></select></div>
            <div v-for="field in (['fromTime', 'toTime'] as const)" :key="field" class="admin-field"><label :for="fieldId(field)">{{ field === 'fromTime' ? '开始时间（含）' : '结束时间（不含）' }}</label><input :id="fieldId(field)" v-model="filters[field]" class="setting-input" type="datetime-local" :name="field" :aria-invalid="!!filterErrors[field]" :aria-describedby="filterErrors[field] ? fieldId(field + '-error') : undefined" @input="delete filterErrors[field]"><span v-if="filterErrors[field]" :id="fieldId(field + '-error')" class="governance-error">{{ filterErrors[field] }}</span></div>
          </div>
          <p v-if="!isSuper" class="setting-hint">操作者可留空，或填写本人编号 {{ operatorId }}。</p>
          <div class="governance-actions"><button type="submit" class="primary-button compact">{{ auditLoading ? '查询中…' : '查询审计' }}</button><button type="button" class="secondary-button compact" @click="filters = emptyFilters(); filterErrors = {}">清空筛选</button><button type="button" class="secondary-button compact" :disabled="!auditReady || filtersDirty" @click="exportAudit">导出当前查询 CSV</button></div>
        </fieldset>
      </form></component>
      <p v-if="filtersDirty" class="setting-hint" role="status">筛选已修改，请查询后再翻页或导出；下方仍是上次查询结果。</p>
      <p v-if="auditError" class="governance-error" role="alert">读取失败：{{ auditError }}<button type="button" class="text-button" :disabled="auditLoading || exportBusy" @click="loadAudit(auditReady && hasMore)">重试</button></p>
      <p v-if="auditLoading" role="status">正在读取审计记录…</p>
      <div v-if="auditReady" v-content-motion="auditPageCount">
        <p v-if="!auditItems.length" class="admin-empty">当前查询没有可见审计记录。</p>
        <div v-else class="governance-table-scroll" tabindex="0" role="region" aria-label="权限审计明细，可横向滚动">
          <table class="governance-table"><caption>已加载 {{ auditItems.length }} 条记录 · {{ auditPageCount }} 页</caption><thead><tr><th scope="col">时间 / 记录</th><th scope="col">操作 / 账号</th><th scope="col">功能变化（修改前 → 修改后）</th></tr></thead>
            <tbody><tr v-for="item in auditItems" :key="item.auditId"><td><time>{{ item.createTime }}</time><small>{{ item.auditId }}</small></td><td>{{ actionLabel(item.action) }}<small>操作者 {{ item.actorId ?? '已脱敏' }}<br>目标账号 {{ item.targetUserId ?? '不适用' }}<br>对象 {{ item.targetId ?? '未提供' }}</small></td><td><ul v-if="item.beforePermissions || item.afterPermissions" class="governance-changes"><li v-for="feature in features" :key="feature.key">{{ feature.label }}：{{ flagLabel(item.beforePermissions?.[feature.key]) }} → {{ flagLabel(item.afterPermissions?.[feature.key]) }}</li></ul><span v-else class="setting-hint">此类事件不提供功能开关快照</span></td></tr></tbody>
          </table>
        </div>
        <div class="governance-actions"><button v-if="hasMore" type="button" class="secondary-button compact" :disabled="auditLoading || exportBusy || filtersDirty" @click="loadAudit(true)">{{ auditLoading ? '读取中…' : '加载下一页' }}</button><span v-else-if="auditItems.length" class="setting-hint">已到最后一页</span></div>
      </div>
      <p v-else-if="!auditLoading && !auditError" class="setting-hint">尚未查询审计记录。</p>
      <div role="status" aria-live="polite"><p v-if="exportBusy">正在导出，已读取 {{ exportPages }} 页… <button type="button" class="text-button" @click="cancelExport">取消导出</button></p><p v-else>{{ exportNotice }}</p></div>
      <p v-if="exportError" class="governance-error" role="alert">{{ exportError }}<button type="button" class="text-button" :disabled="auditLoading || exportBusy || filtersDirty" @click="exportAudit">重新导出</button></p>
    </section>

    <section class="card">
      <header class="card-header"><div><span class="section-label">员工交接准备</span><h2 :id="fieldId('handover-title')">只读摘要</h2></div></header>
      <p class="setting-hint">仅统计控制面已登记的文件元数据与显式授权，不代表对象存储完整盘点。当前不支持资产转移，查看摘要不会执行转移或撤权。</p>
      <p v-if="membersLoading" role="status">正在读取可查看的员工…</p>
      <p v-if="membersError" class="governance-error" role="alert">员工读取失败：{{ membersError }} <button type="button" class="text-button" :disabled="membersLoading" @click="loadMembers">重试</button></p>
      <p v-else-if="membersReady && !members.length" class="admin-empty">当前管理范围内没有可查看的员工。</p>
      <form v-if="membersReady && members.length" :aria-labelledby="fieldId('handover-title')" novalidate @submit.prevent="loadSummary">
        <div class="governance-actions"><div class="admin-field"><label :for="fieldId('employee')">选择员工</label><select :id="fieldId('employee')" v-model="targetUserId" class="setting-input" name="employee" :aria-invalid="summaryInvalid" :aria-describedby="summaryInvalid ? fieldId('employee-error') : undefined"><option value="">请选择员工</option><option v-for="member in members" :key="member.userId" :value="member.userId">{{ member.nickName || member.userName }} · {{ member.userId }}</option></select><span v-if="summaryInvalid" :id="fieldId('employee-error')" class="governance-error">请先选择员工</span></div><button type="submit" class="primary-button compact" :disabled="summaryLoading">{{ summaryLoading ? '读取中…' : '查看交接摘要' }}</button></div>
      </form>
      <p v-if="summaryLoading" role="status">正在读取员工摘要…</p>
      <p v-if="summaryError" class="governance-error" role="alert">摘要读取失败：{{ summaryError }}<button type="button" class="text-button" :disabled="summaryLoading" @click="loadSummary">重试</button></p>
      <div v-if="summary" v-content-motion="summary" class="governance-summary">
        <h3>账号 {{ summary.userId }} · {{ summary.status === '0' ? '正常' : summary.status === '1' ? '停用' : '状态未知' }}</h3>
        <dl class="governance-summary-grid"><div><dt>部门编号</dt><dd>{{ summary.deptId ?? '未分配' }}</dd></div><div><dt>管理范围</dt><dd>{{ ADMIN_SCOPE_LABELS[summary.adminScope] ?? '未知范围' }}</dd></div><div><dt>已分配权限组</dt><dd>{{ formatCount(summary.assignedRoleCount) }}</dd></div><div><dt>权限来源</dt><dd>{{ sourceLabel(summary.permission.permissionSource) }}</dd></div><div><dt>基线版本</dt><dd>{{ summary.permission.baselineRevision ?? '不适用' }}</dd></div></dl>
        <ul class="governance-flags governance-changes"><li v-for="feature in features" :key="feature.key">{{ feature.label }}：{{ flagLabel(summary.permission.permissions[feature.key]) }}</li></ul>
        <dl class="governance-summary-grid"><div><dt>个人有效文件</dt><dd>{{ formatCount(summary.assets.personalActiveFiles) }}</dd></div><div><dt>个人回收文件</dt><dd>{{ formatCount(summary.assets.personalRecycledFiles) }}</dd></div><div><dt>个人已登记容量（字节）</dt><dd>{{ formatCount(summary.assets.personalRegisteredBytes) }}</dd></div><div><dt>上传到共享空间的文件</dt><dd>{{ formatCount(summary.assets.sharedUploadedFiles) }}</dd></div><div><dt>显式空间授权</dt><dd>{{ formatCount(summary.assets.explicitSpaceGrants) }}</dd></div><div><dt>显式文件授权</dt><dd>{{ formatCount(summary.assets.explicitFileGrants) }}</dd></div></dl>
        <p class="governance-readonly">只读核对 · 仅已登记资产 · 未执行资产转移</p>
      </div>
      <p v-else-if="!summaryLoading && !summaryError && membersReady && members.length" class="setting-hint">选择员工并查看摘要后，才会显示权限与资产计数。</p>
    </section>
  </div>
</template>

