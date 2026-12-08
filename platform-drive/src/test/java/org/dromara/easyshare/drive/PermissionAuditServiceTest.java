package org.dromara.easyshare.drive;

import org.dromara.common.core.exception.ServiceException;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.*;
import org.dromara.easyshare.drive.mapper.EsPermissionAuditMapper;
import org.dromara.easyshare.drive.service.*;
import org.junit.jupiter.api.*;
import org.mockito.ArgumentCaptor;
import org.mockito.MockedStatic;
import tools.jackson.databind.json.JsonMapper;
import java.util.List;
import java.util.Set;
import java.time.LocalDateTime;
import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.Mockito.*;
import static org.mockito.ArgumentMatchers.*;

class PermissionAuditServiceTest {
    private final EsPermissionAuditMapper mapper = mock(EsPermissionAuditMapper.class);
    private final PermissionRoleService roles = mock(PermissionRoleService.class);
    private final JsonMapper json = JsonMapper.builder().build();
    private final PermissionAuditService service = new PermissionAuditService(mapper, roles, json);
    private MockedStatic<LoginHelper> login;

    @BeforeEach void setup() {
        login = mockStatic(LoginHelper.class);
        login.when(LoginHelper::getUserId).thenReturn(7L);
        when(roles.reviewRange(7L)).thenReturn(new PermissionRoleService.MemberRange(false, Set.of(100L)));
    }
    @AfterEach void close() { login.close(); }

    @Test void noManagementScopeNeverQueriesAuditStorage() {
        when(roles.reviewRange(7L)).thenThrow(new ServiceException("无管理权"));
        assertThrows(ServiceException.class, () -> service.page(new PermissionAuditQuery()));
        verifyNoInteractions(mapper);
    }

    @Test void outsideTargetIsRejectedBeforePaginationAndExport() {
        var q = new PermissionAuditQuery(); q.setTargetUserId(9L);
        when(roles.requireReviewTarget(7L, 9L)).thenThrow(new ServiceException("无权查看"));
        var controller = new PermissionGovernanceController(null, service, null);
        assertThrows(ServiceException.class, () -> controller.audit(q));
        assertThrows(ServiceException.class, () -> controller.export(q));
        verifyNoInteractions(mapper);
    }

    @Test void scopedManagersCannotSearchOtherActorsOrGlobalEvents() {
        var q = new PermissionAuditQuery(); q.setActorId(8L);
        assertThrows(ServiceException.class, () -> service.page(q));
        q.setActorId(null); q.setAction("role.save");
        assertThrows(ServiceException.class, () -> service.page(q));
        verifyNoInteractions(mapper);
    }

    @Test void collaborationAndDepartmentEventsCanBeFilteredBySuperAdministrator() {
        login.when(() -> LoginHelper.isSuperAdmin(7L)).thenReturn(true);
        when(roles.reviewRange(7L)).thenReturn(new PermissionRoleService.MemberRange(true, Set.of()));
        for (String action : List.of("space.create", "space.update", "member.department")) {
            var q = new PermissionAuditQuery(); q.setAction(action);
            when(mapper.selectPage(eq(q), any(), eq(51))).thenReturn(List.of(row(11L, 7L, action)));
            assertEquals(action, service.page(q).items().getFirst().action());
        }
    }

    @Test void scopeIsPassedBeforeBoundedPaginationAndForeignActorsAreHidden() {
        var q = new PermissionAuditQuery(); q.setLimit(1);
        var row = row(11L, 999L, "feature.save");
        row.setBeforeState("{\"knowledge\":true,\"password\":\"SECRET\",\"nickName\":\"other person\"}");
        row.setAfterState("{\"knowledge\":false,\"drive\":true,\"path\":\"private.txt\"}");
        when(mapper.selectPage(eq(q), any(), eq(2))).thenReturn(List.of(row, row(10L, 7L, "role.assign")));
        var page = service.page(q);
        assertTrue(page.hasMore()); assertEquals("11", page.nextBeforeId()); assertEquals(1, page.items().size());
        assertNull(page.items().getFirst().actorId());
        assertEquals(Boolean.TRUE, page.items().getFirst().beforePermissions().knowledge());
        String output = json.writeValueAsString(page);
        assertFalse(output.contains("SECRET")); assertFalse(output.contains("other person")); assertFalse(output.contains("private.txt"));
        ArgumentCaptor<PermissionAuditScope> captor = ArgumentCaptor.forClass(PermissionAuditScope.class);
        verify(mapper).selectPage(eq(q), captor.capture(), eq(2));
        assertFalse(captor.getValue().superAdmin()); assertFalse(captor.getValue().all());
        assertEquals(Set.of(100L), captor.getValue().deptIds());
    }

    @Test void superAdminRetainsOperatorIdentifiersButStillReceivesSafeProjection() {
        login.when(() -> LoginHelper.isSuperAdmin(7L)).thenReturn(true);
        when(roles.reviewRange(7L)).thenReturn(new PermissionRoleService.MemberRange(true, Set.of()));
        var row = row(11L, 999L, "role.save");
        row.setAfterState("{\"roleName\":\"SECRET-NAME\"}");
        when(mapper.selectPage(any(), any(), eq(51))).thenReturn(List.of(row));
        var page = service.page(new PermissionAuditQuery());
        assertEquals("999", page.items().getFirst().actorId());
        assertNull(page.items().getFirst().afterPermissions());
        assertFalse(json.writeValueAsString(page).contains("SECRET-NAME"));
    }

    @Test void unknownAndMalformedHistoryCannotInjectCsvOrExposeRawText() {
        login.when(() -> LoginHelper.isSuperAdmin(7L)).thenReturn(true);
        var row = row(11L, 7L, "=COMMAND()"); row.setTargetId("=HYPERLINK(secret)");
        row.setBeforeState("{invalid}"); row.setAfterState("SECRET");
        when(mapper.selectPage(any(), any(), eq(51))).thenReturn(List.of(row));
        var controller = new PermissionGovernanceController(null, service, null);
        var response = controller.export(new PermissionAuditQuery());
        var csv = new String(response.getBody(), java.nio.charset.StandardCharsets.UTF_8);
        assertTrue(csv.contains("other")); assertFalse(csv.contains("COMMAND"));
        assertFalse(csv.contains("SECRET")); assertFalse(csv.contains("HYPERLINK"));
        assertEquals("no-store", response.getHeaders().getFirst("Cache-Control"));
    }

    @Test void invalidLimitsUnknownActionsAndReversedDatesNeverReachMapper() {
        var q = new PermissionAuditQuery(); q.setLimit(101);
        assertThrows(ServiceException.class, () -> service.page(q));
        q.setLimit(50); q.setAction("whatever");
        assertThrows(ServiceException.class, () -> service.page(q));
        q.setAction(null); q.setBeforeId(-1L);
        assertThrows(ServiceException.class, () -> service.page(q));
        q.setBeforeId(null); q.setFromTime(LocalDateTime.of(2026,11,25,12,0)); q.setToTime(q.getFromTime());
        assertThrows(ServiceException.class, () -> service.page(q));
        verifyNoInteractions(mapper);
    }

    @Test void mapperSqlContainsBothHistoricalAndCurrentScopeBeforeLimit() throws Exception {
        var method = EsPermissionAuditMapper.class.getMethod("selectPage", PermissionAuditQuery.class, PermissionAuditScope.class, int.class);
        String sql = String.join("", method.getAnnotation(org.apache.ibatis.annotations.Select.class).value());
        var config = new org.apache.ibatis.session.Configuration();
        var source = new org.apache.ibatis.scripting.xmltags.XMLLanguageDriver().createSqlSource(config, sql, java.util.Map.class);
        var params = java.util.Map.of("q", new PermissionAuditQuery(), "scope",
            new PermissionAuditScope(false, false, Set.of(100L), 1L), "take", 51);
        String rendered = source.getBoundSql(params).getSql();
        assertTrue(rendered.contains("u.dept_id IN")); assertTrue(rendered.contains("a.subject_dept_id IN"));
        assertTrue(rendered.indexOf("a.subject_dept_id IN") < rendered.indexOf("LIMIT"));
        assertTrue(rendered.contains("JOIN sys_user")); assertTrue(rendered.contains("u.user_id !="));
    }

    private PermissionAuditRow row(long id, long actor, String action) {
        var row = new PermissionAuditRow(); row.setAuditId(id); row.setActorId(actor); row.setAction(action);
        row.setTargetId("8"); row.setSubjectUserId(8L); row.setCreateTime(LocalDateTime.of(2026,11,25,12,0));
        return row;
    }
}
