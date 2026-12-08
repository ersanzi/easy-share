import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { PermissionAuditQuery, PermissionBaseline } from '../../types/core'

const bridge = vi.hoisted(() => ({
  AdminPermissionBaseline: vi.fn(), AdminSavePermissionBaseline: vi.fn(),
  AdminPermissionAudit: vi.fn(), AdminPermissionAuditExport: vi.fn(),
  AdminPermissionHandoverSummary: vi.fn(),
}))
// 只替换桥接层：实际 core 封装必须按同一个契约调用五个导出方法。
vi.mock('../../../wailsjs/go/desktopapp/App', async importOriginal => ({
  ...await importOriginal<object>(), ...bridge,
}))
import { core } from '../../services/core'

beforeEach(() => vi.clearAllMocks())
describe('治理 Core 调用契约', () => {
  const policy: PermissionBaseline = { revision: 7, knowledge: false, meeting: true, drive: false, shared: false, plugin: false }
  it('读取、保存完整基线并保留乐观锁版本', async () => {
    bridge.AdminPermissionBaseline.mockResolvedValue(policy)
    bridge.AdminSavePermissionBaseline.mockResolvedValue({ ...policy, revision: 8 })
    expect(await core.adminPermissionBaseline()).toEqual(policy)
    expect(await core.adminSavePermissionBaseline(policy)).toEqual({ ...policy, revision: 8 })
    expect(bridge.AdminSavePermissionBaseline).toHaveBeenCalledWith(policy)
  })
  it('列表和单页导出共用查询，保留长 ID、本地时间和响应头游标', async () => {
    const query: PermissionAuditQuery = { limit: 50, beforeId: '1761300000000000099', targetUserId: '1761300000000000042', actorId: '1761300000000000043', action: 'feature.save', fromTime: '2026-11-25T09:30', toTime: '2026-11-26T09:30' }
    const page = { items: [], nextBeforeId: query.beforeId, hasMore: true }
    const csv = { csv: '\uFEFFaudit_id\r\n"1"\r\n', nextBeforeId: query.beforeId, hasMore: true }
    bridge.AdminPermissionAudit.mockResolvedValue(page)
    bridge.AdminPermissionAuditExport.mockResolvedValue(csv)
    expect(await core.adminPermissionAudit(query)).toEqual(page)
    expect(await core.adminPermissionAuditExport(query)).toEqual(csv)
    expect(bridge.AdminPermissionAudit).toHaveBeenCalledWith(query)
    expect(bridge.AdminPermissionAuditExport).toHaveBeenCalledWith(query)
  })
  it('只读摘要不转换员工 ID，透传失败而不伪装空对象', async () => {
    bridge.AdminPermissionHandoverSummary.mockRejectedValue(new Error('不在管理范围内'))
    await expect(core.adminPermissionHandoverSummary('1761300000000000042')).rejects.toThrow('不在管理范围内')
    expect(bridge.AdminPermissionHandoverSummary).toHaveBeenCalledWith('1761300000000000042')
  })
})

