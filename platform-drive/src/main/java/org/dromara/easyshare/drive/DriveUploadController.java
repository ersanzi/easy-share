package org.dromara.easyshare.drive;

import cn.dev33.satoken.annotation.SaCheckLogin;
import jakarta.validation.Valid;
import jakarta.validation.constraints.Max;
import jakarta.validation.constraints.Min;
import jakarta.validation.constraints.NotBlank;
import jakarta.validation.constraints.NotEmpty;
import jakarta.validation.constraints.NotNull;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.domain.R;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.EsSpace;
import org.dromara.easyshare.drive.domain.EsUploadSession;
import org.dromara.easyshare.drive.service.DriveFileService;
import org.dromara.easyshare.drive.service.DriveUploadService;
import org.dromara.easyshare.drive.service.FileRoleService;
import org.springframework.validation.annotation.Validated;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RestController;

import java.util.List;

/**
 * 网盘分片断点续传接口（/easyshare/drive/upload-session/*）。
 * <p>
 * 从原巨型 {@link DriveController} 拆出，保持全部路由、校验与 JSON 契约不变。
 */
@Validated
@SaCheckLogin
@RestController
@RequiredArgsConstructor
@RequestMapping("/easyshare/drive")
public class DriveUploadController {

    private final DriveFileService fileService;
    private final FileRoleService fileRoleService;
    private final DriveUploadService uploadService;

    /** 创建上传会话：配额校验 → 清理同路径遗留会话 → 建 S3 Multipart → 落行。 */
    @PostMapping("/upload-session/create")
    public R<SessionVo> uploadCreate(@Validated @RequestBody DriveController.PutBo body) {
        Long userId = LoginHelper.getUserId();
        long size = body.size() == null ? 0L : body.size();
        String space = DriveSpaceSupport.normalizeSpace(body.space());
        Long ownerId = DriveSpaceSupport.ownerIdOf(space, userId);
        if (EsSpace.TYPE_SHARED.equals(space)) {
            fileRoleService.assertEditable(
                fileService.selectActiveByPath(space, ownerId,
                    DriveKeys.normalizeRelative(body.path())), userId);
        }
        EsUploadSession session = uploadService.create(space,
            ownerId, userId, body.path(), size, body.expectedVersion(),
            body.contentMd5());
        return R.ok(new SessionVo(session.getSessionId(), session.getUploadId(),
            session.getPartSize()));
    }

    /** 签发单分片上传 URL（会话归属强校验）。 */
    @PostMapping("/upload-session/part")
    public R<DriveController.PresignVo> uploadPart(@Validated @RequestBody PartBo body) {
        Long userId = LoginHelper.getUserId();
        String url = uploadService.presignPart(userId, body.sessionId(), body.partNumber());
        return R.ok(new DriveController.PresignVo(url, null, false));
    }

    /** 完成上传（幂等）：重复 Complete 直接返回成功与 fileId。 */
    @PostMapping("/upload-session/complete")
    public R<CompleteVo> uploadComplete(@Validated @RequestBody CompleteBo body) {
        Long userId = LoginHelper.getUserId();
        Long fileId = uploadService.complete(userId, body.sessionId(),
            body.parts().stream()
                .map(part -> new DriveStorage.UploadPart(part.partNumber(), part.etag()))
                .toList());
        return R.ok(new CompleteVo(fileId));
    }

    /** 放弃会话并清理 S3 端已传分片。 */
    @PostMapping("/upload-session/abort")
    public R<Void> uploadAbort(@Validated @RequestBody SessionBo body) {
        Long userId = LoginHelper.getUserId();
        uploadService.abort(userId, body.sessionId());
        return R.ok();
    }

    public record SessionVo(Long sessionId, String uploadId, Long partSize) {
    }

    public record PartBo(
        @NotNull(message = "会话ID不能为空") Long sessionId,
        @NotNull(message = "分片号不能为空") @Min(value = 1, message = "分片号最小为 1") @Max(value = 10000, message = "分片号最大为 10000") Integer partNumber) {
    }

    public record CompleteBo(
        @NotNull(message = "会话ID不能为空") Long sessionId,
        @NotEmpty(message = "分片清单不能为空") @Valid List<PartEtag> parts) {

        public record PartEtag(
            @NotNull Integer partNumber,
            @NotBlank String etag) {
        }
    }

    public record CompleteVo(Long fileId) {
    }

    public record SessionBo(
        @NotNull(message = "会话ID不能为空") Long sessionId) {
    }
}
