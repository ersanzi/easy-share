package org.dromara.easyshare.drive.service;

import lombok.RequiredArgsConstructor;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.domain.*;
import org.dromara.easyshare.drive.mapper.EsPermissionBaselineMapper;
import org.dromara.easyshare.drive.mapper.EsUserPermissionMapper;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;

/** 基线只决定尚未初始化的账号；已有显式行、角色及初始快照不受策略修改影响。 */
@Service
@RequiredArgsConstructor
public class PermissionBaselineService {
    private final EsPermissionBaselineMapper policies;
    private final EsUserPermissionMapper permissions;
    private final PermissionSubjectService subjects;
    private final PermissionWriteService writes;

    public PermissionBaselineVo get() {
        subjects.requireActiveSuperAdmin();
        return current();
    }

    @Transactional(rollbackFor = Exception.class)
    public PermissionBaselineVo save(PermissionBaselineVo policy) {
        validate(policy);
        writes.begin();
        writes.requireSuperAdmin();
        PermissionBaselineVo before = current();
        if (before.revision() != policy.revision() || policies.updatePolicy(policy) != 1)
            throw new ServiceException("初始权限策略已更新，请刷新后重试");
        PermissionBaselineVo after = new PermissionBaselineVo(policy.revision() + 1,
            policy.knowledge(), policy.meeting(), policy.drive(), policy.shared(), policy.plugin());
        writes.audit("baseline.save", 1L, before, after);
        return after;
    }

    /** 只读预览不会替员工创建授权，修改策略后仍未初始化的账号会使用新策略。 */
    public PermissionResolutionVo preview(Long userId) {
        PermissionBaselineVo policy = current();
        return new PermissionResolutionVo(policy.permissions(userId), "baseline_pending", policy.revision());
    }

    /** 由首次权限裁决调用；事务锁和二次读保证并发首登不会覆盖管理员授权或重复审计。 */
    @Transactional(rollbackFor = Exception.class)
    public EsUserPermission initialize(Long userId) {
        writes.begin(userId);
        subjects.requireActiveUser(userId);
        EsUserPermission existing = permissions.selectById(userId);
        if (existing != null) return existing;
        PermissionBaselineVo policy = current();
        EsUserPermission row = new EsUserPermission();
        row.setUserId(userId);
        row.setKnowledge(policy.knowledge()); row.setMeeting(policy.meeting());
        row.setDrive(policy.drive()); row.setShared(policy.shared()); row.setPlugin(policy.plugin());
        row.setPermissionSource("initial_baseline"); row.setBaselineRevision(policy.revision());
        if (permissions.insert(row) != 1) throw new ServiceException("初始权限保存失败");
        writes.audit("baseline.initialize", userId, null, PermissionResolutionVo.ofRow(row));
        return row;
    }

    private PermissionBaselineVo current() {
        PermissionBaselineVo policy = policies.selectPolicy();
        if (policy == null) throw new ServiceException("初始权限策略尚未初始化，请联系管理员完成迁移");
        validate(policy);
        return policy;
    }

    private static void validate(PermissionBaselineVo policy) {
        if (policy == null || policy.revision() < 1 || policy.revision() == Long.MAX_VALUE)
            throw new ServiceException("初始权限策略版本非法");
        if (policy.shared() && !policy.drive()) throw new ServiceException("开启共享空间必须同时开启网盘");
    }
}
