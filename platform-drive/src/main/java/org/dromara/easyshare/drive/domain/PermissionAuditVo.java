package org.dromara.easyshare.drive.domain;
import java.time.LocalDateTime;
import java.util.List;

/** 审计安全投影：不含原始 JSON、账号姓名、文件路径或角色名称。ID 使用字符串避免 JS 精度丢失。 */
public record PermissionAuditVo(String auditId, String actorId, String action, String targetId,
    String targetUserId, LocalDateTime createTime, Flags beforePermissions, Flags afterPermissions) {
    public record Flags(Boolean knowledge, Boolean meeting, Boolean drive, Boolean shared, Boolean plugin) {}
    public record Page(List<PermissionAuditVo> items, String nextBeforeId, boolean hasMore) {
        public Page { items = List.copyOf(items); }
    }
}
