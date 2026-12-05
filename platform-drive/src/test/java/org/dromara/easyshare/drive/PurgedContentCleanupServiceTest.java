package org.dromara.easyshare.drive;

import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.domain.EsFile;
import org.dromara.easyshare.drive.mapper.EsPermissionWriteMapper;
import org.dromara.easyshare.drive.mapper.EsPurgedContentMapper;
import org.dromara.easyshare.drive.service.PurgedContentCleanupService;
import org.dromara.easyshare.drive.service.SpaceUsageService;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.jdbc.datasource.DataSourceTransactionManager;
import org.springframework.transaction.TransactionDefinition;
import org.springframework.transaction.support.TransactionSynchronizationManager;
import org.springframework.transaction.support.TransactionTemplate;

import javax.sql.DataSource;
import java.sql.Connection;
import java.util.List;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.*;
import static org.mockito.Mockito.*;

/** 真实 Spring 事务提交/回滚配合 JDBC 替身；对象与引用映射由故障可控的 mock 提供。 */
class PurgedContentCleanupServiceTest {
    private static final String CONTENT = ".content/11111111-1111-4111-8111-111111111111";
    private static final String SNAPSHOT = ".recycle/batch-1/7/v3";
    private static final String PREFIX = DriveKeys.userPrefix(1L);
    private EsPurgedContentMapper mapper;
    private EsPermissionWriteMapper locks;
    private DriveStorage storage;
    private SpaceUsageService usage;
    private PurgedContentCleanupService service;
    private DataSource dataSource;
    private DataSourceTransactionManager manager;
    private Connection connection;
    private EsFile row;

    @BeforeEach void setup() throws Exception {
        mapper = mock(EsPurgedContentMapper.class); locks = mock(EsPermissionWriteMapper.class);
        storage = mock(DriveStorage.class); usage = mock(SpaceUsageService.class);
        dataSource = mock(DataSource.class); connection = connection();
        when(dataSource.getConnection()).thenReturn(connection);
        manager = new DataSourceTransactionManager(dataSource);
        service = new PurgedContentCleanupService(mapper, locks, storage, usage, manager);
        when(locks.lockGuard()).thenReturn(1);
        row = new EsFile(); row.setFileId(7L); row.setSpaceType(EsFile.TYPE_PERSONAL); row.setOwnerId(1L);
        row.setFilePath("docs/reused.txt"); row.setDirectory(false); row.setState(EsFile.STATE_PURGED);
        row.setContentPath(CONTENT); row.setRecycleBatchId("batch-1"); row.setRecycleSnapshotVersion(3L);
        row.setRecycleStoragePath(SNAPSHOT);
        when(mapper.lockPurged(7L)).thenReturn(row);
        when(mapper.referenced(anyString(), anyLong(), anyString())).thenReturn(false);
        when(mapper.clearContent(anyLong(), anyString())).thenReturn(1);
        when(mapper.clearRecycle(anyLong(), anyString())).thenReturn(1);
    }

    @Test void deletesOnlyAfterOriginalCommitInIndependentTransactionAndPreservesTombstone() throws Exception {
        Connection cleanupConnection = connection();
        when(dataSource.getConnection()).thenReturn(connection, cleanupConnection);
        new TransactionTemplate(manager).executeWithoutResult(status -> {
            service.scheduleAfterCommit(List.of(7L));
            verifyNoInteractions(locks, mapper, storage);
        });
        var order = inOrder(connection, cleanupConnection, locks, mapper, storage, usage);
        order.verify(connection).commit();
        order.verify(cleanupConnection).setAutoCommit(false);
        order.verify(locks).lockGuard(); order.verify(mapper).lockPurged(7L);
        order.verify(mapper).referenced(EsFile.TYPE_PERSONAL, 1L, CONTENT);
        order.verify(mapper).referenced(EsFile.TYPE_PERSONAL, 1L, SNAPSHOT);
        order.verify(storage).deleteAt(PREFIX, CONTENT); order.verify(storage).metadataAt(PREFIX, CONTENT);
        order.verify(mapper).clearContent(7L, CONTENT);
        order.verify(storage).deleteAt(PREFIX, SNAPSHOT); order.verify(storage).metadataAt(PREFIX, SNAPSHOT);
        order.verify(mapper).clearRecycle(7L, SNAPSHOT);
        order.verify(cleanupConnection).commit(); order.verify(usage).invalidate(PREFIX);
        assertEquals("docs/reused.txt", row.getFilePath()); assertEquals(EsFile.STATE_PURGED, row.getState());
        verifyNoMoreInteractions(storage);
        verify(connection, never()).rollback(); verify(cleanupConnection, never()).rollback();
    }

    @Test void originalRollbackDiscardsCleanupHookAndNeverDestroysBytes() throws Exception {
        assertThrows(ServiceException.class, () -> new TransactionTemplate(manager).executeWithoutResult(status -> {
            service.scheduleAfterCommit(List.of(7L));
            throw new ServiceException("purge事务后续失败");
        }));
        verify(connection).rollback(); verify(connection, never()).commit();
        verifyNoInteractions(locks, mapper, storage, usage);
    }

    @Test void rollbackOnlyAlsoDiscardsCleanupAndRegistrationNeedsRealTransaction() throws Exception {
        assertThrows(ServiceException.class, () -> service.scheduleAfterCommit(List.of(7L)));
        TransactionSynchronizationManager.initSynchronization();
        try { assertThrows(ServiceException.class, () -> service.scheduleAfterCommit(List.of(7L))); }
        finally { TransactionSynchronizationManager.clearSynchronization(); }
        new TransactionTemplate(manager).executeWithoutResult(status -> {
            service.scheduleAfterCommit(List.of(7L)); status.setRollbackOnly();
        });
        verify(connection).rollback(); verifyNoInteractions(locks, mapper, storage, usage);
    }

    @Test void afterCommitFailureCannotTurnCommittedPurgeIntoRollbackAndOtherFilesContinue() throws Exception {
        Connection failedCleanup = connection(), nextCleanup = connection();
        when(dataSource.getConnection()).thenReturn(connection, failedCleanup, nextCleanup);
        doThrow(new ServiceException("S3不可用")).when(storage).deleteAt(PREFIX, CONTENT);
        assertDoesNotThrow(() -> new TransactionTemplate(manager).executeWithoutResult(status ->
            service.scheduleAfterCommit(List.of(7L, 8L))));
        verify(connection).commit(); verify(connection, never()).rollback();
        verify(failedCleanup).rollback(); verify(mapper).lockPurged(8L); verify(nextCleanup).commit();
        verify(mapper, never()).clearContent(anyLong(), anyString());
        verify(mapper, never()).clearRecycle(anyLong(), anyString());
    }

    @Test void referencedContentSurvivesButUnreferencedOwnedSnapshotCanBeReclaimed() {
        when(mapper.referenced(EsFile.TYPE_PERSONAL, 1L, CONTENT)).thenReturn(true);
        assertTrue(service.reap(7L));
        verify(storage, never()).deleteAt(PREFIX, CONTENT); verify(mapper, never()).clearContent(anyLong(), anyString());
        verify(storage).deleteAt(PREFIX, SNAPSHOT); verify(mapper).clearRecycle(7L, SNAPSHOT);
        verify(storage, never()).deleteAt(PREFIX, row.getFilePath());
    }

    @Test void allLiveReferencesKeepRetryMarkersAndNoCapacityIsCredited() {
        when(mapper.referenced(anyString(), anyLong(), anyString())).thenReturn(true);
        assertFalse(service.reap(7L));
        verifyNoInteractions(storage, usage);
        verify(mapper, never()).clearContent(anyLong(), anyString());
        verify(mapper, never()).clearRecycle(anyLong(), anyString());
    }

    @Test void referencedSnapshotDoesNotBlockIndependentContentCleanup() {
        when(mapper.referenced(EsFile.TYPE_PERSONAL, 1L, SNAPSHOT)).thenReturn(true);
        assertTrue(service.reap(7L));
        verify(storage).deleteAt(PREFIX, CONTENT); verify(mapper).clearContent(7L, CONTENT);
        verify(storage, never()).deleteAt(PREFIX, SNAPSHOT); verify(mapper, never()).clearRecycle(anyLong(), anyString());
    }

    @Test void unknownOrFailedSecondReferenceQueryStopsBeforeEitherDelete() throws Exception {
        when(mapper.referenced(EsFile.TYPE_PERSONAL, 1L, SNAPSHOT)).thenReturn(null)
            .thenThrow(new ServiceException("引用查询失败"));
        assertThrows(ServiceException.class, () -> service.reap(7L));
        assertThrows(ServiceException.class, () -> service.reap(7L));
        verify(connection, times(2)).rollback(); verifyNoInteractions(storage, usage);
    }

    @Test void storageDeleteFailureRetainsMarkersAndLaterRetryCanFinish() throws Exception {
        doThrow(new ServiceException("删除超时")).doNothing().when(storage).deleteAt(PREFIX, CONTENT);
        assertThrows(ServiceException.class, () -> service.reap(7L));
        verify(mapper, never()).clearContent(anyLong(), anyString());
        verify(mapper, never()).clearRecycle(anyLong(), anyString());
        assertTrue(service.reap(7L));
        verify(storage, times(2)).deleteAt(PREFIX, CONTENT); verify(storage).deleteAt(PREFIX, SNAPSHOT);
        verify(connection).rollback(); verify(connection).commit();
        verify(usage, times(2)).invalidate(PREFIX);
    }

    @Test void successfulDeleteWithRemainingObjectOrFailedHeadCannotForgetRetryMarker() throws Exception {
        when(storage.metadataAt(PREFIX, CONTENT)).thenReturn(new DriveStorage.ObjectMetadata(3, "still-present"))
            .thenThrow(new ServiceException("HEAD不可用"));
        assertThrows(ServiceException.class, () -> service.reap(7L));
        assertThrows(ServiceException.class, () -> service.reap(7L));
        verify(mapper, never()).clearContent(anyLong(), anyString());
        verify(storage, never()).deleteAt(PREFIX, SNAPSHOT); verify(connection, times(2)).rollback();
    }

    @Test void failedMarkerUpdateRollsBackAndAlreadyAbsentObjectIsRetriedIdempotently() throws Exception {
        when(mapper.clearContent(7L, CONTENT)).thenReturn(0, 1);
        assertThrows(ServiceException.class, () -> service.reap(7L));
        assertEquals(CONTENT, row.getContentPath());
        assertTrue(service.reap(7L));
        verify(storage, times(2)).deleteAt(PREFIX, CONTENT);
        verify(connection).rollback(); verify(connection).commit();
        verify(storage, never()).deleteAt(PREFIX, "docs/reused.txt");
    }

    @Test void partialFailureRollsBackBothMarkersAndSafelyRepeatsFirstDelete() throws Exception {
        when(mapper.clearRecycle(7L, SNAPSHOT)).thenThrow(new ServiceException("快照标记写入失败")).thenReturn(1);
        assertThrows(ServiceException.class, () -> service.reap(7L));
        assertTrue(service.reap(7L));
        verify(storage, times(2)).deleteAt(PREFIX, CONTENT); verify(storage, times(2)).deleteAt(PREFIX, SNAPSHOT);
        verify(connection).rollback(); verify(connection).commit();
        verify(usage, times(2)).invalidate(PREFIX);
    }

    @Test void failedGuardOrBusyRowNeverReachesReferencesOrStorage() {
        when(locks.lockGuard()).thenReturn(0, 1);
        assertThrows(ServiceException.class, () -> service.reap(7L)); verifyNoInteractions(mapper, storage);
        when(mapper.lockPurged(7L)).thenThrow(new ServiceException("NOWAIT冲突"));
        assertThrows(ServiceException.class, () -> service.reap(7L));
        verify(mapper, never()).referenced(anyString(), anyLong(), anyString()); verifyNoInteractions(storage, usage);
    }

    @Test void missingOrChangedIdentityAndLifecycleCannotDeleteAnything() {
        when(mapper.lockPurged(7L)).thenReturn(null); assertFalse(service.reap(7L));
        when(mapper.lockPurged(7L)).thenReturn(row);
        for (String state : new String[]{EsFile.STATE_ACTIVE, EsFile.STATE_RECYCLED, null}) {
            row.setState(state); assertThrows(ServiceException.class, () -> service.reap(7L));
        }
        row.setState(EsFile.STATE_PURGED); row.setFileId(8L);
        assertThrows(ServiceException.class, () -> service.reap(7L)); verifyNoInteractions(storage, usage);
    }

    @Test void rawLegacyAndTraversingOrForeignKeysAreNeverDeleted() {
        for (String key : new String[]{"docs/reused.txt", ".content/../docs/reused.txt", CONTENT + "/", "users/2/" + CONTENT,
            ".content/not-a-server-uuid", ".versions/7-3-backup"}) {
            row.setContentPath(key); assertThrows(ServiceException.class, () -> service.reap(7L), key);
        }
        row.setContentPath(CONTENT);
        for (String key : new String[]{".recycle/batch-2/7/v3", ".recycle/batch-1/8/v3", ".recycle/batch-1/7/v4",
            SNAPSHOT + "/", ".recycle/batch-1/7/../7/v3"}) {
            row.setRecycleStoragePath(key); assertThrows(ServiceException.class, () -> service.reap(7L), key);
        }
        verifyNoInteractions(storage, usage); verify(mapper, never()).referenced(anyString(), anyLong(), anyString());
    }

    @Test void legacyLogicalBodyIsRetainedWhileExclusiveSnapshotIsCleaned() {
        row.setContentPath(null); assertTrue(service.reap(7L));
        verify(storage).deleteAt(PREFIX, SNAPSHOT);
        verify(storage, never()).deleteAt(PREFIX, row.getFilePath()); verify(mapper, never()).clearContent(anyLong(), anyString());
        row.setRecycleStoragePath(null); assertFalse(service.reap(7L));
    }

    @Test void invalidSpaceOrDirectoryReferenceCannotTouchStorage() {
        row.setSpaceType(EsFile.TYPE_SHARED); assertThrows(ServiceException.class, () -> service.reap(7L));
        row.setSpaceType(EsFile.TYPE_PERSONAL); row.setOwnerId(0L); assertThrows(ServiceException.class, () -> service.reap(7L));
        row.setOwnerId(1L); row.setDirectory(true); assertThrows(ServiceException.class, () -> service.reap(7L));
        verifyNoInteractions(storage, usage);
    }

    @Test void sharedCleanupUsesOnlySharedNamespaceAndCommittedReferences() {
        row.setSpaceType(EsFile.TYPE_SHARED); row.setOwnerId(0L);
        assertTrue(service.reap(7L));
        verify(mapper).referenced(EsFile.TYPE_SHARED, 0L, CONTENT);
        verify(mapper).referenced(EsFile.TYPE_SHARED, 0L, SNAPSHOT);
        verify(storage).deleteAt(DriveKeys.sharedPrefix(), CONTENT);
        verify(storage).deleteAt(DriveKeys.sharedPrefix(), SNAPSHOT);
        verify(storage, never()).deleteAt(eq(PREFIX), anyString());
        assertFalse(TransactionSynchronizationManager.isActualTransactionActive());
    }

    @Test void cleanupUsesFreshReadCommittedViewAndCacheFailureCannotMaskStorageOutcome() throws Exception {
        when(connection.getTransactionIsolation()).thenReturn(Connection.TRANSACTION_REPEATABLE_READ);
        doThrow(new ServiceException("缓存暂不可用")).when(usage).invalidate(PREFIX);
        assertTrue(service.reap(7L));
        verify(connection).setTransactionIsolation(TransactionDefinition.ISOLATION_READ_COMMITTED);
        verify(connection).commit(); verify(connection, never()).rollback();
        assertEquals(CONTENT, row.getContentPath(), "mock没有伪造数据库提交，墓碑结构保持可检查");
    }

    @Test void immediateCleanupIsBoundedAndDeduplicatedForLargeBatches() {
        when(mapper.lockPurged(anyLong())).thenReturn(null);
        List<Long> ids = java.util.stream.LongStream.rangeClosed(1, 100).boxed().toList();
        new TransactionTemplate(manager).executeWithoutResult(status -> service.scheduleAfterCommit(ids));
        verify(mapper, times(16)).lockPurged(anyLong());
        verify(mapper, never()).lockPurged(17L);
        clearInvocations(mapper);
        new TransactionTemplate(manager).executeWithoutResult(status -> service.scheduleAfterCommit(List.of(7L, 7L, 8L)));
        verify(mapper).lockPurged(7L); verify(mapper).lockPurged(8L);
    }

    private static Connection connection() throws Exception {
        Connection connection = mock(Connection.class);
        when(connection.getAutoCommit()).thenReturn(true);
        when(connection.getTransactionIsolation()).thenReturn(Connection.TRANSACTION_READ_COMMITTED);
        return connection;
    }
}

