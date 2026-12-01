import { QUOTA_UNLIMITED } from '../types/core'

const BYTE_UNITS = ['B', 'KB', 'MB', 'GB', 'TB'] as const

/**
 * 统一字节数格式化（默认 1 位小数，适合文件大小与传输量展示）。
 */
export const formatBytes = (value: number): string => {
  const bytes = Number.isFinite(value) ? Math.max(0, value) : 0
  if (bytes < 1024) return `${bytes} B`
  let scaled = bytes
  let unit = 0
  while (scaled >= 1024 && unit < BYTE_UNITS.length - 1) {
    scaled /= 1024
    unit++
  }
  return `${scaled.toFixed(1)} ${BYTE_UNITS[unit]}`
}

/**
 * 空间配额与容量统计格式化（支持不限标记，保留 2 位小数以精确展示 GB/TB 配额）。
 */
export const formatQuotaBytes = (bytes: number): string => {
  if (bytes === QUOTA_UNLIMITED) return '不限'
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < BYTE_UNITS.length - 1) {
    value /= 1024
    unit++
  }
  return `${unit === 0 ? value : value.toFixed(2)} ${BYTE_UNITS[unit]}`
}

/**
 * 可选字节量格式化（空值或非正数显示破折号，用于下载进度/安装包大小等场景）。
 */
export const formatOptionalBytes = (bytes?: number): string => {
  if (!bytes || !Number.isFinite(bytes) || bytes <= 0) return '—'
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < BYTE_UNITS.length - 1) {
    value /= 1024
    unit++
  }
  return `${value.toFixed(value >= 100 || unit === 0 ? 0 : 1)} ${BYTE_UNITS[unit]}`
}

/**
 * 传输速率格式化（非正数返回空串）。
 */
export const formatSpeed = (bytesPerSecond?: number): string => {
  if (!bytesPerSecond || !Number.isFinite(bytesPerSecond) || bytesPerSecond <= 0) return ''
  return `${formatOptionalBytes(bytesPerSecond)}/s`
}

/**
 * 截取 ISO 时间戳到分钟（YYYY-MM-DD HH:mm），用于后端已按统一格式下发的时间串。
 */
export const formatIsoMinute = (value?: string | null): string =>
  value ? value.replace('T', ' ').slice(0, 16) : ''

/**
 * 本地时区紧凑日期时间（M/D HH:mm），用于文件列表与回收站行。
 */
export const formatShortDateTime = (value?: string | null): string => {
  if (!value) return ''
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return ''
  return `${d.getMonth() + 1}/${d.getDate()} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

/**
 * 本地时区完整日期时间（YYYY-MM-DD HH:mm），用于详情面板与历史记录。
 */
export const formatFullDateTime = (value?: string | null): string => {
  if (!value) return ''
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

/**
 * 秒数格式化为 MM:SS，用于录音/会议时长。
 */
export const formatClockDuration = (seconds: number): string => {
  const total = Number.isFinite(seconds) ? Math.max(0, Math.floor(seconds)) : 0
  return `${String(Math.floor(total / 60)).padStart(2, '0')}:${String(total % 60).padStart(2, '0')}`
}

/**
 * 统一从未知异常中提取可读错误信息；当传入 fallback 且非 Error 实例时回落到 fallback。
 */
export const errorMessage = (value: unknown, fallback?: string): string => {
  if (value instanceof Error) return value.message
  if (fallback !== undefined) return fallback
  return String(value)
}
