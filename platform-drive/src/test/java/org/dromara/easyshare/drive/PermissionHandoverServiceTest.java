package org.dromara.easyshare.drive;

import org.dromara.common.core.exception.ServiceException;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.*;
import org.dromara.easyshare.drive.mapper.*;
import org.dromara.easyshare.drive.service.*;
import org.junit.jupiter.api.Test;
import java.util.List;
import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.Mockito.*;

class PermissionHandoverServiceTest {
    private final PermissionRoleService roles = mock(PermissionRoleService.class);
    private final FeaturePermissionService features = mock(FeaturePermissionService.class);
    private final EsPermissionHandoverMapper assets = mock(EsPermissionHandoverMapper.class);
    private final EsUserRoleMapper bindings = mock(EsUserRoleMapper.class);
    private final PermissionHandoverService service = new PermissionHandoverService(roles, features, assets, bindings);

    @Test void unauthorizedTargetDoesNotReadPermissionsOrAssets() {
        try (var login = mockStatic(LoginHelper.class)) {
            login.when(LoginHelper::getUserId).thenReturn(7L);
            when(roles.requireReviewTarget(7L, 8L)).thenThrow(new ServiceException("无权查看"));
            assertThrows(ServiceException.class, () -> service.summary(8L));
            verifyNoInteractions(features, assets, bindings);
        }
    }

    @Test void disabledEmployeeSummaryIsReadOnlyAndExplicitAboutCoverage() {
        try (var login = mockStatic(LoginHelper.class)) {
            login.when(LoginHelper::getUserId).thenReturn(7L);
            var target = new SysUserDept(); target.setUserId(8L); target.setStatus("1"); target.setDeptId(100L);
            when(roles.requireReviewTarget(7L, 8L)).thenReturn(target);
            when(features.preview(8L)).thenReturn(new PermissionResolutionVo(PermissionVo.none(8L), "inactive", null));
            when(assets.summarize(8L)).thenReturn(new PermissionHandoverAssets(2, 1, 123, 4, 1, 3));
            when(bindings.selectRoleIdsOfUser(8L)).thenReturn(List.of(9L));
            var summary = service.summary(8L);
            assertEquals("1", summary.status()); assertEquals("registered_metadata_only", summary.assetCoverage());
            assertFalse(summary.transferSupported()); assertEquals(1, summary.assignedRoleCount());
            assertEquals(2, summary.assets().personalActiveFiles());
            verify(features, never()).resolved(8L);
            verify(roles, times(2)).requireReviewTarget(7L, 8L);
        }
    }

    @Test void scopeRevokedDuringReadPreventsReturningSummary() {
        try (var login = mockStatic(LoginHelper.class)) {
            login.when(LoginHelper::getUserId).thenReturn(7L);
            when(roles.requireReviewTarget(7L, 8L)).thenReturn(new SysUserDept()).thenThrow(new ServiceException("范围已变"));
            assertThrows(ServiceException.class, () -> service.summary(8L));
            verifyNoInteractions(bindings);
        }
    }
}
