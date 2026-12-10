package org.dromara.easyshare.drive.service;

import com.baomidou.mybatisplus.core.toolkit.IdWorker;
import com.baomidou.mybatisplus.core.toolkit.Wrappers;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.DriveKeys;
import org.dromara.easyshare.drive.DriveObject;
import org.dromara.easyshare.drive.DriveScope;
import org.dromara.easyshare.drive.DriveStorage;
import org.dromara.easyshare.drive.domain.EsFile;
import org.dromara.easyshare.drive.domain.EsFileChangeLog;
import org.dromara.easyshare.drive.mapper.DriveListingScanMapper;
import org.dromara.easyshare.drive.mapper.EsFileMapper;
import org.springframework.stereotype.Service;
import org.springframework.transaction.PlatformTransactionManager;
import org.springframework.transaction.support.TransactionTemplate;

import java.time.LocalDateTime;
import java.time.ZoneId;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.UUID;

/** 历史逻辑对象只整理一次；每个调用最多处理 500 个直接对象或目录前缀。 */
@Service
@RequiredArgsConstructor
public class DriveDirectoryIndexService {
    private static final class ListingChanged extends RuntimeException { }
    // 固定条带不随空间数量增长；同进程每空间只推进一批，避免多个窗口重复导入。
    private final java.util.concurrent.locks.ReentrantLock[] listingLocks = java.util.stream.IntStream.range(0, 256)
        .mapToObj(ignored -> new java.util.concurrent.locks.ReentrantLock()).toArray(java.util.concurrent.locks.ReentrantLock[]::new);
    private final DriveStorage storage;
    private final DriveListingScanMapper scans;
    private final EsFileMapper files;
    private final DriveChangeLogService changes;
    private final PlatformTransactionManager transactions;

    public boolean advance(String selector, Long owner, String prefix) {
        String space = DriveScope.fileType(selector);
        scans.register(space, owner, "");
        if (!scans.pending(space, owner)) return false;
        var lock = listingLocks[Math.floorMod(java.util.Objects.hash(space, owner), listingLocks.length)];
        if (!lock.tryLock()) return true;
        try { return advanceClaimed(selector, space, owner, prefix); }
        finally { lock.unlock(); }
    }

    private boolean advanceClaimed(String selector, String space, Long owner, String prefix) {
        String lease = UUID.randomUUID().toString();
        DriveListingScanMapper.Scan scan = scans.claim(space, owner, lease);
        if (scan == null) return scans.pending(space, owner);
        try {
            long before = changes.currentVersion(selector, owner);
            // HTTP 请求不包在数据库事务里；崩溃后从已确认的 continuation 继续。
            DriveStorage.LegacyListingPage page = storage.legacyListingPage(prefix, scan.getDirectory(), scan.getContinuation());
            TransactionTemplate transaction = new TransactionTemplate(transactions);
            transaction.setTimeout(6);
            transaction.executeWithoutResult(status -> {
                if (changes.currentVersion(selector, owner) != before) throw new ListingChanged();
                int recorded = importObjects(space, owner, page.objects());
                // 只允许本批自己的补登记推进水位；并发删除/移动后的旧 S3 列表必须丢弃。
                if (changes.currentVersion(selector, owner) != Math.addExact(before, recorded)) throw new ListingChanged();
                for (String directory : page.directories()) scans.register(space, owner, directory);
                if (scans.checkpoint(space, owner, scan.getDirectory(), lease, page.next(), page.next() == null) != 1)
                    throw new ServiceException("历史文件整理领取已失效，请重试");
            });
            return scans.pending(space, owner);
        } catch (RuntimeException ex) {
            scans.release(space, owner, scan.getDirectory(), lease);
            if (ex instanceof ListingChanged) return true;
            throw ex;
        }
    }

    private int importObjects(String space, Long owner, List<DriveObject> objects) {
        if (objects.isEmpty()) return 0;
        int recorded = 0;
        Map<String, DriveObject> normalized = new java.util.LinkedHashMap<>();
        for (DriveObject object : objects) {
            String path = DriveKeys.normalizeRelative(object.path().replaceAll("/+$", ""));
            DriveKeys.requireUserPath(path);
            normalized.put(object.path().endsWith("/") ? path + "/" : path, object);
        }
        List<String> paths = normalized.keySet().stream().map(path -> path.replaceAll("/+$", "")).distinct().toList();
        Map<String, EsFile> active = new HashMap<>();
        java.util.Set<String> hidden = new java.util.HashSet<>();
        for (EsFile row : files.selectList(Wrappers.<EsFile>lambdaQuery().eq(EsFile::getSpaceType, space)
            .eq(EsFile::getOwnerId, owner).in(EsFile::getFilePath, paths))) {
            if (EsFile.STATE_ACTIVE.equals(row.getState())) active.put(row.getFilePath(), row);
            else hidden.add(row.getFilePath());
        }
        for (Map.Entry<String, DriveObject> entry : normalized.entrySet()) {
            boolean directory = entry.getKey().endsWith("/");
            String path = entry.getKey().replaceAll("/+$", "");
            DriveObject object = entry.getValue();
            EsFile existing = active.get(path);
            if (existing == null && hidden.contains(path)) continue; // 软删后的旧逻辑别名不能重新认领。
            if (existing != null && existing.directoryEntry() != directory)
                throw new ServiceException("历史目录标记与同名文件冲突");
            LocalDateTime time = object.lastModified() == null ? LocalDateTime.of(1970, 1, 1, 0, 0)
                : LocalDateTime.ofInstant(object.lastModified(), ZoneId.systemDefault());
            if (existing == null) {
                EsFile row = new EsFile();
                row.setFileId(IdWorker.getId()); row.setSpaceType(space); row.setOwnerId(owner);
                row.setUploadBy(0L); row.setFilePath(path); row.setFileName(path.substring(path.lastIndexOf('/') + 1));
                row.setFileSize(directory ? 0L : object.size()); row.setDirectory(directory);
                row.setState(EsFile.STATE_ACTIVE); row.setVersionId(1L);
                row.setLegacyListingVerified(!directory); row.setCreateTime(time); row.setUpdateTime(time);
                if (files.insertLegacy(row) != null) {
                    active.put(path, row);
                    changes.record(space, owner, EsFileChangeLog.EVENT_CREATED, row, row.getFileId(), path, null);
                    recorded++;
                }
            } else if (!directory && existing.getContentPath() == null && !Boolean.TRUE.equals(existing.getLegacyListingVerified())) {
                long version = existing.getVersionId() == null ? 0L : existing.getVersionId();
                existing.setLegacyListingVerified(true); existing.setFileSize(object.size()); existing.setUpdateTime(time);
                if (files.confirmLegacy(existing, version) == 1) {
                    changes.record(space, owner, EsFileChangeLog.EVENT_UPDATED, existing, existing.getFileId(), path, null);
                    recorded++;
                }
            }
        }
        return recorded;
    }
}
