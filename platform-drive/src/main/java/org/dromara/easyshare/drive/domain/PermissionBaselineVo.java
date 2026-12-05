package org.dromara.easyshare.drive.domain;

/** 新账号的初始功能策略；版本只用于识别快照来源，不授予管理范围。 */
public record PermissionBaselineVo(long revision, boolean knowledge, boolean meeting,
    boolean drive, boolean shared, boolean plugin) {
    public PermissionVo permissions(Long userId) {
        return new PermissionVo(userId, knowledge, meeting, drive, shared, plugin);
    }
}
