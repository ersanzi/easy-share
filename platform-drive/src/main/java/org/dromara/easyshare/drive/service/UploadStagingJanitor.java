package org.dromara.easyshare.drive.service;

import com.baomidou.mybatisplus.core.conditions.query.LambdaQueryWrapper;
import lombok.RequiredArgsConstructor;
import lombok.extern.slf4j.Slf4j;
import org.dromara.easyshare.drive.domain.EsUploadSession;
import org.dromara.easyshare.drive.mapper.EsUploadSessionMapper;
import org.springframework.scheduling.annotation.Scheduled;
import org.springframework.stereotype.Component;
import java.time.LocalDateTime;

/** 允许七天离线续传；逐会话事务回收暂存与分片，失败保留状态下轮再试。 */
@Component
@RequiredArgsConstructor
@Slf4j
public class UploadStagingJanitor {
    private final EsUploadSessionMapper sessions;
    private final DriveUploadService uploads;

    @Scheduled(fixedDelay = 3600000)
    public void sweep() {
        LocalDateTime cutoff = LocalDateTime.now().minusDays(7);
        var rows = sessions.selectList(new LambdaQueryWrapper<EsUploadSession>()
            .isNotNull(EsUploadSession::getUploadMode).isNotNull(EsUploadSession::getStagingPath)
            .lt(EsUploadSession::getCreateTime, cutoff).orderByAsc(EsUploadSession::getSessionId).last("limit 100"));
        for (var row : rows) try { uploads.reapExpired(row.getSessionId(), cutoff); }
        catch (RuntimeException ex) { log.warn("过期上传清理失败 session={}", row.getSessionId()); }
    }
}
