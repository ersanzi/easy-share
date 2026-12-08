package org.dromara.easyshare.drive;

import cn.dev33.satoken.annotation.SaCheckLogin;
import cn.dev33.satoken.annotation.SaCheckRole;
import org.apache.ibatis.session.Configuration;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.AdminUserDirectoryRow;
import org.dromara.easyshare.drive.mapper.AdminUserDirectoryMapper;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.Mockito.*;

class AdminUserDirectoryControllerTest {
    @Test void queryKeepsStringIdentityAndAppliesPagingWithoutReadingPassword() {
        var directory = mock(AdminUserDirectoryMapper.class);
        when(directory.count(1L, "王_强%", "0")).thenReturn(61L);
        when(directory.list(1L, "王_强%", "0", 30, 30L)).thenReturn(List.of(new AdminUserDirectoryRow(
            "1876001234567890123", "wang_qiang", "王强", "研发部", "0", "", "")));
        try (var login = mockStatic(LoginHelper.class)) {
            login.when(LoginHelper::getUserId).thenReturn(1L);
            var result = new AdminUserDirectoryController(directory).query(2, 30, " 王_强% ", "0").getData();
            assertEquals(61, result.total());
            assertEquals("1876001234567890123", result.rows().getFirst().userId());
            assertEquals("研发部", result.rows().getFirst().deptName());
            verify(directory).list(1L, "王_强%", "0", 30, 30L);
        }
    }

    @Test void countAndRowsShareActorStateAndLiteralKeywordBoundaries() {
        var config = new Configuration(); config.setMapUnderscoreToCamelCase(true);
        config.addMapper(AdminUserDirectoryMapper.class);
        var parameters = Map.of("actorId", 1L, "keyword", "王_强%", "status", "0", "limit", 30, "offset", 30L);
        for (String method : List.of("count", "list")) {
            var statement = config.getMappedStatement(AdminUserDirectoryMapper.class.getName() + "." + method).getBoundSql(parameters);
            String sql = statement.getSql().replaceAll("\\s+", " ").trim().toLowerCase(java.util.Locale.ROOT);
            assertTrue(sql.contains("join sys_user actor on actor.user_id = ?"));
            assertFalse(sql.contains("tenant_id"), "部署基线已移除租户列，不能依赖上游源码的表结构");
            assertTrue(sql.contains("actor.del_flag = '0' and u.del_flag = '0'"));
            assertTrue(sql.contains("u.status = ?"));
            assertTrue(sql.contains("position(lower(?) in lower(coalesce(u.user_name, '')))")
                && sql.contains("position(lower(?) in lower(coalesce(u.nick_name, '')))"));
            assertFalse(sql.contains("王_强%")); assertFalse(sql.contains("password"));
            if (method.equals("list")) assertTrue(sql.endsWith("order by u.user_id limit ? offset ?"));
        }
    }

    @Test void malformedFiltersAreRejectedBeforeDatabaseRead() {
        var directory = mock(AdminUserDirectoryMapper.class);
        var controller = new AdminUserDirectoryController(directory);
        assertThrows(ServiceException.class, () -> controller.query(0, 30, "", ""));
        assertThrows(ServiceException.class, () -> controller.query(1, 1000, "", ""));
        assertThrows(ServiceException.class, () -> controller.query(1, 30, "", "all"));
        assertThrows(ServiceException.class, () -> controller.query(1, 30, "名".repeat(101), ""));
        verifyNoInteractions(directory);
    }

    @Test void directoryRequiresLoggedInSuperAdministrator() {
        var type = AdminUserDirectoryController.class;
        assertNotNull(type.getAnnotation(SaCheckLogin.class));
        assertArrayEquals(new String[]{"superadmin"}, type.getAnnotation(SaCheckRole.class).value());
    }
}
