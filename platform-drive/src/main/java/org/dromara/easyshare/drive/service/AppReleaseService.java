package org.dromara.easyshare.drive.service;

import com.baomidou.mybatisplus.core.toolkit.Wrappers;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.DriveKeys;
import org.dromara.easyshare.drive.DriveStorage;
import org.dromara.easyshare.drive.domain.AppManifestVo;
import org.dromara.easyshare.drive.domain.AppReleaseVo;
import org.dromara.easyshare.drive.domain.EsAppRelease;
import org.dromara.easyshare.drive.domain.EsAppReleaseAsset;
import org.dromara.easyshare.drive.domain.UploadVo;
import org.dromara.easyshare.drive.mapper.EsAppReleaseAssetMapper;
import org.dromara.easyshare.drive.mapper.EsAppReleaseMapper;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;

import java.util.Comparator;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.Set;
import java.util.stream.Collectors;

/**
 * 客户端在线升级的发布管理。
 * <p>
 * 版本与资产放 PG，安装包本体放 RustFS（releases/{version}/ 前缀），控制面只签发
 * 预签名 URL——与云盘同一套哲学：字节不经过控制面（ADR-0007）。
 * <p>
 * 生命周期：prepareUpload（建 pending 资产 + 预签名 PUT）→ 发布方直传 →
 * publishAsset（校验对象存在且大小一致，置已发布）→ 客户端 latest / download-url。
 * 回滚 = deleteRelease（删记录 + 删对象）。
 *
 * @author EasyShare
 */
@Service
@RequiredArgsConstructor
public class AppReleaseService {

    private final EsAppReleaseMapper releaseMapper;
    private final EsAppReleaseAssetMapper assetMapper;
    private final DriveStorage storage;

    private static final Set<String> PLATFORMS = Set.of(
        EsAppReleaseAsset.PLATFORM_WINDOWS, EsAppReleaseAsset.PLATFORM_MACOS);

    private static final Set<String> KINDS = Set.of(
        EsAppReleaseAsset.KIND_INSTALLER, EsAppReleaseAsset.KIND_DMG, EsAppReleaseAsset.KIND_ZIP);

    private static final String RELEASE_PREFIX = "releases/";

    /**
     * 上传准备：建/复用版本与资产（pending），返回预签名 PUT URL。
     * 同版本同平台同类型重传是「覆盖发布」：复用资产行、对象同名覆盖。
     *
     * @param bo 上传请求
     * @return 资产 ID 与预签名 URL
     */
    @Transactional(rollbackFor = Exception.class)
    public UploadVo prepareUpload(UploadCommand bo) {
        String version = ReleaseArtifactSupport.requireVersion(
            bo.version(), "版本号格式非法（示例 0.1.0 / 0.1.0-preview.1）");
        String filename = ReleaseArtifactSupport.requireFilename(bo.filename());
        String sha256 = ReleaseArtifactSupport.requireSha256(bo.sha256());
        String platform = requirePlatform(bo.platform());
        String kind = requireKind(bo.kind());
        long sizeBytes = ReleaseArtifactSupport.requirePositiveSize(bo.sizeBytes());

        EsAppRelease release = releaseMapper.selectOne(Wrappers.<EsAppRelease>lambdaQuery()
            .eq(EsAppRelease::getVersion, version));
        if (release == null) {
            release = new EsAppRelease();
            release.setVersion(version);
            release.setNotes(bo.notes());
            releaseMapper.insert(release);
        } else if (bo.notes() != null && !bo.notes().isBlank()) {
            // 重传时允许顺带更新说明；不传则保留原文
            release.setNotes(bo.notes());
            releaseMapper.updateById(release);
        }

        String prefix = prefixOf(version);
        EsAppReleaseAsset asset = assetMapper.selectOne(Wrappers.<EsAppReleaseAsset>lambdaQuery()
            .eq(EsAppReleaseAsset::getReleaseId, release.getReleaseId())
            .eq(EsAppReleaseAsset::getPlatform, platform)
            .eq(EsAppReleaseAsset::getKind, kind));
        if (asset == null) {
            asset = new EsAppReleaseAsset();
            asset.setReleaseId(release.getReleaseId());
        }
        asset.setPlatform(platform);
        asset.setKind(kind);
        asset.setFilename(filename);
        asset.setSizeBytes(sizeBytes);
        asset.setSha256(sha256);
        asset.setObjectKey(DriveKeys.keyAt(prefix, filename));
        asset.setStatus(EsAppReleaseAsset.STATUS_PENDING);
        if (asset.getId() == null) {
            assetMapper.insert(asset);
        } else {
            assetMapper.updateById(asset);
        }
        return new UploadVo(String.valueOf(asset.getId()), storage.presignPutAt(prefix, filename));
    }

    /**
     * 发布资产：校验对象真实存在且大小一致后置已发布。
     * 中断/失败的上传不允许进入 latest 清单——校验是发布与上传之间唯一的关卡。
     *
     * @param assetId 资产 ID
     */
    public void publishAsset(Long assetId) {
        EsAppReleaseAsset asset = requireAsset(assetId);
        if (EsAppReleaseAsset.STATUS_PUBLISHED.equals(asset.getStatus())) {
            return;
        }
        ReleaseArtifactSupport.verifyUploadedObject(
            storage, RELEASE_PREFIX, asset.getObjectKey(), asset.getFilename(), asset.getSizeBytes());
        asset.setStatus(EsAppReleaseAsset.STATUS_PUBLISHED);
        assetMapper.updateById(asset);
    }

    /**
     * 某平台的最新清单：已发布资产中按版本首次发布时间取最新。
     *
     * @param platform windows / macos
     * @return 清单；该平台从未发布过则为 null（客户端据此提示「暂无发布」）
     */
    public AppManifestVo latest(String platform) {
        String target = requirePlatform(platform);
        List<EsAppReleaseAsset> published = assetMapper.selectList(Wrappers.<EsAppReleaseAsset>lambdaQuery()
            .eq(EsAppReleaseAsset::getPlatform, target)
            .eq(EsAppReleaseAsset::getStatus, EsAppReleaseAsset.STATUS_PUBLISHED));
        if (published.isEmpty()) {
            return null;
        }
        Map<Long, List<EsAppReleaseAsset>> byRelease = published.stream()
            .collect(Collectors.groupingBy(EsAppReleaseAsset::getReleaseId));
        EsAppRelease release = releaseMapper.selectByIds(byRelease.keySet()).stream()
            .filter(Objects::nonNull)
            .max(Comparator.comparing(EsAppRelease::getCreateTime,
                    Comparator.nullsFirst(Comparator.naturalOrder()))
                .thenComparing(EsAppRelease::getReleaseId))
            .orElseThrow(() -> new ServiceException("发布记录缺失，请检查 es_app_release 表"));
        return new AppManifestVo(release.getVersion(), release.getNotes(),
            ReleaseArtifactSupport.formatTime(release.getCreateTime()),
            byRelease.get(release.getReleaseId()).stream().map(AppReleaseService::toAssetVo).toList());
    }

    /**
     * 解析资产的下载 URL。预签名 GET 有效期短（默认 10 分钟），客户端现取现用。
     *
     * @param assetId 资产 ID
     * @return 预签名 GET URL
     */
    public String resolveDownloadUrl(Long assetId) {
        EsAppReleaseAsset asset = requireAsset(assetId);
        return ReleaseArtifactSupport.presignPublishedDownload(
            storage, RELEASE_PREFIX, asset.getStatus(), EsAppReleaseAsset.STATUS_PUBLISHED,
            asset.getObjectKey(), asset.getFilename());
    }

    /**
     * 管理端版本列表（新在前），含各版本名下全部资产。
     *
     * @return 版本视图列表
     */
    public List<AppReleaseVo> listAll() {
        List<EsAppRelease> releases = releaseMapper.selectList(Wrappers.<EsAppRelease>lambdaQuery()
            .orderByDesc(EsAppRelease::getCreateTime)
            .orderByDesc(EsAppRelease::getReleaseId));
        if (releases.isEmpty()) {
            return List.of();
        }
        Map<Long, List<EsAppReleaseAsset>> byRelease = assetMapper.selectList(
                Wrappers.<EsAppReleaseAsset>lambdaQuery()).stream()
            .collect(Collectors.groupingBy(EsAppReleaseAsset::getReleaseId));
        return releases.stream()
            .map(r -> new AppReleaseVo(String.valueOf(r.getReleaseId()), r.getVersion(), r.getNotes(),
                ReleaseArtifactSupport.formatTime(r.getCreateTime()),
                byRelease.getOrDefault(r.getReleaseId(), List.of()).stream()
                    .map(AppReleaseService::toAssetVo).toList()))
            .toList();
    }

    /**
     * 删除版本（回滚）：先删对象再删记录，对象删除失败则整体回滚——记录留着便于重试。
     *
     * @param releaseId 版本 ID
     */
    @Transactional(rollbackFor = Exception.class)
    public void deleteRelease(Long releaseId) {
        List<EsAppReleaseAsset> assets = assetMapper.selectList(Wrappers.<EsAppReleaseAsset>lambdaQuery()
            .eq(EsAppReleaseAsset::getReleaseId, releaseId));
        for (EsAppReleaseAsset asset : assets) {
            // S3 删除幂等：对象不存在也返回成功
            storage.deleteAt(ReleaseArtifactSupport.objectPrefix(asset.getObjectKey(), RELEASE_PREFIX), asset.getFilename());
            assetMapper.deleteById(asset.getId());
        }
        releaseMapper.deleteById(releaseId);
    }

    /**
     * 上传准备请求。
     */
    public record UploadCommand(
        String version,
        String platform,
        String kind,
        String filename,
        Long sizeBytes,
        String sha256,
        String notes
    ) {
    }

    private EsAppReleaseAsset requireAsset(Long assetId) {
        EsAppReleaseAsset asset = assetMapper.selectById(assetId);
        if (asset == null) {
            throw new ServiceException("资产不存在: " + assetId);
        }
        return asset;
    }

    private static AppManifestVo.AssetVo toAssetVo(EsAppReleaseAsset asset) {
        return new AppManifestVo.AssetVo(String.valueOf(asset.getId()), asset.getPlatform(), asset.getKind(),
            asset.getFilename(), asset.getSizeBytes(), asset.getSha256(), asset.getStatus());
    }

    private static String prefixOf(String version) {
        return RELEASE_PREFIX + version + "/";
    }

    private static String requirePlatform(String raw) {
        String value = raw == null ? "" : raw.trim();
        if (!PLATFORMS.contains(value)) {
            throw new ServiceException("platform 只允许 windows 或 macos");
        }
        return value;
    }

    private static String requireKind(String raw) {
        String value = raw == null ? "" : raw.trim();
        if (!KINDS.contains(value)) {
            throw new ServiceException("kind 只允许 installer、dmg 或 zip");
        }
        return value;
    }
}
