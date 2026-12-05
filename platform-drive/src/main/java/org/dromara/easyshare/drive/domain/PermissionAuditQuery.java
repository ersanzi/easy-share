package org.dromara.easyshare.drive.domain;

import lombok.Data;
import org.springframework.format.annotation.DateTimeFormat;
import java.time.LocalDateTime;

/** 游标分页；时间采用现有审计表的本地数据库时间，区间为左闭右开。 */
@Data
public class PermissionAuditQuery {
    private int limit = 50;
    private Long beforeId;
    private Long targetUserId;
    private Long actorId;
    private String action;
    @DateTimeFormat(iso = DateTimeFormat.ISO.DATE_TIME)
    private LocalDateTime fromTime;
    @DateTimeFormat(iso = DateTimeFormat.ISO.DATE_TIME)
    private LocalDateTime toTime;
}
