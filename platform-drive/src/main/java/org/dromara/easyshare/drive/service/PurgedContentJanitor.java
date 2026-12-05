package org.dromara.easyshare.drive.service;

import lombok.RequiredArgsConstructor;
import lombok.extern.slf4j.Slf4j;
import org.dromara.easyshare.drive.mapper.EsPurgedContentMapper;
import org.springframework.scheduling.annotation.Scheduled;
import org.springframework.stereotype.Component;

import java.util.List;

/** 有界轮转 purged 墓碑；历史引用或坏对象不能永久占住队头饿死后续文件。 */
@Slf4j
@Component
@RequiredArgsConstructor
public class PurgedContentJanitor {
    private static final int PAGE_SIZE = 100;
    private final EsPurgedContentMapper mapper;
    private final PurgedContentCleanupService cleanup;
    private long afterId;

    @Scheduled(fixedDelayString = "60000", initialDelayString = "60000")
    public synchronized void sweep() {
        List<Long> ids;
        try { ids = mapper.candidates(afterId, PAGE_SIZE); }
        catch (RuntimeException ex) {
            log.warn("读取正文清理队列失败，下轮重试", ex);
            return;
        }
        if (ids.isEmpty()) { afterId = 0; return; }
        for (Long id : ids) {
            try { cleanup.reap(id); }
            catch (RuntimeException ex) { log.warn("正文清理待重试 fileId={}", id, ex); }
            // 不论是否仍被引用或处理失败，下一页都前进；走到底后会重新核对旧候选。
            afterId = id;
        }
    }
}

