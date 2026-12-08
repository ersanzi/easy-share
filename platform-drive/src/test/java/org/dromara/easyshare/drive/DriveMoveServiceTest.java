package org.dromara.easyshare.drive;

import cn.hutool.extra.spring.SpringUtil;
import com.baomidou.mybatisplus.core.MybatisConfiguration;
import com.baomidou.mybatisplus.core.incrementer.DefaultIdentifierGenerator;
import com.baomidou.mybatisplus.core.incrementer.IdentifierGenerator;
import com.baomidou.mybatisplus.core.conditions.update.LambdaUpdateWrapper;
import com.baomidou.mybatisplus.core.metadata.TableInfoHelper;
import org.apache.ibatis.builder.MapperBuilderAssistant;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.common.mybatis.utils.IdGeneratorUtil;
import org.dromara.easyshare.drive.domain.EsFile;
import org.dromara.easyshare.drive.mapper.EsFileMapper;
import org.dromara.easyshare.drive.service.*;
import org.junit.jupiter.api.BeforeAll;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;
import org.mockito.MockedStatic;
import org.springframework.beans.factory.support.DefaultListableBeanFactory;
import org.springframework.test.util.ReflectionTestUtils;
import java.util.List;
import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.*;
import static org.mockito.Mockito.*;

class DriveMoveServiceTest {
    private DriveStorage storage;
    private DriveFileService fileService;
    private EsFileMapper files;
    private PermissionWriteService writes;
    private SpaceService spaces;
    private FileRoleService roles;
    private org.mockito.MockedStatic<LoginHelper> login;
    private DriveChangeLogService changes;
    private DriveMoveService service;
    private EsFile row;
    @BeforeAll static void metadata() throws ClassNotFoundException {
        // 新 RuoYi 在类初始化时取得并持有生成器。只在当前线程初始化窗口补 bean 查询，
        // 不写 SpringUtil 的全局 BeanFactory，也不把测试 mock 缓存在生产静态字段里。
        var factory = new DefaultListableBeanFactory();
        factory.registerSingleton("identifierGenerator", new DefaultIdentifierGenerator());
        try (MockedStatic<SpringUtil> spring = mockStatic(SpringUtil.class)) {
            spring.when(() -> SpringUtil.getBean(IdentifierGenerator.class))
                .thenAnswer(invocation -> factory.getBean(IdentifierGenerator.class));
            Class.forName(IdGeneratorUtil.class.getName(), true, IdGeneratorUtil.class.getClassLoader());
        }
        TableInfoHelper.initTableInfo(new MapperBuilderAssistant(new MybatisConfiguration(), ""), EsFile.class);
    }
    @BeforeEach void setUp() {
        if (login != null) login.close();
        login = mockStatic(LoginHelper.class); login.when(LoginHelper::getUserId).thenReturn(1L);
        storage=mock(DriveStorage.class); fileService=mock(DriveFileService.class); files=mock(EsFileMapper.class);
        writes=mock(PermissionWriteService.class); changes=mock(DriveChangeLogService.class);
        service=new DriveMoveService(storage, fileService);
        ReflectionTestUtils.setField(service,"files",files); ReflectionTestUtils.setField(service,"writes",writes);
        ReflectionTestUtils.setField(service,"changes",changes);
        spaces=mock(SpaceService.class); roles=mock(FileRoleService.class);
        ReflectionTestUtils.setField(service,"spaces",spaces); ReflectionTestUtils.setField(service,"roles",roles);
        row=new EsFile(); row.setFileId(7L); row.setOwnerId(1L); row.setSpaceType("personal"); row.setState("active");
        row.setFilePath("a.txt"); row.setFileName("a.txt"); row.setVersionId(2L); row.setFileSize(4L);
        when(fileService.lockActiveForPresign("personal",1L,"a.txt")).thenReturn(row);
        when(files.update(any(),any())).thenReturn(1); when(files.insert(any(EsFile.class))).thenReturn(1);
        when(storage.metadataAt(anyString(),anyString())).thenReturn(new DriveStorage.ObjectMetadata(4,"etag"));
        when(storage.sha256At(anyString(),anyString())).thenReturn("sha");
        when(storage.md5At(anyString(),anyString())).thenReturn("md5");
    }
    @AfterEach void closeLogin() { if (login != null) { login.close(); login = null; } }
    @Test void readOnlySharedSpaceCannotMoveAnothersFileEvenForSamePath() {
        shared(); doThrow(new ServiceException("共享空间只读")).when(spaces).requireUploadPermission(1L,true);
        assertThrows(ServiceException.class,this::moveShared);
        assertThrows(ServiceException.class, () -> service.move("shared",0L,DriveKeys.sharedPrefix(),"a.txt","a.txt"));
        var order=inOrder(writes,fileService,spaces);
        order.verify(writes).begin(1L); order.verify(fileService).lockActiveForPresign("shared",0L,"a.txt");
        order.verify(spaces).requireUploadPermission(1L,true);
        verifyNoInteractions(storage,files,changes,roles);
        verify(fileService,never()).activeAt(anyString(),anyLong(),anyString());
    }

    @Test void sharedMoveRejectsReadDownloadAndOutOfDepartmentScopeWithRealRoleRules() {
        for (String role : new String[]{FileRoleService.ROLE_READ, FileRoleService.ROLE_DOWNLOAD, null}) {
            setUp(); shared();
            var members=mock(org.dromara.easyshare.drive.mapper.EsFileMemberMapper.class);
            when(spaces.deptIdOf(1L)).thenReturn(200L); when(spaces.sharedPermissionOf(1L)).thenReturn("write");
            when(members.selectRole(7L,"user",1L)).thenReturn(role);
            if (role == null) row.setVisibleDepts("100");
            roles=new FileRoleService(members,files,spaces,
                mock(org.dromara.easyshare.drive.mapper.SysUserDeptMapper.class),
                mock(org.dromara.easyshare.drive.mapper.SysDeptRowMapper.class),writes);
            ReflectionTestUtils.setField(service,"roles",roles);
            assertThrows(ServiceException.class,this::moveShared,String.valueOf(role));
            verifyNoInteractions(storage,changes); verify(files,never()).update(any(),any());
            verify(files,never()).insert(any(EsFile.class));
            verify(fileService,never()).activeAt(anyString(),anyLong(),anyString());
        }
    }

    @Test void moveRechecksRevocationAfterLockInsteadOfTrustingControllerPrecheck() {
        shared(); spaces.requireUploadPermission(1L,true); clearInvocations(spaces);
        when(fileService.lockActiveForPresign("shared",0L,"a.txt")).thenAnswer(invocation -> {
            doThrow(new ServiceException("写授权已撤销")).when(spaces).requireUploadPermission(1L,true);
            return row;
        });
        assertThrows(ServiceException.class,this::moveShared);
        verifyNoInteractions(storage,files,changes); assertEquals("a.txt",row.getFilePath());
    }

    @Test void moveRejectsForeignPersonalOwnerPrefixAndInvalidSharedScopeBeforeLocks() {
        assertThrows(ServiceException.class, () -> service.move("personal",2L,"users/2/","a.txt","b.txt"));
        assertThrows(ServiceException.class, () -> service.move("personal",1L,"users/2/","a.txt","b.txt"));
        assertThrows(ServiceException.class, () -> service.move("shared",1L,DriveKeys.sharedPrefix(),"a.txt","b.txt"));
        assertThrows(ServiceException.class, () -> service.move("unknown",1L,"users/1/","a.txt","b.txt"));
        login.when(LoginHelper::getUserId).thenReturn(null);
        assertThrows(ServiceException.class,this::move);
        verifyNoInteractions(writes,fileService,files,storage,spaces,roles,changes);
    }

    @Test void disabledPersonalSpaceCannotMoveOrTouchStorage() {
        doThrow(new ServiceException("个人空间已停用")).when(spaces).requireUploadPermission(1L,false);
        assertThrows(ServiceException.class,this::move);
        verifyNoInteractions(storage,files,changes); verify(spaces).requireUploadPermission(1L,false);
    }

    @Test void sharedMoveChecksSpaceAndCurrentFileAfterGuardAndRowLockBeforePublishing() {
        shared(); row.setContentPath(".content/current"); moveShared();
        var order=inOrder(writes,fileService,spaces,roles,files);
        order.verify(writes).begin(1L); order.verify(fileService).lockActiveForPresign("shared",0L,"a.txt");
        order.verify(spaces).requireUploadPermission(1L,true); order.verify(roles).assertEditable(row,1L);
        order.verify(fileService).activeAt("shared",0L,"b.txt"); order.verify(files).update(any(),any());
        verifyNoInteractions(storage);
    }

    private void shared() {
        row.setSpaceType("shared"); row.setOwnerId(0L); row.setUploadBy(99L);
        when(fileService.lockActiveForPresign("shared",0L,"a.txt")).thenReturn(row);
    }
    private void moveShared() { service.move("shared",0L,DriveKeys.sharedPrefix(),"a.txt","b.txt"); }
    private void move(){service.move("personal",1L,"users/1/","a.txt","b.txt");}
    @Test void immutableMoveOnlyPublishesPathAndPreservesPointerAndShadow() {
        row.setContentPath(".content/original"); move();
        verifyNoInteractions(storage);
        assertEquals(".content/original",row.getContentPath()); assertEquals(3L,row.getVersionId());
        assertEquals("b.txt",row.getFilePath());
        var shadows=ArgumentCaptor.forClass(EsFile.class); verify(files).insert(shadows.capture());
        assertEquals("a.txt",shadows.getValue().getFilePath()); assertEquals("purged",shadows.getValue().getState());
        assertNotNull(shadows.getValue().getFileId()); assertTrue(shadows.getValue().getFileId() > 0);
        assertNotEquals(row.getFileId(),shadows.getValue().getFileId());
        var order=inOrder(writes,fileService,files,changes);
        order.verify(writes).begin(1L); order.verify(fileService).lockActiveForPresign("personal",1L,"a.txt");
        order.verify(files).update(any(),any()); order.verify(files).insert(any(EsFile.class));
        order.verify(changes).record(eq("personal"),eq(1L),anyString(),same(row),eq(7L),eq("b.txt"),eq("a.txt"));
    }
    @Test void legacyMoveVerifiesNewObjectBeforePublishingAndNeverDeletesEitherPath() {
        move(); assertTrue(row.getContentPath().startsWith(".content/"));
        var order=inOrder(storage,files);
        order.verify(storage).copyAt(eq("users/1/"),eq("a.txt"),startsWith(".content/"));
        order.verify(storage).md5At("users/1/",row.getContentPath()); order.verify(files).update(any(),any());
        verify(storage,never()).deleteAt(anyString(),anyString());
        verify(storage,never()).copyAt(anyString(),anyString(),eq("b.txt"));
    }
    @Test void failedOrCorruptCopyNeverChangesDirectoryOrDeletesOldBody() {
        for(String failure:List.of("copy","size","sha","md5")) {
            setUp();
            if(failure.equals("copy")) doThrow(new ServiceException("copy failed")).when(storage).copyAt(anyString(),anyString(),anyString());
            if(failure.equals("size")) when(storage.metadataAt(anyString(),startsWith(".content/"))).thenReturn(new DriveStorage.ObjectMetadata(5,"bad"));
            if(failure.equals("sha")) when(storage.sha256At(anyString(),startsWith(".content/"))).thenReturn("bad");
            if(failure.equals("md5")) {row.setContentMd5("expected");}
            assertThrows(ServiceException.class,this::move,failure);
            verify(files,never()).update(any(),any()); verify(files,never()).insert(any(EsFile.class));
            verifyNoInteractions(changes); verify(storage,never()).deleteAt(anyString(),anyString());
            assertEquals("a.txt",row.getFilePath());
        }
    }
    @Test void publicationConflictPreservesSourceAndDoesNotPublishShadowOrEvent() {
        when(files.update(any(),any())).thenReturn(0);
        assertThrows(ServiceException.class,this::move);
        verify(files,never()).insert(any(EsFile.class)); verifyNoInteractions(changes);
        verify(storage,never()).deleteAt(anyString(),anyString()); assertEquals("a.txt",row.getFilePath());
    }
    @Test void occupiedDestinationRejectsBeforeStorage() {
        when(fileService.activeAt("personal",1L,"b.txt")).thenReturn(new EsFile());
        assertThrows(ServiceException.class,this::move); verifyNoInteractions(storage); verify(files,never()).update(any(),any());
    }
    @Test void missingCurrentIdentityIsFailureRatherThanMovingUnregisteredRawObject() {
        when(fileService.lockActiveForPresign("personal",1L,"a.txt")).thenReturn(null);
        assertThrows(ServiceException.class,this::move); verifyNoInteractions(storage,files,changes);
    }
    @Test void wildcardNamesUseLiteralSqlPrefixForDirectoryAndDestinationChecks() {
        row.setContentPath(".content/original");
        service.move("personal", 1L, "users/1/", "a.txt", "a_b%!x");
        var query = ArgumentCaptor.forClass(com.baomidou.mybatisplus.core.conditions.query.LambdaQueryWrapper.class);
        verify(files).exists(query.capture());
        assertTrue(query.getValue().getSqlSegment().contains("ESCAPE '!'") );
        assertTrue(query.getValue().getParamNameValuePairs().containsValue("a!_b!%!!x/%"));
    }

    @Test void nonemptyDirectoryStillRejectsRecursion() {
        row.setDirectory(true); when(files.exists(any())).thenReturn(true);
        assertThrows(ServiceException.class,this::move); verify(files,never()).update(any(),any());
    }
    @Test void emptyDirectoryKeepsMarkerHiddenByShadowWithoutDeletingStorage() {
        row.setDirectory(true); when(storage.listAt("users/1/")).thenReturn(List.of()); move();
        assertEquals("b.txt",row.getFilePath()); verify(files).insert(any(EsFile.class));
        verify(storage,never()).deleteDirectory(anyString(),anyString()); verify(storage,never()).copyAt(anyString(),anyString(),anyString());
    }
    @Test void updateIncludesOriginalIdentityPathAndVersionForConcurrentRestore() {
        row.setContentPath(".content/original"); move();
        var update=ArgumentCaptor.forClass(LambdaUpdateWrapper.class); verify(files).update(isNull(),update.capture());
        String sql=update.getValue().getSqlSegment();
        assertTrue(sql.contains("file_id")); assertTrue(sql.contains("file_path")); assertTrue(sql.contains("version_id"));
        assertTrue(update.getValue().getParamNameValuePairs().containsValue(2L));
    }
}
