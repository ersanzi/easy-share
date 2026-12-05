package org.dromara.easyshare.drive;

import org.dromara.easyshare.drive.domain.*;
import org.dromara.easyshare.drive.mapper.*;
import org.dromara.easyshare.drive.service.AppReleaseService;
import org.dromara.easyshare.drive.service.PluginService;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.*;
import static org.mockito.Mockito.*;

/** 发布资产与用户云盘一致，预签名只能写入资产登记的确切字节数。 */
class ReleaseUploadSizeTest {
    private static final String SHA256 = "a".repeat(64);

    @Test void installerUploadSignsTheSameSizeThatWasPersistedBeforeIssuance() {
        var releases = mock(EsAppReleaseMapper.class);
        var assets = mock(EsAppReleaseAssetMapper.class);
        var storage = mock(DriveStorage.class);
        var release = new EsAppRelease(); release.setReleaseId(71L);
        when(releases.selectOne(any())).thenReturn(release);
        when(assets.insert(any(EsAppReleaseAsset.class))).thenAnswer(invocation -> {
            invocation.<EsAppReleaseAsset>getArgument(0).setId(72L); return 1;
        });
        when(storage.presignPutAt("releases/1.2.3/", "installer.exe", 12345L)).thenReturn("signed-url");
        var service = new AppReleaseService(releases, assets, storage);
        var response = service.prepareUpload(new AppReleaseService.UploadCommand(
            "1.2.3", "windows", "installer", "installer.exe", 12345L, SHA256, null));
        var asset = ArgumentCaptor.forClass(EsAppReleaseAsset.class);
        var order = inOrder(assets, storage);
        order.verify(assets).insert(asset.capture());
        order.verify(storage).presignPutAt("releases/1.2.3/", "installer.exe", asset.getValue().getSizeBytes());
        assertEquals(12345L, asset.getValue().getSizeBytes());
        assertEquals("signed-url", response.uploadUrl());
    }

    @Test void pluginUploadSignsTheSameSizeThatWasPersistedBeforeIssuance() {
        var plugins = mock(EsPluginMapper.class);
        var releases = mock(EsPluginReleaseMapper.class);
        var assets = mock(EsPluginReleaseAssetMapper.class);
        var storage = mock(DriveStorage.class);
        var release = new EsPluginRelease(); release.setReleaseId(81L);
        when(releases.selectOne(any())).thenReturn(release);
        when(assets.insert(any(EsPluginReleaseAsset.class))).thenAnswer(invocation -> {
            invocation.<EsPluginReleaseAsset>getArgument(0).setId(82L); return 1;
        });
        when(storage.presignPutAt("plugins/test-plugin/1.2.3/", "plugin.zip", 54321L)).thenReturn("signed-url");
        var service = new PluginService(plugins, releases, assets, storage);
        var response = service.prepareUpload(new PluginService.UploadCommand(
            "test-plugin", "测试插件", null, null, null, "1.2.3", "plugin.zip", 54321L, SHA256, null));
        var asset = ArgumentCaptor.forClass(EsPluginReleaseAsset.class);
        var order = inOrder(assets, storage);
        order.verify(assets).insert(asset.capture());
        order.verify(storage).presignPutAt("plugins/test-plugin/1.2.3/", "plugin.zip", asset.getValue().getSizeBytes());
        assertEquals(54321L, asset.getValue().getSizeBytes());
        assertEquals("signed-url", response.uploadUrl());
    }
}
