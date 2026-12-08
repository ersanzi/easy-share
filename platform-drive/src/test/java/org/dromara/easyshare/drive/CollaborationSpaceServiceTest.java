package org.dromara.easyshare.drive;

import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.domain.*;
import org.dromara.easyshare.drive.mapper.*;
import org.dromara.easyshare.drive.service.*;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.*;
import static org.mockito.Mockito.*;

class CollaborationSpaceServiceTest {
    private final EsSpaceMapper spaces = mock(EsSpaceMapper.class);
    private final EsSpaceMemberMapper members = mock(EsSpaceMemberMapper.class);
    private final SpaceUsageService usage = mock(SpaceUsageService.class);
    private final CapacityService capacity = mock(CapacityService.class);
    private final FeaturePermissionService features = mock(FeaturePermissionService.class);
    private final PermissionSubjectService subjects = mock(PermissionSubjectService.class);
    private final PermissionWriteService writes = mock(PermissionWriteService.class);
    private final SpaceService service = new SpaceService(spaces, members, usage, capacity,
        mock(SysUserDeptMapper.class), mock(SysDeptRowMapper.class), features, subjects, writes);
    private EsSpace space;
    private SysUserDept user;

    @BeforeEach void setup() {
        space = new EsSpace(); space.setSpaceId(1001L); space.setSpaceType("department");
        space.setDeptId(10L); space.setOwnerId(1L); space.setStatus("0"); space.setQuotaBytes(-1L);
        user = new SysUserDept(); user.setUserId(22L); user.setDeptId(10L);
        when(spaces.selectById(1001L)).thenReturn(space);
        when(subjects.activeUser(22L)).thenReturn(user);
        when(subjects.requireActiveUser(22L)).thenReturn(user);
        when(subjects.activeDept(10L)).thenReturn(true);
        when(features.sharedFeatureEnabled(22L)).thenReturn(true);
        when(capacity.poolBytes()).thenReturn(-1L);
    }

    @Test void departmentMembersMaintainDocumentsAndLoseAccessAfterTransfer() {
        assertEquals("write", service.collaborationPermission(space, 22L));
        assertEquals("spaces/1001/", service.checkWritableSelector(22L, "1001", 12));
        user.setDeptId(20L);
        assertNull(service.collaborationPermission(space, 22L));
        assertThrows(ServiceException.class, () -> service.checkReadableSelector(22L, "1001"));
        assertThrows(ServiceException.class, () -> service.requireFileScopeUpload(22L, "shared", 1001L));
    }

    @Test void departmentDisabledAndFeatureDisabledBothCloseAccess() {
        when(subjects.activeDept(10L)).thenReturn(false);
        assertNull(service.collaborationPermission(space, 22L));
        when(subjects.activeDept(10L)).thenReturn(true);
        when(features.sharedFeatureEnabled(22L)).thenReturn(false);
        assertThrows(ServiceException.class, () -> service.checkWritableSelector(22L, "1001", 0));
    }

    @Test void teamReadMemberCannotWriteAndUnknownSpaceDoesNotSelectPersonal() {
        space.setSpaceType("team"); space.setDeptId(null);
        EsSpaceMember read = new EsSpaceMember(); read.setPermission("read");
        when(members.selectOne(any())).thenReturn(read);
        assertEquals("read", service.collaborationPermission(space, 22L));
        assertThrows(ServiceException.class, () -> service.checkWritableSelector(22L, "1001", 0));
        assertThrows(ServiceException.class, () -> service.checkReadableSelector(22L, "1002"));
    }

    @Test void projectOwnerCannotAssignQuotaWithoutSuperAdminAuthority() {
        space.setSpaceType("team"); space.setDeptId(null); space.setOwnerId(22L);
        doThrow(new ServiceException("只有超级管理员")).when(writes).requireSuperAdmin();
        assertThrows(ServiceException.class, () -> service.updateCollaboration(1001L, 22L, "项目资料", "", -1L, null));
        verify(spaces, never()).updateById(any(EsSpace.class));
    }

    @Test void ordinaryWriterCannotInviteOrPromoteAnotherMember() {
        assertThrows(ServiceException.class, () -> service.grantCollaboration(1001L, 22L, "user", 23L, "manage"));
        verify(members, never()).insert(any(EsSpaceMember.class));
    }
}
