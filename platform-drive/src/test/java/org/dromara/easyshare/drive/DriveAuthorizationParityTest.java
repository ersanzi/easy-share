package org.dromara.easyshare.drive;

import jakarta.servlet.http.HttpServletRequest;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.EsFile;
import org.dromara.easyshare.drive.domain.EsSpace;
import org.dromara.easyshare.drive.mapper.EsFileMapper;
import org.dromara.easyshare.drive.mapper.EsRecycleBatchMapper;
import org.dromara.easyshare.drive.service.*;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.mockito.MockedStatic;
import tools.jackson.databind.json.JsonMapper;

import java.util.List;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.*;
import static org.mockito.Mockito.*;

/**
 * T-12 授权缺口回归测试：覆盖历史版本读写、外链分享、星标/最近访问、
 * 历史回收站条目与超管配置/发布端点的统一权限门控。
 */
class DriveAuthorizationParityTest {

    private SpaceService spaces;
    private DriveFileService files;
    private FileRoleService roles;
    private FileMarkService marks;
    private ShareService shares;
    private FileVersionService versions;
    private DriveController controller;
    private MockedStatic<LoginHelper> login;

    @BeforeEach
    void setUp() {
        spaces = mock(SpaceService.class);
        files = mock(DriveFileService.class);
        roles = mock(FileRoleService.class);
        marks = mock(FileMarkService.class);
        shares = mock(ShareService.class);
        versions = mock(FileVersionService.class);
        controller = new DriveController(
            mock(DriveStorage.class), spaces, mock(SpaceUsageService.class), files,
            roles, mock(DriveUploadService.class), mock(DriveMoveService.class),
            mock(DriveChangeLogService.class), mock(UserDisplayService.class),
            marks, shares, mock(DriveRecycleService.class), versions);
        login = mockStatic(LoginHelper.class);
        login.when(LoginHelper::getUserId).thenReturn(7L);
    }

    @AfterEach
    void tearDown() {
        login.close();
    }

    @Test
    void versionsRequiresSharedSpaceAndFileReadRole() {
        when(spaces.checkSharedReadable(7L)).thenReturn("shared/");
        EsFile secret = new EsFile();
        secret.setFileId(99L);
        when(files.selectActiveByPath("shared", 0L, "secret.pdf")).thenReturn(secret);
        doThrow(new ServiceException("无权访问该文件")).when(roles).assertReadable(secret, 7L);

        assertThrows(ServiceException.class, () -> controller.versions("secret.pdf", "shared"));
        verifyNoInteractions(versions);
    }

    @Test
    void restoreVersionRequiresSharedWritableAndFileEditRole() {
        when(spaces.checkSharedWritable(7L, 0L)).thenThrow(new ServiceException("共享空间只读"));
        assertThrows(ServiceException.class,
            () -> controller.restoreVersion(new DriveController.VersionRestoreBo("doc.md", 2L, "shared")));
        verifyNoInteractions(versions);

        reset(spaces);
        when(spaces.checkSharedWritable(7L, 0L)).thenReturn("shared/");
        EsFile row = new EsFile();
        row.setFileId(10L);
        when(files.selectActiveByPath("shared", 0L, "doc.md")).thenReturn(row);
        doThrow(new ServiceException("需要编辑权限")).when(roles).assertEditable(row, 7L);

        assertThrows(ServiceException.class,
            () -> controller.restoreVersion(new DriveController.VersionRestoreBo("doc.md", 2L, "shared")));
        verifyNoInteractions(versions);
    }

    @Test
    void shareRequiresSharedReadableAndFileEditRole() {
        when(spaces.checkSharedReadable(7L)).thenReturn("shared/");
        EsFile row = new EsFile();
        row.setFileId(11L);
        when(files.selectActiveByPath("shared", 0L, "plan.docx")).thenReturn(row);
        doThrow(new ServiceException("仅编辑权限可分享")).when(roles).assertEditable(row, 7L);

        assertThrows(ServiceException.class,
            () -> controller.share(new DriveController.ShareBo("plan.docx", 24, "shared"), mock(HttpServletRequest.class)));
        verifyNoInteractions(shares);
    }

    @Test
    void starsAndRecentsEnforceSharedSpaceReadability() {
        when(spaces.checkSharedReadable(7L)).thenThrow(new ServiceException("无共享空间权限"));

        assertThrows(ServiceException.class, () -> controller.stars("shared"));
        assertThrows(ServiceException.class, () -> controller.star(new DriveController.StarBo("a.txt", true, "shared")));
        assertThrows(ServiceException.class, () -> controller.recents("shared", 10));
        verifyNoInteractions(marks);
    }

    @Test
    void legacySharedRecycleRestoreAndPurgeRequireFileManageRole() {
        EsFileMapper fileMapper = mock(EsFileMapper.class);
        EsRecycleBatchMapper batchMapper = mock(EsRecycleBatchMapper.class);
        FileRoleService roleService = mock(FileRoleService.class);
        SpaceService spaceService = mock(SpaceService.class);
        when(spaceService.checkSharedWritable(7L, 0L)).thenReturn("shared/");

        EsFile legacy = new EsFile();
        legacy.setFileId(55L);
        legacy.setSpaceType(EsSpace.TYPE_SHARED);
        legacy.setOwnerId(0L);
        legacy.setFilePath("old.txt");
        legacy.setState(EsFile.STATE_RECYCLED);
        legacy.setRecycleBatchId(null);
        when(fileMapper.selectById(55L)).thenReturn(legacy);
        doThrow(new ServiceException("仅管理者可操作")).when(roleService).assertManage(legacy, 7L);

        DriveRecycleService recycleService = new DriveRecycleService(
            fileMapper, batchMapper, mock(DriveFileService.class), mock(DriveStorage.class),
            mock(DriveChangeLogService.class), roleService, mock(SpaceUsageService.class),
            mock(RecycleBatchLedger.class));

        assertThrows(ServiceException.class, () -> recycleService.restore("shared", 0L, 7L, 55L));
        assertThrows(ServiceException.class, () -> recycleService.purge("shared", 0L, 7L, 55L));
        verify(roleService, times(2)).assertManage(legacy, 7L);
    }

    @Test
    void superAdminConfigAndReleaseEndpointsRejectDisabledSuperAdmin() {
        PermissionSubjectService subjects = mock(PermissionSubjectService.class);
        doThrow(new ServiceException("超管账号已停用")).when(subjects).requireActiveSuperAdmin();

        ServiceConfigController serviceConfig = new ServiceConfigController(mock(SysConfigService.class), subjects);
        AiConfigController aiConfig = new AiConfigController(mock(SysConfigService.class), JsonMapper.builder().build(), subjects);
        AppReleaseController appRelease = new AppReleaseController(mock(AppReleaseService.class), subjects);
        PluginController plugin = new PluginController(mock(PluginService.class), subjects);

        assertThrows(ServiceException.class, () -> serviceConfig.saveConfig(new ServiceConfigController.SaveBo("http://x")));
        assertThrows(ServiceException.class, aiConfig::config);
        assertThrows(ServiceException.class, appRelease::listReleases);
        assertThrows(ServiceException.class, () -> plugin.listReleases(null));
    }
}
