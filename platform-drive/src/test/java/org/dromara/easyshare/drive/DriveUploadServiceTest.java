package org.dromara.easyshare.drive;

import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.domain.*;
import org.dromara.easyshare.drive.mapper.EsUploadSessionMapper;
import org.dromara.easyshare.drive.service.*;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.BeforeAll;
import org.junit.jupiter.api.Test;
import org.springframework.util.unit.DataSize;
import java.util.List;
import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.*;
import static org.mockito.Mockito.*;

/** 实际写入与发布之间的失败、重放、越权、同名竞争，均不得改变已发布正文。 */
class DriveUploadServiceTest {
    static final String PREFIX = "users/1/";
    static final String MD5 = "d41d8cd98f00b204e9800998ecf8427e";
    EsUploadSessionMapper mapper;
    DriveStorage storage;
    DriveFileService files;
    SpaceService spaces;
    SpaceUsageService usage;
    DrivePublicationService publication;
    DriveUploadService service;
    static final java.time.LocalDateTime CUTOFF = java.time.LocalDateTime.of(2026, 11, 19, 0, 0);

    @BeforeAll static void metadata() {
        com.baomidou.mybatisplus.core.metadata.TableInfoHelper.initTableInfo(
            new org.apache.ibatis.builder.MapperBuilderAssistant(new com.baomidou.mybatisplus.core.MybatisConfiguration(), ""),
            EsUploadSession.class);
    }

    @BeforeEach void setup() {
        mapper = mock(EsUploadSessionMapper.class); storage = mock(DriveStorage.class);
        files = mock(DriveFileService.class); spaces = mock(SpaceService.class);
        usage = mock(SpaceUsageService.class); publication = mock(DrivePublicationService.class);
        var properties = new DriveProperties(); properties.setPartSize(DataSize.ofMegabytes(8));
        service = new DriveUploadService(mapper, storage, files, spaces, usage, properties, publication);
        when(mapper.insert(any(EsUploadSession.class))).thenAnswer(inv -> {
            inv.<EsUploadSession>getArgument(0).setSessionId(101L); return 1;
        });
        when(mapper.updateById(any(EsUploadSession.class))).thenReturn(1);
        when(mapper.update(any(), any())).thenReturn(1);
        when(spaces.checkPersonalWritable(eq(1L), anyLong())).thenReturn(PREFIX);
        when(storage.createUpload(eq(PREFIX), anyString())).thenReturn("upload-id");
    }

    EsUploadSession session(String mode) {
        var s = new EsUploadSession(); s.setSessionId(101L); s.setSpaceType("personal");
        s.setOwnerId(1L); s.setUploadBy(1L); s.setFilePath("a.txt"); s.setDeclaredSize(0L);
        s.setContentMd5(MD5); s.setExpectedVersion(3L); s.setExpectedFileId(71L);
        s.setUploadMode(mode); s.setStagingPath(".uploads/isolated"); s.setSealedPath(".content/immutable");
        s.setUploadId("upload-id"); s.setStatus(EsUploadSession.STATUS_UPLOADING);
        when(mapper.lockById(101L)).thenReturn(s); when(mapper.selectById(101L)).thenReturn(s);
        when(storage.md5At(PREFIX, s.getSealedPath())).thenReturn(MD5);
        when(publication.publish(s, PREFIX, 0L, MD5)).thenReturn(71L);
        return s;
    }

    @Test void captureIdentityEvenWithoutClientVersionAndNeverAdvanceAtPresign() {
        var old = new EsFile(); old.setFileId(71L); old.setVersionId(3L);
        when(files.selectActiveByPath("personal", 1L, "a.txt")).thenReturn(old);
        var created = service.createSingle("personal", 1L, 1L, "a.txt", 0, null, MD5, null);
        assertEquals(71L, created.getExpectedFileId()); assertEquals(3L, created.getExpectedVersion());
        assertTrue(created.getStagingPath().startsWith(".uploads/"));
        assertTrue(created.getSealedPath().startsWith(".content/"));
        assertNotEquals(created.getStagingPath(), created.getSealedPath());
        service.presignSingle(created);
        verify(storage).presignPutAt(PREFIX, created.getStagingPath(), 0L);
        verify(files, never()).registerOnPresign(anyString(), anyLong(), anyLong(), anyString(), anyLong(), any(), any());
        verify(publication, never()).publish(any(), anyString(), anyLong(), anyString());
    }

    @Test void multipartCreatesIndependentDestinationForEachSession() {
        var first = service.create("personal", 1L, 1L, "a.txt", 0, 0L, MD5);
        var second = service.create("personal", 1L, 1L, "a.txt", 0, 0L, MD5);
        assertNotEquals(first.getSealedPath(), second.getSealedPath());
        verify(storage, never()).createUpload(PREFIX, "a.txt");
        verify(storage, never()).abortUpload(anyString(), anyString(), anyString());
    }

    @Test void singleSignsPersistedDeclaredSizeAndRequiresCurrentAccessBeforeSigning() {
        var s = session("single"); s.setDeclaredSize(1024L);
        service.presignSingle(s);
        var order = inOrder(publication, storage);
        order.verify(publication).requireAccess(s);
        order.verify(storage).presignPutAt(PREFIX, s.getStagingPath(), 1024L);
    }

    @Test void revokedSingleAccessCannotIssueAnotherUploadUrl() {
        var s = session("single");
        doThrow(new ServiceException("revoked")).when(publication).requireAccess(s);
        assertThrows(ServiceException.class, () -> service.presignSingle(s));
        verify(storage, never()).presignPutAt(anyString(), anyString(), anyLong());
    }

    @Test void singleRejectsInvalidPersistedSizeAndFinishedSessions() {
        var s = session("single");
        for (Long size : new Long[]{null, -1L}) {
            s.setDeclaredSize(size);
            assertThrows(ServiceException.class, () -> service.presignSingle(s));
        }
        s.setDeclaredSize(0L); s.setStatus(EsUploadSession.STATUS_COMPLETED);
        assertThrows(ServiceException.class, () -> service.presignSingle(s));
        verify(storage, never()).presignPutAt(anyString(), anyString(), anyLong());
    }

    @Test void multipartSignsPersistedFullAndSmallFinalPartLengthsAfterAuthorization() {
        var s = session("multipart");
        long partSize = 8 * 1024 * 1024L;
        s.setPartSize(partSize); s.setDeclaredSize(partSize * 2 + 17);
        service.presignPart(1L, 101L, 1);
        service.presignPart(1L, 101L, 2);
        service.presignPart(1L, 101L, 3);
        var order = inOrder(publication, storage);
        for (int number = 1; number <= 3; number++) {
            order.verify(publication).requireAccess(s);
            order.verify(storage).presignPartAt(PREFIX, s.getSealedPath(), s.getUploadId(), number,
                number == 3 ? 17L : partSize);
        }
        assertThrows(ServiceException.class, () -> service.presignPart(1L, 101L, 4));
        verify(storage, times(3)).presignPartAt(anyString(), anyString(), anyString(), anyInt(), anyLong());
    }

    @Test void multipartRejectsInvalidPersistedShapeAndPartNumbersWithoutIssuingUrl() {
        var s = session("multipart");
        for (Long size : new Long[]{null, -1L, 0L}) {
            s.setDeclaredSize(size); s.setPartSize(8L);
            assertThrows(ServiceException.class, () -> service.presignPart(1L, 101L, 1));
        }
        s.setDeclaredSize(16L);
        for (Long partSize : new Long[]{null, -1L, 0L}) {
            s.setPartSize(partSize);
            assertThrows(ServiceException.class, () -> service.presignPart(1L, 101L, 1));
        }
        s.setPartSize(8L);
        for (int number : new int[]{Integer.MIN_VALUE, 0, 3, 10001, Integer.MAX_VALUE})
            assertThrows(ServiceException.class, () -> service.presignPart(1L, 101L, number));
        verify(storage, never()).presignPartAt(anyString(), anyString(), anyString(), anyInt(), anyLong());
    }

    @Test void multipartLengthArithmeticHandlesLongMaxAndTenThousandPartBoundary() {
        var s = session("multipart"); s.setDeclaredSize(Long.MAX_VALUE);
        s.setPartSize(Long.MAX_VALUE / 2 + 1);
        service.presignPart(1L, 101L, 2);
        verify(storage).presignPartAt(PREFIX, s.getSealedPath(), s.getUploadId(), 2, Long.MAX_VALUE / 2);
        s.setPartSize(1L); s.setDeclaredSize(10000L);
        service.presignPart(1L, 101L, 10000);
        verify(storage).presignPartAt(PREFIX, s.getSealedPath(), s.getUploadId(), 10000, 1L);
        s.setDeclaredSize(10001L);
        assertThrows(ServiceException.class, () -> service.presignPart(1L, 101L, 10001));
        verify(storage, times(2)).presignPartAt(anyString(), anyString(), anyString(), anyInt(), anyLong());
    }

    @Test void foreignAndRevokedMultipartSessionsNeverReachPresigner() {
        var s = session("multipart"); s.setDeclaredSize(16L); s.setPartSize(8L);
        assertThrows(ServiceException.class, () -> service.presignPart(2L, 101L, 1));
        doThrow(new ServiceException("revoked")).when(publication).requireAccess(s);
        assertThrows(ServiceException.class, () -> service.presignPart(1L, 101L, 1));
        verify(storage, never()).presignPartAt(anyString(), anyString(), anyString(), anyInt(), anyLong());
    }

    @Test void rejectUnregisteredLegacyContentRatherThanOverwriteWithoutHistory() {
        when(storage.metadataAt(PREFIX, "a.txt")).thenReturn(new DriveStorage.ObjectMetadata(0, MD5));
        assertThrows(ServiceException.class, () -> service.create("personal", 1L, 1L, "a.txt", 0));
        verify(mapper, never()).insert(any(EsUploadSession.class));
    }

    @Test void singleSealsThenHashesThenPublishesAndReplayDoesNotCopyAgain() {
        var s = session("single");
        when(storage.metadataAt(PREFIX, s.getSealedPath())).thenReturn(null, new DriveStorage.ObjectMetadata(0, MD5));
        assertEquals(71L, service.complete(1L, 101L, List.of()));
        assertEquals(71L, service.complete(1L, 101L, List.of()));
        var order = inOrder(storage, publication, mapper);
        order.verify(storage).copyAt(PREFIX, s.getStagingPath(), s.getSealedPath());
        order.verify(storage).md5At(PREFIX, s.getSealedPath());
        order.verify(publication).publish(s, PREFIX, 0L, MD5);
        order.verify(mapper).updateById(s);
        verify(storage, times(1)).copyAt(anyString(), anyString(), anyString());
        verify(publication, times(1)).publish(any(), anyString(), anyLong(), anyString());
        assertEquals(71L, s.getCommittedFileId());
    }

    @Test void unknownCompleteOutcomeReusesSealedObjectWithoutOverwritingIt() {
        var s = session("multipart");
        when(storage.metadataAt(PREFIX, s.getSealedPath())).thenReturn(new DriveStorage.ObjectMetadata(0, MD5));
        var parts = List.of(new DriveStorage.UploadPart(1, "etag"));
        assertEquals(71L, service.complete(1L, 101L, parts));
        verify(storage, never()).completeUpload(anyString(), anyString(), anyString(), anyList());
        assertThrows(ServiceException.class, () -> service.complete(1L, 101L,
            List.of(new DriveStorage.UploadPart(1, "changed"))));
    }

    @Test void multipartCompletesOnlyItsSealedDestinationThenPublishes() {
        var s = session("multipart"); var parts = List.of(new DriveStorage.UploadPart(1, "etag"));
        when(storage.metadataAt(PREFIX, s.getSealedPath())).thenReturn(null, new DriveStorage.ObjectMetadata(0, MD5));
        service.complete(1L, 101L, parts);
        var order = inOrder(storage, publication);
        order.verify(storage).completeUpload(PREFIX, s.getSealedPath(), "upload-id", parts);
        order.verify(storage).md5At(PREFIX, s.getSealedPath());
        order.verify(publication).publish(s, PREFIX, 0, MD5);
    }

    @Test void corruptSizeOrHashNeverReachesPublication() {
        var s = session("single");
        when(storage.metadataAt(PREFIX, s.getSealedPath())).thenReturn(new DriveStorage.ObjectMetadata(1, MD5));
        assertThrows(ServiceException.class, () -> service.complete(1L, 101L, List.of()));
        when(storage.metadataAt(PREFIX, s.getSealedPath())).thenReturn(new DriveStorage.ObjectMetadata(0, MD5));
        when(storage.md5At(PREFIX, s.getSealedPath())).thenReturn("ffffffffffffffffffffffffffffffff");
        assertThrows(ServiceException.class, () -> service.complete(1L, 101L, List.of()));
        verify(publication, never()).publish(any(), anyString(), anyLong(), anyString());
        verify(mapper, never()).updateById(any(EsUploadSession.class));
    }

    @Test void storageFailureDoesNotMarkCompleteOrPublish() {
        var s = session("single"); doThrow(new ServiceException("offline")).when(storage)
            .copyAt(PREFIX, s.getStagingPath(), s.getSealedPath());
        assertThrows(ServiceException.class, () -> service.complete(1L, 101L, List.of()));
        verify(publication, never()).publish(any(), anyString(), anyLong(), anyString());
        verify(mapper, never()).updateById(any(EsUploadSession.class));
    }

    @Test void ownershipAndRevokedAccessCheckedBeforeTouchingBytes() {
        var s = session("single");
        assertThrows(ServiceException.class, () -> service.complete(2L, 101L, List.of()));
        assertThrows(ServiceException.class, () -> service.abort(2L, 101L));
        doThrow(new ServiceException("revoked")).when(publication).requireAccess(s);
        assertThrows(ServiceException.class, () -> service.complete(1L, 101L, List.of()));
        verifyNoInteractions(storage);
    }

    @Test void oldSessionAndInvalidPartOrderCannotPublish() {
        var s = session("multipart");
        assertThrows(ServiceException.class, () -> service.complete(1L, 101L, List.of()));
        assertThrows(ServiceException.class, () -> service.complete(1L, 101L, List.of(new DriveStorage.UploadPart(2, "e"))));
        s.setUploadMode(null);
        assertThrows(ServiceException.class, () -> service.complete(1L, 101L, List.of()));
        verifyNoInteractions(storage);
    }

    @Test void completedSessionReturnsItsOwnFileIdentityEvenAfterPathRecreated() {
        var s = session("single");
        when(storage.metadataAt(PREFIX, s.getSealedPath())).thenReturn(new DriveStorage.ObjectMetadata(0, MD5));
        service.complete(1L, 101L, List.of());
        when(files.fileIdOfPath("personal", 1L, "a.txt")).thenReturn(999L);
        assertEquals(71L, service.complete(1L, 101L, List.of()));
    }


    /** 截止时刻固定，边界必须严格早于七天；测试不依赖睡眠或系统时区。 */
    EsUploadSession expiredSession(String mode) {
        var s = session(mode); s.setCreateTime(CUTOFF.minusSeconds(1)); return s;
    }

    @Test void reapExpiredSkipsMissingUndatedAndStillResumableSessions() {
        when(mapper.lockById(101L)).thenReturn(null);
        assertFalse(service.reapExpired(101L, CUTOFF));
        var s = session("single");
        for (var created : new java.time.LocalDateTime[]{null, CUTOFF, CUTOFF.plusNanos(1)}) {
            s.setCreateTime(created); assertFalse(service.reapExpired(101L, CUTOFF));
        }
        verifyNoInteractions(storage, usage, publication);
        verify(mapper, never()).updateById(any(EsUploadSession.class)); verify(mapper, never()).update(any(), any());
    }

    @Test void reapExpiredSingleAbortsReceiptThenDeletesOnlyStagingAndClearsCandidateMarker() {
        var s = expiredSession("single");
        assertTrue(service.reapExpired(101L, CUTOFF)); assertEquals(EsUploadSession.STATUS_ABORTED, s.getStatus());
        var update = org.mockito.ArgumentCaptor.forClass(com.baomidou.mybatisplus.core.conditions.update.LambdaUpdateWrapper.class);
        var order = inOrder(mapper, storage, usage);
        order.verify(mapper).lockById(101L); order.verify(mapper).updateById(s);
        order.verify(storage).deleteAt(PREFIX, ".uploads/isolated");
        order.verify(mapper).update(isNull(), update.capture()); order.verify(usage).invalidate(PREFIX);
        assertTrue(update.getValue().getSqlSet().contains("staging_path"));
        assertFalse(update.getValue().getSqlSet().contains("sealed_path"));
        assertFalse(update.getValue().getSqlSet().contains("completion_digest"));
        assertTrue(update.getValue().getSqlSegment().contains("session_id"));
        assertTrue(update.getValue().getParamNameValuePairs().containsValue(101L));
        assertTrue(update.getValue().getParamNameValuePairs().containsValue(null));
        verify(storage, never()).abortUpload(anyString(), anyString(), anyString());
        verify(storage, never()).deleteAt(PREFIX, s.getSealedPath()); verify(storage, never()).deleteAt(PREFIX, s.getFilePath());
        verifyNoInteractions(publication, files);
    }

    @Test void reapExpiredMultipartAbortsOnlyItsOwnUploadBeforeClearingStaging() {
        var s = expiredSession("multipart"); assertTrue(service.reapExpired(101L, CUTOFF));
        var order = inOrder(mapper, storage);
        order.verify(mapper).lockById(101L);
        order.verify(storage).abortUpload(PREFIX, s.getSealedPath(), s.getUploadId());
        order.verify(mapper).updateById(s); order.verify(storage).deleteAt(PREFIX, s.getStagingPath());
        order.verify(mapper).update(any(), any());
        verify(storage, never()).deleteAt(PREFIX, s.getSealedPath());
        verify(storage, never()).deleteAt(PREFIX, s.getFilePath());
    }

    @Test void reapExpiredCompletedSessionsKeepPublishedContentAndCompletionReceipt() {
        for (String mode : List.of("single", "multipart")) {
            setup(); var s = expiredSession(mode); s.setStatus(EsUploadSession.STATUS_COMPLETED);
            s.setCommittedFileId(71L); s.setCompletionDigest("confirmed-request");
            assertTrue(service.reapExpired(101L, CUTOFF));
            assertEquals(EsUploadSession.STATUS_COMPLETED, s.getStatus()); assertEquals(71L, s.getCommittedFileId());
            assertEquals("confirmed-request", s.getCompletionDigest()); assertEquals(".content/immutable", s.getSealedPath());
            verify(storage).deleteAt(PREFIX, ".uploads/isolated");
            verify(storage, never()).abortUpload(anyString(), anyString(), anyString());
            verify(storage, never()).deleteAt(PREFIX, s.getSealedPath());
            verify(mapper, never()).updateById(any(EsUploadSession.class));
            verify(mapper, never()).deleteById(any(java.io.Serializable.class));
            verifyNoInteractions(publication);
        }
    }

    @Test void reapExpiredAlreadyAbortedReceiptDoesNotAbortMultipartTwice() {
        var s = expiredSession("multipart"); s.setStatus(EsUploadSession.STATUS_ABORTED);
        assertTrue(service.reapExpired(101L, CUTOFF));
        verify(storage, never()).abortUpload(anyString(), anyString(), anyString());
        verify(mapper, never()).updateById(any(EsUploadSession.class));
        verify(storage).deleteAt(PREFIX, s.getStagingPath()); verify(mapper).update(any(), any());
    }

    @Test void reapExpiredAbortFailureDoesNotAdvanceStateOrForgetCandidate() {
        var s = expiredSession("multipart");
        doThrow(new ServiceException("storage unavailable")).when(storage).abortUpload(PREFIX, s.getSealedPath(), s.getUploadId());
        assertThrows(ServiceException.class, () -> service.reapExpired(101L, CUTOFF));
        assertEquals(EsUploadSession.STATUS_UPLOADING, s.getStatus()); assertEquals(".uploads/isolated", s.getStagingPath());
        verify(mapper, never()).updateById(any(EsUploadSession.class)); verify(mapper, never()).update(any(), any());
        verify(storage, never()).deleteAt(anyString(), anyString()); verifyNoInteractions(usage);
    }

    @Test void reapExpiredStateWriteFailureStopsBeforeAnyObjectDeletion() {
        expiredSession("multipart"); when(mapper.updateById(any(EsUploadSession.class))).thenReturn(0);
        assertThrows(ServiceException.class, () -> service.reapExpired(101L, CUTOFF));
        verify(storage, never()).deleteAt(anyString(), anyString());
        verify(mapper, never()).update(any(), any()); verifyNoInteractions(usage);
    }

    @Test void reapExpiredStagingDeleteFailureRollsBackAndKeepsRetryMarker() throws Exception {
        var s = expiredSession("single");
        doThrow(new ServiceException("delete unavailable")).when(storage).deleteAt(PREFIX, s.getStagingPath());
        java.sql.Connection connection = mock(java.sql.Connection.class);
        DriveUploadService transactional = transactionalService(connection);
        assertThrows(ServiceException.class, () -> transactional.reapExpired(101L, CUTOFF));
        verify(connection).rollback(); verify(connection, never()).commit();
        verify(mapper, never()).update(any(), any()); verifyNoInteractions(usage);
        verify(storage, never()).deleteAt(PREFIX, s.getSealedPath());
        assertEquals(".uploads/isolated", s.getStagingPath());
    }

    @Test void reapExpiredMustRejectZeroRowCleanupMarkerWrite() {
        var s = expiredSession("single"); s.setStatus(EsUploadSession.STATUS_COMPLETED);
        when(mapper.update(any(), any())).thenReturn(0);
        assertThrows(ServiceException.class, () -> service.reapExpired(101L, CUTOFF),
            "未保存清理标记不能返回成功，否则最早100项会阻塞后续清理");
        verifyNoInteractions(usage);
        assertEquals(EsUploadSession.STATUS_COMPLETED, s.getStatus());
        verify(storage, never()).deleteAt(PREFIX, s.getSealedPath());
    }

    @Test void reapExpiredCleanupMarkerExceptionRollsBackWithoutDeletingPublishedContent() throws Exception {
        var s = expiredSession("single"); s.setStatus(EsUploadSession.STATUS_COMPLETED);
        when(mapper.update(any(), any())).thenThrow(new ServiceException("database unavailable"));
        java.sql.Connection connection = mock(java.sql.Connection.class);
        DriveUploadService transactional = transactionalService(connection);
        assertThrows(ServiceException.class, () -> transactional.reapExpired(101L, CUTOFF));
        verify(connection).rollback(); verify(connection, never()).commit();
        verifyNoInteractions(usage); verify(storage, never()).deleteAt(PREFIX, s.getSealedPath());
        verify(storage, never()).abortUpload(anyString(), anyString(), anyString());
    }

    @Test void reapExpiredNeverDeletesContentOrLogicalPathEvenIfStoredAsStaging() {
        for (String path : List.of(".content/immutable", "a.txt", ".versions/history")) {
            setup(); var s = expiredSession("single"); s.setStatus(EsUploadSession.STATUS_COMPLETED); s.setStagingPath(path);
            assertTrue(service.reapExpired(101L, CUTOFF));
            verify(storage, never()).deleteAt(anyString(), anyString());
            verify(storage, never()).abortUpload(anyString(), anyString(), anyString());
        }
    }

    @Test void reapExpiredSharedSessionUsesSharedPrefixAndDoesNotTouchPersonalNamespace() {
        var s = expiredSession("multipart"); s.setSpaceType(EsUploadSession.TYPE_SHARED); s.setOwnerId(0L);
        assertTrue(service.reapExpired(101L, CUTOFF));
        verify(storage).abortUpload("shared/", s.getSealedPath(), s.getUploadId());
        verify(storage).deleteAt("shared/", s.getStagingPath()); verify(usage).invalidate("shared/");
        verify(storage, never()).deleteAt(eq(PREFIX), anyString());
    }

    @Test void reapExpiredRejectsUnrecognizedLegacyProtocolBeforeStorageMutation() {
        var s = expiredSession("multipart"); s.setUploadMode(null);
        assertThrows(ServiceException.class, () -> service.reapExpired(101L, CUTOFF));
        verifyNoInteractions(storage, usage); verify(mapper, never()).updateById(any(EsUploadSession.class));
        verify(mapper, never()).update(any(), any());
    }

    private DriveUploadService transactionalService(java.sql.Connection connection) throws Exception {
        javax.sql.DataSource dataSource = mock(javax.sql.DataSource.class);
        when(dataSource.getConnection()).thenReturn(connection); when(connection.getAutoCommit()).thenReturn(true);
        var proxy = new org.springframework.aop.framework.ProxyFactory(service); proxy.setProxyTargetClass(true);
        proxy.addAdvice(new org.springframework.transaction.interceptor.TransactionInterceptor(
            new org.springframework.jdbc.datasource.DataSourceTransactionManager(dataSource),
            new org.springframework.transaction.annotation.AnnotationTransactionAttributeSource()));
        return (DriveUploadService) proxy.getProxy();
    }

    @Test void bothMutatingEndpointsHaveRealTransactionBoundary() throws Exception {
        assertNotNull(DriveUploadService.class.getMethod("complete", Long.class, long.class, List.class)
            .getAnnotation(org.springframework.transaction.annotation.Transactional.class));
        assertNotNull(DriveUploadService.class.getMethod("abort", Long.class, long.class)
            .getAnnotation(org.springframework.transaction.annotation.Transactional.class));
    }
}
