package org.dromara.easyshare.drive;

import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.domain.*;
import org.dromara.easyshare.drive.mapper.*;
import org.dromara.easyshare.drive.service.AppReleaseService;
import org.dromara.easyshare.drive.service.PluginService;
import org.junit.jupiter.api.Test;

import java.time.LocalDateTime;
import java.util.List;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyCollection;
import static org.mockito.Mockito.*;

class ReleaseArtifactServicesTest {

    @Test
    void appReleasePublishUsesMetadataAtAndLatestBatchesReleases() {
        EsAppReleaseMapper releaseMapper = mock(EsAppReleaseMapper.class);
        EsAppReleaseAssetMapper assetMapper = mock(EsAppReleaseAssetMapper.class);
        DriveStorage storage = mock(DriveStorage.class);
        AppReleaseService service = new AppReleaseService(releaseMapper, assetMapper, storage);

        EsAppReleaseAsset pending = new EsAppReleaseAsset();
        pending.setId(10L);
        pending.setReleaseId(100L);
        pending.setPlatform(EsAppReleaseAsset.PLATFORM_WINDOWS);
        pending.setKind(EsAppReleaseAsset.KIND_INSTALLER);
        pending.setFilename("easyshare-0.5.2.exe");
        pending.setObjectKey("releases/0.5.2/easyshare-0.5.2.exe");
        pending.setSizeBytes(4096L);
        pending.setSha256("a".repeat(64));
        pending.setStatus(EsAppReleaseAsset.STATUS_PENDING);
        when(assetMapper.selectById(10L)).thenReturn(pending);

        // 对象未上传时拒绝发布
        when(storage.metadataAt("releases/0.5.2/", "easyshare-0.5.2.exe")).thenReturn(null);
        assertThrows(ServiceException.class, () -> service.publishAsset(10L));

        // 大小不一致时拒绝发布
        when(storage.metadataAt("releases/0.5.2/", "easyshare-0.5.2.exe"))
            .thenReturn(new DriveStorage.ObjectMetadata(2048L, "etag"));
        assertThrows(ServiceException.class, () -> service.publishAsset(10L));

        // 大小一致时置为 published，且不调用 listAt
        when(storage.metadataAt("releases/0.5.2/", "easyshare-0.5.2.exe"))
            .thenReturn(new DriveStorage.ObjectMetadata(4096L, "etag"));
        service.publishAsset(10L);
        assertEquals(EsAppReleaseAsset.STATUS_PUBLISHED, pending.getStatus());
        verify(storage, never()).listAt(any());

        // latest 批量查 releaseMapper.selectByIds，不逐条 selectById
        EsAppRelease r1 = new EsAppRelease();
        r1.setReleaseId(100L);
        r1.setVersion("0.5.2");
        r1.setCreateTime(LocalDateTime.of(2026, 11, 1, 10, 0));
        when(assetMapper.selectList(any())).thenReturn(List.of(pending));
        when(releaseMapper.selectByIds(anyCollection())).thenReturn(List.of(r1));
        AppManifestVo manifest = service.latest("windows");
        assertNotNull(manifest);
        assertEquals("0.5.2", manifest.version());
        verify(releaseMapper, never()).selectById(any());
    }

    @Test
    void pluginMarketListUsesThreeBatchQueriesAndPublishChecksMetadata() {
        EsPluginMapper pluginMapper = mock(EsPluginMapper.class);
        EsPluginReleaseMapper releaseMapper = mock(EsPluginReleaseMapper.class);
        EsPluginReleaseAssetMapper assetMapper = mock(EsPluginReleaseAssetMapper.class);
        DriveStorage storage = mock(DriveStorage.class);
        PluginService service = new PluginService(pluginMapper, releaseMapper, assetMapper, storage);

        EsPlugin p1 = new EsPlugin(); p1.setPluginId("clip"); p1.setName("剪贴板");
        EsPlugin p2 = new EsPlugin(); p2.setPluginId("todo"); p2.setName("待办");
        when(pluginMapper.selectList(any())).thenReturn(List.of(p1, p2));

        EsPluginRelease r1 = new EsPluginRelease();
        r1.setReleaseId(1L); r1.setPluginId("clip"); r1.setVersion("1.0.0");
        r1.setCreateTime(LocalDateTime.of(2026, 10, 1, 10, 0));
        EsPluginRelease r2 = new EsPluginRelease();
        r2.setReleaseId(2L); r2.setPluginId("clip"); r2.setVersion("1.1.0");
        r2.setCreateTime(LocalDateTime.of(2026, 11, 1, 10, 0));
        when(releaseMapper.selectList(any())).thenReturn(List.of(r1, r2));

        EsPluginReleaseAsset a1 = new EsPluginReleaseAsset();
        a1.setId(11L); a1.setReleaseId(1L); a1.setFilename("clip-1.0.0.zip");
        a1.setSizeBytes(100L); a1.setSha256("a".repeat(64)); a1.setStatus(EsPluginReleaseAsset.STATUS_PUBLISHED);
        EsPluginReleaseAsset a2 = new EsPluginReleaseAsset();
        a2.setId(12L); a2.setReleaseId(2L); a2.setFilename("clip-1.1.0.zip");
        a2.setSizeBytes(200L); a2.setSha256("b".repeat(64)); a2.setStatus(EsPluginReleaseAsset.STATUS_PUBLISHED);
        when(assetMapper.selectList(any())).thenReturn(List.of(a1, a2));

        List<PluginManifestVo> market = service.marketList();
        assertEquals(1, market.size());
        assertEquals("clip", market.getFirst().id());
        assertEquals("1.1.0", market.getFirst().version());
        // 每个 mapper 只查一次，不再按插件数量 O(P) 循环扫表
        verify(pluginMapper, times(1)).selectList(any());
        verify(releaseMapper, times(1)).selectList(any());
        verify(assetMapper, times(1)).selectList(any());

        // 发布核验走 O(1) metadataAt
        EsPluginReleaseAsset pending = new EsPluginReleaseAsset();
        pending.setId(20L);
        pending.setFilename("todo-1.0.0.zip");
        pending.setObjectKey("plugins/todo/1.0.0/todo-1.0.0.zip");
        pending.setSizeBytes(512L);
        pending.setStatus(EsPluginReleaseAsset.STATUS_PENDING);
        when(assetMapper.selectById(20L)).thenReturn(pending);
        when(storage.metadataAt("plugins/todo/1.0.0/", "todo-1.0.0.zip"))
            .thenReturn(new DriveStorage.ObjectMetadata(512L, "etag"));
        service.publishAsset(20L);
        assertEquals(EsPluginReleaseAsset.STATUS_PUBLISHED, pending.getStatus());
        verify(storage, never()).listAt(any());
    }
}
