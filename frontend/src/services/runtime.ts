/**
 * Wails 运行时事件的唯一前端适配层（对应 core.ts 对 Go RPC 的封装）。
 *
 * 所有组件与 composable 只依赖本模块，禁止直接 import `wailsjs/runtime/runtime`：
 *  - 事件名集中声明在 HostEventName，消除跨文件字符串拼写漂移；
 *  - 测试与非 Wails 预览环境只需替换这一处接缝。
 */
import {
  EventsOff,
  EventsOn,
  OnFileDrop,
  OnFileDropOff,
  Quit,
  WindowIsMaximised,
  WindowMinimise,
  WindowToggleMaximise,
} from '../../wailsjs/runtime/runtime'

export type HostEventName =
  | 'auth:expired'
  | 'auth:restored'
  | 'auth:user-updated'
  | 'clipboard:changed'
  | 'cloud:changed'
  | 'core-event'
  | 'desktop:open-view'
  | 'knowledge:session-changed'
  | 'knowledge:target-changed'
  | 'plugin:updates-available'
  | 'update:available'
  | 'update:downloaded'
  | 'update:error'
  | 'update:progress'

export const onHostEvent = (event: HostEventName, callback: (...data: any[]) => void): (() => void) =>
  EventsOn(event, callback)

export const offHostEvent = (event: HostEventName): void => {
  EventsOff(event)
}

export const registerFileDrop = (
  callback: (x: number, y: number, paths: string[]) => void,
  useDropTarget: boolean,
): void => {
  OnFileDrop(callback, useDropTarget)
}

export const unregisterFileDrop = (): void => {
  OnFileDropOff()
}

export const minimiseWindow = (): void => {
  WindowMinimise()
}

export const toggleMaximiseWindow = (): void => {
  WindowToggleMaximise()
}

export const isWindowMaximised = (): Promise<boolean> => WindowIsMaximised()

export const quitApp = (): void => {
  Quit()
}
