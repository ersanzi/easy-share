package org.dromara.easyshare.drive.service;

import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.DriveStorage;

import java.time.LocalDateTime;
import java.time.format.DateTimeFormatter;
import java.util.regex.Pattern;

/**
 * 安装包与插件包发布链路的公共校验与对象存储辅助（供 {@link AppReleaseService} 与 {@link PluginService} 共用）。
 * <p>
 * 两套发布体系共享完全一致的版本号/单段文件名/SHA256 约束、对象键前缀拆分、
 * 时间格式与 O(1) HeadObject 发布核验，收口至此消除平行拷贝。
 */
final class ReleaseArtifactSupport {

    /** 版本号：数字段 + 可选预发布后缀，如 0.1.0、0.1.0-preview.1 */
    static final Pattern VERSION_PATTERN = Pattern.compile("^\\d+(\\.\\d+)*(-[0-9A-Za-z.\\-]+)?$");

    /** 文件名：单段、无路径分隔——拼对象键时不能逃出发布前缀 */
    static final Pattern FILENAME_PATTERN = Pattern.compile("^[A-Za-z0-9._-]{1,120}$");

    static final Pattern SHA256_PATTERN = Pattern.compile("^[0-9a-fA-F]{64}$");

    /** 对外时间格式（清单 publishedAt / 管理列表 createTime） */
    private static final DateTimeFormatter TIME_FORMAT = DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm:ss");

    private ReleaseArtifactSupport() {
    }

    static String requireMatch(Pattern pattern, String raw, String message) {
        String value = raw == null ? "" : raw.trim();
        if (!pattern.matcher(value).matches()) {
            throw new ServiceException(message);
        }
        return value;
    }

    static String requireVersion(String raw, String message) {
        return requireMatch(VERSION_PATTERN, raw, message);
    }

    static String requireFilename(String raw) {
        return requireMatch(FILENAME_PATTERN, raw, "文件名只允许字母数字与 . _ - 且不含路径");
    }

    static String requireSha256(String raw) {
        return requireMatch(SHA256_PATTERN, raw, "sha256 必须是 64 位十六进制").toLowerCase();
    }

    static long requirePositiveSize(Long sizeBytes) {
        if (sizeBytes == null || sizeBytes <= 0) {
            throw new ServiceException("文件大小必须为正数");
        }
        return sizeBytes;
    }

    /** 对象键 {prefix}/{filename} → 前缀 {prefix}/ */
    static String objectPrefix(String objectKey, String defaultPrefix) {
        if (objectKey == null) {
            return defaultPrefix;
        }
        int slash = objectKey.lastIndexOf('/');
        return slash >= 0 ? objectKey.substring(0, slash + 1) : defaultPrefix;
    }

    /** 发布前核验对象已直传且大小一致（走 O(1) HeadObject，避免列举整个前缀）。 */
    static void verifyUploadedObject(DriveStorage storage, String defaultPrefix,
                                     String objectKey, String filename, long expectedSizeBytes) {
        DriveStorage.ObjectMetadata uploaded = storage.metadataAt(objectPrefix(objectKey, defaultPrefix), filename);
        if (uploaded == null) {
            throw new ServiceException("对象存储中找不到 " + objectKey + "，请先完成直传再发布");
        }
        if (uploaded.size() != expectedSizeBytes) {
            throw new ServiceException(String.format(
                "对象大小与清单不一致：登记 %d 字节，实际上传 %d 字节", expectedSizeBytes, uploaded.size()));
        }
    }

    static String presignPublishedDownload(DriveStorage storage, String defaultPrefix,
                                           String status, String publishedStatus,
                                           String objectKey, String filename) {
        if (!publishedStatus.equals(status)) {
            throw new ServiceException("该资产未发布");
        }
        return storage.presignGetAt(objectPrefix(objectKey, defaultPrefix), filename);
    }

    static String formatTime(LocalDateTime time) {
        return time == null ? null : TIME_FORMAT.format(time);
    }
}
