package org.dromara.easyshare.drive;

import org.dromara.common.core.exception.ServiceException;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.*;
import org.dromara.easyshare.drive.mapper.*;
import org.dromara.easyshare.drive.service.*;
import org.junit.jupiter.api.*;
import org.mockito.MockedStatic;
import java.util.*;
import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.*;
import static org.mockito.Mockito.*;

/** 投递走真实服务边界：禁止伪造接收、越权源、版本漂移和重复发送。 */
class DeliveryServiceTest {
    private MockedStatic<LoginHelper> login;
    private EsDeliveryMapper deliveries;
    private EsFileMapper files;
    private DriveStorage storage;
    private PermissionWriteService writes;
    private FeaturePermissionService features;
    private SpaceService spaces;
    private FileRoleService roles;
    private DeliveryService service;
    private EsFile file;
    private EsDelivery sent;
    private final String request = "7ea16a4b-26e9-4e4e-bb5b-3b3d1fc01811";
    private final String batch = "0b0de0a1-c5cf-4490-b6be-5400ed7103a4";

    @BeforeEach void setup() {
        login = mockStatic(LoginHelper.class); login.when(LoginHelper::getUserId).thenReturn(1L);
        deliveries = mock(EsDeliveryMapper.class); files = mock(EsFileMapper.class); storage = mock(DriveStorage.class);
        writes = mock(PermissionWriteService.class); features = mock(FeaturePermissionService.class);
        spaces = mock(SpaceService.class); roles = mock(FileRoleService.class);
        var subjects = mock(PermissionSubjectService.class);
        SysUserDept user = new SysUserDept(); user.setUserId(1L); user.setNickName("小李"); user.setUserName("li");
        when(subjects.requireActiveUser(anyLong())).thenReturn(user);
        when(features.enabled(anyLong(), eq(FeaturePermissionService.DRIVE))).thenReturn(true);
        when(deliveries.member(1L, 2L)).thenReturn(new DeliveryMember("2", "chen", "小陈", "研发", ""));
        file = new EsFile(); file.setFileId(7L); file.setVersionId(3L); file.setFileName("方案.pdf");
        file.setFilePath("方案.pdf"); file.setSpaceType("personal"); file.setOwnerId(1L); file.setState("active");
        file.setFileSize(4L); file.setContentPath(".content/body"); file.setContentMd5("8d777f385d3dfec8815d20f7496026dc");
        when(files.selectOne(any())).thenReturn(file);
        when(storage.metadataAt("users/1/", ".content/body")).thenReturn(new DriveStorage.ObjectMetadata(4, "etag"));
        when(deliveries.insert(any(EsDelivery.class))).thenAnswer(i -> { sent = i.getArgument(0); return 1; });
        when(deliveries.byRequest(1L, request)).thenAnswer(i -> sent);
        service = new DeliveryService(deliveries, files, mock(EsFileVersionMapper.class), storage, subjects,
            writes, features, spaces, roles, mock(FileVersionService.class));
    }
    @AfterEach void cleanup() { login.close(); }
    private DeliveryView send() { return service.send(2L, 7L, 3, request, batch); }

    @Test void immutableIdentityAndIdempotentRetry() {
        DeliveryView first = send(), retry = send();
        assertEquals(first.deliveryId(), retry.deliveryId()); assertEquals("小李", first.senderName());
        assertEquals("小陈", first.recipientName()); assertFalse(first.canDownload());
        verify(deliveries, times(1)).insert(any(EsDelivery.class));
        verify(writes, times(2)).begin(2L);
        assertEquals(".content/body", sent.getContentPath()); assertTrue(first.createdAt().endsWith("Z"));
    }
    @Test void requestCannotBeReboundToNewVersion() {
        send(); assertThrows(ServiceException.class, () -> service.send(2L, 7L, 4, request, batch));
        verify(deliveries, times(1)).insert(any(EsDelivery.class));
    }
    @Test void selfDeliveryRejectedBeforeAnyWrite() {
        assertThrows(ServiceException.class, () -> service.send(1L, 7L, 3, request, batch));
        verifyNoInteractions(writes, files, storage);
    }
    @Test void recipientMustBeAnActiveControlPlaneMember() {
        when(deliveries.member(1L, 2L)).thenReturn(null);
        assertThrows(ServiceException.class, this::send); verifyNoInteractions(files, storage);
    }
    @Test void recipientCanBlockNewFiles() {
        when(deliveries.mode(2L, 1L)).thenReturn("blocked");
        assertThrows(ServiceException.class, this::send); verifyNoInteractions(files, storage);
    }
    @Test void sourceMustBelongToSender() {
        file.setOwnerId(9L); assertThrows(ServiceException.class, this::send);
        verifyNoInteractions(storage); verify(deliveries, never()).insert(any(EsDelivery.class));
    }
    @Test void changedVersionAndDirectoryDoNotSend() {
        file.setVersionId(4L); assertThrows(ServiceException.class, this::send);
        file.setVersionId(3L); file.setDirectory(true); assertThrows(ServiceException.class, this::send);
        verifyNoInteractions(storage);
    }
    @Test void sharedRecipientNeedsDownloadPermission() {
        file.setSpaceType("shared"); file.setOwnerId(0L);
        doThrow(new ServiceException("仅可阅读")).when(roles).assertDownloadable(file, 2L);
        assertThrows(ServiceException.class, this::send); verifyNoInteractions(storage);
        verify(spaces).checkSharedReadable(1L); verify(spaces).checkSharedReadable(2L);
    }
    @Test void recipientOnlyDownloadAndRevocation() {
        send(); when(deliveries.lockOwned(2L, sent.getDeliveryId())).thenReturn(sent);
        when(storage.presignDeliveryGetUrlsAt(anyString(), anyString())).thenReturn(new DriveStorage.TransferUrls("https://store.test/signed", null));
        login.when(LoginHelper::getUserId).thenReturn(2L);
        assertEquals("方案.pdf", service.download(sent.getDeliveryId()).fileName());
        sent.setState("revoked"); assertThrows(ServiceException.class, () -> service.download(sent.getDeliveryId()));
        login.when(LoginHelper::getUserId).thenReturn(1L);
        when(deliveries.lockOwned(1L, sent.getDeliveryId())).thenReturn(sent);
        assertThrows(ServiceException.class, () -> service.download(sent.getDeliveryId()));
        verify(storage, times(1)).presignDeliveryGetUrlsAt(anyString(), anyString());
    }
    @Test void completionIsRecipientOnlyAndCannotUndoRejection() {
        send(); when(deliveries.lockOwned(1L, sent.getDeliveryId())).thenReturn(sent);
        assertThrows(ServiceException.class, () -> service.transition(sent.getDeliveryId(), "complete"));
        login.when(LoginHelper::getUserId).thenReturn(2L);
        when(deliveries.lockOwned(2L, sent.getDeliveryId())).thenReturn(sent); sent.setState("rejected");
        assertThrows(ServiceException.class, () -> service.transition(sent.getDeliveryId(), "complete"));
        verify(deliveries, never()).transition(anyString(), anyString(), anyString());
    }
    @Test void preferenceMustReferToActualSender() {
        assertThrows(ServiceException.class, () -> service.preference(2L, "auto"));
        when(deliveries.knownSender(1L, 2L)).thenReturn(1L); when(deliveries.setMode(1L, 2L, "auto")).thenReturn(1);
        service.preference(2L, "auto"); verify(deliveries).setMode(1L, 2L, "auto");
        assertThrows(ServiceException.class, () -> service.preference(2L, "unknown"));
    }
    @Test void malformedCursorAndUnknownDirectionAreRejected() {
        assertThrows(ServiceException.class, () -> service.history("all", "!!bad", 40, ""));
        assertThrows(ServiceException.class, () -> service.history("everyone", "", 40, ""));
        verify(deliveries, never()).history(anyLong(), anyString(), any(), any(), anyInt(), anyString());
    }

    @Test void globalDefaultCannotOverrideExplicitRecipientPreference() {
        when(deliveries.knownSender(1L, 2L)).thenReturn(1L);
        when(deliveries.mode(1L, 2L)).thenReturn("blocked");
        assertEquals("blocked", service.preference(2L, "auto", true));
        verify(deliveries).setInitialMode(1L, 2L, "auto");
        verify(deliveries, never()).setMode(anyLong(), anyLong(), anyString());
    }

    @Test void automaticDownloadRechecksCurrentReceiveMode() {
        send();
        login.when(LoginHelper::getUserId).thenReturn(2L);
        when(deliveries.lockOwned(2L, sent.getDeliveryId())).thenReturn(sent);
        when(deliveries.mode(2L, 1L)).thenReturn("manual");
        assertThrows(ServiceException.class, () -> service.download(sent.getDeliveryId(), true));
        verify(storage, never()).presignDeliveryGetUrlsAt(anyString(), anyString());
        when(deliveries.mode(2L, 1L)).thenReturn("auto");
        when(storage.presignDeliveryGetUrlsAt(anyString(), anyString())).thenReturn(new DriveStorage.TransferUrls("https://store.test/signed", null));
        assertEquals("方案.pdf", service.download(sent.getDeliveryId(), true).fileName());
    }

    @Test void oldPreferenceRequestRemainsReadableWithStrictPrimitiveChecks() throws Exception {
        var mapper = tools.jackson.databind.json.JsonMapper.builder()
            .enable(tools.jackson.databind.DeserializationFeature.FAIL_ON_NULL_FOR_PRIMITIVES).build();
        var request = mapper.readValue("{\"senderId\":2,\"mode\":\"manual\"}", DeliveryController.PreferenceRequest.class);
        assertEquals(2L, request.senderId());
        assertFalse(Boolean.TRUE.equals(request.onlyIfUnset()));
        assertFalse(Boolean.TRUE.equals(mapper.readValue("{}", DeliveryController.DownloadRequest.class).automatic()));
    }
}
