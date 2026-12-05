package org.dromara.easyshare.drive.service;

import lombok.RequiredArgsConstructor;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.PermissionHandoverVo;
import org.dromara.easyshare.drive.mapper.EsPermissionHandoverMapper;
import org.dromara.easyshare.drive.mapper.EsUserRoleMapper;
import org.springframework.stereotype.Service;

@Service
@RequiredArgsConstructor
public class PermissionHandoverService {
    private final PermissionRoleService roles;
    private final FeaturePermissionService features;
    private final EsPermissionHandoverMapper assets;
    private final EsUserRoleMapper bindings;

    public PermissionHandoverVo summary(Long userId) {
        var target = roles.requireReviewTarget(LoginHelper.getUserId(), userId);
        var permission = features.preview(userId);
        var counts = assets.summarize(userId);
        // 返回前再复核组织范围，读取期间调岗/停用操作者不能带出摘要。
        roles.requireReviewTarget(LoginHelper.getUserId(), userId);
        return new PermissionHandoverVo(String.valueOf(userId), target.getStatus(),
            target.getDeptId() == null ? null : String.valueOf(target.getDeptId()), permission,
            roles.adminScopeOf(userId), bindings.selectRoleIdsOfUser(userId).size(), counts,
            "registered_metadata_only", false);
    }
}
