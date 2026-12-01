package org.dromara.easyshare.drive.service;

import org.dromara.common.core.exception.ServiceException;

/**
 * EasyShare 标识与逗号分隔部门列表的统一解析工具。
 * <p>
 * 收口原本散落在 {@code SpaceController}、{@code KnowledgeAclService}、
 * {@code DriveFileService}、{@code FileRoleService} 的重复正整数雪花 ID 与
 * 部门 CSV 解析逻辑，同时消除 {@code FileRoleService -> DriveFileService} 静态循环依赖。
 */
public final class DriveIds {

    private DriveIds() {
    }

    /**
     * 解析前端传入的纯数字非负雪花 ID 字符串（拒绝负数/空白/非数字）。
     */
    public static Long parseNumericId(String raw, String emptyMessage, String invalidMessage) {
        if (raw == null || raw.isBlank()) {
            throw new ServiceException(emptyMessage);
        }
        for (int i = 0; i < raw.length(); i++) {
            char c = raw.charAt(i);
            if (c < '0' || c > '9') {
                throw new ServiceException(invalidMessage);
            }
        }
        try {
            return Long.parseLong(raw);
        } catch (NumberFormatException ex) {
            throw new ServiceException(invalidMessage);
        }
    }

    /**
     * 解析严格为正的雪花 ID（首位 1-9，最多 19 位）。
     */
    public static Long parsePositiveId(String raw, String invalidMessage) {
        try {
            if (raw == null || !raw.matches("[1-9][0-9]{0,18}")) {
                throw new NumberFormatException();
            }
            return Long.parseLong(raw);
        } catch (NumberFormatException ex) {
            throw new ServiceException(invalidMessage);
        }
    }

    /**
     * 判断逗号分隔的部门 ID 列表中是否精确包含指定 {@code deptId}。
     */
    public static boolean deptListContains(String csv, long deptId) {
        if (csv == null || csv.isBlank()) {
            return false;
        }
        String target = Long.toString(deptId);
        int start = 0;
        int len = csv.length();
        while (start <= len) {
            int comma = csv.indexOf(',', start);
            int end = comma < 0 ? len : comma;
            if (end - start == target.length() && csv.regionMatches(start, target, 0, target.length())) {
                return true;
            }
            if (comma < 0) {
                break;
            }
            start = comma + 1;
        }
        return false;
    }
}
