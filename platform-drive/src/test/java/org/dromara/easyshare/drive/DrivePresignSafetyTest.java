package org.dromara.easyshare.drive;

import org.dromara.common.core.exception.ServiceException;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.EsUploadSession;
import org.dromara.easyshare.drive.service.*;
import org.dromara.easyshare.drive.mapper.SysUserDeptMapper;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.*;
import static org.mockito.Mockito.*;

/** 旧客户端不可把暂存 PUT 当成完成；新协议签发不提前登记文件或依客户端摘要秒传。 */
class DrivePresignSafetyTest {
    @Test void protocolMustBeExplicitAndResponseRetainsCompletionIdentity() {
        var uploads = mock(DriveUploadService.class);
        var files = mock(DriveFileService.class); var versions = mock(FileVersionService.class);
        var storage = mock(DriveStorage.class);
        var controller = new DriveController(storage, mock(SpaceService.class), mock(SpaceUsageService.class), files,
            mock(FileRoleService.class), uploads, mock(DriveMoveService.class), mock(DriveChangeLogService.class),
            mock(SysUserDeptMapper.class), mock(FileMarkService.class), mock(ShareService.class), mock(DriveRecycleService.class), versions);
        try (var login = mockStatic(LoginHelper.class)) {
            login.when(LoginHelper::getUserId).thenReturn(1L);
            assertThrows(ServiceException.class, () -> controller.presignPut(new DriveController.PutBo("a.txt", "personal", 0L, null, 0L, null)));
            verifyNoInteractions(uploads, storage, files, versions);
            var s = new EsUploadSession(); s.setSessionId(9007199254740993L); s.setFilePath("a.txt");
            when(uploads.createSingle("personal", 1L, 1L, "a.txt", 0L, 0L, null, null)).thenReturn(s);
            when(uploads.presignSingleUrls(s)).thenReturn(new DriveStorage.TransferUrls("https://store.invalid/stage", null));
            var result = controller.presignPut(new DriveController.PutBo("a.txt", "personal", 0L, null, 0L, null, 2)).getData();
            assertEquals(2, result.commitProtocol()); assertEquals(s.getSessionId(), result.sessionId());
            assertEquals("https://store.invalid/stage", result.url()); assertFalse(result.deduped());
            verifyNoInteractions(storage, files, versions);
        }
    }
}
