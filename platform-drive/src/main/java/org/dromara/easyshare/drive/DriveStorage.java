package org.dromara.easyshare.drive;

import jakarta.annotation.PreDestroy;
import lombok.RequiredArgsConstructor;
import lombok.extern.slf4j.Slf4j;
import org.dromara.common.core.exception.ServiceException;
import org.springframework.stereotype.Component;
import software.amazon.awssdk.auth.credentials.AwsBasicCredentials;
import software.amazon.awssdk.auth.credentials.StaticCredentialsProvider;
import software.amazon.awssdk.core.async.AsyncRequestBody;
import software.amazon.awssdk.core.async.AsyncResponseTransformer;
import software.amazon.awssdk.core.checksums.RequestChecksumCalculation;
import software.amazon.awssdk.core.checksums.ResponseChecksumValidation;
import software.amazon.awssdk.http.nio.netty.NettyNioAsyncHttpClient;
import software.amazon.awssdk.regions.Region;
import software.amazon.awssdk.services.s3.S3AsyncClient;
import software.amazon.awssdk.services.s3.S3Configuration;
import software.amazon.awssdk.services.s3.model.CompletedMultipartUpload;
import software.amazon.awssdk.services.s3.model.CompletedPart;
import software.amazon.awssdk.services.s3.model.ListObjectsV2Response;
import software.amazon.awssdk.services.s3.model.GetObjectRequest;
import software.amazon.awssdk.services.s3.model.HeadObjectRequest;
import software.amazon.awssdk.services.s3.model.S3Exception;
import software.amazon.awssdk.services.s3.model.UploadPartRequest;
import software.amazon.awssdk.services.s3.presigner.S3Presigner;

import java.io.IOException;
import java.io.InputStream;
import java.net.URI;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.time.Duration;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

/**
 * RustFS 存储访问层：只有控制面持有真实 AK/SK（ADR-0007 不变量 1，修 KI-2）。
 * <p>
 * 对外只暴露预签名 URL 与列举/删除，客户端拿不到密钥。
 * 所有方法收的都是**相对路径**，绝对键由 {@link DriveKeys} 按登录用户拼出。
 *
 * @author EasyShare
 */
@Slf4j
@Component
@RequiredArgsConstructor
public class DriveStorage {

    private final DriveProperties properties;

    // 保持存储单元测试可独立构造；生产容器必须注入目录 Mapper，查询错误不能退回旧对象。
    @org.springframework.beans.factory.annotation.Autowired
    private org.dromara.easyshare.drive.mapper.EsFileMapper fileMapper;

    private String readablePath(String prefix, String relative) {
        String path = DriveKeys.normalizeRelative(relative);
        if (fileMapper == null || internalPath(path)) return path;
        var scope = fileScope(prefix);
        if (scope == null) return path;
        var row = fileMapper.selectOne(scope.eq(org.dromara.easyshare.drive.domain.EsFile::getFilePath, path)
            .eq(org.dromara.easyshare.drive.domain.EsFile::getState, org.dromara.easyshare.drive.domain.EsFile.STATE_ACTIVE));
        return row == null || row.getContentPath() == null ? path : row.getContentPath();
    }

    private com.baomidou.mybatisplus.core.conditions.query.LambdaQueryWrapper<org.dromara.easyshare.drive.domain.EsFile> fileScope(String prefix) {
        String space;
        long owner;
        if (DriveKeys.sharedPrefix().equals(prefix)) { space = "shared"; owner = 0L; }
        else if (prefix.matches("spaces/[1-9][0-9]{0,18}/")) {
            space = "shared"; owner = Long.parseLong(prefix.substring(7, prefix.length() - 1));
        }
        else if (prefix.matches("users/[0-9]+/")) {
            space = "personal";
            owner = Long.parseLong(prefix.substring(6, prefix.length() - 1));
        } else return null;
        return new com.baomidou.mybatisplus.core.conditions.query.LambdaQueryWrapper<org.dromara.easyshare.drive.domain.EsFile>()
            .eq(org.dromara.easyshare.drive.domain.EsFile::getSpaceType, space)
            .eq(org.dromara.easyshare.drive.domain.EsFile::getOwnerId, owner);
    }

    private static boolean internalPath(String path) {
        String first = path.split("/", 2)[0].toLowerCase(java.util.Locale.ROOT);
        return java.util.Set.of(".content", ".uploads", ".versions", ".recycle").contains(first);
    }

    /** 已发布文件的路径/大小来自同一目录快照；内部暂存及旧逻辑别名不再出现在列表。 */
    private List<DriveObject> withPublished(String prefix, List<DriveObject> objects) {
        var scope = fileScope(prefix);
        if (scope == null) return objects;
        Map<String, DriveObject> visible = new java.util.LinkedHashMap<>();
        for (DriveObject object : objects) if (!internalPath(object.path())) visible.put(object.path(), object);
        if (fileMapper != null) {
            var rows = fileMapper.selectList(scope);
            var active = new java.util.HashMap<String, org.dromara.easyshare.drive.domain.EsFile>();
            for (var row : rows) if (org.dromara.easyshare.drive.domain.EsFile.STATE_ACTIVE.equals(row.getState()))
                active.put(row.getFilePath(), row);
            for (var row : rows) if (!active.containsKey(row.getFilePath())) {
                visible.remove(row.getFilePath());
                visible.remove(row.getFilePath() + "/");
            }
            for (var row : active.values()) if (row.getContentPath() != null && !row.directoryEntry()) {
                var time = row.getUpdateTime() == null ? row.getCreateTime() : row.getUpdateTime();
                visible.put(row.getFilePath(), new DriveObject(row.getFilePath(), row.getFileSize() == null ? 0 : row.getFileSize(),
                    time == null ? null : time.atZone(java.time.ZoneId.systemDefault()).toInstant()));
            }
        }
        return new ArrayList<>(visible.values());
    }

    private volatile S3AsyncClient client;
    private volatile S3Presigner presigner;
    private volatile S3Presigner internalPresigner;
    private volatile S3Presigner lanPresigner;

    /**
     * 惰性初始化 S3 客户端，未配置 RustFS 时不影响控制面其余功能启动。
     */
    private void ensureReady() {
        if (client != null) {
            return;
        }
        synchronized (this) {
            if (client != null) {
                return;
            }
            if (isBlank(properties.getEndpoint()) || isBlank(properties.getAccessKey())
                || isBlank(properties.getSecretKey()) || isBlank(properties.getBucket())) {
                throw new ServiceException("云盘存储未配置，请检查控制面 easyshare.drive.* 配置");
            }
            StaticCredentialsProvider credentials = StaticCredentialsProvider.create(
                AwsBasicCredentials.create(properties.getAccessKey(), properties.getSecretKey()));
            Region region = Region.of(properties.getRegion());
            URI endpoint = URI.create(properties.getEndpoint());
            // 默认客户端地址参与签名；控制面对象操作走独立内网，避免 NPS 回流。
            URI internalEndpoint = isBlank(properties.getInternalEndpoint())
                ? endpoint : URI.create(properties.getInternalEndpoint());
            URI lanEndpoint = null;
            try { lanEndpoint = clientLanEndpoint(); }
            catch (ServiceException | IllegalArgumentException ex) {
                // 可选入口误配不能影响默认存储；日志不打印地址、签名或凭据。
                log.warn("客户端内网入口未启用，请检查内网域名、TLS、路径与端口配置");
            }

            // forcePathStyle：RustFS 与 MinIO 一样不支持 virtual-host 风格桶名
            // checksum WHEN_REQUIRED：SDK 2.30+ 默认发 CRC32 分块校验，RustFS beta 不认
            this.presigner = S3Presigner.builder()
                .region(region)
                .credentialsProvider(credentials)
                .endpointOverride(endpoint)
                .serviceConfiguration(S3Configuration.builder().pathStyleAccessEnabled(true).build())
                .build();
            // 内网 Host 本身参与 SigV4；不能在公网 URL 签好后替换地址。
            this.internalPresigner = S3Presigner.builder()
                .region(region)
                .credentialsProvider(credentials)
                .endpointOverride(internalEndpoint)
                .serviceConfiguration(S3Configuration.builder().pathStyleAccessEnabled(true).build())
                .build();
            if (lanEndpoint != null && !lanEndpoint.toString().equals(endpoint.toString().replaceAll("/$", ""))) {
                this.lanPresigner = S3Presigner.builder()
                    .region(region)
                    .credentialsProvider(credentials)
                    .endpointOverride(lanEndpoint)
                    .serviceConfiguration(S3Configuration.builder().pathStyleAccessEnabled(true).build())
                    .build();
            }
            this.client = S3AsyncClient.builder()
                .credentialsProvider(credentials)
                .endpointOverride(internalEndpoint)
                .region(region)
                .forcePathStyle(true)
                .requestChecksumCalculation(RequestChecksumCalculation.WHEN_REQUIRED)
                .responseChecksumValidation(ResponseChecksumValidation.WHEN_REQUIRED)
                .httpClient(NettyNioAsyncHttpClient.builder()
                    .connectionTimeout(Duration.ofSeconds(60))
                    .maxConcurrency(64)
                    .build())
                .build();
        }
    }

    /**
     * 按前缀签发上传 URL。刻意不签 Content-Type：客户端可自由带该头而不破坏签名。
     * 前缀与大小由服务端产出；Content-Length 纳入签名，直传不能超过声明大小。
     *
     * @param prefix   空间前缀
     * @param relative 相对路径
     * @param size     已登记的字节数，允许空文件
     * @return 预签名 PUT URL
     */
    public String presignPutAt(String prefix, String relative, long size) {
        return presignPutUrlsAt(prefix, relative, size).url();
    }

    /** 同一暂存键独立签发两条路径，切换链路不会重新登记上传或推进版本。 */
    public TransferUrls presignPutUrlsAt(String prefix, String relative, long size) {
        if (size < 0) throw new ServiceException("文件大小无效");
        ensureReady();
        requireSafePutExpiry();
        String key = DriveKeys.keyAt(prefix, relative);
        var request = software.amazon.awssdk.services.s3.model.PutObjectRequest.builder()
            .bucket(properties.getBucket()).key(key).contentLength(size).build();
        String url = presigner.presignPutObject(b -> b
                .signatureDuration(properties.getPutExpiry())
                .putObjectRequest(request))
            .url().toExternalForm();
        String lanUrl = lanPresigner == null ? null : lanPresigner.presignPutObject(b -> b
            .signatureDuration(properties.getPutExpiry()).putObjectRequest(request)).url().toExternalForm();
        return new TransferUrls(url, lanUrl);
    }

    /**
     * 按前缀签发下载 URL。
     *
     * @param prefix   空间前缀
     * @param relative 相对路径
     * @return 预签名 GET URL
     */
    public String presignGetAt(String prefix, String relative) {
        return presignGetUrlsAt(prefix, relative).url();
    }

    /** 正文映射只读取一次，两条地址必须指向同一已发布内容。 */
    public TransferUrls presignGetUrlsAt(String prefix, String relative) {
        ensureReady();
        String key = DriveKeys.keyAt(prefix, readablePath(prefix, relative));
        var request = GetObjectRequest.builder().bucket(properties.getBucket()).key(key).build();
        String url = presigner.presignGetObject(b -> b
                .signatureDuration(properties.getGetExpiry())
                .getObjectRequest(request))
            .url().toExternalForm();
        String lanUrl = lanPresigner == null ? null : lanPresigner.presignGetObject(b -> b
            .signatureDuration(properties.getGetExpiry()).getObjectRequest(request)).url().toExternalForm();
        return new TransferUrls(url, lanUrl);
    }

    /** 默认地址保持旧契约，内网能力仍为同一对象的短期签名，不包含静态密钥。 */
    public record TransferUrls(String url, String lanUrl) {}

    private URI clientLanEndpoint() {
        boolean explicit = !isBlank(properties.getLanEndpoint());
        String value = explicit ? properties.getLanEndpoint() : properties.getInternalEndpoint();
        if (isBlank(value)) return null;
        URI origin;
        try { origin = URI.create(value.trim()); }
        catch (IllegalArgumentException ex) {
            throw new ServiceException("客户端内网存储入口无效");
        }
        String host = origin.getHost();
        if (host != null && host.startsWith("[")) host = host.substring(1, host.length() - 1);
        boolean literal = host != null && (host.contains(":") || host.matches("[0-9]+\\.[0-9]+\\.[0-9]+\\.[0-9]+"));
        if (!explicit && !literal) return null;
        // 私有 IP 本身不能证明服务器身份，HTTPS 默认入口的内网路径必须保持 TLS。
        if ("https".equalsIgnoreCase(URI.create(properties.getEndpoint()).getScheme())
            && !"https".equalsIgnoreCase(origin.getScheme())) {
            if (explicit) log.warn("HTTPS 存储的内网入口也必须使用 HTTPS，已保留默认入口");
            return null;
        }
        if (!("https".equals(origin.getScheme()) || "http".equals(origin.getScheme())) || host == null
            || origin.getUserInfo() != null || origin.getRawQuery() != null || origin.getRawFragment() != null
            || origin.getPort() == 0 || origin.getPort() > 65535
            || !(origin.getPath() == null || origin.getPath().isEmpty() || "/".equals(origin.getPath())))
            throw new ServiceException("客户端内网存储入口必须是完整 HTTP(S) 地址，不能带路径或凭据");
        if (literal) {
            try {
                var address = java.net.InetAddress.getByName(host);
                byte[] bytes = address.getAddress();
                boolean privateAddress = address.isSiteLocalAddress() || (bytes.length == 16 && (bytes[0] & 0xfe) == 0xfc);
                if (!privateAddress || address.isLoopbackAddress() || address.isAnyLocalAddress()) {
                    if (!explicit) return null;
                    throw new ServiceException("客户端内网存储入口必须使用非回环私有地址");
                }
            } catch (java.net.UnknownHostException ex) {
                throw new ServiceException("客户端内网存储入口 IP 无效");
            }
        } else if ("localhost".equalsIgnoreCase(host)) {
            throw new ServiceException("客户端内网存储入口不能使用 localhost");
        }
        return URI.create(origin.toString().replaceAll("/$", ""));
    }

    /** 成员收发不把地址交给页面；一分钟下载窗口降低撤回后的旧签名存活时间。 */
    public String presignDeliveryGetAt(String prefix, String relative) {
        return presignDeliveryGetUrlsAt(prefix, relative).url();
    }

    /** 成员投递沿用一分钟窗口，两条入口绑定同一封存正文。 */
    public TransferUrls presignDeliveryGetUrlsAt(String prefix, String relative) {
        ensureReady();
        String key = DriveKeys.keyAt(prefix, relative);
        var request = GetObjectRequest.builder().bucket(properties.getBucket()).key(key).build();
        String url = presigner.presignGetObject(b -> b.signatureDuration(Duration.ofSeconds(60))
            .getObjectRequest(request))
            .url().toExternalForm();
        String lanUrl = lanPresigner == null ? null : lanPresigner.presignGetObject(b -> b
            .signatureDuration(Duration.ofSeconds(60)).getObjectRequest(request)).url().toExternalForm();
        return new TransferUrls(url, lanUrl);
    }

    /** 知识服务专用正文下载地址，仍按目录映射定位已发布内容。 */
    public String presignInternalGetAt(String prefix, String relative) {
        ensureReady();
        String key = DriveKeys.keyAt(prefix, readablePath(prefix, relative));
        return internalPresigner.presignGetObject(b -> b
                .signatureDuration(properties.getGetExpiry())
                .getObjectRequest(r -> r.bucket(properties.getBucket()).key(key)))
            .url().toExternalForm();
    }

    /** 对象存在性以存储为准；只有明确的缺键响应返回 null，权限与网络故障继续上抛。 */
    public ObjectMetadata metadataAt(String prefix, String relative) {
        ensureReady();
        String key = DriveKeys.keyAt(prefix, readablePath(prefix, relative));
        try {
            var head = client.headObject(HeadObjectRequest.builder()
                .bucket(properties.getBucket()).key(key).build()).join();
            String etag = head.eTag();
            if (etag != null && etag.length() >= 2 && etag.startsWith("\"") && etag.endsWith("\"")) {
                etag = etag.substring(1, etag.length() - 1);
            }
            return new ObjectMetadata(head.contentLength(), etag);
        } catch (java.util.concurrent.CompletionException ex) {
            Throwable cause = ex.getCause() == null ? ex : ex.getCause();
            if (cause instanceof S3Exception s3 && s3.statusCode() == 404) {
                String code = s3.awsErrorDetails() == null ? null : s3.awsErrorDetails().errorCode();
                if (code == null || "NoSuchKey".equals(code) || "NotFound".equals(code) || "404".equals(code)) {
                    return null;
                }
            }
            throw new ServiceException("对象元数据校验失败: " + cause.getMessage());
        }
    }

    /** 流式核验整对象正文；ETag（含分片 ETag）不是内容哈希。 */
    public String sha256At(String prefix, String relative) {
        ensureReady();
        String key = DriveKeys.keyAt(prefix, readablePath(prefix, relative));
        try (var input = client.getObject(GetObjectRequest.builder()
            .bucket(properties.getBucket()).key(key).build(),
            AsyncResponseTransformer.toBlockingInputStream()).join()) {
            return digestInput(input);
        } catch (IOException | RuntimeException ex) {
            // 不透传 SDK/网络错误原文，避免 URL、请求头或凭据泄露。
            throw new ServiceException("对象 SHA-256 内容校验失败，请确认对象存在且可读后重试");
        }
    }

    /** 已封存对象的整文件 MD5，由服务端流式计算，不能把客户端摘要当作秒传凭证。 */
    public String md5At(String prefix, String relative) {
        ensureReady();
        String key = DriveKeys.keyAt(prefix, readablePath(prefix, relative));
        try (var input = client.getObject(GetObjectRequest.builder().bucket(properties.getBucket()).key(key).build(),
            AsyncResponseTransformer.toBlockingInputStream()).join()) {
            MessageDigest digest = MessageDigest.getInstance("MD5");
            byte[] buffer = new byte[64 * 1024];
            for (int read; (read = input.read(buffer)) != -1;) digest.update(buffer, 0, read);
            return java.util.HexFormat.of().formatHex(digest.digest());
        } catch (IOException | RuntimeException | NoSuchAlgorithmException ex) {
            throw new ServiceException("上传正文校验暂时失败，请重试确认");
        }
    }

    /** HEAD 大小相同还须逐字节流式哈希相同；缺对象返回 false，读取故障上抛。 */
    public boolean sameSnapshotContent(String prefix, String source, String target) {
        ObjectMetadata sourceMetadata = metadataAt(prefix, source);
        ObjectMetadata targetMetadata = metadataAt(prefix, target);
        return sourceMetadata != null && targetMetadata != null
            && sourceMetadata.size() == targetMetadata.size()
            && this.sha256At(prefix, source).equals(this.sha256At(prefix, target));
    }

    /** 固定大小缓冲；流的所有权归调用方，sha256At 用 try-with-resources 关闭。 */
    static String digestInput(InputStream input) throws IOException {
        MessageDigest digest;
        try {
            digest = MessageDigest.getInstance("SHA-256");
        } catch (NoSuchAlgorithmException ex) {
            throw new IllegalStateException("Java 运行环境缺少 SHA-256 算法", ex);
        }
        byte[] buffer = new byte[64 * 1024];
        for (int read; (read = input.read(buffer)) != -1;) {
            digest.update(buffer, 0, read);
        }
        return java.util.HexFormat.of().formatHex(digest.digest());
    }

    /** 单请求对象的 ETag 可核对 MD5；分片 ETag 不匹配时不采用秒传。 */
    public record ObjectMetadata(long size, String etag) {
        public boolean matches(long expectedSize, String md5) {
            return size == expectedSize && md5 != null && md5.matches("(?i)[0-9a-f]{32}")
                && md5.equalsIgnoreCase(etag);
        }
    }

    /**
     * 按前缀列举对象。
     *
     * @param prefix 空间前缀
     * @return 对象列表（路径为相对路径）
     */
    public List<DriveObject> listAt(String prefix) {
        ensureReady();
        List<DriveObject> objects = new ArrayList<>();
        eachObject(prefix, (key, size, modified) -> {
            if (!key.endsWith("/")) {
                objects.add(new DriveObject(key.substring(prefix.length()), size, modified));
            }
        });
        return withPublished(prefix, objects);
    }

    /**
     * 按前缀列举对象（含目录标记对象）。
     *
     * <p>与 {@link #listAt} 的唯一差别是不过滤尾斜杠对象。目录在对象存储里没有
     * 实体，只有「键以 / 结尾的 0 字节标记对象」——{@link #listAt} 把它过滤掉，
     * 于是空文件夹建了也看不见；本方法专供网盘页（/objects?includeDirs=true）
     * 使用，让目录标记参与列表，由客户端按尾斜杠识别为文件夹。
     *
     * <p>其他出口（挂载盘 / WebDAV / 快搜 / 增量列举）继续走 {@link #listAt}：
     * 它们各自有既定的目录语义，忽然多出一种 0 字节「文件」只会造成混乱。
     *
     * @param prefix 空间前缀
     * @return 对象列表（路径为相对路径；目录对象路径带尾斜杠）
     */
    public List<DriveObject> listWithDirs(String prefix) {
        ensureReady();
        List<DriveObject> objects = new ArrayList<>();
        eachObject(prefix, (key, size, modified) ->
            objects.add(new DriveObject(key.substring(prefix.length()), size, modified)));
        return withPublished(prefix, objects);
    }

    /**
     * 创建目录标记对象（0 字节、键以 / 结尾）。
     *
     * <p>S3 系存储没有目录实体，空目录靠标记对象占位；重复创建同一路径时
     * PutObject 覆盖同内容，天然幂等，调用方无需先查存在性。
     *
     * <p>这里只写存储标记；稳定目录身份、版本与回收站由 DriveFileService 管理。
     *
     * @param prefix   空间前缀
     * @param relative 目录的相对路径（规范化后不含首尾斜杠）
     */
    public void createDirectory(String prefix, String relative) {
        ensureReady();
        String key = DriveKeys.keyAt(prefix, relative) + "/";
        join(client.putObject(b -> b
            .bucket(properties.getBucket()).key(key)
            .contentType("application/x-directory")
            .contentLength(0L),
            AsyncRequestBody.empty()));
    }

    /**
     * 创建 Multipart 上传会话（Upload Session 切片，2026-09-06）。
     *
     * @return S3 uploadId
     */
    public String createUpload(String prefix, String relative) {
        ensureReady();
        String key = DriveKeys.keyAt(prefix, relative);
        return join(client.createMultipartUpload(b -> b
                .bucket(properties.getBucket()).key(key)))
            .uploadId();
    }

    /**
     * 签发单分片上传 URL（含 uploadId、partNumber 与确切字节数签名）。
     */
    public String presignPartAt(String prefix, String relative, String uploadId, int partNumber, long size) {
        return presignPartUrlsAt(prefix, relative, uploadId, partNumber, size).url();
    }

    /** 两条分片地址共享 uploadId、partNumber、字节数，失败回退不创建第二份上传。 */
    public TransferUrls presignPartUrlsAt(String prefix, String relative, String uploadId, int partNumber, long size) {
        if (size <= 0 || partNumber < 1 || partNumber > 10000) throw new ServiceException("上传分片无效");
        ensureReady();
        requireSafePutExpiry();
        String key = DriveKeys.keyAt(prefix, relative);
        var request = UploadPartRequest.builder().bucket(properties.getBucket()).key(key)
            .uploadId(uploadId).partNumber(partNumber).contentLength(size).build();
        String url = presigner.presignUploadPart(b -> b
                .signatureDuration(properties.getPutExpiry())
                .uploadPartRequest(request))
            .url().toExternalForm();
        String lanUrl = lanPresigner == null ? null : lanPresigner.presignUploadPart(b -> b
            .signatureDuration(properties.getPutExpiry()).uploadPartRequest(request)).url().toExternalForm();
        return new TransferUrls(url, lanUrl);
    }

    /** 升级排空及暂存回收以十五分钟为最大签名寿命，配置不能悄悄突破此边界。 */
    private void requireSafePutExpiry() {
        if (properties.getPutExpiry() == null || properties.getPutExpiry().isZero()
            || properties.getPutExpiry().isNegative() || properties.getPutExpiry().compareTo(Duration.ofMinutes(15)) > 0)
            throw new ServiceException("上传地址有效期必须在 1 秒到 15 分钟之间");
    }

    /**
     * 提交分片清单完成上传。uploadId 已被消费（重复 Complete/已 Abort）时抛
     * ServiceException——幂等语义由会话表状态在上层保证。
     */
    public void completeUpload(String prefix, String relative, String uploadId,
                               List<UploadPart> parts) {
        ensureReady();
        String key = DriveKeys.keyAt(prefix, relative);
        List<CompletedPart> completed = parts.stream()
            .map(part -> CompletedPart.builder()
                .partNumber(part.partNumber()).eTag(part.etag()).build())
            .toList();
        join(client.completeMultipartUpload(b -> b
            .bucket(properties.getBucket()).key(key).uploadId(uploadId)
            .multipartUpload(CompletedMultipartUpload.builder()
                .parts(completed).build())));
    }

    /**
     * 放弃 Multipart 会话并清理 S3 端已传分片。uploadId 已不存在时静默成功
     * （Abort 本就是清理语义）。
     */
    public void abortUpload(String prefix, String relative, String uploadId) {
        ensureReady();
        String key = DriveKeys.keyAt(prefix, relative);
        try {
            client.abortMultipartUpload(b -> b
                .bucket(properties.getBucket()).key(key).uploadId(uploadId)).join();
        } catch (RuntimeException ex) {
            Throwable cause = ex instanceof java.util.concurrent.CompletionException && ex.getCause() != null
                ? ex.getCause() : ex;
            // 只有明确的会话不存在才是幂等成功；权限、存储或网络失败必须保留清理重试。
            if (cause instanceof S3Exception s3 && s3.statusCode() == 404
                && s3.awsErrorDetails() != null && "NoSuchUpload".equals(s3.awsErrorDetails().errorCode())) return;
            throw new ServiceException("取消分片上传暂时失败，请稍后重试");
        }
    }

    /**
     * 上传分片回执：分片号与 S3 返回的 ETag（Complete 的最小必填项）。
     */
    public record UploadPart(int partNumber, String etag) {
    }

    /**
     * 按前缀删除对象。
     *
     * @param prefix   空间前缀
     * @param relative 相对路径
     */
    public void deleteAt(String prefix, String relative) {
        ensureReady();
        String key = DriveKeys.keyAt(prefix, relative);
        join(client.deleteObject(b -> b.bucket(properties.getBucket()).key(key)));
    }

    /**
     * 删除目录标记对象。与 {@link #createDirectory} 对称：键要拼回尾斜杠，
     * 而 {@link DriveKeys#keyAt} 内部的 normalizeRelative 拒绝尾斜杠，
     * 故这里不能复用 deleteAt，必须自己拼键。
     *
     * @param prefix   空间前缀
     * @param relative 目录的相对路径（规范化后不含首尾斜杠）
     */
    public void deleteDirectory(String prefix, String relative) {
        ensureReady();
        String key = DriveKeys.keyAt(prefix, relative) + "/";
        join(client.deleteObject(b -> b.bucket(properties.getBucket()).key(key)));
    }

    /**
     * 删除目录及其内部**所有目录标记对象**（递归删的存储侧一半，文件对象不碰）。
     *
     * <p>为什么只删标记对象：文件对象此刻已归回收站里的行所有，
     * 由 {@code /recycle/purge} 或 30 天巡检负责真删；这里若一起删，
     * 还原出来的就是「目录在、内容空」的幽灵文件。
     *
     * <p>先收集再删：{@link #eachObject} 是分页遍历，边删边翻页会让后续页
     * 的 continuationToken 指向已经变动的结果集。
     *
     * @param prefix   空间前缀
     * @param relative 目录相对路径（不含首尾斜杠）
     * @return 删除的子目录标记对象数（不含目录自身）
     */
    public int deleteDirectoryTree(String prefix, String relative) {
        ensureReady();
        String dirKey = DriveKeys.keyAt(prefix, relative) + "/";
        List<String> markers = new ArrayList<>();
        eachObject(dirKey, (key, size, modified) -> {
            if (key.endsWith("/") && !key.equals(dirKey)) {
                markers.add(key);
            }
        });
        for (String marker : markers) {
            join(client.deleteObject(b -> b.bucket(properties.getBucket()).key(marker)));
        }
        join(client.deleteObject(b -> b.bucket(properties.getBucket()).key(dirKey)));
        return markers.size();
    }

    /**
     * 服务端复制对象（改名的第一步）：字节不出对象存储，不经过控制面，也不占客户端带宽。
     *
     * <p>S3 的 CopyObject 是**服务端操作**，这对「资源管理器里改个名」很关键——
     * 旧实现走「下载 + 上传 + 删除」，一个 2 GB 文件改名要先下载再上传，
     * 客户端等几分钟、流量翻倍，且中途失败留下两份。
     *
     * <p>单次 CopyObject 上限 5 GB（S3 规范）。超过需分片复制，当前不实现；
     * 调用方按返回值判断是否成功，不做静默降级。
     *
     * @param prefix   空间前缀
     * @param from     源相对路径
     * @param to       目标相对路径
     */
    public void copyAt(String prefix, String from, String to) {
        ensureReady();
        String sourcePath = readablePath(prefix, from);
        String sourceKey = DriveKeys.keyAt(prefix, sourcePath);
        String targetKey = DriveKeys.keyAt(prefix, to);
        ObjectMetadata metadata = metadataAt(prefix, sourcePath);
        if (metadata == null) throw new ServiceException("待复制正文不存在，未改变已发布文件");
        String condition = metadata.etag() == null ? null : "\"" + metadata.etag() + "\"";
        if (metadata.size() <= 5L * 1024 * 1024 * 1024) {
            join(client.copyObject(b -> b.sourceBucket(properties.getBucket()).sourceKey(sourceKey)
                .destinationBucket(properties.getBucket()).destinationKey(targetKey).copySourceIfMatch(condition)));
            return;
        }
        // 大文件使用服务端分片复制；固定内存，且每片锁定同一个源 ETag，防止混合版本。
        String uploadId = createUpload(prefix, to);
        List<UploadPart> parts = new ArrayList<>();
        long partSize = Math.max(128L * 1024 * 1024, (metadata.size() + 9999L) / 10000L);
        try {
            for (long start = 0; start < metadata.size(); start += partSize) {
                int partNumber = parts.size() + 1;
                String range = "bytes=" + start + "-" + Math.min(metadata.size() - 1, start + partSize - 1);
                var result = join(client.uploadPartCopy(b -> b.sourceBucket(properties.getBucket()).sourceKey(sourceKey)
                    .destinationBucket(properties.getBucket()).destinationKey(targetKey).uploadId(uploadId)
                    .partNumber(partNumber).copySourceRange(range).copySourceIfMatch(condition)));
                parts.add(new UploadPart(partNumber, result.copyPartResult().eTag()));
            }
            completeUpload(prefix, to, uploadId, parts);
        } catch (RuntimeException ex) {
            abortUpload(prefix, to, uploadId);
            throw ex;
        }
    }

    /**
     * 汇总某前缀下所有对象的字节数。配额校验的用量来源——真值只在这里，不在库里。
     *
     * @param prefix 空间前缀
     * @return 已用字节数
     */
    public long sumBytes(String prefix) {
        ensureReady();
        long[] total = {0L};
        // 暂存是同一次上传的短期副本；用户额度统计正文和历史，暂存由过期回收控制。
        eachObject(prefix, (key, size, modified) -> { if (!key.startsWith(prefix + ".uploads/")) total[0] += size; });
        return total[0];
    }

    /**
     * 单次全桶遍历，按空间前缀分组汇总字节数。
     * <p>
     * 管理页要显示每个账号的已用量，逐账号 list 会是 N 次请求；这里一次列完按前缀分组，
     * 只发一次（翻页除外）。
     *
     * @return 空间前缀 → 已用字节数
     */
    public Map<String, Long> sumBytesGrouped() {
        ensureReady();
        Map<String, Long> grouped = new HashMap<>();
        eachObject("", (key, size, modified) -> {
            String prefix = spacePrefixOf(key);
            if (prefix != null && !key.startsWith(prefix + ".uploads/")) {
                grouped.merge(prefix, size, Long::sum);
            }
        });
        return grouped;
    }

    /**
     * 从对象键反推它属于哪个空间前缀，不属于任何已知空间返回 null。
     */
    private static String spacePrefixOf(String key) {
        if (key.startsWith(DriveKeys.sharedPrefix())) {
            return DriveKeys.sharedPrefix();
        }
        if (key.startsWith("users/") || key.startsWith("spaces/")) {
            int slash = key.indexOf('/', key.indexOf('/') + 1);
            if (slash > 0) {
                return key.substring(0, slash + 1);
            }
        }
        return null;
    }

    /** 历史逻辑路径逐层登记；delimiter 跳过整棵内部封存正文，不读取任何正文。 */
    public LegacyListingPage legacyListingPage(String prefix, String directory, String continuation) {
        ensureReady();
        String relativePrefix = directory.isEmpty() ? "" : DriveKeys.normalizeRelative(directory) + "/";
        ListObjectsV2Response response = join(client.listObjectsV2(b -> b.bucket(properties.getBucket())
            .prefix(prefix + relativePrefix).delimiter("/").maxKeys(500).continuationToken(continuation)
            .overrideConfiguration(override -> override.apiCallTimeout(Duration.ofSeconds(8)))));
        List<DriveObject> objects = new ArrayList<>();
        response.contents().forEach(object -> {
            if (!object.key().startsWith(prefix)) throw new ServiceException("历史目录响应越过空间边界");
            String path = object.key().substring(prefix.length());
            if (!path.isEmpty() && !internalPath(path)) objects.add(new DriveObject(path, object.size(), object.lastModified()));
        });
        List<String> directories = new ArrayList<>();
        response.commonPrefixes().forEach(common -> {
            if (!common.prefix().startsWith(prefix)) throw new ServiceException("历史目录响应越过空间边界");
            String path = common.prefix().substring(prefix.length()).replaceAll("/+$", "");
            if (!path.isEmpty() && !internalPath(path)) directories.add(DriveKeys.normalizeRelative(path));
        });
        String next = Boolean.TRUE.equals(response.isTruncated()) ? response.nextContinuationToken() : null;
        if (Boolean.TRUE.equals(response.isTruncated()) && (next == null || next.isBlank() || next.equals(continuation)))
            throw new ServiceException("历史目录分页位置无效，请重试");
        return new LegacyListingPage(objects, directories, next);
    }

    public record LegacyListingPage(List<DriveObject> objects, List<String> directories, String next) { }

    /**
     * 翻页遍历某前缀下的对象，屏蔽 continuation token 细节。
     */
    private void eachObject(String prefix, ObjectVisitor visitor) {
        String token = null;
        do {
            final String continuation = token;
            ListObjectsV2Response response = join(client.listObjectsV2(b -> b
                .bucket(properties.getBucket())
                .prefix(prefix)
                .maxKeys(1000)
                .continuationToken(continuation)));
            response.contents().forEach(o -> visitor.visit(o.key(), o.size(), o.lastModified()));
            token = Boolean.TRUE.equals(response.isTruncated()) ? response.nextContinuationToken() : null;
        } while (token != null);
    }

    /**
     * 对象访问回调。
     */
    private interface ObjectVisitor {
        void visit(String key, long size, java.time.Instant lastModified);
    }

    /**
     * 阻塞等待异步结果，并把 SDK 的 CompletionException 展开为可读错误。
     */
    private static <T> T join(java.util.concurrent.CompletableFuture<T> future) {
        try {
            return future.join();
        } catch (java.util.concurrent.CompletionException e) {
            Throwable cause = e.getCause() == null ? e : e.getCause();
            throw new ServiceException("对象存储访问失败: " + cause.getMessage());
        }
    }

    private static boolean isBlank(String value) {
        return value == null || value.isBlank();
    }

    @PreDestroy
    public void close() {
        if (lanPresigner != null) {
            lanPresigner.close();
        }
        if (internalPresigner != null) {
            internalPresigner.close();
        }
        if (presigner != null) {
            presigner.close();
        }
        if (client != null) {
            client.close();
        }
    }
}
