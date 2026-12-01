import { describe, expect, it } from 'vitest'
import { QUOTA_UNLIMITED } from '../../types/core'
import {
  errorMessage,
  formatBytes,
  formatClockDuration,
  formatFullDateTime,
  formatIsoMinute,
  formatOptionalBytes,
  formatQuotaBytes,
  formatShortDateTime,
  formatSpeed,
} from '../format'
import { fileKind, fileTypeLabel } from '../fileMeta'

describe('utils/format', () => {
  it('formats standard byte sizes safely', () => {
    expect(formatBytes(-10)).toBe('0 B')
    expect(formatBytes(512)).toBe('512 B')
    expect(formatBytes(1536)).toBe('1.5 KB')
    expect(formatBytes(2 * 1024 * 1024)).toBe('2.0 MB')
    expect(formatBytes(3 * 1024 * 1024 * 1024)).toBe('3.0 GB')
  })

  it('formats quota sizes with unlimited support and 2 decimals', () => {
    expect(formatQuotaBytes(QUOTA_UNLIMITED)).toBe('不限')
    expect(formatQuotaBytes(0)).toBe('0 B')
    expect(formatQuotaBytes(500)).toBe('500 B')
    expect(formatQuotaBytes(1024 * 1024 * 1024)).toBe('1.00 GB')
  })

  it('formats optional bytes and speed', () => {
    expect(formatOptionalBytes(undefined)).toBe('—')
    expect(formatOptionalBytes(0)).toBe('—')
    expect(formatOptionalBytes(512)).toBe('512 B')
    expect(formatOptionalBytes(1536)).toBe('1.5 KB')
    expect(formatOptionalBytes(150 * 1024)).toBe('150 KB')
    expect(formatSpeed(0)).toBe('')
    expect(formatSpeed(2048)).toBe('2.0 KB/s')
  })

  it('formats dates and durations consistently', () => {
    expect(formatIsoMinute('2026-12-01T14:35:22Z')).toBe('2026-12-01 14:35')
    expect(formatIsoMinute(null)).toBe('')
    expect(formatShortDateTime('invalid')).toBe('')
    expect(formatFullDateTime('')).toBe('')
    expect(formatClockDuration(125)).toBe('02:05')
    expect(formatClockDuration(-5)).toBe('00:00')
  })

  it('extracts error messages with optional fallback', () => {
    expect(errorMessage(new Error('boom'))).toBe('boom')
    expect(errorMessage('raw')).toBe('raw')
    expect(errorMessage('raw', 'fallback')).toBe('fallback')
  })
})

describe('utils/fileMeta', () => {
  it('classifies common extensions and directories', () => {
    expect(fileKind('report.docx')).toBe('doc')
    expect(fileKind('budget.xlsx')).toBe('xls')
    expect(fileKind('deck.pptx')).toBe('ppt')
    expect(fileKind('spec.pdf')).toBe('pdf')
    expect(fileKind('photo.png')).toBe('img')
    expect(fileKind('archive.tar')).toBe('zip')
    expect(fileKind('call.wav')).toBe('audio')
    expect(fileKind('demo.mp4')).toBe('video')
    expect(fileKind('main.ts')).toBe('code')
    expect(fileKind('README')).toBe('generic')

    expect(fileTypeLabel('anything.txt', true)).toBe('文件夹')
    expect(fileTypeLabel('spec.pdf')).toBe('PDF 文档')
    expect(fileTypeLabel('unknown')).toBe('文件')
  })
})
