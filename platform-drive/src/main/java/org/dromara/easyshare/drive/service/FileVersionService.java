package org.dromara.easyshare.drive.service;

import org.dromara.easyshare.drive.DriveScope;

import com.baomidou.mybatisplus.core.conditions.query.LambdaQueryWrapper;
import com.baomidou.mybatisplus.core.conditions.update.LambdaUpdateWrapper;
import com.baomidou.mybatisplus.core.toolkit.Wrappers;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.DriveKeys;
import org.dromara.easyshare.drive.DriveStorage;
import org.dromara.easyshare.drive.domain.EsFile;
import org.dromara.easyshare.drive.domain.EsFileChangeLog;
import org.dromara.easyshare.drive.domain.EsFileVersion;
import org.dromara.easyshare.drive.mapper.EsFileMapper;
import org.dromara.easyshare.drive.mapper.EsFileVersionMapper;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;
import org.springframework.transaction.annotation.Propagation;

import java.time.LocalDateTime;
import java.util.List;
import java.util.Objects;
import java.util.UUID;

/** 版本绑定稳定 fileId；服务内重新裁决权限，正文只写新键，事务失败不覆盖当前内容。 */
@Service
@RequiredArgsConstructor
public class FileVersionService {
    private final EsFileVersionMapper versionMapper;
    private final EsFileMapper fileMapper;
    private final DriveStorage storage;
    @Autowired private PermissionWriteService writes;
    @Autowired private DriveChangeLogService changes;
    @Autowired private SpaceService spaces;
    @Autowired private FileRoleService roles;
    @Autowired private FeaturePermissionService features;

    /** 只供已取得权限保护与活动行锁的发布事务调用，不能在行锁后倒序重取权限锁。 */
    @Transactional(propagation = Propagation.MANDATORY, rollbackFor = Exception.class)
    public void snapshot(Long userId, String rawSpace, Long ownerId, String prefix, String path) {
        String spaceType = DriveScope.fileType(rawSpace);
        EsFile row = active(spaceType, ownerId, path, true);
        if (row != null) snapshotLocked(userId, prefix, row);
    }

    private void snapshotLocked(Long userId, String prefix, EsFile row) {
        if (row.directoryEntry()) throw new ServiceException("目录不支持正文版本");
        long version = version(row);
        Long existing = versionMapper.selectCount(Wrappers.<EsFileVersion>lambdaQuery()
            .eq(EsFileVersion::getFileId, row.getFileId()).eq(EsFileVersion::getVersionId, version));
        if (existing != null && existing > 0) return;
        String key = row.getContentPath();
        String md5 = row.getContentMd5();
        if (key == null) {
            // 文件名可复用；fileId、版本和随机数共同隔离不同生命周期及失败重试。
            key = ".versions/" + row.getFileId() + "-" + version + "-" + UUID.randomUUID();
            md5 = copyVerified(storage, prefix, row.getFilePath(), key, size(row), md5).md5();
        } else if (!key.startsWith(".content/")) {
            throw new ServiceException("已发布正文引用无效，未创建版本");
        }
        EsFileVersion record = new EsFileVersion();
        record.setFileId(row.getFileId()); record.setVersionId(version);
        record.setSpaceType(row.getSpaceType()); record.setOwnerId(row.getOwnerId());
        record.setFilePath(row.getFilePath()); record.setFileSize(size(row));
        record.setContentMd5(md5); record.setStoragePath(key);
        record.setCreatedAt(LocalDateTime.now()); record.setCreatedBy(userId);
        // 已持有活动行锁。唯一键冲突必须让事务回滚，不能吞 PostgreSQL 的失败事务。
        if (versionMapper.insert(record) != 1) throw new ServiceException("版本留档未提交，原正文保留");
    }

    /** 路径只定位当前身份；同名重建不能读取旧 fileId 的历史。移动后历史仍随身份。 */
    public List<EsFileVersion> list(String rawSpace, Long ownerId, String path) {
        String spaceType = DriveScope.fileType(rawSpace);
        Long userId = LoginHelper.getUserId();
        requireScope(userId, spaceType, ownerId, null);
        if (EsFile.TYPE_SHARED.equals(spaceType)) {
            if (ownerId != null && ownerId > 0) {
                String confirmed = spaces.checkReadableFileScope(userId, spaceType, ownerId);
                if (!DriveScope.prefix(spaceType, ownerId).equals(confirmed)) throw new ServiceException("协同空间授权未确认");
            }
            else spaces.checkSharedReadable(userId);
        }
        else if (!features.enabled(userId, FeaturePermissionService.DRIVE))
            throw new ServiceException("你的账号未开通网盘功能");
        EsFile current = active(spaceType, ownerId, path, false);
        if (current == null || current.directoryEntry()) return List.of();
        if (EsFile.TYPE_SHARED.equals(spaceType) && !roles.visible(current, userId))
            throw new ServiceException("文件不存在或无权查看历史版本");
        return versionMapper.selectList(Wrappers.<EsFileVersion>lambdaQuery()
            .eq(EsFileVersion::getSpaceType, spaceType).eq(EsFileVersion::getOwnerId, ownerId)
            .eq(EsFileVersion::getFileId, current.getFileId()).orderByDesc(EsFileVersion::getVersionId));
    }

    /** 当前内容先留档，再核验独立副本，最后 CAS 发布；不覆盖逻辑路径或已有正文。 */
    @Transactional(rollbackFor = Exception.class)
    public void restore(Long userId, String rawSpace, Long ownerId, String prefix, String path, long versionId) {
        String spaceType = DriveScope.fileType(rawSpace);
        if (!Objects.equals(LoginHelper.getUserId(), userId)) throw new ServiceException("恢复操作者与登录账号不一致");
        prefix = requireScope(userId, spaceType, ownerId, prefix);
        if (EsFile.TYPE_SHARED.equals(spaceType) && ownerId > 0
            && !prefix.equals(spaces.checkWritableFileScope(userId, spaceType, ownerId, 0))) throw new ServiceException("协同空间授权未确认");
        writes.begin(userId);
        EsFile current = active(spaceType, ownerId, path, true);
        if (current == null || current.directoryEntry()) throw new ServiceException("当前文件不存在或身份已变化");
        boolean shared = EsFile.TYPE_SHARED.equals(spaceType);
        if (shared && ownerId > 0) spaces.requireFileScopeUpload(userId, spaceType, ownerId);
        else spaces.requireUploadPermission(userId, shared);
        if (shared) roles.assertEditable(current, userId);
        long next = nextVersion(current);
        EsFileVersion target = versionMapper.selectOne(Wrappers.<EsFileVersion>lambdaQuery()
            .eq(EsFileVersion::getSpaceType, spaceType).eq(EsFileVersion::getOwnerId, ownerId)
            .eq(EsFileVersion::getFileId, current.getFileId()).eq(EsFileVersion::getVersionId, versionId));
        if (target == null || !Objects.equals(target.getFileId(), current.getFileId()))
            throw new ServiceException("该版本不存在或不属于当前文件");
        String source = target.getStoragePath();
        if (source == null || !(source.startsWith(".versions/") || source.startsWith(".content/")))
            throw new ServiceException("历史正文引用无效");
        snapshotLocked(userId, prefix, current);
        String destination = ".content/" + UUID.randomUUID();
        VerifiedContent verified = copyVerified(storage, prefix, source, destination,
            target.getFileSize() == null ? 0L : target.getFileSize(), target.getContentMd5());
        LambdaUpdateWrapper<EsFile> update = new LambdaUpdateWrapper<EsFile>()
            .eq(EsFile::getFileId, current.getFileId()).eq(EsFile::getState, EsFile.STATE_ACTIVE)
            .eq(EsFile::getFilePath, current.getFilePath())
            .eq(current.getVersionId() != null, EsFile::getVersionId, current.getVersionId())
            .isNull(current.getVersionId() == null, EsFile::getVersionId)
            .set(EsFile::getContentPath, destination).set(EsFile::getFileSize, verified.size())
            .set(EsFile::getContentMd5, verified.md5()).set(EsFile::getMd5Reliable, "server")
            .set(EsFile::getVersionId, next);
        if (fileMapper.update(null, update) != 1) throw new ServiceException("恢复期间文件已变化，原正文保留");
        current.setContentPath(destination); current.setFileSize(verified.size());
        current.setContentMd5(verified.md5()); current.setMd5Reliable("server"); current.setVersionId(next);
        changes.record(spaceType, ownerId, EsFileChangeLog.EVENT_UPDATED, current,
            current.getFileId(), current.getFilePath(), null);
    }

    /** 所有外部生命周期入口的空间归属与存储前缀都由当前主体约束，不能信任传入 owner/prefix。 */
    static String requireScope(Long user, String space, Long owner, String prefix) {
        if (user == null || user <= 0 || owner == null
            || EsFile.TYPE_PERSONAL.equals(space) && !user.equals(owner)
            || EsFile.TYPE_SHARED.equals(space) && (owner < 0L || owner == 1L)
            || !EsFile.TYPE_PERSONAL.equals(space) && !EsFile.TYPE_SHARED.equals(space))
            throw new ServiceException("无权访问该文件空间");
        String expected = DriveScope.prefix(space, owner);
        if (prefix != null && !expected.equals(prefix)) throw new ServiceException("文件存储空间与当前账号不一致");
        return expected;
    }

    private EsFile active(String rawSpace, Long owner, String path, boolean lock) {
        String space = DriveScope.fileType(rawSpace);
        LambdaQueryWrapper<EsFile> query = Wrappers.<EsFile>lambdaQuery()
            .eq(EsFile::getSpaceType, space).eq(EsFile::getOwnerId, owner)
            .eq(EsFile::getFilePath, DriveKeys.requireUserPath(path)).eq(EsFile::getState, EsFile.STATE_ACTIVE);
        if (lock) query.last("limit 1 for update");
        return fileMapper.selectOne(query);
    }

    static long version(EsFile row) { return row.getVersionId() == null ? 0L : row.getVersionId(); }
    static long size(EsFile row) { return row.getFileSize() == null ? 0L : row.getFileSize(); }
    static long nextVersion(EsFile row) {
        long version = version(row);
        if (version == Long.MAX_VALUE) throw new ServiceException("文件版本已达上限");
        return version + 1L;
    }
    record VerifiedContent(long size, String md5) { }

    /** 复制目标必须是调用方生成的新内部键；大小、前后源身份及正文摘要均确认后才可发布。 */
    static VerifiedContent copyVerified(DriveStorage storage, String prefix, String source,
                                        String destination, long expectedSize, String expectedMd5) {
        DriveStorage.ObjectMetadata before = storage.metadataAt(prefix, source);
        if (before == null || before.size() != expectedSize) throw new ServiceException("源正文缺失或大小不符，原记录保留");
        String hash = storage.sha256At(prefix, source);
        if (hash == null || hash.isBlank()) throw new ServiceException("源正文摘要不可用");
        storage.copyAt(prefix, source, destination);
        DriveStorage.ObjectMetadata copied = storage.metadataAt(prefix, destination);
        if (copied == null || copied.size() != expectedSize || !hash.equals(storage.sha256At(prefix, destination))
            || !before.equals(storage.metadataAt(prefix, source)) || !hash.equals(storage.sha256At(prefix, source)))
            throw new ServiceException("正文复制核验失败，原记录保留");
        String md5 = storage.md5At(prefix, destination);
        if (md5 == null || md5.isBlank() || expectedMd5 != null && !expectedMd5.equalsIgnoreCase(md5))
            throw new ServiceException("正文 MD5 核验失败，原记录保留");
        return new VerifiedContent(copied.size(), md5);
    }
}
