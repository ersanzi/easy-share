package org.dromara.easyshare.drive;

import cn.dev33.satoken.annotation.SaCheckLogin;
import jakarta.servlet.http.HttpServletRequest;
import jakarta.validation.constraints.Max;
import jakarta.validation.constraints.Min;
import jakarta.validation.constraints.NotBlank;
import jakarta.validation.constraints.NotEmpty;
import jakarta.validation.constraints.NotNull;
import lombok.RequiredArgsConstructor;
import lombok.extern.slf4j.Slf4j;
import org.dromara.common.core.domain.R;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.EsFile;
import org.dromara.easyshare.drive.domain.EsUploadSession;
import org.dromara.easyshare.drive.domain.EsSpace;
import org.dromara.easyshare.drive.domain.SysUserDept;
import org.dromara.easyshare.drive.service.DriveFileService;
import org.dromara.easyshare.drive.service.DriveMoveService;
import org.dromara.easyshare.drive.service.DriveUploadService;
import org.dromara.easyshare.drive.service.SpaceService;
import org.dromara.easyshare.drive.service.SpaceUsageService;
import org.springframework.validation.annotation.Validated;
import jakarta.validation.Valid;
import org.springframework.web.bind.annotation.*;

import java.time.Instant;
import java.time.LocalDateTime;
import java.time.ZoneId;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.Set;
import java.util.stream.Collectors;

/**
 * EasyShare 云盘存储授权接口（ADR-0007 决策 3）。
 * <p>
 * 隔离的强制点在这里：用户 ID 一律取自登录态（{@link LoginHelper#getUserId()}），
 * **从不接受客户端传入的用户标识**，因此客户端无法伪造他人身份或构造跨用户对象键。
 * 这也是不直接复用 RuoYi {@code /resource/oss} 的原因——那套的 {@code createBy}
 * 过滤是"客户端传了才生效"，且下载/删除无归属校验。
 * <p>
 * 客户端只能指定「个人还是共享」（{@code space}）与相对路径，前缀由
 * {@link SpaceService} 校验权限后产出——客户端无法自己拼前缀，也就无法跨空间。
 * <p>
 * 2026-09-06 起接入 es_file 目录层：列表响应带稳定 {@code fileId}
 * （Cloudreve 对标 P0），删除可按 {@code fileId} 或路径（过渡期双轨）。
 *
 * @author EasyShare
 */
@Validated
@SaCheckLogin
@RestController
@RequiredArgsConstructor
@Slf4j
@RequestMapping("/easyshare/drive")
public class DriveController {

    /**
     * 变更日志保留条数（切片 2 的裁剪策略）。
     *
     * <p>日志是给客户端做增量的缓存而非真相源：客户端离线太久、日志覆盖不了
     * 它的差距时走全量重建（不带 sinceVersion 再调一次）。因此只需保留
     * 「最近足够多条」——超过即裁。10000 条按每空间每天几百次变更估算约一个月。
     */
    private static final int changeLogTrimKeep = 10_000;

    private final DriveStorage storage;
    private final SpaceService spaceService;
    private final SpaceUsageService usageService;
    private final DriveFileService fileService;
    private final org.dromara.easyshare.drive.service.FileRoleService fileRoleService;
    private final DriveMoveService moveService;
    private final org.dromara.easyshare.drive.service.DriveChangeLogService changeLogService;
    /** 账号展示名批量查询服务（把 es_file.upload_by 还原成可读名字）。 */
    private final org.dromara.easyshare.drive.service.UserDisplayService userDisplayService;
    /** 不同入口仍共用同一安全批次服务；旧请求体可忽略新增结果。 */
    private final org.dromara.easyshare.drive.service.DriveRecycleService recycleService;
    /** 版本历史（单请求覆盖上传前留档） */
    private final org.dromara.easyshare.drive.service.FileVersionService versionService;

    /** 创建数据库目录；沿用个人空间配额初始化和共享空间写权限。 */
    @PostMapping("/directories")
    public R<FileVo> createDirectory(@Validated @RequestBody DirectoryBo body) {
        DriveKeys.requireUserPath(body.path());
        Long userId = LoginHelper.getUserId();
        String space = body.space() == null || body.space().isBlank() ? EsSpace.TYPE_PERSONAL : body.space();
        if (!EsSpace.TYPE_PERSONAL.equals(space) && !EsSpace.TYPE_SHARED.equals(space)) {
            throw new org.dromara.common.core.exception.ServiceException("未知空间类型");
        }
        String prefix = EsSpace.TYPE_SHARED.equals(space)
            ? spaceService.checkSharedWritable(userId, 0L)
            : spaceService.checkPersonalWritable(userId, 0L);
        Long ownerId = ownerIdOf(space, userId);
        // 先补账存量对象，避免把实际文件误认为可用目录路径。
        fileService.list(space, ownerId, userId, storage.listWithDirs(prefix).stream()
            .filter(object -> !object.path().startsWith(org.dromara.easyshare.drive.domain.EsFileVersion.STORAGE_DIR))
            .toList());
        EsFile row = fileService.createDirectory(space, ownerId, userId, body.path());
        return R.ok(new FileVo(row.getFilePath(), 0L, toInstant(row.getCreateTime()),
            row.getFileId(), row.getVersionId(), null, toInstant(row.getCreateTime()), null, true));
    }

    public record DirectoryBo(@NotBlank String path, String space) {
    }

    /**
     * 列举指定空间内的文件。默认个人空间。响应按 es_file 目录层回填稳定 fileId
     * （目录层上线前的存量对象在首次列举时惰性补账，自愈归账）。
     *
     * <p>{@code includeDirs=true} 时额外返回目录标记对象（键以 / 结尾的 0 字节
     * 占位）。默认 false：挂载盘 / WebDAV / 快搜这些出口各自有既定目录语义，
     * 多一种 0 字节「文件」只会造成混乱。目前只有网盘页（CloudPanel）请求它。
     *
     * @param space       personal / shared
     * @param includeDirs 是否包含目录标记对象
     * @return 相对路径列表（含 fileId）
     */
    @GetMapping("/objects")
    public R<List<FileVo>> objects(
        @RequestParam(defaultValue = EsSpace.TYPE_PERSONAL) String space,
        @RequestParam(defaultValue = "false") boolean includeDirs) {
        Long userId = LoginHelper.getUserId();
        String prefix = readablePrefix(space);
        Long ownerId = ownerIdOf(space, userId);
        // 查库 → 藏掉软删 → 回填 fileId（KI-10）。三步的配套关系是正确性的一部分，
        // 故收在 DriveFileService.list 里一次做完，控制器不再自己串。
        // 版本快照（.versions/）必须先剔掉：它是实现细节，不是用户文件。
        // 旧marker同样参与目录身份迁移；includeDirs只控制旧客户端的尾斜杠展示。
        List<DriveObject> raw = storage.listWithDirs(prefix)
            .stream()
            .filter(object -> !object.path()
                .startsWith(org.dromara.easyshare.drive.domain.EsFileVersion.STORAGE_DIR))
            .toList();
        DriveFileService.Listing listing = fileService.list(space, ownerId, userId, raw);
        List<DriveObject> objects = listing.objects();
        // 文档级可见性（片 2 数据面）：共享列表按用户部门过滤（上传者本人恒可见）；
        // 过滤在唯一列举出口做，网盘页/挂载盘/快搜文件路全部自动生效
        if (EsSpace.TYPE_SHARED.equals(space)) {
            objects = fileService.filterSharedVisible(objects,
                listing.activeByPath(), userId);
        }
        // 上传者昵称一次 IN 查询批量取（不在流里逐行查库）。
        // 行不存在（未登记的存量对象）时 createdAt / uploadByName 均为 null，
        // 客户端按「没有就不显示」处理，不用占位符充数。
        Map<String, EsFile> activeRows = listing.activeByPath();
        Map<Long, String> uploaderNames = uploaderNamesOf(activeRows);
        return R.ok(objects.stream()
            .map(object -> {
                FileVo file = toFileVo(object, listing, activeRows, uploaderNames);
                return includeDirs && file.directory()
                    ? new FileVo(file.path() + "/", file.size(), file.lastModified(), file.fileId(),
                        file.versionId(), file.contentMd5(), file.createdAt(), file.uploadByName(), true, file.effectiveRole())
                    : file;
            })
            .toList());
    }

    /**
     * 列表项的唯一装配点：列举（/objects）与增量全量重建（/changes）两条路径都走这里。
     *
     * <p>收成一个方法的原因是**这两条路径必须产出同构的 FileVo**：上一轮给
     * {@code FileVo} 加字段时只改了 /objects，/changes 那条当场编译失败——
     * 两处各写一遍构造器，就等于给「改一半」留了固定的口子。
     *
     * <p>行不存在（未登记的存量对象）时 md5 / createdAt / uploadByName 均为 null，
     * 与「登记了但未上报」同语义，客户端一律按「没有就不显示」处理。
     */
    private static FileVo toFileVo(DriveObject object, DriveFileService.Listing listing,
                                   Map<String, EsFile> activeRows, Map<Long, String> uploaderNames) {
        EsFile row = activeRows.get(object.path());
        return new FileVo(
            object.path(), object.size(), object.lastModified(),
            listing.fileIds().get(object.path()),
            listing.versions().get(object.path()),
            row == null ? null : row.getContentMd5(),
            row == null ? null : toInstant(row.getCreateTime()),
            row == null || row.getUploadBy() == null ? null : uploaderNames.get(row.getUploadBy()),
            row != null && row.directoryEntry(), object.effectiveRole());
    }

    /**
     * 批量取上传者显示名。
     *
     * <p>一次 {@code IN} 查询解决整页，避免在流里逐行查库（N+1）。
     * 优先 {@code nickName}，为空退回 {@code userName}；两者都空则该 ID 不进结果集，
     * 调用方拿到 null，客户端按「没有就不显示」处理。
     */
    private Map<Long, String> uploaderNamesOf(Map<String, EsFile> activeRows) {
        Set<Long> ids = activeRows.values().stream()
            .map(EsFile::getUploadBy)
            .filter(id -> id != null && id > 0)
            .collect(Collectors.toSet());
        return userDisplayService.userNamesById(ids);
    }

    /**
     * es_file 的时间列是服务器本地时区的 {@link LocalDateTime}，
     * 对外统一成 {@link Instant}（与 lastModified 同类型），客户端解析无歧义。
     */
    private static Instant toInstant(LocalDateTime time) {
        return time == null ? null : time.atZone(ZoneId.systemDefault()).toInstant();
    }

    /**
     * 增量列举（路线图切片 2）：拉取 sinceVersion 之后的文件变更。
     *
     * <p>不带 {@code sinceVersion} 表示**全量重建**：返回当前完整列表 +
     * {@code newestSpaceVersion}，客户端从此版本继续增量。
     * 个人空间带 {@code sinceVersion} 时返回一页连续变更；返回的版本只到本页末尾。
     *
     * <p>共享空间的文件版本不含成员、角色、部门和账号状态变化，无法证明旧缓存仍被授权。
     * 其增量请求一律返回重置错误，客户端必须清空缓存并不带 sinceVersion 全量同步。
     * 不能成功返回空增量或只增加 files 字段：旧客户端会保留已撤权的缓存文件。
     * 删除和移动日志中的历史路径也不能作为撤权 tombstone 下发，可能泄露从未可见的名称。
     */
    @GetMapping("/changes")
    public R<ChangesVo> changes(
        @RequestParam(defaultValue = EsSpace.TYPE_PERSONAL) String space,
        @RequestParam(required = false) Long sinceVersion) {
        Long userId = LoginHelper.getUserId();
        String prefix = readablePrefix(space);
        Long ownerId = ownerIdOf(space, userId);
        if (sinceVersion != null && EsSpace.TYPE_SHARED.equals(space)) {
            return resetChanges(sinceVersion, "共享空间权限需要重新核验");
        }
        long newest = changeLogService.currentVersion(space, ownerId);
        if (sinceVersion == null) {
            DriveFileService.Listing listing = fileService.list(
                space, ownerId, userId, storage.listWithDirs(prefix).stream()
                    .filter(object -> !object.path()
                        .startsWith(org.dromara.easyshare.drive.domain.EsFileVersion.STORAGE_DIR))
                    .toList());
            List<DriveObject> objects = listing.objects();
            if (EsSpace.TYPE_SHARED.equals(space)) {
                objects = fileService.filterSharedVisible(objects,
                    listing.activeByPath(), userId);
            }
            Map<String, EsFile> activeRows = listing.activeByPath();
            Map<Long, String> uploaderNames = uploaderNamesOf(activeRows);
            List<FileVo> full = objects.stream()
                .map(object -> toFileVo(object, listing, activeRows, uploaderNames))
                .toList();
            changeLogService.trim(space, ownerId, changeLogTrimKeep);
            // 只交付列举开始前的水位；补登记和并发写入留待下一轮，避免列表未看到却跳过事件。
            return R.ok(new ChangesVo(newest, null, full, null, false, false));
        }
        var page = changeLogService.changesAfter(space, ownerId, sinceVersion, newest);
        if (page.resetRequired()) {
            return resetChanges(sinceVersion, "同步游标失效或变更日志不完整");
        }
        List<ChangeVo> changes = page.entries()
            .stream()
            .map(log -> {
                // 变更日志只记身份；给客户端补上 size/lastModified，
                // 否则挂载盘增量合并时只能得到 0 字节的占位对象。
                var file = fileService.selectActiveById(space, ownerId, log.getFileId());
                return new ChangeVo(
                    log.getSpaceVersion(), log.getEventType(), log.getFileId(),
                    log.getFilePath(), log.getOldPath(),
                    file == null ? 0L : file.getFileSize(),
                    file == null ? null : file.getCreateTime(),
                    Boolean.TRUE.equals(log.getDirectory()));
            })
            .toList();
        return R.ok(new ChangesVo(page.nextVersion(), sinceVersion, null, changes, false, page.hasMore()));
    }

    /** 业务码与显式标记同时返回，兼容只检查 R.code 的旧客户端失败后退全量。 */
    private static R<ChangesVo> resetChanges(long sinceVersion, String reason) {
        R<ChangesVo> response = R.fail(409, "DRIVE_SYNC_RESET_REQUIRED：" + reason
            + "，请清空本地缓存和游标后重新全量同步");
        response.setData(new ChangesVo(sinceVersion, sinceVersion, null, null, true, false));
        return response;
    }

    /**
     * 签发上传用预签名 URL，签发前校验空间配额。
     * <p>
     * 这是配额唯一能强制的时机：URL 签出后客户端直传 RustFS，字节不经控制面。
     * 因此配额是**软上限**——客户端申报的 size 可能小于实际写入量，且一次签名 15 分钟内
     * 有效。真实用量以 RustFS 为准，超额只能在下一次签发时被拦住。
     * <p>
     * 签发同时在 es_file 目录层登记（幂等 upsert），文件自此有稳定 fileId。
     * <p>
     * **秒传（切片 6）**：body 带 {@code contentMd5} 且同空间已有同哈希 active 行时，
     * 服务端直接 {@code CopyObject} 复制既有对象到目标键，响应置 {@code deduped=true}，
     * 客户端跳过 PUT。未带哈希的旧调用方行为完全不变。
     *
     * @param body 相对路径、空间、申报大小（可选 contentMd5 / expectedVersion）
     * @return 预签名 URL（秒传命中时 url 为 null、deduped=true）
     */
    @PostMapping("/presign-put")
    @org.springframework.transaction.annotation.Transactional(rollbackFor = Exception.class)
    public R<PresignVo> presignPut(@Validated @RequestBody PutBo body) {
        DriveKeys.requireUserPath(body.path());
        Long userId = LoginHelper.getUserId();
        long size = body.size() == null ? 0L : body.size();
        String space = body.space();
        Long ownerId = ownerIdOf(space, userId);
        String prefix = EsSpace.TYPE_SHARED.equals(space)
            ? spaceService.checkSharedWritable(userId, size)
            : spaceService.checkPersonalWritable(userId, size);
        // 覆盖已有文件 = 「上传新版」动作：共享空间按文档级角色拦（edit 起步；
        // 新路径无行不拦，建新文件走空间级写权限）。未登记行不拦与列表口径一致。
        if (EsSpace.TYPE_SHARED.equals(space)) {
            fileRoleService.assertEditable(
                fileService.selectActiveByPath(space, ownerId,
                    DriveKeys.normalizeRelative(body.path())), userId);
        }
        // 签发即视为将写入：作废缓存，下一次校验重新聚合真实用量
        usageService.invalidate(prefix);
        String path = DriveKeys.normalizeRelative(body.path());
        EsFile current = fileService.lockActiveForPresign(space, ownerId, path);
        boolean unfinishedRetry = sameUnfinishedUpload(current, userId, size, body.expectedVersion(), body.contentMd5())
            && storage.metadataAt(prefix, path) == null;
        if (unfinishedRetry) {
            // 上次只登记了同一份上传意图；不复制不存在的旧对象、不重复推进版本。
            // 仍校验既有版本、目录类型与祖先；行锁保持到本事务签发完成。
            fileService.assertVersion(space, ownerId, path, current.getVersionId());
        } else {
            fileService.assertVersion(space, ownerId, path, body.expectedVersion());
            versionService.snapshot(userId, space, ownerId, prefix, path);
        }
        // 数据库哈希只是候选；确认真实对象大小和单请求 ETag 后才允许秒传。
        EsFile source = null;
        if (body.contentMd5() != null && !body.contentMd5().isBlank()) {
            EsFile candidate = fileService.findByContentHash(space, ownerId, body.contentMd5());
            if (candidate != null && !candidate.directoryEntry() && !candidate.getFilePath().equals(path)) {
                DriveStorage.ObjectMetadata metadata = storage.metadataAt(prefix, candidate.getFilePath());
                if (metadata != null && metadata.matches(size, body.contentMd5())) {
                    source = candidate;
                }
            }
        }
        if (!unfinishedRetry) {
            fileService.registerOnPresign(space, ownerId, userId, path, size,
                body.expectedVersion(), body.contentMd5());
        }
        if (source != null) {
            // 若 Copy 期间源消失或出错，事务回滚本次登记，不留下假成功/新幽灵版本。
            storage.copyAt(prefix, source.getFilePath(), path);
            usageService.invalidate(prefix);
            return R.ok(new PresignVo(null, path, true));
        }
        // 上传声明可见范围（可选，仅共享空间语义）：登记后立即写入目录层
        if (body.visibleDepts() != null && !body.visibleDepts().isEmpty()
            && EsSpace.TYPE_SHARED.equals(space)) {
            fileService.setRegisteredVisibleDepts(space, ownerId,
                userId, body.path(), body.visibleDepts());
        }
        return R.ok(new PresignVo(storage.presignPutAt(prefix, body.path()), body.path(), false));
    }

    // 仅恢复同一上传者的精确意图；不同内容、空哈希、其他版本绝不借缺对象绕过 CAS。
    static boolean sameUnfinishedUpload(EsFile row, Long userId, long size, Long expectedVersion, String md5) {
        return row != null && !row.directoryEntry() && EsFile.STATE_ACTIVE.equals(row.getState())
            && Objects.equals(row.getUploadBy(), userId)
            && expectedVersion != null && expectedVersion >= 0 && expectedVersion < Long.MAX_VALUE
            && Objects.equals(row.getVersionId(), expectedVersion + 1L)
            && size >= 0 && Objects.equals(row.getFileSize(), size)
            && DriveFileService.MD5_RELIABLE_CLIENT.equals(row.getMd5Reliable())
            && md5 != null && md5.matches("(?i)[0-9a-f]{32}") && md5.equalsIgnoreCase(row.getContentMd5());
    }

    /**
     * 签发下载用预签名 URL。
     * <p>
     * 与列表共用同一份可见性口径：**软删的行不能被签、受限的行不能被签**。
     * 只在列表里过滤而这里不查，等于「看不见但拿得到」——
     * 知道路径的人仍能绕过文档级可见性把文件拿走。
     *
     * @param body 相对路径与空间
     * @return 预签名 URL
     */
    @PostMapping("/presign-get")
    public R<PresignVo> presignGet(@Validated @RequestBody PathBo body) {
        DriveKeys.requireUserPath(body.path());
        Long userId = LoginHelper.getUserId();
        String prefix = readablePrefix(body.space());
        fileService.assertDownloadable(body.space(), ownerIdOf(body.space(), userId), body.path(),
            spaceService.deptIdOf(userId), userId);
        return R.ok(new PresignVo(storage.presignGetAt(prefix, body.path()), body.path(), false));
    }

    /**
     * 删除指定空间内的文件。共享空间需要写权限。
     * 支持 fileId（优先，稳定身份链路）或路径（过渡期兼容）；两者都给时以 fileId 为准。
     *
     * <p>目录带 {@code recursive=true} 时删整棵子树（对标钉盘 {@code deleteDentry}：
     * 子文件逐个软删进回收站、内部目录标记对象一并清掉）。不带该标记时**只删目录自身**
     * ——即只清标记对象，子文件不动，与挂载盘/WebDAV 的既有语义一致。
     *
     * @param body 相对路径（或 fileId）、空间，以及目录是否递归
     * @return 操作结果
     */
    @DeleteMapping("/object")
    public R<org.dromara.easyshare.drive.service.DriveRecycleService.Result> delete(@Validated @RequestBody PathBo body) {
        Long userId = LoginHelper.getUserId();
        String space = body.space() == null || body.space().isBlank() ? EsSpace.TYPE_PERSONAL : body.space();
        if (EsSpace.TYPE_SHARED.equals(space)) { spaceService.checkSharedWritable(userId, 0L); }
        Long ownerId = ownerIdOf(space, userId);
        // 列表惰性接入旧marker；新删除必须先有真实稳定身份，不能将无行对象直接真删。
        String prefix = readablePrefix(space);
        fileService.list(space, ownerId, userId, storage.listWithDirs(prefix).stream()
            .filter(object -> !object.path().startsWith(org.dromara.easyshare.drive.domain.EsFileVersion.STORAGE_DIR)).toList());
        return R.ok(recycleService.recycle(space, ownerId, userId, body.fileId(), body.path(),
            body.expectedVersion(), body.operationId(), Boolean.TRUE.equals(body.recursive())));
    }

    /**
     * 改名 / 移动（切片 4）。
     * <p>
     * **服务端复制 + 删除源**，字节不出对象存储：旧实现是客户端
     * 「下载 + 上传 + 删除」，一个 2 GB 文件改名要先拉回本地再传上去，
     * 等几分钟、流量翻倍、中途失败留两份。S3 的 CopyObject 把这一步变成服务端操作。
     * <p>
     * **fileId 不变**——这是「身份与路径解耦」的落点：改名后分享链接、任务引用、
     * 知识索引仍指向同一个文件。旧实现走「上传新键 + 删旧键」，
     * 等于换了一个文件（新 fileId），引用全断。
     * <p>
     * 顺序刻意是「先占目录行、再复制、最后删源」：目录行是唯一性闸门，
     * 目标已存在时先拒绝，不会留下复制出来的垃圾；源最后删，失败也不丢数据。
     *
     * @param body 源路径、目标路径与空间
     * @return 目标路径
     */
    @PostMapping("/move")
    public R<MoveVo> move(@Validated @RequestBody MoveBo body) {
        Long userId = LoginHelper.getUserId();
        boolean shared = EsSpace.TYPE_SHARED.equals(body.space());
        String prefix = shared
            ? spaceService.checkSharedWritable(userId, 0L)
            : DriveKeys.userPrefix(userId);
        Long ownerId = ownerIdOf(body.space(), userId);
        String from = DriveKeys.requireUserPath(body.from());
        String to = DriveKeys.requireUserPath(body.to());
        if (from.equals(to)) {
            return R.ok(new MoveVo(to));
        }
        // 改名/移动 = 编辑动作（企业权限第三片）：已登记行按文档级角色拦（edit 起步；
        // 目录标记等未登记行不拦，沿用空间级写权限口径）
        if (shared) {
            fileRoleService.assertEditable(
                fileService.selectActiveByPath(body.space(), ownerId, from), userId);
        }
        // 行改 → 复制 → 删源，失败时补偿（顺序理由与补偿细节见 DriveMoveService）
        moveService.move(body.space(), ownerId, prefix, from, to);
        usageService.invalidate(prefix);
        return R.ok(new MoveVo(to));
    }

    /**
     * 新建文件夹（目录标记对象）。
     *
     * <p>对象存储没有目录实体，空目录靠「键以 / 结尾的 0 字节标记对象」占位；
     * 建完后网盘页（/objects?includeDirs=true）即可看到它，点进去能继续上传。
     * 重复创建同一路径时服务端覆盖同内容，幂等，不报「已存在」——
     * 与本地文件系统的行为对齐，避免用户为了点第二次「新建文件夹」先删一次。
     *
     * <p>刻意只建标记对象、不写 es_file 行：目录没有内容哈希、版本与上传者，
     * 补一行 file_size=0 的「文件」只会污染秒传判定与回收站语义（详见
     * {@link DriveStorage#createDirectory}）。目录的权威目录层留待后续切片。
     *
     * <p>共享空间与 move 同口径：先过可写校验再动手，无权限者连标记对象都建不了。
     *
     * @param body 目录的相对路径与空间
     * @return 创建成功后的相对路径（带尾斜杠，与列举出口的目录对象同形）
     */
    @PostMapping("/mkdir")
    public R<MkdirVo> mkdir(@Validated @RequestBody MkdirBo body) {
        // 保留旧API响应尾斜杠，内部与CFAPI共用持久目录和冲突校验，不再只建marker。
        FileVo directory = createDirectory(new DirectoryBo(body.path(), body.space())).getData();
        return R.ok(new MkdirVo(directory.path() + "/"));
    }

    /**
     * 设置文档可见部门。visibleDepts 必须显式提供，空数组表示清除部门限制、恢复继承。
     * 操作者校验：个人空间=owner、共享空间=可管理成员。
     */
    @PostMapping("/file-visibility")
    public R<String> fileVisibility(@Validated @RequestBody VisibilityBo body) {
        Long userId = LoginHelper.getUserId();
        String saved = fileService.setRegisteredVisibleDepts(body.space(),
            ownerIdOf(body.space(), userId), userId, body.path(), body.visibleDepts());
        return R.ok(saved);
    }

    /** 目录层的空间归属键：个人空间 = 用户本人，共享空间 = 0（全局单例）。 */
    private Long ownerIdOf(String space, Long userId) {
        return DriveSpaceSupport.ownerIdOf(space, userId);
    }

    /** 取可读空间的前缀。个人空间无需授权（自己的），共享空间要有成员行。 */
    private String readablePrefix(String space) {
        return DriveSpaceSupport.readablePrefix(spaceService, space, LoginHelper.getUserId());
    }

    /**
     * 路径类请求体（预签名下载 / 删除 / 打点共用）。
     *
     * @param path      空间内相对路径；目录以尾斜杠标识
     * @param space     personal / shared，空则按个人空间
     * @param fileId    稳定身份（优先于 path）
     * @param recursive 仅对目录生效：true 时连同子树一起删（子文件进回收站）
     */
    public record PathBo(
        String path,
        String space,
        Long fileId,
        Boolean recursive,
        Long expectedVersion,
        String operationId) {
        public PathBo(String path, String space, Long fileId, Boolean recursive) {
            this(path, space, fileId, recursive, null, null);
        }
    }
    /**
     * 改名 / 移动请求体。
     *
     * @param from  源相对路径
     * @param to    目标相对路径
     * @param space personal / shared，空则按个人空间
     */
    public record MoveBo(
        @NotBlank(message = "源路径不能为空") String from,
        @NotBlank(message = "目标路径不能为空") String to,
        String space) {
    }

    /**
     * 改名结果。
     *
     * @param path 移动后的相对路径
     */
    public record MoveVo(String path) {
    }

    /**
     * 新建文件夹请求体。
     *
     * @param path  目录的空间内相对路径（如 "photos/2024"；不含首尾斜杠）
     * @param space personal / shared，空则按个人空间
     */
    public record MkdirBo(
        @NotBlank(message = "目录路径不能为空") String path,
        String space) {
    }

    /**
     * 新建文件夹结果。
     *
     * @param path 创建成功后的相对路径，带尾斜杠——与列举出口返回的目录对象同形，
     *             客户端按同一套尾斜杠规则识别，不必为两种响应各写一份判断
     */
    public record MkdirVo(String path) {
    }


    /**
     * 上传签发请求体。
     *
     * @param path  空间内的相对路径
     * @param space personal / shared，空则按个人空间
     * @param size  申报的文件字节数，用于配额判定
     */
    public record PutBo(
        @NotBlank(message = "文件路径不能为空") String path,
        String space,
        Long size,
        List<Long> visibleDepts,
        /**
         * 调用方看到的版本号（可选，路线图切片 1 的 CAS）。
         *
         * <p>传了就做**乐观并发校验**：与服务端当前版本不一致时拒绝签发，
         * 让用户刷新后重试，而不是静默覆盖别人的修改。
         *
         * <p>不传 = 不做校验（旧调用方/新建场景），行为与本字段引入前一致——
         * 这是刻意的向后兼容：升级客户端与服务端不必同时上线。
         */
        Long expectedVersion,
        /**
         * 内容 MD5（十六进制小写，切片 6 的秒传判定键）。
         *
         * <p>客户端**整文件读算**后随请求上报。服务端同空间已有同哈希 active 行时
         * 直接服务端复制既有对象，客户端跳过字节上传（分片路径在 complete 判定）。
         * 不传 = 不判秒传，行为与本字段引入前一致。
         */
        String contentMd5) {
    }

    /**
     * 预签名结果。
     *
     * @param url     预签名 URL；秒传命中时为 null（客户端跳过 PUT）
     * @param path    对应的相对路径
     * @param deduped 秒传命中标记（切片 6）：true = 服务端已复制既有对象，无需上传
     */
    public record PresignVo(String url, String path, boolean deduped) {
    }

    /**
     * 带稳定身份的文件视图。
     *
     * @param path         空间内相对路径
     * @param size         字节数
     * @param lastModified 最后修改时间
     * @param fileId       目录层稳定文件 ID（存量对象惰性补账后亦有）
     * @param versionId    该文件的当前版本号；客户端下次写同一路径时应带回做 CAS
     * @param contentMd5   内容 MD5（切片 3 冲突判定 + 切片 6 秒传；未上报为 null）
     * @param createdAt    首次登记时间（es_file.create_time）；存量未登记对象为 null
     * @param uploadByName 上传者显示名（nickName 优先，退回 userName）；未知为 null
     */
    public record FileVo(String path, long size, Instant lastModified, Long fileId, Long versionId,
                         String contentMd5, Instant createdAt, String uploadByName, boolean directory,
                         String effectiveRole) {
        /** 个人盘与创建目录旧调用保持同构；共享角色由唯一列表装配点补齐。 */
        public FileVo(String path, long size, Instant lastModified, Long fileId, Long versionId,
                      String contentMd5, Instant createdAt, String uploadByName, boolean directory) {
            this(path, size, lastModified, fileId, versionId, contentMd5, createdAt, uploadByName, directory, null);
        }
    }

    /**
     * 增量列举结果。
     *
     * @param newestSpaceVersion 成功时客户端下次增量应带的已交付版本；有后续页时不等于空间最新版本
     * @param sinceVersion       本次请求带入的版本；null 表示这是全量重建
     * @param files              仅全量重建时非空：当前完整文件列表
     * @param changes            仅增量拉取时非空：sinceVersion 之后的变更
     * @param resetRequired      必须清空本地缓存及游标，重新全量同步；此时不交付文件或历史事件
     * @param hasMore            本次读取水位内仍有后续页，继续携带 newestSpaceVersion 拉取
     */
    public record ChangesVo(long newestSpaceVersion, Long sinceVersion,
                            List<FileVo> files, List<ChangeVo> changes, boolean resetRequired, boolean hasMore) {
    }

    /**
     * 单条文件变更。
     *
     * @param spaceVersion 该变更对应的空间版本
     * @param event        created / updated / deleted / restored / moved / purged
     * @param fileId       稳定文件 ID
     * @param path         事件后的当前路径；purged 为 null
     * @param oldPath      moved 的源路径；其他事件为 null
     */
    public record ChangeVo(long spaceVersion, String event, Long fileId,
                           String path, String oldPath, long size,
                           java.time.LocalDateTime lastModified, boolean directory) {
    }

    /**
     * 文档可见性请求体。
     */
    public record VisibilityBo(
        @NotBlank(message = "文件路径不能为空") String path,
        @NotBlank(message = "空间不能为空") String space,
        @NotNull(message = "可见部门列表不能为空，请明确提供部门列表或空数组") List<Long> visibleDepts) {
    }
}
