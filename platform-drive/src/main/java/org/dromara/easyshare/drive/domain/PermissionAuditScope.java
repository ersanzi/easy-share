package org.dromara.easyshare.drive.domain;
import java.util.Set;

/** 服务端计算的读取边界，绝不接受客户端传入。 */
public record PermissionAuditScope(boolean superAdmin, boolean all, Set<Long> deptIds, Long protectedUserId) {
    public PermissionAuditScope { deptIds = Set.copyOf(deptIds); }
}
