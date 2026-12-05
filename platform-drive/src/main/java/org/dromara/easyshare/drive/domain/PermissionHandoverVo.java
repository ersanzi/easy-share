package org.dromara.easyshare.drive.domain;

/** 离职准备只读摘要，不返回文件名、路径、签名 URL 或其他账号身份。 */
public record PermissionHandoverVo(String userId, String status, String deptId,
    PermissionResolutionVo permission, String adminScope, long assignedRoleCount,
    PermissionHandoverAssets assets, String assetCoverage, boolean transferSupported) {}
