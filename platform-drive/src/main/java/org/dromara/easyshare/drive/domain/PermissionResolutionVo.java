package org.dromara.easyshare.drive.domain;

/** 生效值和来源一起返回，前端不得从缺行或角色名称推断权限。 */
public record PermissionResolutionVo(PermissionVo permissions, String permissionSource, Long baselineRevision) {
    public static PermissionResolutionVo ofRow(EsUserPermission row) {
        return new PermissionResolutionVo(PermissionVo.of(row),
            row.getPermissionSource() == null ? "explicit" : row.getPermissionSource(), row.getBaselineRevision());
    }
}
