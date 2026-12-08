package org.dromara.easyshare.drive.service;

import com.baomidou.mybatisplus.core.conditions.update.LambdaUpdateWrapper;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.domain.*;
import org.dromara.easyshare.drive.mapper.EsFileMapper;
import org.springframework.dao.DuplicateKeyException;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;
import java.util.Objects;

/** 只发布已经封存、核验的对象；数据库事务失败不会改变旧正文。 */
@Service
@RequiredArgsConstructor
public class DrivePublicationService {
    private final EsFileMapper mapper;
    private final DriveFileService files;
    private final FileVersionService versions;
    private final DriveChangeLogService changes;
    private final FileRoleService roles;
    private final PermissionWriteService writes;
    private final FeaturePermissionService features;
    private final SpaceService spaces;

    /** 每次签发和重试都重新读取账号/空间/文件权限，旧会话不是授权凭据。 */
    public void requireAccess(EsUploadSession session) {
        if (!features.enabled(session.getUploadBy(), FeaturePermissionService.DRIVE))
            throw new ServiceException("网盘权限已撤销，上传未发布");
        if (EsSpace.TYPE_SHARED.equals(session.getSpaceType())) {
            if (session.getOwnerId() != null && session.getOwnerId() > 0)
                spaces.requireFileScopeUpload(session.getUploadBy(), session.getSpaceType(), session.getOwnerId());
            else spaces.requireUploadPermission(session.getUploadBy(), true);
            roles.assertEditable(files.selectActiveByPath(session.getSpaceType(), session.getOwnerId(),
                session.getFilePath()), session.getUploadBy());
        } else {
            spaces.requireUploadPermission(session.getUploadBy(), false);
        }
    }

    @Transactional(rollbackFor = Exception.class)
    public Long publish(EsUploadSession session, String prefix, long actualSize, String actualMd5) {
        // 与权限撤销使用同一锁顺序：先权限保护，再文件行；核验字节在取此锁前完成。
        writes.begin(session.getUploadBy());
        if (!features.enabled(session.getUploadBy(), FeaturePermissionService.DRIVE))
            throw new ServiceException("网盘权限已撤销，上传未发布");
        if (EsSpace.TYPE_SHARED.equals(session.getSpaceType())) {
            if (session.getOwnerId() != null && session.getOwnerId() > 0)
                spaces.checkWritableFileScope(session.getUploadBy(), session.getSpaceType(), session.getOwnerId(), 0L);
            else spaces.checkSharedWritable(session.getUploadBy(), 0L);
        } else {
            spaces.checkPersonalWritable(session.getUploadBy(), 0L);
        }
        EsFile current = files.lockActiveForPresign(session.getSpaceType(), session.getOwnerId(), session.getFilePath());
        if (!Objects.equals(session.getExpectedFileId(), current == null ? null : current.getFileId()))
            throw conflict();
        files.assertVersion(session.getSpaceType(), session.getOwnerId(), session.getFilePath(), session.getExpectedVersion());
        if (EsSpace.TYPE_SHARED.equals(session.getSpaceType())) roles.assertEditable(current, session.getUploadBy());
        if (current != null && current.directoryEntry()) throw new ServiceException("该位置是目录，不能上传文件");
        if (current != null) versions.snapshot(session.getUploadBy(), session.getSpaceType(),
            session.getOwnerId(), prefix, session.getFilePath());
        EsFile published;
        if (current == null) {
            published = new EsFile();
            published.setSpaceType(session.getSpaceType());
            published.setOwnerId(session.getOwnerId());
            published.setUploadBy(session.getUploadBy());
            published.setFilePath(session.getFilePath());
            published.setFileName(session.getFilePath().substring(session.getFilePath().lastIndexOf('/') + 1));
            published.setDirectory(false);
            published.setState(EsFile.STATE_ACTIVE);
            published.setVersionId(1L);
            published.setContentPath(session.getSealedPath());
            published.setFileSize(actualSize);
            published.setContentMd5(actualMd5);
            published.setMd5Reliable("server");
            try {
                if (mapper.insert(published) != 1) throw conflict();
            } catch (DuplicateKeyException ex) {
                // 缺行没有行锁，唯一路径索引才是并发新建的最终裁决；绝不吞掉冲突。
                throw conflict();
            }
        } else {
            long version = current.getVersionId() == null ? 0L : current.getVersionId();
            if (version == Long.MAX_VALUE) throw new ServiceException("文件版本已达上限，请联系管理员");
            var update = new LambdaUpdateWrapper<EsFile>()
                .eq(EsFile::getFileId, current.getFileId()).eq(EsFile::getState, EsFile.STATE_ACTIVE)
                .eq(EsFile::getFilePath, session.getFilePath())
                .eq(current.getVersionId() != null, EsFile::getVersionId, version)
                .isNull(current.getVersionId() == null, EsFile::getVersionId)
                .set(EsFile::getVersionId, version + 1L).set(EsFile::getContentPath, session.getSealedPath())
                .set(EsFile::getFileSize, actualSize).set(EsFile::getContentMd5, actualMd5)
                .set(EsFile::getMd5Reliable, "server");
            if (mapper.update(null, update) != 1) throw conflict();
            published = current;
            published.setVersionId(version + 1L);
            published.setContentPath(session.getSealedPath());
            published.setFileSize(actualSize);
            published.setContentMd5(actualMd5);
            published.setMd5Reliable("server");
        }
        changes.record(session.getSpaceType(), session.getOwnerId(), current == null
            ? EsFileChangeLog.EVENT_CREATED : EsFileChangeLog.EVENT_UPDATED, published,
            published.getFileId(), published.getFilePath(), null);
        return published.getFileId();
    }

    private static ServiceException conflict() {
        return new ServiceException("文件版本已过期：文件在上传期间已被修改、删除或重建；旧内容已保留，请刷新后重试");
    }
}
