// 原生 WebView 与 Safari 共用的让步点，避免大批次的连续微任务饿死绘制和取消按钮。
export const yieldDriveOperation = async () => {
  const scheduler = (window as Window & { scheduler?: { yield: () => Promise<void> } }).scheduler
  if (scheduler?.yield) await scheduler.yield()
  else await new Promise<void>(resolve => window.setTimeout(resolve, 0))
}

// 操作编号没有凭据意义；使用平台随机源避免不同窗口/批次重用删除操作。
export const driveOperationId = () => Array.from(crypto.getRandomValues(new Uint8Array(16)), value => value.toString(16).padStart(2, '0')).join('')

export const selectedFileIdentity = (value: string | number | undefined) => typeof value === 'string' ? value
  : typeof value === 'number' && Number.isSafeInteger(value) ? String(value) : ''
