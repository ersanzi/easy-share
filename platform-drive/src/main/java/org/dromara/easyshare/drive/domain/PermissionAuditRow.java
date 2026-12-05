package org.dromara.easyshare.drive.domain;

import lombok.Data;
import java.time.LocalDateTime;

/** 数据库内部投影；禁止直接作为控制器返回值。 */
@Data
public class PermissionAuditRow {
    private Long auditId;
    private Long actorId;
    private String action;
    private String targetId;
    private String beforeState;
    private String afterState;
    private LocalDateTime createTime;
    private Long subjectUserId;
}
