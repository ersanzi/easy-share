package org.dromara.easyshare.drive;

import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.mapper.EsPurgedContentMapper;
import org.dromara.easyshare.drive.service.PurgedContentCleanupService;
import org.dromara.easyshare.drive.service.PurgedContentJanitor;
import org.junit.jupiter.api.Test;

import java.util.List;

import static org.mockito.ArgumentMatchers.*;
import static org.mockito.Mockito.*;

class PurgedContentJanitorTest {
    private final EsPurgedContentMapper mapper = mock(EsPurgedContentMapper.class);
    private final PurgedContentCleanupService cleanup = mock(PurgedContentCleanupService.class);
    private final PurgedContentJanitor janitor = new PurgedContentJanitor(mapper, cleanup);

    @Test void referencedOrFailingOldRowsCannotStarveLaterCandidatesAndAreRetriedAfterWrap() {
        when(mapper.candidates(0, 100)).thenReturn(List.of(7L, 9L));
        when(mapper.candidates(9, 100)).thenReturn(List.of(11L));
        when(mapper.candidates(11, 100)).thenReturn(List.of());
        when(cleanup.reap(7L)).thenReturn(false);
        when(cleanup.reap(9L)).thenThrow(new ServiceException("存储不可用"));
        when(cleanup.reap(11L)).thenReturn(true);
        janitor.sweep(); janitor.sweep(); janitor.sweep(); janitor.sweep();
        var order = inOrder(mapper, cleanup);
        order.verify(mapper).candidates(0, 100);
        order.verify(cleanup).reap(7L); order.verify(cleanup).reap(9L);
        order.verify(mapper).candidates(9, 100); order.verify(cleanup).reap(11L);
        order.verify(mapper).candidates(11, 100); order.verify(mapper).candidates(0, 100);
        order.verify(cleanup).reap(7L); order.verify(cleanup).reap(9L);
    }

    @Test void queryFailureKeepsCursorForNextAttemptAndDoesNotInventSuccess() {
        when(mapper.candidates(0, 100)).thenReturn(List.of(7L));
        when(mapper.candidates(7, 100)).thenThrow(new ServiceException("数据库不可用")).thenReturn(List.of(8L));
        janitor.sweep(); janitor.sweep(); janitor.sweep();
        verify(mapper, times(2)).candidates(7, 100);
        verify(cleanup).reap(7L); verify(cleanup).reap(8L); verifyNoMoreInteractions(cleanup);
    }

    @Test void oneSweepProcessesOnlyOneBoundedPage() {
        List<Long> ids = java.util.stream.LongStream.rangeClosed(1, 100).boxed().toList();
        when(mapper.candidates(0, 100)).thenReturn(ids);
        janitor.sweep();
        verify(mapper).candidates(0, 100); verifyNoMoreInteractions(mapper);
        verify(cleanup, times(100)).reap(anyLong());
    }

    @Test void emptyQueueDoesNotCallCleanup() {
        when(mapper.candidates(0, 100)).thenReturn(List.of());
        janitor.sweep(); janitor.sweep();
        verify(mapper, times(2)).candidates(0, 100); verifyNoInteractions(cleanup);
    }
}

