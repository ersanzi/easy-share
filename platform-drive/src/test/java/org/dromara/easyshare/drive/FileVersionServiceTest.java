package org.dromara.easyshare.drive;

import com.baomidou.mybatisplus.core.MybatisConfiguration;
import com.baomidou.mybatisplus.core.conditions.query.LambdaQueryWrapper;
import com.baomidou.mybatisplus.core.conditions.update.LambdaUpdateWrapper;
import com.baomidou.mybatisplus.core.metadata.TableInfoHelper;
import org.apache.ibatis.builder.MapperBuilderAssistant;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.*;
import org.dromara.easyshare.drive.mapper.*;
import org.dromara.easyshare.drive.service.*;
import org.junit.jupiter.api.*;
import org.mockito.ArgumentCaptor;
import org.springframework.test.util.ReflectionTestUtils;
import org.springframework.aop.framework.ProxyFactory;
import org.springframework.jdbc.datasource.DataSourceTransactionManager;
import org.springframework.transaction.annotation.AnnotationTransactionAttributeSource;
import org.springframework.transaction.interceptor.TransactionInterceptor;
import javax.sql.DataSource;
import java.sql.Connection;
import java.util.List;
import java.util.HashMap;
import java.util.Map;
import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.*;
import static org.mockito.Mockito.*;

/** 目录映射与存储分离：失败仅留下内部孤儿副本，不能覆盖客户端仍在用的正文。 */
class FileVersionServiceTest {
    private EsFileMapper files;
    private EsFileVersionMapper versions;
    private DriveStorage storage;
    private DriveChangeLogService changes;
    private PermissionWriteService writes;
    private SpaceService spaces;
    private FileRoleService roles;
    private FeaturePermissionService features;
    private org.mockito.MockedStatic<LoginHelper> login;
    private FileVersionService service;
    private EsFile current;
    private EsFileVersion target;
    private Map<String,String> objects;
    @BeforeAll static void metadata() {
        var assistant=new MapperBuilderAssistant(new MybatisConfiguration(),"");
        TableInfoHelper.initTableInfo(assistant,EsFile.class); TableInfoHelper.initTableInfo(assistant,EsFileVersion.class);
    }
    @BeforeEach void setup() {
        if (login != null) login.close();
        login = mockStatic(LoginHelper.class); login.when(LoginHelper::getUserId).thenReturn(1L);
        files=mock(EsFileMapper.class); versions=mock(EsFileVersionMapper.class); storage=mock(DriveStorage.class);
        changes=mock(DriveChangeLogService.class); writes=mock(PermissionWriteService.class);
        service=new FileVersionService(versions,files,storage);
        ReflectionTestUtils.setField(service,"changes",changes); ReflectionTestUtils.setField(service,"writes",writes);
        spaces=mock(SpaceService.class); roles=mock(FileRoleService.class); features=mock(FeaturePermissionService.class);
        ReflectionTestUtils.setField(service,"spaces",spaces); ReflectionTestUtils.setField(service,"roles",roles);
        ReflectionTestUtils.setField(service,"features",features);
        when(features.enabled(1L, FeaturePermissionService.DRIVE)).thenReturn(true);
        current=new EsFile(); current.setFileId(7L); current.setFilePath("a.txt"); current.setSpaceType("personal");
        current.setOwnerId(1L); current.setState("active"); current.setVersionId(3L); current.setFileSize(4L);
        current.setContentPath(".content/current"); current.setContentMd5("live");
        target=new EsFileVersion(); target.setFileId(7L); target.setVersionId(1L); target.setFileSize(4L);
        target.setContentMd5("past"); target.setStoragePath(".content/history");
        objects=new HashMap<>(Map.of(".content/current","live",".content/history","past","a.txt","live"));
        when(files.selectOne(any())).thenReturn(current); when(files.update(any(),any())).thenReturn(1);
        when(versions.selectOne(any())).thenReturn(target); when(versions.insert(any(EsFileVersion.class))).thenReturn(1);
        when(storage.metadataAt(anyString(),anyString())).thenAnswer(i->{String s=objects.get(i.getArgument(1));return s==null?null:new DriveStorage.ObjectMetadata(s.length(),s);});
        when(storage.sha256At(anyString(),anyString())).thenAnswer(i->objects.get(i.getArgument(1)));
        when(storage.md5At(anyString(),anyString())).thenAnswer(i->objects.get(i.getArgument(1)));
        doAnswer(i->{objects.put(i.getArgument(2),objects.get(i.getArgument(1)));return null;}).when(storage).copyAt(anyString(),anyString(),anyString());
    }
    @AfterEach void closeLogin() { if (login != null) { login.close(); login = null; } }
    @Test void readOnlySharedSpaceCannotRestoreAnothersFileOrReadVersionRows() {
        shared();
        doThrow(new ServiceException("共享空间仅可读")).when(spaces).requireUploadPermission(1L, true);
        assertThrows(ServiceException.class, this::restoreShared);
        var order=inOrder(writes,files,spaces);
        order.verify(writes).begin(1L); order.verify(files).selectOne(argThat(q->q.getSqlSegment().contains("for update")));
        order.verify(spaces).requireUploadPermission(1L,true);
        verifyNoInteractions(versions,storage,changes,roles); verify(files,never()).update(any(),any());
    }

    @Test void writableSharedSpaceStillRejectsReadAndDownloadOnlyFileMembers() {
        for (String role : List.of(FileRoleService.ROLE_READ, FileRoleService.ROLE_DOWNLOAD)) {
            setup(); shared(); installRealRoles(role);
            assertThrows(ServiceException.class, this::restoreShared, role);
            verify(spaces).requireUploadPermission(1L,true);
            verifyNoInteractions(versions,storage,changes); verify(files,never()).update(any(),any());
        }
    }

    @Test void restoreChecksRevokedWritePermissionAfterLockEvenIfOuterCheckPreviouslyPassed() {
        shared(); spaces.requireUploadPermission(1L,true); clearInvocations(spaces);
        when(files.selectOne(any())).thenAnswer(invocation -> {
            doThrow(new ServiceException("锁定前已撤销写权限")).when(spaces).requireUploadPermission(1L,true);
            return current;
        });
        assertThrows(ServiceException.class,this::restoreShared);
        verifyNoInteractions(versions,storage,changes); verify(files,never()).update(any(),any());
    }

    @Test void departmentRestrictedFileDeniesHistoryAndRestoreDespiteSpaceWriteAccess() {
        shared(); current.setVisibleDepts("100"); installRealRoles(null);
        assertThrows(ServiceException.class, () -> service.list("shared",0L,"a.txt"));
        assertThrows(ServiceException.class,this::restoreShared);
        verifyNoInteractions(versions,storage,changes); verify(files,never()).update(any(),any());
    }

    @Test void visibleReadOnlyMemberMayListHistoryButCannotRestoreIt() {
        shared(); installRealRoles(FileRoleService.ROLE_READ);
        when(versions.selectList(any())).thenReturn(List.of(target));
        assertEquals(List.of(target),service.list("shared",0L,"a.txt"));
        verify(spaces).checkSharedReadable(1L); verify(versions).selectList(any());
        assertThrows(ServiceException.class,this::restoreShared);
        verify(versions,never()).selectOne(any()); verify(versions,never()).insert(any(EsFileVersion.class));
        verifyNoInteractions(storage,changes);
    }

    @Test void revokedSharedReadAccessBlocksHistoryBeforeResolvingFileOrVersions() {
        doThrow(new ServiceException("共享授权已撤销")).when(spaces).checkSharedReadable(1L);
        assertThrows(ServiceException.class, () -> service.list("shared",0L,"a.txt"));
        verifyNoInteractions(files,versions,storage,roles);
    }

    @Test void forgedSubjectForeignOwnerAndPrefixCannotReadOrRestoreAnotherPersonalSpace() {
        assertThrows(ServiceException.class, () -> service.list("personal",2L,"a.txt"));
        assertThrows(ServiceException.class, () -> service.restore(2L,"personal",2L,"users/2/","a.txt",1L));
        assertThrows(ServiceException.class, () -> service.restore(1L,"personal",2L,"users/2/","a.txt",1L));
        assertThrows(ServiceException.class, () -> service.restore(1L,"personal",1L,"users/2/","a.txt",1L));
        assertThrows(ServiceException.class, () -> service.list("shared",1L,"a.txt"));
        assertThrows(ServiceException.class, () -> service.list("unknown",1L,"a.txt"));
        login.when(LoginHelper::getUserId).thenReturn(null);
        assertThrows(ServiceException.class, () -> service.list("personal",1L,"a.txt"));
        verifyNoInteractions(files,versions,storage,writes,spaces,roles);
    }

    @Test void disabledPersonalDriveCannotListOrRestoreHistory() {
        when(features.enabled(1L,FeaturePermissionService.DRIVE)).thenReturn(false);
        assertThrows(ServiceException.class, () -> service.list("personal",1L,"a.txt"));
        verifyNoInteractions(files,versions);
        doThrow(new ServiceException("网盘已停用")).when(spaces).requireUploadPermission(1L,false);
        assertThrows(ServiceException.class,this::restore);
        verifyNoInteractions(versions,storage,changes);
    }

    @Test void editableSharedRestoreAuthorizesLockedFileBeforeReadingAndSnapshottingHistory() {
        shared(); restoreShared();
        var order=inOrder(writes,files,spaces,roles,versions);
        order.verify(writes).begin(1L); order.verify(files).selectOne(any());
        order.verify(spaces).requireUploadPermission(1L,true); order.verify(roles).assertEditable(current,1L);
        order.verify(versions).selectOne(any()); order.verify(versions).insert(any(EsFileVersion.class));
        verify(storage).copyAt(eq(DriveKeys.sharedPrefix()),eq(".content/history"),startsWith(".content/"));
    }

    private void shared() { current.setSpaceType("shared"); current.setOwnerId(0L); current.setUploadBy(99L); }
    private void restoreShared() { service.restore(1L,"shared",0L,DriveKeys.sharedPrefix(),"a.txt",1L); }
    private void installRealRoles(String role) {
        var members=mock(EsFileMemberMapper.class);
        when(spaces.deptIdOf(1L)).thenReturn(200L); when(spaces.sharedPermissionOf(1L)).thenReturn("write");
        when(members.selectRole(7L,EsFileMember.TYPE_USER,1L)).thenReturn(role);
        roles=new FileRoleService(members,files,spaces,mock(SysUserDeptMapper.class),mock(SysDeptRowMapper.class),writes);
        ReflectionTestUtils.setField(service,"roles",roles);
    }
    private void restore(){service.restore(1L,"personal",1L,"users/1/","a.txt",1L);}
    private void snapshot(){service.snapshot(1L,"personal",1L,"users/1/","a.txt");}
    @Test void publishedSnapshotReferencesImmutableObjectWithoutCopying() {
        snapshot(); var saved=ArgumentCaptor.forClass(EsFileVersion.class); verify(versions).insert(saved.capture());
        assertEquals(".content/current",saved.getValue().getStoragePath()); assertEquals(7L,saved.getValue().getFileId());
        verifyNoInteractions(storage);
    }
    @Test void oldRawSnapshotsUseUniqueIdentityKeysEvenForSamePathAndVersion() {
        current.setContentPath(null); snapshot(); current.setFileId(8L); snapshot();
        var saved=ArgumentCaptor.forClass(EsFileVersion.class); verify(versions,times(2)).insert(saved.capture());
        assertTrue(saved.getAllValues().get(0).getStoragePath().startsWith(".versions/7-3-"));
        assertTrue(saved.getAllValues().get(1).getStoragePath().startsWith(".versions/8-3-"));
        assertNotEquals(saved.getAllValues().get(0).getStoragePath(),saved.getAllValues().get(1).getStoragePath());
        assertEquals("live",objects.get("a.txt"));
    }
    @Test void oldRawCopyFailureDoesNotCreateVersionRecord() {
        current.setContentPath(null); doThrow(new ServiceException("copy failed")).when(storage).copyAt(anyString(),anyString(),anyString());
        assertThrows(ServiceException.class,this::snapshot); verify(versions,never()).insert(any(EsFileVersion.class));
        assertEquals("live",objects.get("a.txt"));
    }
    @Test void repeatedSnapshotUsesFileIdAndVersionAndDoesNotCopy() {
        when(versions.selectCount(any())).thenReturn(1L); snapshot(); verify(versions,never()).insert(any(EsFileVersion.class)); verifyNoInteractions(storage);
    }
    @Test void historyFollowsCurrentFileIdRatherThanReusablePath() {
        current.setFileId(99L); service.list("personal",1L,"a.txt");
        var query=ArgumentCaptor.forClass(LambdaQueryWrapper.class); verify(versions).selectList(query.capture());
        assertTrue(query.getValue().getSqlSegment().contains("file_id"));
        assertFalse(query.getValue().getSqlSegment().contains("file_path"));
        assertTrue(query.getValue().getParamNameValuePairs().containsValue(99L));
    }
    @Test void missingActiveFileHasNoPathBasedHistory() {
        when(files.selectOne(any())).thenReturn(null); assertEquals(List.of(),service.list("personal",1L,"a.txt"));
        verifyNoInteractions(versions); assertThrows(ServiceException.class,this::restore); verifyNoInteractions(storage);
    }
    @Test void sameNameRecreatedFileCannotRestorePreviousIdentity() {
        current.setFileId(99L); assertThrows(ServiceException.class,this::restore);
        verify(storage,never()).copyAt(anyString(),anyString(),anyString()); verify(files,never()).update(any(),any());
        var query=ArgumentCaptor.forClass(LambdaQueryWrapper.class); verify(versions).selectOne(query.capture());
        query.getValue().getSqlSegment(); assertTrue(query.getValue().getParamNameValuePairs().containsValue(99L));
    }
    @Test void restoreLocksThenSnapshotsAndPublishesVerifiedNewPointerWithMonotonicVersion() {
        restore(); assertTrue(current.getContentPath().startsWith(".content/")); assertEquals(4L,current.getVersionId());
        assertEquals("past",objects.get(current.getContentPath())); assertEquals("past",current.getContentMd5());
        assertEquals("live",objects.get(".content/current")); assertEquals("live",objects.get("a.txt"));
        var order=inOrder(writes,files,versions,storage,changes);
        order.verify(writes).begin(1L); order.verify(files).selectOne(argThat(q->q.getSqlSegment().contains("for update")));
        order.verify(versions).selectOne(any()); order.verify(versions).insert(any(EsFileVersion.class));
        order.verify(storage).copyAt(eq("users/1/"),eq(".content/history"),startsWith(".content/"));
        order.verify(files).update(any(),any()); order.verify(changes).record(eq("personal"),eq(1L),eq("updated"),same(current),eq(7L),eq("a.txt"),isNull());
        verify(storage,never()).deleteAt(anyString(),anyString());
    }
    @Test void corruptOrMissingVersionBodyNeverPublishes() {
        for(String failure:List.of("missing","size","md5","sha")) {
            setup(); if(failure.equals("missing"))objects.remove(".content/history");
            if(failure.equals("size"))objects.put(".content/history","too long");
            if(failure.equals("md5"))target.setContentMd5("wrong");
            if(failure.equals("sha"))doAnswer(i->{objects.put(i.getArgument(2),"evil");return null;}).when(storage).copyAt(anyString(),anyString(),anyString());
            assertThrows(ServiceException.class,this::restore,failure); verify(files,never()).update(any(),any());
            assertEquals(".content/current",current.getContentPath()); assertEquals("live",objects.get(".content/current"));
        }
    }
    @Test void staleVersionCasLeavesConcurrentWinnerAndHistoryUntouched() {
        when(files.update(any(),any())).thenReturn(0); assertThrows(ServiceException.class,this::restore);
        assertEquals("live",objects.get(".content/current")); assertEquals("past",objects.get(".content/history"));
        var update=ArgumentCaptor.forClass(LambdaUpdateWrapper.class); verify(files).update(isNull(),update.capture());
        String where=update.getValue().getSqlSegment(); assertTrue(where.contains("file_id")); assertTrue(where.contains("version_id"));
        assertTrue(where.contains("state")); assertTrue(where.contains("file_path"));
        assertEquals(".content/current",current.getContentPath()); verifyNoInteractions(changes);
    }
    @Test void versionOverflowFailsBeforeCopyOrSnapshot() {
        current.setVersionId(Long.MAX_VALUE); assertThrows(ServiceException.class,this::restore); verifyNoInteractions(storage,versions);
    }
    @Test void changelogFailureRollsBackRealSpringTransactionAndKeepsAllOldObjects() throws Exception {
        DataSource dataSource=mock(DataSource.class); Connection connection=mock(Connection.class);
        when(dataSource.getConnection()).thenReturn(connection); when(connection.getAutoCommit()).thenReturn(true);
        var factory=new ProxyFactory(service); factory.setProxyTargetClass(true);
        factory.addAdvice(new TransactionInterceptor(new DataSourceTransactionManager(dataSource),new AnnotationTransactionAttributeSource()));
        FileVersionService transactional=(FileVersionService)factory.getProxy();
        doThrow(new ServiceException("changelog failed")).when(changes).record(anyString(),anyLong(),anyString(),any(),anyLong(),anyString(),isNull());
        assertThrows(ServiceException.class,()->transactional.restore(1L,"personal",1L,"users/1/","a.txt",1L));
        verify(connection).rollback(); verify(connection,never()).commit();
        assertEquals("live",objects.get(".content/current")); assertEquals("live",objects.get("a.txt"));
        assertEquals("past",objects.get(".content/history")); verify(storage,never()).deleteAt(anyString(),anyString());
    }
}
