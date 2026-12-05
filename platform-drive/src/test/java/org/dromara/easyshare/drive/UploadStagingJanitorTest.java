package org.dromara.easyshare.drive;

import com.baomidou.mybatisplus.core.MybatisConfiguration;
import com.baomidou.mybatisplus.core.conditions.query.LambdaQueryWrapper;
import com.baomidou.mybatisplus.core.metadata.TableInfoHelper;
import org.apache.ibatis.builder.MapperBuilderAssistant;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.domain.EsUploadSession;
import org.dromara.easyshare.drive.mapper.EsUploadSessionMapper;
import org.dromara.easyshare.drive.service.DriveUploadService;
import org.dromara.easyshare.drive.service.UploadStagingJanitor;
import org.junit.jupiter.api.BeforeAll;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;

import java.time.LocalDateTime;
import java.util.List;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.*;
import static org.mockito.Mockito.*;

/** 调度仅选择有界过期候选，逐项事务由上传服务处理；单项故障不能阻断其他会话。 */
class UploadStagingJanitorTest {
    private EsUploadSessionMapper sessions;
    private DriveUploadService uploads;
    private UploadStagingJanitor janitor;

    @BeforeAll static void metadata() {
        TableInfoHelper.initTableInfo(new MapperBuilderAssistant(new MybatisConfiguration(), ""), EsUploadSession.class);
    }
    @BeforeEach void setup() {
        sessions = mock(EsUploadSessionMapper.class);
        uploads = mock(DriveUploadService.class);
        janitor = new UploadStagingJanitor(sessions, uploads);
    }

    @Test void queryUsesSevenDayStrictCutoffAndBoundedStableOrder() {
        when(sessions.selectList(any())).thenReturn(List.of());
        LocalDateTime earliest = LocalDateTime.now().minusDays(7);
        janitor.sweep();
        LocalDateTime latest = LocalDateTime.now().minusDays(7);
        var query = ArgumentCaptor.forClass(LambdaQueryWrapper.class);
        verify(sessions).selectList(query.capture());
        LambdaQueryWrapper<?> candidate = query.getValue();
        String sql = candidate.getSqlSegment().toLowerCase(java.util.Locale.ROOT);
        assertTrue(sql.contains("upload_mode is not null"));
        assertTrue(sql.contains("staging_path is not null"));
        assertTrue(sql.contains("create_time <")); assertFalse(sql.contains("create_time <="));
        assertTrue(sql.contains("order by session_id asc")); assertTrue(sql.contains("limit 100"));
        LocalDateTime cutoff = candidate.getParamNameValuePairs().values().stream()
            .filter(LocalDateTime.class::isInstance).map(LocalDateTime.class::cast).findFirst().orElseThrow();
        assertFalse(cutoff.isBefore(earliest)); assertFalse(cutoff.isAfter(latest));
        assertFalse(sql.contains("status ="), "已完成会话仍需清暂存，但不能删除正文或提交回执");
        verifyNoInteractions(uploads);
    }

    @Test void eachCandidateUsesTheSameCutoffAndItsOwnIdentity() {
        when(sessions.selectList(any())).thenReturn(List.of(session(11L), session(12L), session(13L)));
        when(uploads.reapExpired(anyLong(), any())).thenReturn(true, false, true);
        janitor.sweep();
        var cutoff = ArgumentCaptor.forClass(LocalDateTime.class);
        var order = inOrder(uploads);
        order.verify(uploads).reapExpired(eq(11L), cutoff.capture());
        order.verify(uploads).reapExpired(eq(12L), cutoff.capture());
        order.verify(uploads).reapExpired(eq(13L), cutoff.capture());
        assertEquals(1, cutoff.getAllValues().stream().distinct().count());
        verifyNoMoreInteractions(uploads);
    }

    @Test void oneFailureDoesNotStopRemainingCandidatesAndCanRetryNextSweep() {
        when(sessions.selectList(any())).thenReturn(List.of(session(11L), session(12L)));
        when(uploads.reapExpired(eq(11L), any())).thenThrow(new ServiceException("store offline")).thenReturn(true);
        when(uploads.reapExpired(eq(12L), any())).thenReturn(true);
        assertDoesNotThrow(janitor::sweep);
        verify(uploads).reapExpired(eq(12L), any());
        assertDoesNotThrow(janitor::sweep);
        verify(uploads, times(2)).reapExpired(eq(11L), any());
        verify(uploads, times(2)).reapExpired(eq(12L), any());
        verify(sessions, never()).update(any(), any());
        verify(sessions, never()).deleteById(any(java.io.Serializable.class));
    }

    @Test void candidateReadFailureIsNotReportedAsSuccessfulCleanup() {
        when(sessions.selectList(any())).thenThrow(new ServiceException("database offline"));
        assertThrows(ServiceException.class, janitor::sweep);
        verifyNoInteractions(uploads);
    }

    private static EsUploadSession session(long id) {
        EsUploadSession session = new EsUploadSession(); session.setSessionId(id); return session;
    }
}
