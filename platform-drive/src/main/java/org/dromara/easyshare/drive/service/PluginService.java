package org.dromara.easyshare.drive.service;

import com.baomidou.mybatisplus.core.toolkit.Wrappers;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.DriveKeys;
import org.dromara.easyshare.drive.DriveStorage;
import org.dromara.easyshare.drive.domain.EsPlugin;
import org.dromara.easyshare.drive.domain.EsPluginRelease;
import org.dromara.easyshare.drive.domain.EsPluginReleaseAsset;
import org.dromara.easyshare.drive.domain.PluginManifestVo;
import org.dromara.easyshare.drive.domain.UploadVo;
import org.dromara.easyshare.drive.mapper.EsPluginMapper;
import org.dromara.easyshare.drive.mapper.EsPluginReleaseAssetMapper;
import org.dromara.easyshare.drive.mapper.EsPluginReleaseMapper;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;

import java.util.ArrayList;
import java.util.Comparator;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.regex.Pattern;
import java.util.stream.Collectors;

/**
 * 插件商城的发布与清单管理。
 * <p>
 * 与 {@link AppReleaseService} 共用 {@link ReleaseArtifactSupport} 的校验与对象核验能力：
 * 插件/版本/资产放 PG，zip 本体放 RustFS（plugins/{pluginId}/{version}/ 前缀），
 * 控制面只签发预签名 URL——字节不经过控制面。
 *
 * @author EasyShare
 */
@Service
@RequiredArgsConstructor
public class PluginService {

    private final EsPluginMapper pluginMapper;
    private final EsPluginReleaseMapper releaseMapper;
    private final EsPluginReleaseAssetMapper assetMapper;
    private final DriveStorage storage;

    /** 插件 ID：与客户端 manifest.id 同规则（小写字母开头，字母/数字/连字符，2~32 位） */
    private static final Pattern PLUGIN_ID_PATTERN = Pattern.compile("^[a-z][a-z0-9-]{1,31}$");

    private static final String PLUGIN_PREFIX = "plugins/";

    /**
     * 上传准备：upsert 插件登记（名称/说明/图标随发布刷新）+ 建/复用版本与资产（pending），
     * 返回预签名 PUT URL。同插件同版本重传是「覆盖发布」。
     */
    @Transactional(rollbackFor = Exception.class)
    public UploadVo prepareUpload(UploadCommand bo) {
        String pluginId = ReleaseArtifactSupport.requireMatch(PLUGIN_ID_PATTERN, bo.pluginId(),
            "插件 ID 非法（小写字母开头，字母/数字/连字符，2~32 位）");
        String version = ReleaseArtifactSupport.requireVersion(bo.version(), "版本号格式非法（示例 1.0.0）");
        String filename = ReleaseArtifactSupport.requireFilename(bo.filename());
        String sha256 = ReleaseArtifactSupport.requireSha256(bo.sha256());
        long sizeBytes = ReleaseArtifactSupport.requirePositiveSize(bo.sizeBytes());
        if (bo.name() == null || bo.name().isBlank()) {
            throw new ServiceException("插件名称不能为空");
        }

        // 插件登记：随发布 upsert（商城展示信息以最新发布为准）
        EsPlugin plugin = pluginMapper.selectById(pluginId);
        if (plugin == null) {
            plugin = new EsPlugin();
            plugin.setPluginId(pluginId);
        }
        plugin.setName(bo.name());
        if (bo.description() != null) plugin.setDescription(bo.description());
        if (bo.icon() != null) plugin.setIcon(bo.icon());
        if (bo.author() != null) plugin.setAuthor(bo.author());
        if (plugin.getCreateTime() == null) {
            pluginMapper.insert(plugin);
        } else {
            pluginMapper.updateById(plugin);
        }

        // 版本：同插件同版本复用（覆盖发布）
        EsPluginRelease release = releaseMapper.selectOne(Wrappers.<EsPluginRelease>lambdaQuery()
            .eq(EsPluginRelease::getPluginId, pluginId)
            .eq(EsPluginRelease::getVersion, version));
        if (release == null) {
            release = new EsPluginRelease();
            release.setPluginId(pluginId);
            release.setVersion(version);
            release.setNotes(bo.notes());
            releaseMapper.insert(release);
        } else if (bo.notes() != null && !bo.notes().isBlank()) {
            release.setNotes(bo.notes());
            releaseMapper.updateById(release);
        }

        // 资产：一个版本一个 zip
        String prefix = prefixOf(pluginId, version);
        EsPluginReleaseAsset asset = assetMapper.selectOne(Wrappers.<EsPluginReleaseAsset>lambdaQuery()
            .eq(EsPluginReleaseAsset::getReleaseId, release.getReleaseId()));
        if (asset == null) {
            asset = new EsPluginReleaseAsset();
            asset.setReleaseId(release.getReleaseId());
        }
        asset.setFilename(filename);
        asset.setSizeBytes(sizeBytes);
        asset.setSha256(sha256);
        asset.setObjectKey(DriveKeys.keyAt(prefix, filename));
        asset.setStatus(EsPluginReleaseAsset.STATUS_PENDING);
        if (asset.getId() == null) {
            assetMapper.insert(asset);
        } else {
            assetMapper.updateById(asset);
        }
        return new UploadVo(String.valueOf(asset.getId()), storage.presignPutAt(prefix, filename));
    }

    /**
     * 发布资产：校验对象真实存在且大小一致后置已发布。
     */
    public void publishAsset(Long assetId) {
        EsPluginReleaseAsset asset = requireAsset(assetId);
        if (EsPluginReleaseAsset.STATUS_PUBLISHED.equals(asset.getStatus())) {
            return;
        }
        ReleaseArtifactSupport.verifyUploadedObject(
            storage, PLUGIN_PREFIX, asset.getObjectKey(), asset.getFilename(), asset.getSizeBytes());
        asset.setStatus(EsPluginReleaseAsset.STATUS_PUBLISHED);
        assetMapper.updateById(asset);
    }

    /**
     * 商城清单：全部「有已发布版本」的插件，各带最新已发布版本（固定 3 次批量查询，消除 O(P×A) 扫描）。
     */
    public List<PluginManifestVo> marketList() {
        List<EsPlugin> plugins = pluginMapper.selectList(Wrappers.<EsPlugin>lambdaQuery());
        if (plugins.isEmpty()) {
            return List.of();
        }
        Map<Long, EsPluginReleaseAsset> publishedAssets = assetMapper.selectList(
                Wrappers.<EsPluginReleaseAsset>lambdaQuery()
                    .eq(EsPluginReleaseAsset::getStatus, EsPluginReleaseAsset.STATUS_PUBLISHED))
            .stream().collect(Collectors.toMap(EsPluginReleaseAsset::getReleaseId, a -> a, (a, b) -> a));
        if (publishedAssets.isEmpty()) {
            return List.of();
        }
        Map<String, List<EsPluginRelease>> releasesByPlugin = releaseMapper.selectList(
                Wrappers.<EsPluginRelease>lambdaQuery())
            .stream()
            .filter(r -> publishedAssets.containsKey(r.getReleaseId()))
            .collect(Collectors.groupingBy(EsPluginRelease::getPluginId));

        List<PluginManifestVo> out = new ArrayList<>();
        for (EsPlugin plugin : plugins) {
            PluginManifestVo latest = pickLatest(plugin, releasesByPlugin.get(plugin.getPluginId()), publishedAssets);
            if (latest != null) {
                out.add(latest);
            }
        }
        out.sort(Comparator.comparing(PluginManifestVo::publishedAt,
            Comparator.nullsLast(Comparator.reverseOrder())));
        return out;
    }

    /**
     * 单插件的最新清单；从未发布过则为 null。
     */
    public PluginManifestVo latest(String pluginId) {
        String id = ReleaseArtifactSupport.requireMatch(PLUGIN_ID_PATTERN, pluginId, "插件 ID 非法");
        EsPlugin plugin = pluginMapper.selectById(id);
        if (plugin == null) {
            return null;
        }
        List<EsPluginRelease> releases = releaseMapper.selectList(
            Wrappers.<EsPluginRelease>lambdaQuery()
                .eq(EsPluginRelease::getPluginId, plugin.getPluginId()));
        if (releases.isEmpty()) {
            return null;
        }
        List<Long> releaseIds = releases.stream().map(EsPluginRelease::getReleaseId).toList();
        Map<Long, EsPluginReleaseAsset> published = assetMapper.selectList(
                Wrappers.<EsPluginReleaseAsset>lambdaQuery()
                    .in(EsPluginReleaseAsset::getReleaseId, releaseIds)
                    .eq(EsPluginReleaseAsset::getStatus, EsPluginReleaseAsset.STATUS_PUBLISHED))
            .stream().collect(Collectors.toMap(EsPluginReleaseAsset::getReleaseId, a -> a, (a, b) -> a));
        return pickLatest(plugin, releases, published);
    }

    /**
     * 解析资产下载 URL。预签名 GET 有效期短（默认 10 分钟），客户端现取现用。
     */
    public String resolveDownloadUrl(Long assetId) {
        EsPluginReleaseAsset asset = requireAsset(assetId);
        return ReleaseArtifactSupport.presignPublishedDownload(
            storage, PLUGIN_PREFIX, asset.getStatus(), EsPluginReleaseAsset.STATUS_PUBLISHED,
            asset.getObjectKey(), asset.getFilename());
    }

    /**
     * 管理端：某插件全部版本（新在前）。pluginId 为空时返回全部插件全部版本。
     */
    public List<PluginManifestVo> listAll(String pluginId) {
        var query = Wrappers.<EsPluginRelease>lambdaQuery()
            .orderByDesc(EsPluginRelease::getCreateTime)
            .orderByDesc(EsPluginRelease::getReleaseId);
        if (pluginId != null && !pluginId.isBlank()) {
            query.eq(EsPluginRelease::getPluginId, pluginId);
        }
        List<EsPluginRelease> releases = releaseMapper.selectList(query);
        if (releases.isEmpty()) {
            return List.of();
        }
        Map<String, EsPlugin> plugins = pluginMapper.selectList(Wrappers.<EsPlugin>lambdaQuery())
            .stream().collect(Collectors.toMap(EsPlugin::getPluginId, p -> p));
        Map<Long, EsPluginReleaseAsset> assets = assetMapper.selectList(
                Wrappers.<EsPluginReleaseAsset>lambdaQuery()).stream()
            .collect(Collectors.toMap(EsPluginReleaseAsset::getReleaseId, a -> a));
        return releases.stream()
            .map(r -> toVo(plugins.get(r.getPluginId()), r, assets.get(r.getReleaseId())))
            .filter(Objects::nonNull)
            .toList();
    }

    /**
     * 删除版本（下架/回滚）：先删对象再删记录，对象删除失败则整体回滚——记录留着便于重试。
     * 已安装客户端不受影响（插件本地自足，仅停止更新推送）。
     */
    @Transactional(rollbackFor = Exception.class)
    public void deleteRelease(Long releaseId) {
        EsPluginRelease release = releaseMapper.selectById(releaseId);
        if (release == null) {
            throw new ServiceException("版本不存在: " + releaseId);
        }
        List<EsPluginReleaseAsset> assets = assetMapper.selectList(Wrappers.<EsPluginReleaseAsset>lambdaQuery()
            .eq(EsPluginReleaseAsset::getReleaseId, releaseId));
        for (EsPluginReleaseAsset asset : assets) {
            // S3 删除幂等：对象不存在也返回成功
            storage.deleteAt(ReleaseArtifactSupport.objectPrefix(asset.getObjectKey(), PLUGIN_PREFIX), asset.getFilename());
            assetMapper.deleteById(asset.getId());
        }
        releaseMapper.deleteById(releaseId);
    }

    /**
     * 上传准备请求。
     */
    public record UploadCommand(
        String pluginId,
        String name,
        String description,
        String icon,
        String author,
        String version,
        String filename,
        Long sizeBytes,
        String sha256,
        String notes
    ) {
    }

    private static PluginManifestVo pickLatest(EsPlugin plugin, List<EsPluginRelease> releases,
                                               Map<Long, EsPluginReleaseAsset> published) {
        if (releases == null || releases.isEmpty()) {
            return null;
        }
        EsPluginRelease latest = releases.stream()
            .filter(r -> published.containsKey(r.getReleaseId()))
            .max(Comparator.comparing(EsPluginRelease::getCreateTime,
                    Comparator.nullsFirst(Comparator.naturalOrder()))
                .thenComparing(EsPluginRelease::getReleaseId))
            .orElse(null);
        if (latest == null) {
            return null;
        }
        return toVo(plugin, latest, published.get(latest.getReleaseId()));
    }

    private static PluginManifestVo toVo(EsPlugin plugin, EsPluginRelease release, EsPluginReleaseAsset asset) {
        PluginManifestVo.AssetVo assetVo = asset == null ? null : new PluginManifestVo.AssetVo(
            String.valueOf(asset.getId()), asset.getFilename(), asset.getSizeBytes(), asset.getSha256());
        return new PluginManifestVo(
            release.getPluginId(),
            plugin == null ? release.getPluginId() : plugin.getName(),
            plugin == null ? null : plugin.getDescription(),
            plugin == null ? null : plugin.getIcon(),
            plugin == null ? null : plugin.getAuthor(),
            release.getVersion(),
            release.getNotes(),
            ReleaseArtifactSupport.formatTime(release.getCreateTime()),
            assetVo
        );
    }

    private EsPluginReleaseAsset requireAsset(Long assetId) {
        EsPluginReleaseAsset asset = assetMapper.selectById(assetId);
        if (asset == null) {
            throw new ServiceException("资产不存在: " + assetId);
        }
        return asset;
    }

    private static String prefixOf(String pluginId, String version) {
        return PLUGIN_PREFIX + pluginId + "/" + version + "/";
    }
}
