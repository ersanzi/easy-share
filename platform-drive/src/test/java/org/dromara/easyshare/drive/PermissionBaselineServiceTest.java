package org.dromara.easyshare.drive;

import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.domain.*;
import org.dromara.easyshare.drive.mapper.*;
import org.dromara.easyshare.drive.service.*;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import java.util.List;
import java.util.concurrent.atomic.AtomicReference;
import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.Mockito.*;
import static org.mockito.ArgumentMatchers.*;

class PermissionBaselineServiceTest {
    private final EsPermissionBaselineMapper policies = mock(EsPermissionBaselineMapper.class);
    private final EsUserPermissionMapper rows = mock(EsUserPermissionMapper.class);
    private final EsUserRoleMapper roles = mock(EsUserRoleMapper.class);
    private final PermissionSubjectService subjects = PermissionTestFixtures.directory(mock(SysUserDeptMapper.class), mock(SysDeptRowMapper.class));
    private final PermissionWriteService writes = mock(PermissionWriteService.class);
    private final PermissionBaselineService baseline = new PermissionBaselineService(policies, rows, subjects, writes);
    private final FeaturePermissionService features = new FeaturePermissionService(rows, roles, subjects, writes, baseline);
    private final AtomicReference<EsUserPermission> stored = new AtomicReference<>();

    @BeforeEach void setup() {
        when(policies.selectPolicy()).thenReturn(new PermissionBaselineVo(1, false, false, false, false, false));
        when(rows.selectById(8L)).thenAnswer(call -> stored.get());
        when(rows.insert(any(EsUserPermission.class))).thenAnswer(call -> { stored.set(call.getArgument(0)); return 1; });
    }

    @Test void firstPermissionReadFixesSafeBaselineAndAuditsOnlyOnce() {
        var first = features.resolved(8L);
        assertEquals(PermissionVo.none(8L), first.permissions());
        assertEquals("initial_baseline", first.permissionSource());
        assertEquals(1L, first.baselineRevision());
        assertEquals(first, features.resolved(8L));
        verify(rows, times(1)).insert(any(EsUserPermission.class));
        verify(writes, times(1)).audit(eq("baseline.initialize"), eq(8L), isNull(), any());
        var order = inOrder(writes, rows);
        order.verify(writes).begin(8L);
        order.verify(rows).insert(any(EsUserPermission.class));
        order.verify(writes).audit(eq("baseline.initialize"), eq(8L), isNull(), any());
    }

    @Test void administratorPreviewDoesNotFixEmployeesInitialPolicy() {
        assertEquals("baseline_pending", features.preview(8L).permissionSource());
        verifyNoInteractions(writes);
        verify(rows, never()).insert(any(EsUserPermission.class));
        when(policies.selectPolicy()).thenReturn(new PermissionBaselineVo(2, true, false, true, false, false));
        assertTrue(features.resolved(8L).permissions().knowledge());
        assertEquals(2L, stored.get().getBaselineRevision());
    }

    @Test void changingPolicyDoesNotRewriteExistingInitialOrExplicitGrants() {
        features.resolved(8L);
        when(policies.selectPolicy()).thenReturn(new PermissionBaselineVo(2, true, true, true, true, true));
        assertEquals(PermissionVo.none(8L), features.of(8L));
        features.save(8L, true, false, true, false, false);
        assertEquals("explicit", features.resolved(8L).permissionSource());
        assertNull(stored.get().getBaselineRevision());
        assertTrue(features.of(8L).knowledge());
        verify(policies, times(1)).selectPolicy();
    }

    @Test void initializationRechecksExistingRowInsideWriteLock() {
        EsUserPermission explicit = new EsUserPermission(); explicit.setUserId(8L); explicit.setDrive(true);
        explicit.setPermissionSource("explicit"); stored.set(explicit);
        assertSame(explicit, baseline.initialize(8L));
        verify(rows, never()).insert(any(EsUserPermission.class));
        verify(policies, never()).selectPolicy();
        verify(writes, never()).audit(anyString(), any(), any(), any());
    }

    @Test void missingPolicyNeverRestoresAllFeatures() {
        when(policies.selectPolicy()).thenReturn(null);
        assertThrows(ServiceException.class, () -> features.of(8L));
        verify(rows, never()).insert(any(EsUserPermission.class));
    }

    @Test void sharedWithoutDriveAndInvalidRevisionAreRejectedBeforeLock() {
        assertThrows(ServiceException.class, () -> baseline.save(new PermissionBaselineVo(1, false, false, false, true, false)));
        assertThrows(ServiceException.class, () -> baseline.save(new PermissionBaselineVo(0, false, false, false, false, false)));
        assertThrows(ServiceException.class, () -> baseline.save(null));
        verifyNoInteractions(writes);
        verify(policies, never()).updatePolicy(any());
    }

    @Test void nonSuperAdminCannotChangePolicy() {
        doThrow(new ServiceException("无权修改")).when(writes).requireSuperAdmin();
        assertThrows(ServiceException.class, () -> baseline.save(new PermissionBaselineVo(1, true, false, false, false, false)));
        verifyNoInteractions(policies);
    }

    @Test void oldRevisionDoesNotOverwriteOrAudit() {
        assertThrows(ServiceException.class, () -> baseline.save(new PermissionBaselineVo(9, true, false, false, false, false)));
        verify(policies, never()).updatePolicy(any());
        verify(writes, never()).audit(anyString(), any(), any(), any());
    }

    @Test void successfulPolicyChangeAuditsVersionAndPermissions() {
        var policy = new PermissionBaselineVo(1, true, false, true, false, false);
        when(policies.updatePolicy(policy)).thenReturn(1);
        var result = baseline.save(policy);
        assertEquals(2L, result.revision());
        verify(writes).audit(eq("baseline.save"), eq(1L), any(PermissionBaselineVo.class), eq(result));
    }

    @Test void orphanRoleBindingDoesNotInitializeBaseline() {
        when(roles.selectRoleIdsOfUser(8L)).thenReturn(List.of(999L));
        assertEquals("invalid_binding", features.resolved(8L).permissionSource());
        verifyNoInteractions(policies, writes);
    }

    @Test void rolesRemainAuthoritativeWithoutTouchingPolicy() {
        var role = new EsPermissionRole(); role.setRoleId(9L); role.setDrive(true);
        when(roles.selectRoleIdsOfUser(8L)).thenReturn(List.of(9L));
        when(roles.selectRolesOfUser(8L)).thenReturn(List.of(role));
        assertEquals("role", features.resolved(8L).permissionSource());
        assertTrue(features.of(8L).drive());
        verifyNoInteractions(policies, writes);
    }

    @Test void omittedPolicyFieldsAreNotCoercedToFalse() {
        try (var factory = jakarta.validation.Validation.buildDefaultValidatorFactory()) {
            var validator = factory.getValidator();
            var body = new PermissionGovernanceController.BaselineBo(1L, null, false, false, false, false);
            assertFalse(validator.validate(body).isEmpty());
            assertTrue(validator.validate(new PermissionGovernanceController.BaselineBo(1L, false, false, false, false, false)).isEmpty());
        }
    }
}
