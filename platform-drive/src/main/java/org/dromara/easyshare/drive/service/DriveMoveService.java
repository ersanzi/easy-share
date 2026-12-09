package org.dromara.easyshare.drive.service;

import org.dromara.easyshare.drive.DriveScope;

import com.baomidou.mybatisplus.core.conditions.query.LambdaQueryWrapper;
import com.baomidou.mybatisplus.core.conditions.update.LambdaUpdateWrapper;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.common.mybatis.utils.IdGeneratorUtil;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.DriveKeys;
import org.dromara.easyshare.drive.DriveStorage;
import org.dromara.easyshare.drive.domain.EsFile;
import org.dromara.easyshare.drive.domain.EsFileChangeLog;
import org.dromara.easyshare.drive.mapper.EsFileMapper;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;

import java.util.UUID;
import java.util.Objects;

/** 改名只发布目录指针；旧正文和旧路径影子保留，失败不依赖对象回滚。 */
@Service
@RequiredArgsConstructor
public class DriveMoveService {
    private final DriveStorage storage;
    private final DriveFileService fileService;
    @Autowired private EsFileMapper files;
    @Autowired private PermissionWriteService writes;
    @Autowired private DriveChangeLogService changes;
    @Autowired private SpaceService spaces;
    @Autowired private FileRoleService roles;

    @Transactional(rollbackFor = Exception.class)
    public void move(String rawSpace, Long ownerId, String prefix, String from, String to) {
        moveInternal(rawSpace, ownerId, prefix, from, to, null, null);
    }

    /** 选择快照限定稳定身份与版本；重复调用只确认原文件已在目标位置，不移动替代文件。 */
    @Transactional(rollbackFor = Exception.class)
    public void moveSelected(String rawSpace, Long ownerId, String prefix, String from, String to,
                             Long fileId, Long expectedVersion) {
        if (fileId == null || fileId <= 0 || expectedVersion == null || expectedVersion < 0)
            throw new ServiceException("文件选择信息不完整，请刷新后重新选择");
        moveInternal(rawSpace, ownerId, prefix, from, to, fileId, expectedVersion);
    }

    private void moveInternal(String rawSpace, Long ownerId, String prefix, String from, String to,
                              Long fileId, Long expectedVersion) {
        String spaceType = DriveScope.fileType(rawSpace);
        Long userId = LoginHelper.getUserId();
        prefix = FileVersionService.requireScope(userId, spaceType, ownerId, prefix);
        if (EsFile.TYPE_SHARED.equals(spaceType) && ownerId > 0
            && !prefix.equals(spaces.checkWritableFileScope(userId, spaceType, ownerId, 0))) throw new ServiceException("协同空间授权未确认");
        from = DriveKeys.requireUserPath(from); to = DriveKeys.requireUserPath(to);
        writes.begin(userId);
        boolean shared = EsFile.TYPE_SHARED.equals(spaceType);
        EsFile row = fileService.lockActiveForPresign(spaceType, ownerId, from);
        // 行锁等待期间权限可能变化，必须在锁住当前文件后复核，原地移动也不能跳过。
        requireMoveSpaceAccess(userId, spaceType, ownerId);
        if (fileId != null && (row == null || !Objects.equals(row.getFileId(), fileId))) {
            EsFile moved = fileService.lockActiveForPresign(spaceType, ownerId, to);
            requireMoveSpaceAccess(userId, spaceType, ownerId);
            if (moved != null && Objects.equals(moved.getFileId(), fileId)
                && (moved.getVersionId() == null ? 0L : moved.getVersionId()) >= expectedVersion) {
                if (shared) roles.assertEditable(moved, userId);
                return;
            }
            throw new ServiceException("原文件已移动、删除或被替换，未移动当前位置的文件");
        }
        if (row == null) throw new ServiceException("文件不存在或身份已变化，未移动");
        if (shared) roles.assertEditable(row, userId);
        if (expectedVersion != null && (row.getVersionId() == null ? 0L : row.getVersionId()) != expectedVersion)
            throw new ServiceException("文件版本已变化，请刷新后重新选择，未移动");
        if (from.equals(to)) return;
        if (to.startsWith(from + "/")) throw new ServiceException("不能移动到自身子目录");
        if (fileService.activeAt(spaceType, ownerId, to) != null)
            throw new ServiceException("目标位置已有同名文件，未覆盖");
        for (int slash = to.indexOf('/'); slash >= 0; slash = to.indexOf('/', slash + 1)) {
            EsFile ancestor = fileService.activeAt(spaceType, ownerId, to.substring(0, slash));
            if (ancestor != null && !ancestor.directoryEntry()) throw new ServiceException("父路径是文件，不能移动到其下");
        }
        if (!row.directoryEntry() && files.exists(new LambdaQueryWrapper<EsFile>()
            .eq(EsFile::getSpaceType, spaceType).eq(EsFile::getOwnerId, ownerId)
            .eq(EsFile::getState, EsFile.STATE_ACTIVE).apply("file_path LIKE {0} ESCAPE '!'", DriveKeys.sqlLikePrefix(to + "/"))))
            throw new ServiceException("目标位置已有目录子项，未移动");
        if (row.directoryEntry()) {
            final String sourcePath = from;
            boolean registeredChildren = files.exists(new LambdaQueryWrapper<EsFile>()
                .eq(EsFile::getSpaceType, spaceType).eq(EsFile::getOwnerId, ownerId)
                .eq(EsFile::getState, EsFile.STATE_ACTIVE).apply("file_path LIKE {0} ESCAPE '!'", DriveKeys.sqlLikePrefix(from + "/")));
            if (registeredChildren || storage.listAt(prefix).stream().anyMatch(object -> object.path().startsWith(sourcePath + "/")
                && !object.path().equals(sourcePath + "/")))
                throw new ServiceException("目录非空，请先处理子项");
        }
        long nextVersion = FileVersionService.nextVersion(row);
        String contentPath = row.getContentPath();
        String md5 = row.getContentMd5();
        if (!row.directoryEntry() && contentPath == null) {
            contentPath = ".content/" + UUID.randomUUID();
            md5 = FileVersionService.copyVerified(storage, prefix, from, contentPath,
                FileVersionService.size(row), md5).md5();
        } else if (!row.directoryEntry() && !contentPath.startsWith(".content/")) {
            throw new ServiceException("已发布正文引用无效，未移动");
        }
        LambdaUpdateWrapper<EsFile> update = new LambdaUpdateWrapper<EsFile>()
            .eq(EsFile::getFileId, row.getFileId()).eq(EsFile::getState, EsFile.STATE_ACTIVE)
            .eq(EsFile::getFilePath, from)
            .eq(row.getVersionId() != null, EsFile::getVersionId, row.getVersionId())
            .isNull(row.getVersionId() == null, EsFile::getVersionId)
            .set(EsFile::getFilePath, to).set(EsFile::getFileName, to.substring(to.lastIndexOf('/') + 1))
            .set(EsFile::getVersionId, nextVersion);
        if (!row.directoryEntry()) update.set(EsFile::getContentPath, contentPath).set(EsFile::getContentMd5, md5);
        if (files.update(null, update) != 1) throw new ServiceException("文件状态已变化，未提交移动");
        // 旧 raw key/marker 仍可能被旧签名写入。持久影子让列表及按路径读取拒绝懒重建。
        // 不删正文：它可能仍被其他活动行或历史引用；统一交给引用感知 GC。
        EsFile shadow = new EsFile();
        shadow.setFileId(IdGeneratorUtil.nextLongId()); shadow.setSpaceType(spaceType); shadow.setOwnerId(ownerId);
        shadow.setUploadBy(row.getUploadBy()); shadow.setFilePath(from); shadow.setFileName(row.getFileName());
        shadow.setDirectory(row.directoryEntry()); shadow.setState(EsFile.STATE_PURGED);
        shadow.setFileSize(0L); shadow.setVersionId(0L);
        if (files.insert(shadow) != 1) throw new ServiceException("旧路径保护未提交，移动已取消");
        row.setFilePath(to); row.setFileName(to.substring(to.lastIndexOf('/') + 1));
        row.setContentPath(contentPath); row.setContentMd5(md5); row.setVersionId(nextVersion);
        changes.record(spaceType, ownerId, EsFileChangeLog.EVENT_MOVED, row, row.getFileId(), to, from);
    }

    private void requireMoveSpaceAccess(Long userId, String spaceType, Long ownerId) {
        if (EsFile.TYPE_SHARED.equals(spaceType) && ownerId > 0) spaces.requireFileScopeUpload(userId, spaceType, ownerId);
        else spaces.requireUploadPermission(userId, EsFile.TYPE_SHARED.equals(spaceType));
    }
}
