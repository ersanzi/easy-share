package org.dromara.easyshare.drive.service;

import lombok.RequiredArgsConstructor;
import lombok.extern.slf4j.Slf4j;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.DriveKeys;
import org.dromara.easyshare.drive.DriveRecycleKeys;
import org.dromara.easyshare.drive.DriveStorage;
import org.dromara.easyshare.drive.domain.EsFile;
import org.dromara.easyshare.drive.mapper.EsPermissionWriteMapper;
import org.dromara.easyshare.drive.mapper.EsPurgedContentMapper;
import org.springframework.stereotype.Service;
import org.springframework.transaction.PlatformTransactionManager;
import org.springframework.transaction.TransactionDefinition;
import org.springframework.transaction.support.TransactionSynchronization;
import org.springframework.transaction.support.TransactionSynchronizationManager;
import org.springframework.transaction.support.TransactionTemplate;

import java.util.List;
import java.util.LinkedHashSet;
import java.util.Set;

/**
 * 仅回收已提交的 purged 对象，失败保留墓碑上的指针供下轮重试。
 * 历史保留策略、旧逻辑键及全盘孤儿不在这里清理。
 */
@Slf4j
@Service
@RequiredArgsConstructor
public class PurgedContentCleanupService {
    @org.springframework.beans.factory.annotation.Autowired private SpaceService spaces;
    private final EsPurgedContentMapper mapper;
    private final EsPermissionWriteMapper permissionLocks;
    private final DriveStorage storage;
    private final SpaceUsageService usage;
    private final PlatformTransactionManager transactionManager;

    /** 原删除事务回滚时不会触及存储；大目录剩余成员由有界巡检处理。 */
    public void scheduleAfterCommit(List<Long> fileIds) {
        if (!TransactionSynchronizationManager.isActualTransactionActive()
            || !TransactionSynchronizationManager.isSynchronizationActive()) {
            throw new ServiceException("正文清理必须登记在删除事务内");
        }
        List<Long> immediate = fileIds.stream().distinct().limit(16).toList();
        TransactionSynchronizationManager.registerSynchronization(new TransactionSynchronization() {
            @Override public void afterCommit() {
                for (Long id : immediate) {
                    try { reap(id); }
                    catch (RuntimeException ex) {
                        // 逻辑删除已经提交，不能伪装回滚；墓碑仍在，下轮继续核对引用。
                        log.warn("彻底删除已提交，正文清理待重试 fileId={}", id, ex);
                    }
                }
            }
        });
    }

    /**
     * 单条独立事务，发布/授权保护锁始终先于文件行锁。
     * READ_COMMITTED 确保等待保护锁之后能看到刚提交的引用；不沿用外层快照。
     * 返回是否清除了待清理指针，不代表回收字节数。
     */
    public boolean reap(Long fileId) {
        if (fileId == null || fileId <= 0) throw new ServiceException("清理文件身份无效");
        TransactionTemplate transaction = new TransactionTemplate(transactionManager);
        transaction.setPropagationBehavior(TransactionDefinition.PROPAGATION_REQUIRES_NEW);
        transaction.setIsolationLevel(TransactionDefinition.ISOLATION_READ_COMMITTED);
        Set<String> touched = new LinkedHashSet<>();
        try {
            return Boolean.TRUE.equals(transaction.execute(status -> reapLocked(fileId, touched)));
        } finally {
            // 对象删除不能回滚，即使清理标记写入失败也只能重新统计真实存储，绝不按元数据扣额度。
            for (String prefix : touched) {
                try { usage.invalidate(prefix); }
                catch (RuntimeException ex) { log.warn("正文清理后容量缓存失效待重试 prefix={}", prefix, ex); }
            }
        }
    }

    private boolean reapLocked(Long fileId, Set<String> touched) {
        if (!Integer.valueOf(1).equals(permissionLocks.lockGuard()))
            throw new ServiceException("权限写保护未就绪，正文保留");
        EsFile row = mapper.lockPurged(fileId);
        if (row == null) return false;
        if (!fileId.equals(row.getFileId()) || !EsFile.STATE_PURGED.equals(row.getState()))
            throw new ServiceException("清理身份或生命周期已变化，正文保留");
        String prefix = prefix(row);
        String content = row.getContentPath(), recycle = row.getRecycleStoragePath();
        if (content == null && recycle == null) return false;
        if (row.directoryEntry()) throw new ServiceException("目录不应引用正文，保留异常引用");
        // 不规范化外来键；只能删除服务端生成的不可变正文及该文件专属快照。
        if (content != null && !content.matches("[.]content/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"))
            throw new ServiceException("正文清理键不属于不可变命名空间");
        if (recycle != null) DriveRecycleKeys.requireOwnedPath(recycle,
            row.getRecycleBatchId(), fileId, row.getRecycleSnapshotVersion());
        // 两个引用查询都完成后再动存储；查询失败或未知结果一律保留。
        boolean removeContent = content != null && unreferenced(row, content);
        boolean removeRecycle = recycle != null && unreferenced(row, recycle);
        if (removeContent) {
            deleteConfirmed(prefix, content, touched);
            if (mapper.clearContent(fileId, content) != 1) throw new ServiceException("正文清理标记保存失败，稍后重试");
        }
        if (removeRecycle) {
            deleteConfirmed(prefix, recycle, touched);
            if (mapper.clearRecycle(fileId, recycle) != 1) throw new ServiceException("快照清理标记保存失败，稍后重试");
        }
        return removeContent || removeRecycle;
    }

    private boolean unreferenced(EsFile row, String key) {
        Boolean referenced = mapper.referenced(row.getSpaceType(), row.getOwnerId(), key);
        if (referenced == null) throw new ServiceException("正文引用核对结果未知，保留对象");
        return !referenced;
    }

    private void deleteConfirmed(String prefix, String key, Set<String> touched) {
        touched.add(prefix);
        storage.deleteAt(prefix, key);
        // DELETE 返回成功也须确认当前对象不存在，才能移除持久重试标记。
        if (storage.metadataAt(prefix, key) != null) throw new ServiceException("对象仍存在，正文清理待重试");
    }

    private String prefix(EsFile row) {
        if (EsFile.TYPE_PERSONAL.equals(row.getSpaceType()) && row.getOwnerId() != null && row.getOwnerId() > 0)
            return DriveKeys.userPrefix(row.getOwnerId());
        if (EsFile.TYPE_SHARED.equals(row.getSpaceType()) && row.getOwnerId() != null && row.getOwnerId() >= 0) {
            if (row.getOwnerId() > 0 && (spaces == null || spaces.collaboration(row.getOwnerId()) == null))
                throw new ServiceException("清理对象协同空间不存在");
            return org.dromara.easyshare.drive.DriveScope.prefix(row.getSpaceType(), row.getOwnerId());
        }
        throw new ServiceException("清理对象空间归属无效");
    }
}

