// 会议导出（Markdown / Word）与图文海报（PNG / PDF / 剪贴板）独立 composable。
import { nextTick, onBeforeUnmount, ref, watch, type Ref } from 'vue'
import type { MeetingRecord } from '../types/core'
import { errorMessage } from '../utils/format'
import { buildMeetingMarkdown } from '../utils/meetingModel'

export function downloadBlob(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = filename
  anchor.click()
  URL.revokeObjectURL(url)
}

export function useMeetingExport(options: {
  selected: Ref<MeetingRecord | null>
  formatTime: (seconds: number) => string
  showNotice: (message: string, kind?: 'info' | 'error') => void
}) {
  const { selected, formatTime, showNotice } = options

  const exportBusy = ref('')
  const posterOpen = ref(false)
  const posterTheme = ref<string>('report')
  const posterBusy = ref(false)
  const posterCaptureHost = ref<HTMLElement | null>(null)
  const posterModalRef = ref<HTMLElement | null>(null)

  const exportFile = async (format: 'markdown' | 'docx') => {
    if (!selected.value || exportBusy.value) return
    exportBusy.value = format
    try {
      if (format === 'markdown') {
        const blob = new Blob([buildMeetingMarkdown(selected.value, formatTime)], { type: 'text/markdown;charset=utf-8' })
        downloadBlob(blob, `${selected.value.title} 备忘录.md`)
      } else {
        const response = await fetch(`/kapi/meetings/${encodeURIComponent(selected.value.id)}/export/docx?with_transcript=1`)
        if (!response.ok) throw new Error((await response.text()) || `导出失败（${response.status}）`)
        const blob = await response.blob()
        let filename = `${selected.value.title} 纪要.docx`
        const star = /filename\*=UTF-8''([^;]+)/i.exec(response.headers.get('Content-Disposition') || '')
        if (star) filename = decodeURIComponent(star[1])
        downloadBlob(blob, filename)
      }
      showNotice('已导出')
    } catch (e) {
      showNotice(errorMessage(e), 'error')
    } finally {
      exportBusy.value = ''
    }
  }

  const openPoster = () => {
    posterTheme.value = selected.value?.summary?.visual?.sections?.length ? 'report' : 'classic'
    posterOpen.value = true
  }

  const closePoster = () => {
    if (!posterBusy.value) posterOpen.value = false
  }

  const onPosterKeydown = (event: KeyboardEvent) => {
    if (event.key === 'Escape') closePoster()
  }

  watch(posterOpen, async (open) => {
    if (open) {
      window.addEventListener('keydown', onPosterKeydown)
      await nextTick()
      posterModalRef.value?.querySelector<HTMLElement>('button:not(:disabled)')?.focus()
    } else {
      window.removeEventListener('keydown', onPosterKeydown)
    }
  })

  onBeforeUnmount(() => window.removeEventListener('keydown', onPosterKeydown))

  const capturePosterCanvas = async (): Promise<HTMLCanvasElement> => {
    const { default: html2canvas } = await import('html2canvas')
    const target = posterCaptureHost.value?.querySelector('.meeting-poster, .visual-report') as HTMLElement | null
    if (!target) throw new Error('海报未渲染')
    return html2canvas(target, { scale: 2, backgroundColor: null, logging: false })
  }

  const capturePosterBlob = async (): Promise<Blob> => {
    const canvas = await capturePosterCanvas()
    const blob = await new Promise<Blob | null>(resolve => canvas.toBlob(resolve, 'image/png'))
    if (!blob) throw new Error('图片编码失败')
    return blob
  }

  const posterFileName = (ext: string) =>
    `${selected.value?.title ?? '会议'} ${posterTheme.value === 'report' ? '汇报卡' : '图文纪要'}.${ext}`

  const savePoster = async () => {
    if (!selected.value || posterBusy.value) return
    posterBusy.value = true
    try {
      downloadBlob(await capturePosterBlob(), posterFileName('png'))
      showNotice('海报图片已保存')
    } catch (e) {
      showNotice(errorMessage(e), 'error')
    } finally {
      posterBusy.value = false
    }
  }

  const exportPosterPdf = async () => {
    if (!selected.value || posterBusy.value) return
    posterBusy.value = true
    try {
      const { canvasToFlateData, buildA4Pdf } = await import('../services/pdf')
      const canvas = await capturePosterCanvas()
      downloadBlob(buildA4Pdf(canvasToFlateData(canvas)), posterFileName('pdf'))
      showNotice('PDF 已导出')
    } catch (e) {
      showNotice(errorMessage(e), 'error')
    } finally {
      posterBusy.value = false
    }
  }

  const copyPoster = async () => {
    if (!selected.value || posterBusy.value) return
    posterBusy.value = true
    try {
      const blob = await capturePosterBlob()
      await navigator.clipboard.write([new ClipboardItem({ 'image/png': blob })])
      showNotice('海报图片已复制，可直接粘贴发送')
    } catch {
      showNotice('复制图片失败（剪贴板不可用），请改用「保存图片」', 'error')
    } finally {
      posterBusy.value = false
    }
  }

  return {
    exportBusy,
    exportFile,
    posterOpen,
    posterTheme,
    posterBusy,
    posterCaptureHost,
    posterModalRef,
    openPoster,
    closePoster,
    savePoster,
    exportPosterPdf,
    copyPoster,
  }
}
