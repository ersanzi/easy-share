// 会议听记纯领域模型：逐字稿分块、发言人统计、区块状态、播放定位与 Markdown 备忘录拼装。
import type { MeetingRecord } from '../types/core'

export interface TranscriptBlock {
  speaker: string
  start: number
  end: number
  index: number
  texts: { text: string; index: number }[]
}

export interface SpeakerRow {
  speaker: string
  name: string
  count: number
  seconds: number
}

export interface BlockChip {
  key: string
  label: string
  state: string
  error: string
}

/** 发言人色相轮转：同一场内不撞色，改完名颜色也不跳 */
export const SPEAKER_HUES = [214, 268, 158, 32, 340, 196, 96, 300] as const

export const BLOCK_LABELS: Record<string, string> = {
  transcript: '转写',
  keywords: '关键词',
  summary: '总结',
  mindmap: '导图',
}

export const BLOCK_STATE_LABELS: Record<string, string> = {
  pending: '待生成',
  processing: '生成中',
  ready: '已生成',
  failed: '失败',
  skipped: '未生成',
}

export const POSTER_THEMES = [
  { id: 'report', name: '汇报卡' },
  { id: 'classic', name: '经典' },
  { id: 'carbon', name: '碳素' },
  { id: 'aurora', name: '极光' },
  { id: 'blueprint', name: '蓝图' },
  { id: 'note', name: '暖纸' },
] as const

export function speakerDisplayName(meeting: MeetingRecord | null, speaker: string): string {
  return meeting?.speaker_names?.[speaker] || `说话人 ${Number(speaker) + 1}`
}

export function speakerHueFor(rows: SpeakerRow[], speaker: string): number {
  const index = rows.findIndex(row => row.speaker === speaker)
  return SPEAKER_HUES[(index < 0 ? Number(speaker) || 0 : index) % SPEAKER_HUES.length]
}

/** 逐字稿按「连续同一个人、且间隔 <= 6s」合并成阅读块。 */
export function buildTranscriptBlocks(segments: MeetingRecord['segments'] | undefined): TranscriptBlock[] {
  const blocks: TranscriptBlock[] = []
  ;(segments ?? []).forEach((segment, index) => {
    const previous = blocks[blocks.length - 1]
    const sameSpeaker = previous && previous.speaker === String(segment.speaker)
    if (sameSpeaker && segment.start - previous.end <= 6) {
      previous.texts.push({ text: segment.text, index })
      previous.end = segment.end
      return
    }
    blocks.push({
      speaker: String(segment.speaker),
      start: segment.start,
      end: segment.end,
      index,
      texts: [{ text: segment.text, index }],
    })
  })
  return blocks
}

export function buildSpeakerRows(meeting: MeetingRecord | null): SpeakerRow[] {
  if (!meeting) return []
  const rows = new Map<string, SpeakerRow>()
  const ensure = (speaker: string) => {
    if (!rows.has(speaker)) {
      rows.set(speaker, {
        speaker,
        name: speakerDisplayName(meeting, speaker),
        count: 0,
        seconds: 0,
      })
    }
    return rows.get(speaker)!
  }
  for (const segment of meeting.segments) {
    const row = ensure(String(segment.speaker))
    row.count += 1
    row.seconds += Math.max(0, Number(segment.end) - Number(segment.start))
  }
  for (const speaker of Object.keys(meeting.speaker_names || {})) {
    ensure(speaker)
  }
  return [...rows.values()].sort((left, right) => Number(left.speaker) - Number(right.speaker))
}

export function buildBlockChips(meeting: MeetingRecord | null): BlockChip[] {
  const blocks = meeting?.blocks || {}
  const errors = meeting?.block_errors || {}
  return Object.entries(BLOCK_LABELS).map(([key, label]) => ({
    key,
    label,
    state: blocks[key as keyof typeof blocks] || 'pending',
    error: errors[key as keyof typeof errors] || '',
  }))
}

export function stateLabel(state: string): string {
  return BLOCK_STATE_LABELS[state] || state
}

export function findActiveTimeIndex(items: ReadonlyArray<{ start: number }>, playhead: number): number {
  let index = -1
  items.forEach((item, i) => {
    if (playhead >= item.start) index = i
  })
  return index
}

export function findActiveBlockIndex(blocks: TranscriptBlock[], activeSegmentIndex: number): number {
  if (activeSegmentIndex < 0) return -1
  let index = -1
  blocks.forEach((block, blockIndex) => {
    if (block.texts.some(item => item.index <= activeSegmentIndex)) index = blockIndex
  })
  return index
}

export function filterMeetingsByQuery(
  meetings: MeetingRecord[],
  rawQuery: string,
  previewOf: (meeting: MeetingRecord) => string,
): MeetingRecord[] {
  const query = rawQuery.trim().toLowerCase()
  if (!query) return meetings
  return meetings.filter(meeting =>
    meeting.title.toLowerCase().includes(query) || (previewOf(meeting) || '').toLowerCase().includes(query),
  )
}

export function buildMeetingMarkdown(meeting: MeetingRecord, formatDuration: (seconds: number) => string): string {
  const lines: string[] = [`# ${meeting.title}`, '']
  lines.push(`- 会议时间：${meeting.created_at.replace('T', ' ')}`)
  if (meeting.duration_seconds) lines.push(`- 时长：${formatDuration(meeting.duration_seconds)}`)
  if (meeting.speaker_count) lines.push(`- 发言人：${meeting.speaker_count} 位`)
  lines.push('')
  const summary = meeting.summary
  if (summary?.minutes) lines.push('## 纪要', summary.minutes, '')
  if (summary?.key_points?.length) lines.push('## 要点', ...summary.key_points.map(p => `- ${p}`), '')
  if (meeting.keywords?.length) lines.push('## 关键词', meeting.keywords.join('、'), '')
  if (meeting.todos?.length) {
    lines.push('## 待办', ...meeting.todos.map(t => {
      const suffix = t.owner_hint || t.due_hint ? `（${[t.owner_hint, t.due_hint].filter(Boolean).join('，')}）` : ''
      return `- [${t.done ? 'x' : ' '}] ${t.task}${suffix}`
    }), '')
  }
  lines.push('## 转写全文')
  for (const seg of meeting.segments) {
    const total = Math.floor(seg.start)
    lines.push(`**${speakerDisplayName(meeting, seg.speaker)}** [${String(Math.floor(total / 60)).padStart(2, '0')}:${String(total % 60).padStart(2, '0')}] ${seg.text}`)
  }
  return lines.join('\n')
}
