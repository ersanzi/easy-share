package org.dromara.easyshare.drive;

import cn.dev33.satoken.annotation.SaCheckLogin;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.EsFile;
import org.dromara.easyshare.drive.domain.EsFileMember;
import org.dromara.easyshare.drive.domain.EsSpace;
import org.dromara.easyshare.drive.domain.SysUserDept;
import org.dromara.easyshare.drive.mapper.EsFileMapper;
import org.dromara.easyshare.drive.mapper.EsFileMemberMapper;
import org.dromara.easyshare.drive.mapper.EsPermissionWriteMapper;
import org.dromara.easyshare.drive.mapper.SysDeptRowMapper;
import org.dromara.easyshare.drive.mapper.SysUserDeptMapper;
import org.dromara.easyshare.drive.service.DriveFileService;
import org.dromara.easyshare.drive.service.FileRoleService;
import org.dromara.easyshare.drive.service.PermissionSubjectService;
import org.dromara.easyshare.drive.service.PermissionWriteService;
import org.dromara.easyshare.drive.service.SpaceService;
import org.dromara.easyshare.drive.service.SpaceUsageService;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.NullSource;
import org.junit.jupiter.params.provider.ValueSource;
import org.mockito.MockedStatic;
import org.springframework.transaction.annotation.Transactional;
import org.springframework.transaction.annotation.AnnotationTransactionAttributeSource;
import org.springframework.transaction.interceptor.TransactionInterceptor;
import org.springframework.transaction.support.TransactionSynchronizationManager;
import org.springframework.aop.framework.ProxyFactory;
import org.springframework.jdbc.datasource.DataSourceTransactionManager;
import tools.jackson.databind.json.JsonMapper;
import org.springframework.web.bind.annotation.PostMapping;

import javax.sql.DataSource;
import java.sql.Connection;
import java.util.List;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.Mockito.*;

/** 隔离的 HEAD/身份核验，不访问真实对象、数据库或生产接口。 */
class DriveUploadCommitControllerTest {
    private static final String MD5 = "900150983cd24fb0d6963f7d28e17f72";
    private static final String PREFIX = "users/1/";
    private DriveStorage storage;
    private DriveFileService files;
    private SpaceService spaces;
    private SpaceUsageService usage;
    private FileRoleService roles;
    private PermissionWriteService writes;
    private DriveUploadCommitController controller;
    private MockedStatic<LoginHelper> login;
    private EsFile row;

    @BeforeEach
    void setUp() {
        storage = mock(DriveStorage.class);
        files = mock(DriveFileService.class);
        spaces = mock(SpaceService.class);
        usage = mock(SpaceUsageService.class);
        roles = mock(FileRoleService.class);
        writes = mock(PermissionWriteService.class);
        controller = new DriveUploadCommitController(storage, spaces, usage, files, roles, writes);
        login = mockStatic(LoginHelper.class);
        login.when(LoginHelper::getUserId).thenReturn(1L);
        row = new EsFile();
        row.setFileId(2110952103974817794L);
        row.setVersionId(2L);
        row.setSpaceType("personal");
        row.setOwnerId(1L);
        row.setUploadBy(1L);
        row.setFilePath("a.txt");
        row.setState(EsFile.STATE_ACTIVE);
        row.setContentMd5(MD5);
        when(files.lockActiveForPresign("personal", 1L, "a.txt")).thenReturn(row);
        when(storage.metadataAt(PREFIX, "a.txt")).thenReturn(new DriveStorage.ObjectMetadata(3, MD5));
    }

    @AfterEach
    void tearDown() { login.close(); }

    private DriveUploadCommitController.CommitBo request() {
        return new DriveUploadCommitController.CommitBo("a.txt", null, 3L, MD5, row.getFileId(), 2L);
    }

    @Test
    void verifiesHeadAndInvalidatesWithoutRecountingOrAdvancingVersion() {
        var result = controller.commit(request()).getData();
        assertTrue(result.verified());
        assertEquals("2110952103974817794", result.fileId());
        assertEquals(2L, result.version());
        assertEquals(3L, result.size());
        var order = inOrder(writes, spaces, files, storage, usage);
        order.verify(writes).begin(1L);
        order.verify(spaces).requireUploadPermission(1L, false);
        order.verify(files).lockActiveForPresign("personal", 1L, "a.txt");
        order.verify(storage).metadataAt(PREFIX, "a.txt");
        order.verify(usage).invalidate(PREFIX);
        verifyNoMoreInteractions(writes, spaces, files, storage, usage);
        verifyNoInteractions(roles);
    }

    @Test
    void missingWrongSizedAndWrongHashedObjectsCannotReportSuccess() {
        for (var metadata : new DriveStorage.ObjectMetadata[]{null,
            new DriveStorage.ObjectMetadata(4, MD5),
            new DriveStorage.ObjectMetadata(3, "d41d8cd98f00b204e9800998ecf8427e"),
            new DriveStorage.ObjectMetadata(3, null), new DriveStorage.ObjectMetadata(3, MD5 + "-0")}) {
            when(storage.metadataAt(PREFIX, "a.txt")).thenReturn(metadata);
            assertThrows(ServiceException.class, () -> controller.commit(request()));
        }
        verifyNoInteractions(usage);
    }

    @Test
    void multipartEtagIsNotWholeFileMd5ButCurrentRowHashMustMatch() {
        when(storage.metadataAt(PREFIX, "a.txt"))
            .thenReturn(new DriveStorage.ObjectMetadata(3, "d41d8cd98f00b204e9800998ecf8427e-2"));
        assertTrue(controller.commit(request()).getData().verified());
        row.setContentMd5("d41d8cd98f00b204e9800998ecf8427e");
        assertThrows(ServiceException.class, () -> controller.commit(request()));
        verify(usage, times(1)).invalidate(PREFIX);
    }

    @Test
    void optionalIdentityDoesNotSkipRegisteredRowChecks() {
        assertTrue(controller.commit(new DriveUploadCommitController.CommitBo("a.txt", "personal", 3L,
            MD5, null, null)).getData().verified());
        row.setUploadBy(2L);
        assertThrows(ServiceException.class, () -> controller.commit(request()));
        row.setUploadBy(1L);
        row.setVersionId(3L);
        assertThrows(ServiceException.class, () -> controller.commit(request()));
        row.setVersionId(2L);
        row.setFileId(42L);
        assertThrows(ServiceException.class, () -> controller.commit(new DriveUploadCommitController.CommitBo(
            "a.txt", "personal", 3L, MD5, 41L, 2L)));
        verify(storage, times(1)).metadataAt(PREFIX, "a.txt");
    }

    @Test
    void permissionAndMetadataFailuresPropagateBeforeInvalidation() {
        when(storage.metadataAt(PREFIX, "a.txt")).thenThrow(new ServiceException("HEAD denied"));
        assertThrows(ServiceException.class, () -> controller.commit(request()));
        doThrow(new ServiceException("not writable")).when(spaces).requireUploadPermission(1L, false);
        assertThrows(ServiceException.class, () -> controller.commit(request()));
        verifyNoInteractions(usage);
        verify(files, times(1)).lockActiveForPresign("personal", 1L, "a.txt");
    }

    @Test
    void sharedEditorCanVerifyAnotherUploadersCurrentFileWithoutRecountingQuota() {
        row.setSpaceType("shared");
        row.setOwnerId(0L);
        row.setUploadBy(2L);
        when(files.lockActiveForPresign("shared", 0L, "a.txt")).thenReturn(row);
        when(storage.metadataAt("shared/", "a.txt")).thenReturn(new DriveStorage.ObjectMetadata(3, MD5));
        assertTrue(controller.commit(new DriveUploadCommitController.CommitBo("a.txt", "shared", 3L,
            MD5, null, null)).getData().verified());
        var order = inOrder(writes, spaces, files, roles, storage, usage);
        order.verify(writes).begin(1L);
        order.verify(spaces).requireUploadPermission(1L, true);
        order.verify(files).lockActiveForPresign("shared", 0L, "a.txt");
        order.verify(roles).assertEditable(row, 1L);
        order.verify(storage).metadataAt("shared/", "a.txt");
        order.verify(usage).invalidate("shared/");
        verifyNoMoreInteractions(writes, spaces, files, roles, storage, usage);
    }

    @Test
    void malformedRequestsCannotTouchStorage() {
        for (var body : new DriveUploadCommitController.CommitBo[]{
            new DriveUploadCommitController.CommitBo("../a.txt", "personal", 3L, MD5, null, null),
            new DriveUploadCommitController.CommitBo("a.txt", "foreign", 3L, MD5, null, null),
            new DriveUploadCommitController.CommitBo("a.txt", "personal", -1L, MD5, null, null),
            new DriveUploadCommitController.CommitBo("a.txt", "personal", 3L, "", null, null)}) {
            assertThrows(ServiceException.class, () -> controller.commit(body));
        }
        verifyNoInteractions(writes, spaces, roles, storage, files, usage);
    }

    @Test
    void emptyObjectStillNeedsHeadAndAnActiveRegisteredRow() {
        String emptyMd5 = "d41d8cd98f00b204e9800998ecf8427e";
        row.setContentMd5(emptyMd5);
        var body = new DriveUploadCommitController.CommitBo("a.txt", null, 0L, emptyMd5, null, null);
        when(storage.metadataAt(PREFIX, "a.txt")).thenReturn(new DriveStorage.ObjectMetadata(0, emptyMd5));
        assertEquals(0L, controller.commit(body).getData().size());
        when(storage.metadataAt(PREFIX, "a.txt")).thenReturn(null);
        assertThrows(ServiceException.class, () -> controller.commit(body));
        when(files.lockActiveForPresign("personal", 1L, "a.txt")).thenReturn(null);
        assertThrows(ServiceException.class, () -> controller.commit(body));
        verify(usage, times(1)).invalidate(PREFIX);
    }

    @Test
    void endpointIsLoginProtectedAndTransactionKeepsRowLockThroughHead() throws Exception {
        assertNotNull(DriveUploadCommitController.class.getAnnotation(SaCheckLogin.class));
        var method = DriveUploadCommitController.class.getMethod("commit", DriveUploadCommitController.CommitBo.class);
        assertArrayEquals(new String[]{"/upload-commit"}, method.getAnnotation(PostMapping.class).value());
        assertArrayEquals(new Class<?>[]{Exception.class}, method.getAnnotation(Transactional.class).rollbackFor());
    }

    @ParameterizedTest
    @NullSource
    @ValueSource(longs = {0, -1})
    void missingOrInvalidLoginCannotAcquireLocksOrReadMetadata(Long userId) {
        login.when(LoginHelper::getUserId).thenReturn(userId);
        assertThrows(ServiceException.class, () -> controller.commit(request()));
        verifyNoInteractions(writes, spaces, files, roles, storage, usage);
    }

    @Test
    void personalOwnerAndUploaderAreIndependentIdentityChecks() {
        var body = request();
        row.setOwnerId(2L);
        assertThrows(ServiceException.class, () -> controller.commit(body));
        row.setOwnerId(1L); row.setUploadBy(2L);
        assertThrows(ServiceException.class, () -> controller.commit(body));
        row.setUploadBy(null);
        assertThrows(ServiceException.class, () -> controller.commit(body));
        verifyNoInteractions(roles, storage, usage);
    }

    @ParameterizedTest
    @NullSource
    @ValueSource(strings = {"read", "download", "unknown", ""})
    void realFileRoleRejectsNonEditorsEvenWithSharedWriteAccess(String role) {
        var body = sharedRequest();
        var members = realFileRoles(role, "write");
        assertThrows(ServiceException.class, () -> controller.commit(body));
        verify(members).selectRole(row.getFileId(), EsFileMember.TYPE_USER, 1L);
        verifyNoInteractions(storage, usage);
    }

    @ParameterizedTest
    @ValueSource(strings = {"edit", "manage"})
    void realFileRoleAllowsNonUploaderWithExplicitEditingRole(String role) {
        var body = sharedRequest();
        realFileRoles(role, "write");
        assertTrue(controller.commit(body).getData().verified());
        verify(usage).invalidate("shared/");
    }

    @Test
    void revokedSharedMembershipDefeatsExplicitEditingRoleAndUploaderPrivilege() {
        var body = sharedRequest();
        var members = realFileRoles("edit", null);
        assertThrows(ServiceException.class, () -> controller.commit(body));
        row.setUploadBy(1L);
        assertThrows(ServiceException.class, () -> controller.commit(body));
        verify(spaces, times(2)).sharedPermissionOf(1L);
        verify(members, times(2)).selectRole(row.getFileId(), EsFileMember.TYPE_USER, 1L);
        verifyNoInteractions(storage, usage);
    }

    @Test
    void sharedIdentityMismatchDoesNotAskAclOrHeadForForeignRow() {
        var body = sharedRequest();
        row.setFilePath("other.txt");
        assertThrows(ServiceException.class, () -> controller.commit(body));
        row.setFilePath("a.txt"); row.setSpaceType("personal");
        assertThrows(ServiceException.class, () -> controller.commit(body));
        verifyNoInteractions(roles, storage, usage);
    }

    @Test
    void permissionGuardConflictRollsBackBeforeAnyFileLock() throws Exception {
        var locks = mock(EsPermissionWriteMapper.class);
        when(locks.lockGuard()).thenThrow(new org.springframework.dao.CannotAcquireLockException("busy"));
        var users = mock(SysUserDeptMapper.class);
        var realWrites = new PermissionWriteService(locks,
            new PermissionSubjectService(users, mock(SysDeptRowMapper.class)), JsonMapper.builder().build());
        var connection = mock(Connection.class);
        var proxy = transactionProxy(realWrites, connection);
        assertThrows(ServiceException.class, () -> proxy.commit(request()));
        verify(connection).rollback(); verify(connection, never()).commit();
        verify(locks).lockGuard(); verifyNoMoreInteractions(locks);
        verifyNoInteractions(users, spaces, files, roles, storage, usage);
    }

    @Test
    void disabledSubjectIsRejectedByRealGuardBeforeSpaceAndFileLocks() throws Exception {
        var locks = mock(EsPermissionWriteMapper.class);
        when(locks.lockGuard()).thenReturn(1);
        var users = mock(SysUserDeptMapper.class);
        var inactive = new SysUserDept(); inactive.setUserId(1L); inactive.setStatus("1"); inactive.setDelFlag("0");
        when(users.selectById(1L)).thenReturn(inactive);
        var realWrites = new PermissionWriteService(locks,
            new PermissionSubjectService(users, mock(SysDeptRowMapper.class)), JsonMapper.builder().build());
        var connection = mock(Connection.class);
        var proxy = transactionProxy(realWrites, connection);
        assertThrows(ServiceException.class, () -> proxy.commit(request()));
        verify(connection).rollback(); verify(connection, never()).commit();
        var order = inOrder(locks, users);
        order.verify(locks).lockGuard();
        order.verify(locks).lockDepartments();
        order.verify(locks).lockUsers(List.of(1L));
        order.verify(users).selectById(1L);
        verifyNoInteractions(spaces, files, roles, storage, usage);
    }

    @Test
    void realTransactionTakesGuardBeforeFileLockAndHoldsItThroughHead() throws Exception {
        var locks = mock(EsPermissionWriteMapper.class);
        var users = mock(SysUserDeptMapper.class);
        var realWrites = activeGuard(locks, users);
        var connection = mock(Connection.class);
        var proxy = transactionProxy(realWrites, connection);
        when(files.lockActiveForPresign("personal", 1L, "a.txt")).thenAnswer(call -> {
            assertTrue(TransactionSynchronizationManager.isActualTransactionActive());
            verify(locks).lockGuard(); verify(locks).lockUsers(List.of(1L));
            return row;
        });
        when(storage.metadataAt(PREFIX, "a.txt")).thenAnswer(call -> {
            assertTrue(TransactionSynchronizationManager.isActualTransactionActive());
            verify(connection, never()).commit(); verify(connection, never()).rollback();
            return new DriveStorage.ObjectMetadata(3, MD5);
        });
        assertTrue(proxy.commit(request()).getData().verified());
        var order = inOrder(locks, users, spaces, files, storage, usage, connection);
        order.verify(locks).lockGuard();
        order.verify(locks).lockDepartments();
        order.verify(locks).lockUsers(List.of(1L));
        order.verify(users).selectById(1L);
        order.verify(spaces).requireUploadPermission(1L, false);
        order.verify(files).lockActiveForPresign("personal", 1L, "a.txt");
        order.verify(storage).metadataAt(PREFIX, "a.txt");
        order.verify(usage).invalidate(PREFIX);
        order.verify(connection).commit();
        verify(locks, never()).insertAudit(anyLong(), anyString(), anyString(), anyString(), anyString());
        assertFalse(TransactionSynchronizationManager.isActualTransactionActive());
    }

    @Test
    void metadataFailureRollsBackRealTransactionAndNeverInvalidatesUsage() throws Exception {
        var locks = mock(EsPermissionWriteMapper.class);
        var realWrites = activeGuard(locks, mock(SysUserDeptMapper.class));
        var connection = mock(Connection.class);
        var proxy = transactionProxy(realWrites, connection);
        when(storage.metadataAt(PREFIX, "a.txt")).thenThrow(new ServiceException("HEAD failed"));
        assertThrows(ServiceException.class, () -> proxy.commit(request()));
        verify(files).lockActiveForPresign("personal", 1L, "a.txt");
        verify(storage).metadataAt(PREFIX, "a.txt");
        verify(connection).rollback(); verify(connection, never()).commit();
        verifyNoInteractions(usage);
        assertFalse(TransactionSynchronizationManager.isActualTransactionActive());
    }

    private DriveUploadCommitController.CommitBo sharedRequest() {
        row.setSpaceType(EsSpace.TYPE_SHARED); row.setOwnerId(EsFile.SHARED_OWNER); row.setUploadBy(2L);
        // 限制到另一个部门：没有显式编辑角色时不能退回共享写成员的默认 manage。
        row.setVisibleDepts("200");
        when(files.lockActiveForPresign("shared", 0L, "a.txt")).thenReturn(row);
        when(storage.metadataAt("shared/", "a.txt")).thenReturn(new DriveStorage.ObjectMetadata(3, MD5));
        return new DriveUploadCommitController.CommitBo("a.txt", "shared", 3L, MD5, row.getFileId(), 2L);
    }

    /** 使用真实档位裁决，只有目录/空间的数据边界使用替身。 */
    private EsFileMemberMapper realFileRoles(String role, String spacePermission) {
        var members = mock(EsFileMemberMapper.class);
        when(members.selectRole(row.getFileId(), EsFileMember.TYPE_USER, 1L)).thenReturn(role);
        when(spaces.deptIdOf(1L)).thenReturn(100L);
        when(spaces.sharedPermissionOf(1L)).thenReturn(spacePermission);
        var realRoles = new FileRoleService(members, mock(EsFileMapper.class), spaces,
            mock(SysUserDeptMapper.class), mock(SysDeptRowMapper.class), writes);
        controller = new DriveUploadCommitController(storage, spaces, usage, files, realRoles, writes);
        return members;
    }

    private PermissionWriteService activeGuard(EsPermissionWriteMapper locks, SysUserDeptMapper users) {
        when(locks.lockGuard()).thenReturn(1);
        var active = new SysUserDept(); active.setUserId(1L); active.setStatus("0"); active.setDelFlag("0");
        when(users.selectById(1L)).thenReturn(active);
        return new PermissionWriteService(locks,
            new PermissionSubjectService(users, mock(SysDeptRowMapper.class)), JsonMapper.builder().build());
    }

    /** 真实 Spring 事务代理 + JDBC 替身，验证事务传播/提交回滚，不声称数据库锁并发已验证。 */
    private DriveUploadCommitController transactionProxy(PermissionWriteService realWrites, Connection connection) throws Exception {
        var dataSource = mock(DataSource.class);
        when(dataSource.getConnection()).thenReturn(connection);
        when(connection.getAutoCommit()).thenReturn(true);
        var target = new DriveUploadCommitController(storage, spaces, usage, files, roles, realWrites);
        var factory = new ProxyFactory(target); factory.setProxyTargetClass(true);
        factory.addAdvice(new TransactionInterceptor(new DataSourceTransactionManager(dataSource),
            new AnnotationTransactionAttributeSource()));
        return (DriveUploadCommitController) factory.getProxy();
    }
}
