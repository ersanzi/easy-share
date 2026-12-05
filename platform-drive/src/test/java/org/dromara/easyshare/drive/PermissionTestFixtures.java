package org.dromara.easyshare.drive;

import org.dromara.easyshare.drive.domain.*;
import org.dromara.easyshare.drive.mapper.*;
import org.dromara.easyshare.drive.service.PermissionSubjectService;
import static org.mockito.Mockito.*;
import static org.mockito.ArgumentMatchers.*;

/** 旧行为测试的有效组织目录，拒绝分支须显式覆盖对应主体。 */
final class PermissionTestFixtures {
    /** 旧回归中的账号视为迁移前已有账号，保留旧默认；新账号安全默认由真实策略服务单独回归。 */
    static org.dromara.easyshare.drive.service.PermissionBaselineService legacyBaseline() {
        var baseline = mock(org.dromara.easyshare.drive.service.PermissionBaselineService.class);
        when(baseline.preview(anyLong())).thenAnswer(call ->
            new PermissionResolutionVo(PermissionVo.all(call.getArgument(0)), "legacy_default", null));
        return baseline;
    }
    static PermissionSubjectService directory(SysUserDeptMapper users, SysDeptRowMapper depts) {
        when(users.selectById(any())).thenAnswer(call -> {
            Long id = call.getArgument(0);
            if (id == null || id <= 0) return null;
            SysUserDept user = new SysUserDept(); user.setUserId(id);
            user.setStatus("0"); user.setDelFlag("0");
            return user;
        });
        when(depts.selectById(any())).thenAnswer(call -> {
            Long id = call.getArgument(0);
            if (id == null || id <= 0) return null;
            SysDeptRow dept = new SysDeptRow(); dept.setDeptId(id);
            dept.setStatus("0"); dept.setDelFlag("0");
            return dept;
        });
        return new PermissionSubjectService(users, depts);
    }
}
