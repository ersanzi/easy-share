package org.dromara.easyshare.drive;

import org.dromara.easyshare.drive.domain.EsFile;
import org.dromara.easyshare.drive.domain.EsSpace;
import org.dromara.easyshare.drive.service.SpaceService;

import java.time.Instant;
import java.time.LocalDateTime;
import java.time.ZoneId;

/**
 * 网盘控制器共用的空间归一、归属键与前缀解析辅助（包内私有）。
 */
final class DriveSpaceSupport {

    private DriveSpaceSupport() {
    }

    static String normalizeSpace(String space) {
        return space == null || space.isBlank() ? EsSpace.TYPE_PERSONAL : space;
    }

    static Long ownerIdOf(String space, Long userId) {
        return EsSpace.TYPE_SHARED.equals(space) ? EsFile.SHARED_OWNER : userId;
    }

    static String readablePrefix(SpaceService spaceService, String space, Long userId) {
        return EsSpace.TYPE_SHARED.equals(space)
            ? spaceService.checkSharedReadable(userId)
            : DriveKeys.userPrefix(userId);
    }

    static String writablePrefix(SpaceService spaceService, String space, Long userId) {
        return EsSpace.TYPE_SHARED.equals(space)
            ? spaceService.checkSharedWritable(userId, 0L)
            : spaceService.checkPersonalWritable(userId, 0L);
    }

    static Instant toInstant(LocalDateTime time) {
        return time == null ? null : time.atZone(ZoneId.systemDefault()).toInstant();
    }
}
