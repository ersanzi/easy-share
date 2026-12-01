import { computed, onBeforeUnmount, ref } from 'vue'
import { core } from '../services/core'
import { onHostEvent } from '../services/runtime'
import { errorMessage } from '../utils/format'
import { isLoopbackURL } from '../utils/net'
import type { KnowledgeStatus } from '../types/core'

export interface UseKnowledgeSessionOptions {
  /** 每次成功刷新状态后触发（仅最新未销毁请求）。 */
  onStatus?: (status: KnowledgeStatus) => void
  /** 读取知识服务状态失败时触发（仅最新未销毁请求）。 */
  onError?: (message: string) => void
  /** 管理员更新知识服务地址（knowledge:target-changed）时触发。 */
  onTargetChanged?: () => void
  /** 宿主完成 SSO 登录或登出（knowledge:session-changed）时触发。 */
  onSessionChanged?: () => void | Promise<void>
}

const emptyKnowledgeStatus = (): KnowledgeStatus => ({
  configured: false,
  loggedIn: false,
  serverUrl: '',
  username: '',
  role: '',
  mode: '',
})

/**
 * 知识服务登录态的统一生命周期封装（供「知识」页与「会议听记」页共用）。
 *
 * 收口竞态保护（statusRequest 序号 + disposed 守卫）、回环/SSO 状态派生以及
 * `knowledge:target-changed` / `knowledge:session-changed` 宿主事件订阅与清理。
 */
export function useKnowledgeSession(options: UseKnowledgeSessionOptions = {}) {
  const status = ref<KnowledgeStatus>(emptyKnowledgeStatus())
  const statusLoading = ref(true)
  const serverIsLoopback = computed(() => isLoopbackURL(status.value.serverUrl))
  const ssoSession = computed(() => status.value.mode === 'sso')

  let disposed = false
  let statusRequest = 0
  const stopEvents: Array<() => void> = []

  const invalidateStatus = () => {
    ++statusRequest
  }

  const login = async (serverUrl: string, username: string, password: string): Promise<KnowledgeStatus | null> => {
    if (disposed) return null
    const request = ++statusRequest
    const result = await core.knowledgeLogin(serverUrl, username, password)
    if (disposed || request !== statusRequest) return null
    status.value = result
    statusLoading.value = false
    options.onStatus?.(result)
    return result
  }

  const refreshStatus = async (): Promise<KnowledgeStatus | null> => {
    if (disposed) return null
    const request = ++statusRequest
    try {
      const result = await core.knowledgeStatus()
      if (disposed || request !== statusRequest) return null
      status.value = result
      options.onStatus?.(result)
      return result
    } catch (e) {
      if (!disposed && request === statusRequest) {
        options.onError?.(errorMessage(e))
      }
      return null
    } finally {
      if (!disposed && request === statusRequest) {
        statusLoading.value = false
      }
    }
  }

  const subscribe = () => {
    if (stopEvents.length > 0) return
    if (options.onTargetChanged) {
      stopEvents.push(onHostEvent('knowledge:target-changed', options.onTargetChanged))
    }
    if (options.onSessionChanged) {
      stopEvents.push(onHostEvent('knowledge:session-changed', () => {
        void options.onSessionChanged?.()
      }))
    }
  }

  onBeforeUnmount(() => {
    disposed = true
    ++statusRequest
    stopEvents.forEach(stop => stop())
    stopEvents.length = 0
  })

  return {
    status,
    statusLoading,
    serverIsLoopback,
    ssoSession,
    refreshStatus,
    login,
    invalidateStatus,
    subscribe,
  }
}
