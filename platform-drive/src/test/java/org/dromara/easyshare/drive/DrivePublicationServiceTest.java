package org.dromara.easyshare.drive;

import com.baomidou.mybatisplus.core.MybatisConfiguration;
import com.baomidou.mybatisplus.core.metadata.TableInfoHelper;
import com.baomidou.mybatisplus.core.conditions.update.LambdaUpdateWrapper;
import org.apache.ibatis.builder.MapperBuilderAssistant;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.domain.*;
import org.dromara.easyshare.drive.mapper.EsFileMapper;
import org.dromara.easyshare.drive.service.*;
import org.junit.jupiter.api.*;
import org.springframework.dao.DuplicateKeyException;
import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.*;
import static org.mockito.Mockito.*;

class DrivePublicationServiceTest {
    EsFileMapper mapper; DriveFileService files; FileVersionService versions; DriveChangeLogService changes;
    PermissionWriteService writes; FeaturePermissionService features; SpaceService spaces; FileRoleService roles;
    DrivePublicationService service;
    @BeforeAll static void tables() {
        TableInfoHelper.initTableInfo(new MapperBuilderAssistant(new MybatisConfiguration(), ""), EsFile.class);
    }
    @BeforeEach void setup() {
        mapper = mock(EsFileMapper.class); files = mock(DriveFileService.class); versions = mock(FileVersionService.class);
        changes = mock(DriveChangeLogService.class); writes = mock(PermissionWriteService.class);
        features = mock(FeaturePermissionService.class); spaces = mock(SpaceService.class); roles = mock(FileRoleService.class);
        service = new DrivePublicationService(mapper, files, versions, changes, roles, writes, features, spaces);
        when(features.enabled(1L, "drive")).thenReturn(true);
    }
    EsUploadSession intent(Long id, long version) {
        var s = new EsUploadSession(); s.setUploadBy(1L); s.setSpaceType("personal"); s.setOwnerId(1L);
        s.setFilePath("a.txt"); s.setExpectedFileId(id); s.setExpectedVersion(version); s.setSealedPath(".content/new"); return s;
    }
    EsFile current(long id) {
        var row = new EsFile(); row.setFileId(id); row.setVersionId(3L); row.setFilePath("a.txt");
        row.setContentPath(".content/old"); row.setState("active");
        when(files.lockActiveForPresign("personal", 1L, "a.txt")).thenReturn(row); return row;
    }
    @Test void samePathSameVersionButNewIdentityMustNotOverwrite() {
        current(72L);
        assertThrows(ServiceException.class, () -> service.publish(intent(71L, 3), "users/1/", 0, "hash"));
        verifyNoInteractions(versions, mapper, changes);
    }
    @Test void preservePreviousVersionBeforePublishingZeroLengthBody() {
        current(71L); when(mapper.update(isNull(), any())).thenReturn(1);
        assertEquals(71L, service.publish(intent(71L, 3), "users/1/", 0, "hash"));
        var order = inOrder(writes, files, versions, mapper, changes);
        order.verify(writes).begin(1L);
        order.verify(files).lockActiveForPresign("personal", 1L, "a.txt");
        order.verify(versions).snapshot(1L, "personal", 1L, "users/1/", "a.txt");
        var update = org.mockito.ArgumentCaptor.forClass(LambdaUpdateWrapper.class);
        order.verify(mapper).update(isNull(), update.capture());
        assertTrue(update.getValue().getSqlSet().contains("content_path"));
        assertTrue(update.getValue().getSqlSet().contains("file_size"));
        assertTrue(update.getValue().getParamNameValuePairs().containsValue(0L));
        assertTrue(update.getValue().getSqlSegment().contains("state"));
        assertTrue(update.getValue().getSqlSegment().contains("version_id"));
        order.verify(changes).record(eq("personal"), eq(1L), eq("updated"), any(), eq(71L), eq("a.txt"), isNull());
    }
    @Test void lostCasDoesNotReportSuccessOrWriteChangeEvent() {
        current(71L); when(mapper.update(isNull(), any())).thenReturn(0);
        assertThrows(ServiceException.class, () -> service.publish(intent(71L, 3), "users/1/", 2, "hash"));
        verifyNoInteractions(changes);
    }
    @Test void competingNewFileInsertIsNotSwallowedAsSuccessfulUpload() {
        when(mapper.insert(any(EsFile.class))).thenThrow(new DuplicateKeyException("duplicate"));
        assertThrows(ServiceException.class, () -> service.publish(intent(null, 0), "users/1/", 2, "hash"));
        verifyNoInteractions(changes);
    }
    @Test void secondNewUploadReturnsLegacyConflictMarkerAndPreservesWinner() {
        when(mapper.insert(any(EsFile.class))).thenAnswer(invocation -> {
            EsFile row = invocation.getArgument(0); row.setFileId(71L); return 1;
        });
        var first = intent(null, 0); first.setSealedPath(".content/winner");
        assertEquals(71L, service.publish(first, "users/1/", 2, "winner-hash"));
        var inserted = org.mockito.ArgumentCaptor.forClass(EsFile.class);
        verify(mapper).insert(inserted.capture());
        EsFile winner = inserted.getValue();
        when(files.lockActiveForPresign("personal", 1L, "a.txt")).thenReturn(winner);

        var error = assertThrows(ServiceException.class,
            () -> service.publish(intent(null, 0), "users/1/", 3, "loser-hash"));
        // 桌面端、WebDAV 与任务错误分类依赖此标记，才能保存为冲突副本。
        assertTrue(error.getMessage().contains("版本已过期"));
        assertTrue(error.getMessage().contains("旧内容已保留"));
        assertEquals(".content/winner", winner.getContentPath());
        assertEquals("winner-hash", winner.getContentMd5());
        assertEquals(1L, winner.getVersionId());
        verify(mapper, times(1)).insert(any(EsFile.class));
        verify(changes, times(1)).record(eq("personal"), eq(1L), eq("created"), same(winner), eq(71L), eq("a.txt"), isNull());
        verifyNoInteractions(versions);
    }
    @Test void revokedFeatureCannotChangeMetadata() {
        when(features.enabled(1L, "drive")).thenReturn(false);
        assertThrows(ServiceException.class, () -> service.publish(intent(null, 0), "users/1/", 2, "hash"));
        verifyNoInteractions(files, versions, mapper, changes);
    }
    @Test void snapshotFailurePreservesPublishedRow() {
        current(71L);
        doThrow(new ServiceException("snapshot failed")).when(versions).snapshot(anyLong(), anyString(), anyLong(), anyString(), anyString());
        assertThrows(ServiceException.class, () -> service.publish(intent(71L, 3), "users/1/", 2, "hash"));
        verifyNoInteractions(mapper, changes);
    }
}
