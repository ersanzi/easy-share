package org.dromara.easyshare.drive.service;

import org.dromara.easyshare.drive.DriveScope;

import lombok.RequiredArgsConstructor;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.DriveKeys;
import org.dromara.easyshare.drive.DriveProperties;
import org.dromara.easyshare.drive.DriveStorage;
import org.dromara.easyshare.drive.domain.EsFile;
import org.dromara.easyshare.drive.domain.EsUploadSession;
import org.dromara.easyshare.drive.mapper.EsUploadSessionMapper;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.HexFormat;
import java.util.List;
import java.util.Objects;
import java.util.UUID;

/** 单文件与分片共用提交协议：隔离上传、封存核验、原子发布。 */
@Service
@RequiredArgsConstructor
public class DriveUploadService {
    private final EsUploadSessionMapper sessionMapper;
    private final DriveStorage storage;
    private final DriveFileService fileService;
    private final SpaceService spaceService;
    private final SpaceUsageService usageService;
    private final DriveProperties properties;
    private final DrivePublicationService publication;

    public EsUploadSession create(String rawSpace, Long owner, Long user, String path, long size) {
        String space = DriveScope.fileType(rawSpace);
        return create(space, owner, user, path, size, null, null);
    }

    @Transactional(rollbackFor = Exception.class)
    public EsUploadSession create(String rawSpace, Long owner, Long user, String path, long size,
                                  Long version, String md5) {
        String space = DriveScope.fileType(rawSpace);
        return prepare(space, owner, user, path, size, version, md5, "multipart", null);
    }

    @Transactional(rollbackFor = Exception.class)
    public EsUploadSession createSingle(String rawSpace, Long owner, Long user, String path, long size,
                                        Long version, String md5, List<Long> visibleDepts) {
        String space = DriveScope.fileType(rawSpace);
        return prepare(space, owner, user, path, size, version, md5, "single", visibleDepts);
    }

    private EsUploadSession prepare(String rawSpace, Long owner, Long user, String rawPath, long size,
                                     Long version, String md5, String mode, List<Long> depts) {
        String space = DriveScope.fileType(rawSpace);
        String path = DriveKeys.requireUserPath(rawPath);
        if (!EsUploadSession.TYPE_PERSONAL.equals(space) && !EsUploadSession.TYPE_SHARED.equals(space))
            throw new ServiceException("未知空间类型");
        if (size < 0 || (version != null && version < 0)) throw new ServiceException("文件大小或版本无效");
        if (("multipart".equals(mode) && md5 == null) || md5 != null && !md5.matches("(?i)[0-9a-f]{32}"))
            throw new ServiceException("请提供完整文件摘要，分片确认需要校验原始内容");
        if (depts != null && (depts.size() > 256 || depts.stream().anyMatch(id -> id == null || id <= 0)))
            throw new ServiceException("可见部门无效");
        String prefix = EsUploadSession.TYPE_SHARED.equals(space)
            ? owner != null && owner > 0 ? spaceService.checkWritableFileScope(user, space, owner, size)
                : spaceService.checkSharedWritable(user, size)
            : spaceService.checkPersonalWritable(user, size);
        fileService.assertVersion(space, owner, path, version);
        EsFile current = fileService.selectActiveByPath(space, owner, path);
        if (current == null && storage.metadataAt(prefix, path) != null)
            throw new ServiceException("现有文件尚未登记，请刷新文件列表后重试");
        EsUploadSession session = new EsUploadSession();
        session.setSpaceType(space); session.setOwnerId(owner); session.setUploadBy(user);
        session.setFilePath(path); session.setDeclaredSize(size); session.setContentMd5(md5);
        session.setExpectedFileId(current == null ? null : current.getFileId());
        session.setExpectedVersion(current == null || current.getVersionId() == null ? 0L : current.getVersionId());
        session.setUploadMode(mode); session.setStatus(EsUploadSession.STATUS_UPLOADING);
        session.setPartSize(properties.getPartSize().toBytes());
        session.setStagingPath(".uploads/" + UUID.randomUUID());
        session.setSealedPath(".content/" + UUID.randomUUID());
        if (depts != null) session.setVisibleDepts(depts.stream().distinct().sorted()
            .map(String::valueOf).collect(java.util.stream.Collectors.joining(",")));
        publication.requireAccess(session);
        // 分片完成后 uploadId 已消费，不再存在能够改写正文的 PUT 地址。
        session.setUploadId("multipart".equals(mode)
            ? storage.createUpload(prefix, session.getSealedPath()) : "single");
        try {
            if (sessionMapper.insert(session) != 1) throw new ServiceException("创建上传会话失败");
        } catch (RuntimeException ex) {
            if ("multipart".equals(mode)) storage.abortUpload(prefix, session.getSealedPath(), session.getUploadId());
            throw ex;
        }
        return session;
    }

    public String presignSingle(EsUploadSession session) {
        assertSingleUploadTarget(session);
        return storage.presignPutAt(prefixOf(session), session.getStagingPath(), session.getDeclaredSize());
    }

    /** 内网和默认地址都绑定已创建的同一暂存会话。 */
    public DriveStorage.TransferUrls presignSingleUrls(EsUploadSession session) {
        assertSingleUploadTarget(session);
        return storage.presignPutUrlsAt(prefixOf(session), session.getStagingPath(), session.getDeclaredSize());
    }

    private void assertSingleUploadTarget(EsUploadSession session) {
        requireUploading(session);
        if (!"single".equals(session.getUploadMode())) throw new ServiceException("上传模式不匹配");
        publication.requireAccess(session);
        if (session.getDeclaredSize() == null || session.getDeclaredSize() < 0)
            throw new ServiceException("文件大小无效");
    }

    public String presignPart(Long user, long id, int partNumber) {
        PartTarget target = partTarget(user, id, partNumber);
        EsUploadSession session = target.session();
        return storage.presignPartAt(prefixOf(session), session.getSealedPath(), session.getUploadId(), partNumber, target.length());
    }

    /** 分片链路切换仍复用同一 uploadId，发布与完成协议保持现状。 */
    public DriveStorage.TransferUrls presignPartUrls(Long user, long id, int partNumber) {
        PartTarget target = partTarget(user, id, partNumber);
        EsUploadSession session = target.session();
        return storage.presignPartUrlsAt(prefixOf(session), session.getSealedPath(), session.getUploadId(), partNumber, target.length());
    }

    private record PartTarget(EsUploadSession session, long length) {}

    private PartTarget partTarget(Long user, long id, int partNumber) {
        EsUploadSession session = owned(user, id);
        requireUploading(session);
        if (!"multipart".equals(session.getUploadMode()))
            throw new ServiceException("上传分片无效");
        publication.requireAccess(session);
        Long size = session.getDeclaredSize();
        Long partSize = session.getPartSize();
        if (size == null || size <= 0 || partSize == null || partSize <= 0)
            throw new ServiceException("上传分片无效");
        // 用商与余数求向上取整，避免声明大小接近 Long.MAX_VALUE 时加法溢出。
        long count = size / partSize + (size % partSize == 0 ? 0 : 1);
        if (partNumber < 1 || partNumber > 10000 || partNumber > count)
            throw new ServiceException("上传分片无效");
        // 分片范围已验证，偏移不超过 size；末尾分片只签尚未上传的字节数。
        long length = Math.min(partSize, size - (partNumber - 1L) * partSize);
        return new PartTarget(session, length);
    }

    @Transactional(rollbackFor = Exception.class)
    public Long complete(Long user, long id, List<DriveStorage.UploadPart> parts) {
        EsUploadSession session = requireOwned(user, sessionMapper.lockById(id));
        requireProtocol(session);
        String digest = completionDigest(session, parts);
        publication.requireAccess(session);
        if (EsUploadSession.STATUS_COMPLETED.equals(session.getStatus())) {
            if (!Objects.equals(digest, session.getCompletionDigest()) || session.getCommittedFileId() == null)
                throw new ServiceException("提交内容与已完成会话不一致");
            return session.getCommittedFileId();
        }
        requireUploading(session);
        String prefix = prefixOf(session);
        // 已封存对象在数据库回滚后仍可重用；绝不重新复制覆盖同一封存键。
        if (storage.metadataAt(prefix, session.getSealedPath()) == null) {
            if ("single".equals(session.getUploadMode())) {
                storage.copyAt(prefix, session.getStagingPath(), session.getSealedPath());
            } else {
                storage.completeUpload(prefix, session.getSealedPath(), session.getUploadId(), parts);
            }
        }
        DriveStorage.ObjectMetadata sealed = storage.metadataAt(prefix, session.getSealedPath());
        if (sealed == null || sealed.size() != session.getDeclaredSize())
            throw new ServiceException("上传内容大小与声明不一致，尚未发布；请重新上传");
        String actualMd5 = storage.md5At(prefix, session.getSealedPath());
        if (session.getContentMd5() != null && !session.getContentMd5().equalsIgnoreCase(actualMd5))
            throw new ServiceException("上传内容校验失败，旧内容已保留；请重新上传");
        usageService.invalidate(prefix);
        Long fileId = publication.publish(session, prefix, sealed.size(), actualMd5);
        if (EsUploadSession.TYPE_SHARED.equals(session.getSpaceType()) && session.getVisibleDepts() != null) {
            List<Long> departments = session.getVisibleDepts().isBlank() ? List.of()
                : java.util.Arrays.stream(session.getVisibleDepts().split(",")).map(Long::valueOf).toList();
            fileService.setRegisteredVisibleDepts(session.getSpaceType(), session.getOwnerId(), user,
                session.getFilePath(), departments);
        }
        session.setCommittedFileId(fileId); session.setCompletionDigest(digest);
        session.setStatus(EsUploadSession.STATUS_COMPLETED);
        if (sessionMapper.updateById(session) != 1) throw new ServiceException("上传确认未保存，请重试确认");
        return fileId;
    }

    @Transactional(rollbackFor = Exception.class)
    public void abort(Long user, long id) {
        EsUploadSession session = requireOwned(user, sessionMapper.lockById(id));
        if (EsUploadSession.STATUS_COMPLETED.equals(session.getStatus())) throw new ServiceException("会话已完成，不能放弃");
        if (EsUploadSession.STATUS_ABORTED.equals(session.getStatus())) return;
        // 旧协议只允许清理；完成旧会话会覆盖可见对象，因此显式拒绝。
        if (!"single".equals(session.getUploadMode())) storage.abortUpload(prefixOf(session),
            session.getSealedPath() == null ? session.getFilePath() : session.getSealedPath(), session.getUploadId());
        session.setStatus(EsUploadSession.STATUS_ABORTED);
        if (sessionMapper.updateById(session) != 1) throw new ServiceException("放弃上传失败，请重试");
        usageService.invalidate(prefixOf(session));
    }

    public EsUploadSession owned(Long user, long id) {
        return requireOwned(user, sessionMapper.selectById(id));
    }

    /** 后台只清理过期暂存；正文引用一律保留，避免历史版本/恢复依赖被误删。 */
    @Transactional(rollbackFor = Exception.class)
    public boolean reapExpired(long id, java.time.LocalDateTime cutoff) {
        EsUploadSession session = sessionMapper.lockById(id);
        if (session == null || session.getCreateTime() == null || !session.getCreateTime().isBefore(cutoff)) return false;
        requireProtocol(session);
        if (EsUploadSession.STATUS_UPLOADING.equals(session.getStatus())) {
            if ("multipart".equals(session.getUploadMode()))
                storage.abortUpload(prefixOf(session), session.getSealedPath(), session.getUploadId());
            session.setStatus(EsUploadSession.STATUS_ABORTED);
            if (sessionMapper.updateById(session) != 1) throw new ServiceException("上传过期状态保存失败");
        }
        if (session.getStagingPath() != null && session.getStagingPath().startsWith(".uploads/"))
            storage.deleteAt(prefixOf(session), session.getStagingPath());
        // 保留会话回执支持幂等，清理标识保证批次不会始终停在最早的一百项。
        if (sessionMapper.update(null, new com.baomidou.mybatisplus.core.conditions.update.LambdaUpdateWrapper<EsUploadSession>()
            .eq(EsUploadSession::getSessionId, id).set(EsUploadSession::getStagingPath, null)) != 1)
            throw new ServiceException("上传清理标记未保存，请稍后重试");
        usageService.invalidate(prefixOf(session));
        return true;
    }

    private static EsUploadSession requireOwned(Long user, EsUploadSession session) {
        if (session == null || user == null || !user.equals(session.getUploadBy()))
            throw new ServiceException("上传会话不存在或不属于当前账号");
        return session;
    }
    private static void requireProtocol(EsUploadSession session) {
        if ((!"single".equals(session.getUploadMode()) && !"multipart".equals(session.getUploadMode()))
            || session.getSealedPath() == null || !session.getSealedPath().startsWith(".content/"))
            throw new ServiceException("上传协议已升级，请使用新版客户端重新上传");
    }
    private static void requireUploading(EsUploadSession session) {
        requireProtocol(session);
        if (!EsUploadSession.STATUS_UPLOADING.equals(session.getStatus())) throw new ServiceException("上传会话已结束");
    }
    private static String prefixOf(EsUploadSession session) {
        return DriveScope.prefix(session.getSpaceType(), session.getOwnerId());
    }
    static String completionDigest(EsUploadSession session, List<DriveStorage.UploadPart> parts) {
        if (parts == null) parts = List.of();
        StringBuilder input = new StringBuilder(session.getUploadMode());
        if ("single".equals(session.getUploadMode()) && !parts.isEmpty()) throw new ServiceException("单文件提交不能包含分片");
        if ("multipart".equals(session.getUploadMode()) && (parts.isEmpty() || parts.size() > 10000))
            throw new ServiceException("请提交完整的分片清单");
        int expected = 1;
        for (DriveStorage.UploadPart part : parts) {
            if (part == null || part.partNumber() != expected++ || part.etag() == null
                || !part.etag().matches("[\"a-zA-Z0-9-]{1,160}")) throw new ServiceException("分片清单无效或顺序不完整");
            input.append(':').append(part.partNumber()).append(':').append(part.etag());
        }
        try {
            return HexFormat.of().formatHex(MessageDigest.getInstance("SHA-256").digest(input.toString().getBytes(StandardCharsets.UTF_8)));
        } catch (java.security.NoSuchAlgorithmException ex) { throw new IllegalStateException(ex); }
    }
}
