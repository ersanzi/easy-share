package org.dromara.easyshare.drive;

import cn.dev33.satoken.annotation.SaCheckLogin;
import jakarta.servlet.http.HttpServletRequest;
import jakarta.validation.constraints.NotBlank;
import jakarta.validation.constraints.NotNull;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.domain.R;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.EsFileVersion;
import org.dromara.easyshare.drive.domain.EsShare;
import org.dromara.easyshare.drive.domain.EsSpace;
import org.dromara.easyshare.drive.service.DriveFileService;
import org.dromara.easyshare.drive.service.FileMarkService;
import org.dromara.easyshare.drive.service.FileRoleService;
import org.dromara.easyshare.drive.service.FileVersionService;
import org.dromara.easyshare.drive.service.ShareService;
import org.dromara.easyshare.drive.service.SpaceService;
import org.springframework.validation.annotation.Validated;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;

import java.time.Instant;
import java.util.List;
import java.util.Set;

/**
 * 网盘协作与历史能力接口：星标、最近访问、分享外链与历史版本回滚。
 * <p>
 * 从原巨型 {@link DriveController} 拆出，保持全部路由、权限与 JSON 契约不变。
 */
@Validated
@SaCheckLogin
@RestController
@RequiredArgsConstructor
@RequestMapping("/easyshare/drive")
public class DriveCollabController {

    private final SpaceService spaceService;
    private final DriveFileService fileService;
    private final FileRoleService fileRoleService;
    private final FileMarkService markService;
    private final ShareService shareService;
    private final FileVersionService versionService;

    /** 当前空间下该用户的星标路径集合。 */
    @GetMapping("/stars")
    public R<Set<String>> stars(@RequestParam(defaultValue = EsSpace.TYPE_PERSONAL) String space) {
        Long userId = LoginHelper.getUserId();
        String normalizedSpace = DriveSpaceSupport.normalizeSpace(space);
        DriveSpaceSupport.readablePrefix(spaceService, normalizedSpace, userId);
        return R.ok(markService.starredPaths(userId, normalizedSpace));
    }

    /** 设置或取消星标。 */
    @PostMapping("/star")
    public R<Boolean> star(@Validated @RequestBody StarBo body) {
        Long userId = LoginHelper.getUserId();
        String space = DriveSpaceSupport.normalizeSpace(body.space());
        DriveSpaceSupport.readablePrefix(spaceService, space, userId);
        return R.ok(markService.setStar(userId, space, body.path(), body.starred()));
    }

    /** 记录一次最近访问（打开 / 预览 / 下载时由客户端上报）。 */
    @PostMapping("/touch")
    public R<Void> touch(@Validated @RequestBody DriveController.PathBo body) {
        if (body.path() == null || body.path().isBlank()) {
            return R.ok();
        }
        Long userId = LoginHelper.getUserId();
        String space = DriveSpaceSupport.normalizeSpace(body.space());
        DriveSpaceSupport.readablePrefix(spaceService, space, userId);
        markService.touch(userId, space, body.path());
        return R.ok();
    }

    /** 最近访问路径（按时间倒序）。 */
    @GetMapping("/recents")
    public R<List<String>> recents(
        @RequestParam(defaultValue = EsSpace.TYPE_PERSONAL) String space,
        @RequestParam(defaultValue = "30") int limit) {
        Long userId = LoginHelper.getUserId();
        String normalizedSpace = DriveSpaceSupport.normalizeSpace(space);
        DriveSpaceSupport.readablePrefix(spaceService, normalizedSpace, userId);
        return R.ok(markService.recentPaths(userId, normalizedSpace, limit));
    }

    /** 创建分享链接（共享空间要求文档级 edit 以上角色）。 */
    @PostMapping("/share")
    public R<ShareVo> share(@Validated @RequestBody ShareBo body, HttpServletRequest request) {
        Long userId = LoginHelper.getUserId();
        String space = DriveSpaceSupport.normalizeSpace(body.space());
        String normalizedPath = DriveKeys.normalizeRelative(body.path());
        DriveSpaceSupport.readablePrefix(spaceService, space, userId);
        if (EsSpace.TYPE_SHARED.equals(space)) {
            fileRoleService.assertEditable(
                fileService.selectActiveByPath(space, DriveSpaceSupport.ownerIdOf(space, userId), normalizedPath), userId);
        }
        EsShare share = shareService.create(userId, space, normalizedPath, body.expiresHours());
        return R.ok(toShareVo(share, request));
    }

    /** 我创建的分享（按时间倒序）。 */
    @GetMapping("/shares")
    public R<List<ShareVo>> shares(HttpServletRequest request) {
        return R.ok(shareService.listMine(LoginHelper.getUserId()).stream()
            .map(share -> toShareVo(share, request))
            .toList());
    }

    /** 撤销分享。撤销立即生效，不等自然过期。 */
    @PostMapping("/share/revoke")
    public R<Boolean> revokeShare(@Validated @RequestBody ShareRevokeBo body) {
        return R.ok(shareService.revoke(LoginHelper.getUserId(), body.shareId()));
    }

    /** 某文件的历史版本（版本号倒序；共享空间要求文档级 read 以上权限）。 */
    @GetMapping("/versions")
    public R<List<VersionVo>> versions(
        @RequestParam String path,
        @RequestParam(defaultValue = EsSpace.TYPE_PERSONAL) String space) {
        Long userId = LoginHelper.getUserId();
        String normalizedSpace = DriveSpaceSupport.normalizeSpace(space);
        Long ownerId = DriveSpaceSupport.ownerIdOf(normalizedSpace, userId);
        String normalizedPath = DriveKeys.normalizeRelative(path);
        DriveSpaceSupport.readablePrefix(spaceService, normalizedSpace, userId);
        if (EsSpace.TYPE_SHARED.equals(normalizedSpace)) {
            fileRoleService.assertReadable(
                fileService.selectActiveByPath(normalizedSpace, ownerId, normalizedPath), userId);
        }
        return R.ok(versionService.list(normalizedSpace, ownerId, normalizedPath).stream()
            .map(VersionVo::of)
            .toList());
    }

    /** 回滚到指定版本（改写文件内容：个人空间需可写、共享空间需空间可写且文档 edit 以上角色）。 */
    @PostMapping("/version/restore")
    public R<Void> restoreVersion(@Validated @RequestBody VersionRestoreBo body) {
        Long userId = LoginHelper.getUserId();
        String space = DriveSpaceSupport.normalizeSpace(body.space());
        Long ownerId = DriveSpaceSupport.ownerIdOf(space, userId);
        String normalizedPath = DriveKeys.normalizeRelative(body.path());
        String prefix = DriveSpaceSupport.writablePrefix(spaceService, space, userId);
        if (EsSpace.TYPE_SHARED.equals(space)) {
            fileRoleService.assertEditable(
                fileService.selectActiveByPath(space, ownerId, normalizedPath), userId);
        }
        versionService.restore(userId, space, ownerId, prefix, normalizedPath, body.versionId());
        return R.ok();
    }

    private static ShareVo toShareVo(EsShare share, HttpServletRequest request) {
        return new ShareVo(
            share.getShareId(),
            share.getToken(),
            shareBaseUrl(request) + "/easyshare/s/" + share.getToken(),
            share.getFileName(),
            share.getFileSize() == null ? 0L : share.getFileSize(),
            DriveSpaceSupport.toInstant(share.getExpiresAt()),
            Boolean.TRUE.equals(share.getRevoked()),
            share.getVisitCount() == null ? 0 : share.getVisitCount(),
            DriveSpaceSupport.toInstant(share.getCreatedAt()));
    }

    private static String shareBaseUrl(HttpServletRequest request) {
        String scheme = request.getScheme();
        int port = request.getServerPort();
        boolean defaultPort = ("http".equals(scheme) && port == 80)
            || ("https".equals(scheme) && port == 443);
        return scheme + "://" + request.getServerName() + (defaultPort ? "" : ":" + port);
    }

    public record StarBo(
        @NotBlank String path,
        boolean starred,
        String space) {
    }

    public record ShareBo(
        @NotBlank String path,
        Integer expiresHours,
        String space) {
    }

    public record ShareRevokeBo(
        @NotNull Long shareId) {
    }

    public record ShareVo(Long shareId, String token, String url, String fileName, long fileSize,
                          Instant expiresAt, boolean revoked, int visitCount, Instant createdAt) {
    }

    public record VersionRestoreBo(
        @NotBlank String path,
        @NotNull Long versionId,
        String space) {
    }

    public record VersionVo(Long versionId, long fileSize, String contentMd5,
                            Instant createdAt, Long createdBy) {
        static VersionVo of(EsFileVersion version) {
            return new VersionVo(
                version.getVersionId(),
                version.getFileSize() == null ? 0L : version.getFileSize(),
                version.getContentMd5(),
                DriveSpaceSupport.toInstant(version.getCreatedAt()),
                version.getCreatedBy());
        }
    }
}
