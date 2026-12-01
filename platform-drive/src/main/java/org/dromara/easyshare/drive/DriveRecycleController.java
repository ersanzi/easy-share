package org.dromara.easyshare.drive;

import cn.dev33.satoken.annotation.SaCheckLogin;
import jakarta.validation.constraints.NotNull;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.domain.R;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.EsSpace;
import org.dromara.easyshare.drive.service.DriveRecycleService;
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

/**
 * 网盘回收站接口（/easyshare/drive/recycle*）。
 * <p>
 * 从原巨型 {@link DriveController} 拆出，保持全部路由、权限与 JSON 契约不变。
 */
@Validated
@SaCheckLogin
@RestController
@RequiredArgsConstructor
@RequestMapping("/easyshare/drive")
public class DriveRecycleController {

    private final SpaceService spaceService;
    private final DriveRecycleService recycleService;

    /** 查询回收站删除批次状态（用于客户端超时后核对幂等结果）。 */
    @GetMapping("/recycle/operation")
    public R<DriveRecycleService.Result> recycleOperation(
        @RequestParam String operationId,
        @RequestParam(defaultValue = EsSpace.TYPE_PERSONAL) String space) {
        Long userId = LoginHelper.getUserId();
        String normalizedSpace = DriveSpaceSupport.normalizeSpace(space);
        DriveSpaceSupport.readablePrefix(spaceService, normalizedSpace, userId);
        return R.ok(recycleService.operation(
            normalizedSpace, DriveSpaceSupport.ownerIdOf(normalizedSpace, userId), userId, operationId));
    }

    /** 回收站列表（仅展示删除根，旧非批次数据逐条展示）。 */
    @GetMapping("/recycle")
    public R<List<RecycleVo>> recycle(@RequestParam(defaultValue = EsSpace.TYPE_PERSONAL) String space) {
        Long userId = LoginHelper.getUserId();
        String normalizedSpace = DriveSpaceSupport.normalizeSpace(space);
        DriveSpaceSupport.readablePrefix(spaceService, normalizedSpace, userId);
        Long ownerId = DriveSpaceSupport.ownerIdOf(normalizedSpace, userId);
        return R.ok(recycleService.list(normalizedSpace, ownerId).stream()
            .map(row -> new RecycleVo(
                row.getFileId(),
                row.getFilePath(),
                row.getOriginPath(),
                row.getFileSize(),
                row.getVersionId(),
                DriveSpaceSupport.toInstant(row.getDeletedAt()),
                row.directoryEntry(),
                row.getRecycleBatchId(),
                row.getRecycleSnapshotState()))
            .toList());
    }

    /** 还原：按 origin_path 复位为 active。原位置有同名 active 文件时报冲突。 */
    @PostMapping("/recycle/restore")
    public R<DriveRecycleService.Result> recycleRestore(@Validated @RequestBody RecycleBo body) {
        Long userId = LoginHelper.getUserId();
        String space = DriveSpaceSupport.normalizeSpace(body.space());
        DriveSpaceSupport.readablePrefix(spaceService, space, userId);
        if (EsSpace.TYPE_SHARED.equals(space)) {
            spaceService.checkSharedWritable(userId, 0L);
        }
        return R.ok(recycleService.restore(space, DriveSpaceSupport.ownerIdOf(space, userId), userId, body.fileId()));
    }

    /** 彻底删除：目录行摘除 + RustFS 对象删除（不可还原）。 */
    @PostMapping("/recycle/purge")
    public R<DriveRecycleService.Result> recyclePurge(@Validated @RequestBody RecycleBo body) {
        Long userId = LoginHelper.getUserId();
        String space = DriveSpaceSupport.normalizeSpace(body.space());
        DriveSpaceSupport.readablePrefix(spaceService, space, userId);
        if (EsSpace.TYPE_SHARED.equals(space)) {
            spaceService.checkSharedWritable(userId, 0L);
        }
        return R.ok(recycleService.purge(space, DriveSpaceSupport.ownerIdOf(space, userId), userId, body.fileId()));
    }

    public record RecycleBo(
        @NotNull(message = "文件ID不能为空") Long fileId,
        String space) {
    }

    public record RecycleVo(Long fileId, String path, String originPath,
                            Long size, Long versionId, Instant deletedAt,
                            boolean directory, String batchId, String snapshotState) {
    }
}
