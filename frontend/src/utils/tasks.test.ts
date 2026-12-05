// @vitest-environment node
import { describe, expect, it } from 'vitest'
import type { TaskStatus, TransferTask } from '../types/core'
import {
  summarizeBatchTasks,
  taskIsActive,
  taskIsTerminal,
  taskPriority,
  taskTimestamp,
} from './tasks'

const task = (overrides: Partial<TransferTask> = {}): TransferTask => ({
  id: 'task-1',
  fileName: 'demo.zip',
  direction: 'send',
  peer: 'Office PC',
  totalBytes: 100,
  transferredBytes: 40,
  speed: 0,
  status: 'running',
  createdAt: '2026-07-27T00:00:00Z',
  ...overrides,
})

const statuses: TaskStatus[] = [
  'pending', 'accepted', 'running', 'queued', 'paused', 'waiting_network',
  'interrupted', 'completed', 'rejected', 'failed', 'cancelled',
]

// 小样本复算改动前的八遍汇总，确保旧任务和扩展状态的统计口径一致。
const previousSummary = (tasks: readonly TransferTask[]) => ({
  totalBytes: tasks.reduce((sum, item) => sum + item.totalBytes, 0),
  transferredBytes: tasks.reduce((sum, item) => sum + item.transferredBytes, 0),
  completedCount: tasks.filter(item => item.status === 'completed').length,
  failedCount: tasks.filter(item => taskIsTerminal(item.status) && item.status !== 'completed').length,
  interruptedCount: tasks.filter(item => item.status === 'interrupted').length,
  activeCount: tasks.filter(item => taskIsActive(item.status)).length,
  priority: Math.min(...tasks.map(taskPriority)),
  timestamp: Math.max(...tasks.map(taskTimestamp)),
})

describe('summarizeBatchTasks', () => {
  it('matches all previous counters for mixed legacy and current task states without mutating input', () => {
    const tasks = Object.freeze(statuses.map((status, index) => Object.freeze(task({
      id: `task-${index}`,
      status,
      kind: index % 2 ? 'cloud_upload' : undefined,
      direction: index % 2 ? 'send' : 'receive',
      totalBytes: index * 100,
      transferredBytes: index * 20,
      updatedAt: index % 2 ? '2026-07-27T00:01:00Z' : undefined,
    }))))
    const before = structuredClone(tasks)

    const summary = summarizeBatchTasks(tasks)

    expect(summary).toEqual(previousSummary(tasks))
    expect(summary).toEqual({
      totalBytes: 5500,
      transferredBytes: 1100,
      completedCount: 1,
      failedCount: 3,
      interruptedCount: 1,
      activeCount: 3,
      priority: 0,
      timestamp: Date.parse('2026-07-27T00:01:00Z'),
    })
    expect(tasks).toEqual(before)
    expect(tasks.map(item => item.id)).toEqual(statuses.map((_, index) => `task-${index}`))
  })

  it('preserves empty batch counters and extrema', () => {
    expect(summarizeBatchTasks([])).toEqual(previousSummary([]))
  })

  it('uses the most urgent status and newest timestamp independently', () => {
    const tasks = [
      task({ status: 'completed', updatedAt: '2026-07-27T00:03:00Z' }),
      task({ status: 'interrupted', updatedAt: '2026-07-27T00:02:00Z' }),
      task({ status: 'queued', updatedAt: '2026-07-27T00:01:00Z' }),
    ]
    expect(summarizeBatchTasks(tasks)).toEqual(previousSummary(tasks))
    expect(summarizeBatchTasks(tasks)).toMatchObject({ priority: 0, timestamp: Date.parse('2026-07-27T00:03:00Z') })
    expect(summarizeBatchTasks(tasks.slice(0, 2)).priority).toBe(1)
    expect(summarizeBatchTasks(tasks.slice(0, 1)).priority).toBe(2)
  })

  it('preserves timestamp fallback, invalid dates, and dates before the Unix epoch', () => {
    const old = task({ createdAt: '1969-12-31T23:59:59Z' })
    expect(summarizeBatchTasks([old]).timestamp).toBe(-1000)
    const tasks = [
      old,
      task({ createdAt: undefined }),
      task({ createdAt: '2026-07-27T00:01:00Z', updatedAt: 'invalid' }),
      task({ createdAt: '2026-07-27T00:02:00Z', updatedAt: '' }),
    ]
    expect(summarizeBatchTasks(tasks)).toEqual(previousSummary(tasks))
    expect(summarizeBatchTasks(tasks).timestamp).toBe(Date.parse('2026-07-27T00:02:00Z'))
  })

  it('preserves byte sum semantics rather than changing malformed legacy values', () => {
    const tasks = [task({ totalBytes: -10, transferredBytes: Infinity }), task({ totalBytes: NaN })]
    expect(summarizeBatchTasks(tasks)).toEqual(previousSummary(tasks))
  })

  it.each([1000, 131072])('aggregates %i tasks with exact counters and extrema without argument expansion', count => {
    const baseTimestamp = Date.parse('2026-07-27T00:00:00Z')
    const tasks = Object.freeze(Array.from({ length: count }, (_, index) => Object.freeze(task({
      id: `task-${index}`,
      status: statuses[index % statuses.length],
      totalBytes: index + 1,
      transferredBytes: index % 5,
      updatedAt: new Date(baseTimestamp + index).toISOString(),
    }))))
    const fullCycles = Math.floor(count / statuses.length)
    const remainder = count % statuses.length
    const statusCount = (status: TaskStatus) => fullCycles + (statuses.indexOf(status) < remainder ? 1 : 0)

    expect(summarizeBatchTasks(tasks)).toEqual({
      totalBytes: count * (count + 1) / 2,
      transferredBytes: Math.floor(count / 5) * 10 + (count % 5) * (count % 5 - 1) / 2,
      completedCount: statusCount('completed'),
      failedCount: statusCount('failed') + statusCount('rejected') + statusCount('cancelled'),
      interruptedCount: statusCount('interrupted'),
      activeCount: statusCount('accepted') + statusCount('running') + statusCount('queued'),
      priority: 0,
      timestamp: baseTimestamp + count - 1,
    })
    expect(tasks[0].id).toBe('task-0')
    expect(tasks[count - 1].id).toBe(`task-${count - 1}`)
  })
})
