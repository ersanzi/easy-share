import { describe, expect, it } from 'vitest'
import type { MeetingRecord } from '../types/core'
import {
  buildBlockChips,
  buildMeetingMarkdown,
  buildSpeakerRows,
  buildTranscriptBlocks,
  filterMeetingsByQuery,
  findActiveBlockIndex,
  findActiveTimeIndex,
  speakerDisplayName,
  speakerHueFor,
  stateLabel,
} from '../utils/meetingModel'

function sampleMeeting(): MeetingRecord {
  return {
    id: 'm-1',
    title: 'Q4 架构评审',
    created_at: '2026-11-30T10:00:00',
    status: 'completed',
    duration_seconds: 125,
    speaker_count: 2,
    speaker_names: { '0': '张工' },
    segments: [
      { speaker: '0', start: 0, end: 4, text: '今天同步架构治理进度。' },
      { speaker: '0', start: 8, end: 12, text: '控制面已经拆分完毕。' },
      { speaker: '0', start: 25, end: 30, text: '下面看知识库模块。' },
      { speaker: '1', start: 31, end: 40, text: 'Python 层测试全绿。' },
    ],
    keywords: ['架构治理', '单点真相'],
    todos: [
      { id: 't1', task: '补齐端到端验证', owner_hint: '张工', due_hint: '周五', done: false },
      { id: 't2', task: '合并代码', owner_hint: '', due_hint: '', done: true },
    ],
    blocks: { transcript: 'ready', summary: 'ready', keywords: 'failed', mindmap: 'pending' },
    block_errors: { keywords: 'timeout' },
    summary: {
      minutes: '会议确认架构治理按计划收敛。',
      key_points: ['控制面瘦身完成'],
      chapters: [
        { start: 0, title: '开场', summary: '' },
        { start: 25, title: '知识库', summary: '' },
      ],
    },
  } as unknown as MeetingRecord
}

describe('meetingModel', () => {
  it('groups consecutive same-speaker segments within 6s gap', () => {
    const meeting = sampleMeeting()
    const blocks = buildTranscriptBlocks(meeting.segments)
    expect(blocks).toHaveLength(3)
    expect(blocks[0].texts.map(t => t.index)).toEqual([0, 1])
    expect(blocks[0].end).toBe(12)
    expect(blocks[1].texts.map(t => t.index)).toEqual([2])
    expect(blocks[2].speaker).toBe('1')
  })

  it('aggregates speaker rows, display names, and stable hues', () => {
    const meeting = sampleMeeting()
    const rows = buildSpeakerRows(meeting)
    expect(rows).toEqual([
      { speaker: '0', name: '张工', count: 3, seconds: 13 },
      { speaker: '1', name: '说话人 2', count: 1, seconds: 9 },
    ])
    expect(speakerDisplayName(meeting, '0')).toBe('张工')
    expect(speakerDisplayName(meeting, '1')).toBe('说话人 2')
    expect(speakerHueFor(rows, '0')).not.toBe(speakerHueFor(rows, '1'))
  })

  it('tracks active chapter, segment, and block indices from playhead', () => {
    const meeting = sampleMeeting()
    const blocks = buildTranscriptBlocks(meeting.segments)
    const segIdx = findActiveTimeIndex(meeting.segments, 27)
    expect(segIdx).toBe(2)
    expect(findActiveBlockIndex(blocks, segIdx)).toBe(1)
    expect(findActiveTimeIndex(meeting.summary!.chapters!, 27)).toBe(1)
    expect(findActiveBlockIndex(blocks, -1)).toBe(-1)
  })

  it('builds block chips, filters meetings, and renders markdown memo', () => {
    const meeting = sampleMeeting()
    const chips = buildBlockChips(meeting)
    expect(chips.find(c => c.key === 'keywords')).toEqual({
      key: 'keywords',
      label: '关键词',
      state: 'failed',
      error: 'timeout',
    })
    expect(stateLabel('ready')).toBe('已生成')

    expect(filterMeetingsByQuery([meeting], '评审', () => '')).toHaveLength(1)
    expect(filterMeetingsByQuery([meeting], '无关', () => '')).toHaveLength(0)

    const md = buildMeetingMarkdown(meeting, s => `${s}s`)
    expect(md).toContain('# Q4 架构评审')
    expect(md).toContain('- [ ] 补齐端到端验证（张工，周五）')
    expect(md).toContain('- [x] 合并代码')
    expect(md).toContain('**张工** [00:00] 今天同步架构治理进度。')
  })
})
