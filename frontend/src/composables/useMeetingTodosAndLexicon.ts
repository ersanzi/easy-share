// 会议个性化热词、声纹库与待办事项管理 composable。
import { computed, ref, type Ref } from 'vue'
import { core } from '../services/core'
import type { MeetingRecord, MeetingTodo, MeetingVoiceprint } from '../types/core'
import { errorMessage } from '../utils/format'

export function useMeetingTodosAndLexicon(options: {
  selected: Ref<MeetingRecord | null>
  applyDetailUpdate: (pending: Promise<MeetingRecord>) => Promise<boolean>
  showNotice: (message: string, kind?: 'info' | 'error') => void
}) {
  const { selected, applyDetailUpdate, showNotice } = options

  // ─── 个性化热词 ───
  const hotwords = ref<string[]>([])
  const hotwordsMax = ref(100)
  const newHotword = ref('')
  const hotwordsBusy = ref(false)
  const hotwordsOpen = ref(false)

  const loadHotwords = async () => {
    try {
      const result = await core.meetingHotwordsGet()
      hotwords.value = result.words || []
      hotwordsMax.value = result.max || 100
    } catch {
      // 词表读不到不影响录音：转写按无热词走
    }
  }

  const addHotword = async () => {
    const word = newHotword.value.trim()
    if (!word || hotwordsBusy.value) return
    hotwordsBusy.value = true
    try {
      const result = await core.meetingHotwordsAdd([word])
      hotwords.value = result.words || []
      hotwordsMax.value = result.max || hotwordsMax.value
      newHotword.value = ''
    } catch (e) {
      showNotice(errorMessage(e), 'error')
    } finally {
      hotwordsBusy.value = false
    }
  }

  const removeHotword = async (word: string) => {
    if (hotwordsBusy.value) return
    hotwordsBusy.value = true
    try {
      const result = await core.meetingHotwordRemove(word)
      hotwords.value = result.words || []
    } catch (e) {
      showNotice(errorMessage(e), 'error')
    } finally {
      hotwordsBusy.value = false
    }
  }

  // ─── 声纹库 ───
  const voiceprints = ref<MeetingVoiceprint[]>([])

  const loadVoiceprints = async () => {
    try {
      voiceprints.value = (await core.meetingVoiceprints()) || []
    } catch {
      // 读不到不影响改名，只是下次不会自动认领
    }
  }

  const removeVoiceprint = async (name: string) => {
    if (hotwordsBusy.value) return
    hotwordsBusy.value = true
    try {
      voiceprints.value = (await core.meetingVoiceprintRemove(name)) || []
      showNotice(`已删除「${name}」的声纹，之后的会议不再自动认领`)
    } catch (e) {
      showNotice(errorMessage(e), 'error')
    } finally {
      hotwordsBusy.value = false
    }
  }

  // ─── 待办事项 ───
  const newTodoTask = ref('')
  const newTodoOwner = ref('')
  const todoBusy = ref(false)
  const editingTodoId = ref('')
  const editingTask = ref('')
  const pendingTodosCount = computed(() => (selected.value?.todos || []).filter(todo => !todo.done).length)

  const addTodo = async () => {
    if (!selected.value || todoBusy.value) return
    const task = newTodoTask.value.trim()
    if (!task) {
      showNotice('请先填写待办内容', 'error')
      return
    }
    todoBusy.value = true
    try {
      if (!await applyDetailUpdate(core.meetingTodoAdd(selected.value.id, task, newTodoOwner.value.trim()))) return
      newTodoTask.value = ''
      newTodoOwner.value = ''
    } catch (e) {
      showNotice(errorMessage(e), 'error')
    } finally {
      todoBusy.value = false
    }
  }

  const patchTodo = async (todo: MeetingTodo, patch: Partial<MeetingTodo>) => {
    if (!selected.value || todoBusy.value) return
    todoBusy.value = true
    try {
      if (!await applyDetailUpdate(core.meetingTodoUpdate(
        selected.value.id,
        todo.id,
        patch.task ?? todo.task,
        patch.owner_hint ?? todo.owner_hint,
        patch.due_hint ?? todo.due_hint,
        patch.done ?? todo.done,
      ))) return
    } catch (e) {
      showNotice(errorMessage(e), 'error')
    } finally {
      editingTodoId.value = ''
      todoBusy.value = false
    }
  }

  const toggleTodo = (todo: MeetingTodo) => patchTodo(todo, { done: !todo.done })

  const startEditTodo = (todo: MeetingTodo) => {
    editingTodoId.value = todo.id
    editingTask.value = todo.task
  }

  const saveEditTodo = (todo: MeetingTodo) => {
    const task = editingTask.value.trim()
    if (!task) {
      showNotice('待办内容不能为空', 'error')
      return
    }
    patchTodo(todo, { task })
  }

  const removeTodo = async (todo: MeetingTodo) => {
    if (!selected.value || todoBusy.value) return
    todoBusy.value = true
    try {
      if (!await applyDetailUpdate(core.meetingTodoRemove(selected.value.id, todo.id))) return
    } catch (e) {
      showNotice(errorMessage(e), 'error')
    } finally {
      todoBusy.value = false
    }
  }

  return {
    hotwords,
    hotwordsMax,
    newHotword,
    hotwordsBusy,
    hotwordsOpen,
    loadHotwords,
    addHotword,
    removeHotword,
    voiceprints,
    loadVoiceprints,
    removeVoiceprint,
    newTodoTask,
    newTodoOwner,
    todoBusy,
    editingTodoId,
    editingTask,
    pendingTodosCount,
    addTodo,
    toggleTodo,
    startEditTodo,
    saveEditTodo,
    removeTodo,
  }
}
