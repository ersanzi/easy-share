package org.dromara.easyshare.drive;

import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.Timeout;
import org.dromara.easyshare.drive.domain.EsFile;
import org.dromara.easyshare.drive.mapper.EsFileMapper;
import org.springframework.test.util.ReflectionTestUtils;
import static org.mockito.Mockito.*;

import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;
import java.io.IOException;
import java.net.InetSocketAddress;
import java.net.URI;
import java.net.URLDecoder;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.Arrays;
import java.util.HexFormat;
import java.util.List;
import java.util.Map;
import java.util.TreeMap;
import java.util.concurrent.CopyOnWriteArrayList;

import static org.junit.jupiter.api.Assertions.*;

/** 使用真实 SDK 和隔离回环服务，验证公网签名与内网存储操作各自的地址。 */
@Timeout(30)
class DriveStorageEndpointTest {
    private static final String PREFIX = "users/1/";
    private static final String BUCKET = "isolated-test-bucket";
    private static final String ACCESS_KEY = "test-access";
    private static final String SECRET_KEY = "test-secret";

    @Test
    void internalSourceAndPublicGetIndependentlySignMappedImmutableBody() throws Exception {
        DriveProperties properties = properties("http://objects.example.invalid:11080");
        properties.setInternalEndpoint("http://rustfs:9000");
        DriveStorage storage = new DriveStorage(properties);
        var files = mock(EsFileMapper.class);
        ReflectionTestUtils.setField(storage, "fileMapper", files);
        var row = new EsFile(); row.setContentPath(".content/immutable-version-3");
        when(files.selectOne(any())).thenReturn(row);
        try {
            URI internal = URI.create(storage.presignInternalGetAt(PREFIX, "policy.txt"));
            URI external = URI.create(storage.presignGetAt(PREFIX, "policy.txt"));
            assertEquals("rustfs:9000", internal.getRawAuthority());
            assertEquals("objects.example.invalid:11080", external.getRawAuthority());
            assertEquals("/" + BUCKET + "/users/1/.content/immutable-version-3", internal.getPath());
            assertEquals(internal.getRawPath(), external.getRawPath());
            assertEquals("600", query(internal).get("X-Amz-Expires"));
            assertNotEquals(query(internal).get("X-Amz-Signature"), query(external).get("X-Amz-Signature"));
            assertSignature(internal, "GET");
            assertSignature(external, "GET");
            // 传入已锁定的正文引用不再二次解析可变逻辑路径。
            assertEquals(internal.getPath(), URI.create(storage.presignInternalGetAt(PREFIX, row.getContentPath())).getPath());
        } finally {
            storage.close();
        }
    }

    @Test
    void publicSignaturesKeepTlsHostPortEncodedPathAndMultipartQuery() throws Exception {
        DriveProperties properties = properties("https://storage.example.invalid:11543/s3");
        properties.setInternalEndpoint("http://127.0.0.1:9");
        DriveStorage storage = new DriveStorage(properties);
        try {
            String relative = "资料/report + %?.txt";
            URI put = URI.create(storage.presignPutAt(PREFIX, relative, 1024));
            URI get = URI.create(storage.presignGetAt(PREFIX, relative));
            URI part = URI.create(storage.presignPartAt(PREFIX, relative, "upload/+ =?&", 7, 17));
            for (URI url : List.of(put, get, part)) {
                assertEquals("https", url.getScheme());
                assertEquals("storage.example.invalid:11543", url.getRawAuthority());
                assertEquals("/s3/" + BUCKET + "/users/1/资料/report + %?.txt", url.getPath());
                assertTrue(url.getRawPath().endsWith("/report%20%2B%20%25%3F.txt"));
                assertEquals(url == get ? "host" : "content-length;host", query(url).get("X-Amz-SignedHeaders"));
                assertTrue(query(url).get("X-Amz-Credential").startsWith(ACCESS_KEY + "/"));
                assertFalse(url.toString().contains(SECRET_KEY));
            }
            assertEquals("900", query(put).get("X-Amz-Expires"));
            assertEquals("600", query(get).get("X-Amz-Expires"));
            assertEquals("upload/+ =?&", query(part).get("uploadId"));
            assertEquals("7", query(part).get("partNumber"));
            // 独立重算 SigV4，证明签名包含公网 Host 与端口，而不是签后替换地址。
            assertSignature(put, "PUT", 1024L);
            assertSignature(get, "GET");
            assertSignature(part, "PUT", 17L);
        } finally {
            storage.close();
        }
    }

    @Test
    void metadataBodyCopyAndLifecycleOperationsUseOnlyInternalEndpoint() throws Exception {
        try (LocalS3 internal = new LocalS3(); LocalS3 external = new LocalS3()) {
            DriveProperties properties = properties(external.endpoint());
            properties.setInternalEndpoint(internal.endpoint());
            DriveStorage storage = new DriveStorage(properties);
            try {
                var metadata = storage.metadataAt(PREFIX, "file.txt");
                assertEquals(5, metadata.size());
                assertEquals("test-etag", metadata.etag());
                assertEquals(List.of("HEAD /" + BUCKET + "/users/1/file.txt"), internal.operations);
                assertTrue(external.operations.isEmpty(), "控制面 HEAD 不应穿过公网入口");

                assertEquals("2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824",
                    storage.sha256At(PREFIX, "file.txt"));
                assertEquals("5d41402abc4b2a76b9719d911017c592", storage.md5At(PREFIX, "file.txt"));
                storage.copyAt(PREFIX, "file.txt", "copy.txt");
                assertEquals("file.txt", storage.listAt(PREFIX).getFirst().path());
                storage.createDirectory(PREFIX, "folder");
                String uploadId = storage.createUpload(PREFIX, "multipart.txt");
                assertEquals("local-upload", uploadId);
                storage.completeUpload(PREFIX, "multipart.txt", uploadId,
                    List.of(new DriveStorage.UploadPart(1, "part-etag")));
                storage.abortUpload(PREFIX, "multipart.txt", uploadId);
                storage.deleteAt(PREFIX, "copy.txt");

                List<String> expectedOperations = List.of(
                    "HEAD /" + BUCKET + "/users/1/file.txt",
                    "GET /" + BUCKET + "/users/1/file.txt",
                    "GET /" + BUCKET + "/users/1/file.txt",
                    "HEAD /" + BUCKET + "/users/1/file.txt",
                    "PUT /" + BUCKET + "/users/1/copy.txt",
                    "GET /" + BUCKET,
                    "PUT /" + BUCKET + "/users/1/folder/",
                    "POST /" + BUCKET + "/users/1/multipart.txt",
                    "POST /" + BUCKET + "/users/1/multipart.txt",
                    "DELETE /" + BUCKET + "/users/1/multipart.txt",
                    "DELETE /" + BUCKET + "/users/1/copy.txt");
                assertEquals(expectedOperations.stream().sorted().toList(), internal.operations.stream().sorted().toList());
                assertTrue(external.operations.isEmpty(), "所有服务端对象操作均应使用内网地址");
                assertTrue(internal.hosts.stream().allMatch(internal.authority()::equals));
                assertTrue(internal.authorizations.stream().allMatch(value ->
                    value.startsWith("AWS4-HMAC-SHA256 Credential=" + ACCESS_KEY + "/")));
                assertEquals(List.of(BUCKET + "/users/1/file.txt"), internal.copySources.stream()
                    .map(source -> source.startsWith("/") ? source.substring(1) : source).toList());
                assertEquals(external.authority(), URI.create(storage.presignGetAt(PREFIX, "file.txt")).getRawAuthority());
            } finally {
                storage.close();
            }
        }
    }

    @Test
    void unsetAndBlankInternalEndpointKeepExistingEndpointForOperations() throws Exception {
        try (LocalS3 local = new LocalS3()) {
            for (String internalEndpoint : new String[]{null, "", "  "}) {
                DriveProperties properties = properties(local.endpoint());
                properties.setInternalEndpoint(internalEndpoint);
                DriveStorage storage = new DriveStorage(properties);
                try {
                    assertEquals(5, storage.metadataAt(PREFIX, "file.txt").size());
                    assertEquals(local.authority(), URI.create(storage.presignPutAt(PREFIX, "file.txt", 5)).getRawAuthority());
                    URI source = URI.create(storage.presignInternalGetAt(PREFIX, "file.txt"));
                    assertEquals(local.authority(), source.getRawAuthority());
                    assertSignature(source, "GET");
                } finally {
                    storage.close();
                }
            }
            assertEquals(3, local.operations.size());
        }
    }

    private static DriveProperties properties(String endpoint) {
        DriveProperties properties = new DriveProperties();
        properties.setEndpoint(endpoint);
        properties.setAccessKey(ACCESS_KEY);
        properties.setSecretKey(SECRET_KEY);
        properties.setBucket(BUCKET);
        return properties;
    }

    private static Map<String, String> query(URI url) {
        Map<String, String> values = new TreeMap<>();
        for (String pair : url.getRawQuery().split("&")) {
            String[] parts = pair.split("=", 2);
            values.put(URLDecoder.decode(parts[0], StandardCharsets.UTF_8),
                URLDecoder.decode(parts[1], StandardCharsets.UTF_8));
        }
        return values;
    }

    private static void assertSignature(URI url, String method) throws Exception {
        assertSignature(url, method, null);
    }

    private static void assertSignature(URI url, String method, Long length) throws Exception {
        assertEquals(signature(url, method, length), query(url).get("X-Amz-Signature"));
    }

    private static String signature(URI url, String method, Long length) throws Exception {
        var values = query(url);
        String scope = values.get("X-Amz-Credential").substring(ACCESS_KEY.length() + 1);
        String canonicalQuery = String.join("&", Arrays.stream(url.getRawQuery().split("&"))
            .filter(pair -> !pair.startsWith("X-Amz-Signature="))
            .sorted().toList());
        String canonicalHeaders = (length == null ? "" : "content-length:" + length + "\n")
            + "host:" + url.getRawAuthority() + "\n";
        String canonicalRequest = method + "\n" + url.getRawPath() + "\n" + canonicalQuery + "\n"
            + canonicalHeaders + "\n" + values.get("X-Amz-SignedHeaders") + "\nUNSIGNED-PAYLOAD";
        String stringToSign = "AWS4-HMAC-SHA256\n" + values.get("X-Amz-Date") + "\n" + scope + "\n"
            + HexFormat.of().formatHex(MessageDigest.getInstance("SHA-256")
                .digest(canonicalRequest.getBytes(StandardCharsets.UTF_8)));
        byte[] key = ("AWS4" + SECRET_KEY).getBytes(StandardCharsets.UTF_8);
        for (String part : scope.split("/")) key = hmac(key, part);
        return HexFormat.of().formatHex(hmac(key, stringToSign));
    }

    @Test
    void realSdkSignsExactSingleLengthIncludingZeroAndRejectsChangedLength() throws Exception {
        DriveStorage storage = new DriveStorage(properties("https://objects.example.invalid:11080"));
        try {
            for (long size : new long[]{0, 1, 1024}) {
                URI url = URI.create(storage.presignPutAt(PREFIX, ".uploads/isolated", size));
                assertEquals("content-length;host", query(url).get("X-Amz-SignedHeaders"));
                assertSignature(url, "PUT", size);
                assertNotEquals(query(url).get("X-Amz-Signature"), signature(url, "PUT", size + 1));
            }
        } finally { storage.close(); }
    }

    @Test
    void realSdkSignsExactPartLengthAndRejectsChangedLength() throws Exception {
        DriveStorage storage = new DriveStorage(properties("https://objects.example.invalid:11080"));
        try {
            for (long size : new long[]{1, 1024, 5242880}) {
                URI url = URI.create(storage.presignPartAt(PREFIX, ".content/isolated", "upload-id", 2, size));
                assertEquals("content-length;host", query(url).get("X-Amz-SignedHeaders"));
                assertSignature(url, "PUT", size);
                assertNotEquals(query(url).get("X-Amz-Signature"), signature(url, "PUT", size + 1));
            }
        } finally { storage.close(); }
    }

    private static byte[] hmac(byte[] key, String value) throws Exception {
        Mac mac = Mac.getInstance("HmacSHA256");
        mac.init(new SecretKeySpec(key, "HmacSHA256"));
        return mac.doFinal(value.getBytes(StandardCharsets.UTF_8));
    }

    /** 回环服务记录真实请求并返回最小 S3 响应，不加载生产配置或凭据。 */
    private static class LocalS3 implements AutoCloseable {
        private final HttpServer server;
        private final List<String> operations = new CopyOnWriteArrayList<>();
        private final List<String> copySources = new CopyOnWriteArrayList<>();
        private final List<String> hosts = new CopyOnWriteArrayList<>();
        private final List<String> authorizations = new CopyOnWriteArrayList<>();

        private LocalS3() throws IOException {
            server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
            server.createContext("/", this::respond);
            server.start();
        }

        private String authority() {
            return "127.0.0.1:" + server.getAddress().getPort();
        }

        private String endpoint() {
            return "http://" + authority();
        }

        private void respond(HttpExchange exchange) throws IOException {
            try (exchange) {
                String method = exchange.getRequestMethod();
                URI uri = exchange.getRequestURI();
                operations.add(method + " " + uri.getPath());
                hosts.add(exchange.getRequestHeaders().getFirst("Host"));
                authorizations.add(exchange.getRequestHeaders().getFirst("Authorization"));
                exchange.getRequestBody().readAllBytes();
                exchange.getResponseHeaders().set("ETag", "\"test-etag\"");
                String body = "hello";
                if ("HEAD".equals(method)) {
                    exchange.getResponseHeaders().set("Content-Length", "5");
                    exchange.sendResponseHeaders(200, -1);
                    return;
                }
                if ("GET".equals(method) && uri.getRawQuery() != null) {
                    body = "<ListBucketResult><IsTruncated>false</IsTruncated><Contents>"
                        + "<Key>users/1/file.txt</Key><Size>5</Size>"
                        + "<LastModified>2026-12-04T00:00:00Z</LastModified></Contents></ListBucketResult>";
                } else if ("PUT".equals(method)) {
                    String source = exchange.getRequestHeaders().getFirst("x-amz-copy-source");
                    if (source != null) {
                        copySources.add(source);
                        body = "<CopyObjectResult><ETag>\"test-etag\"</ETag></CopyObjectResult>";
                    } else body = "";
                } else if ("POST".equals(method)) {
                    body = uri.getRawQuery().startsWith("uploads")
                        ? "<InitiateMultipartUploadResult><UploadId>local-upload</UploadId></InitiateMultipartUploadResult>"
                        : "<CompleteMultipartUploadResult><ETag>\"test-etag\"</ETag></CompleteMultipartUploadResult>";
                } else if ("DELETE".equals(method)) body = "";
                byte[] bytes = body.getBytes(StandardCharsets.UTF_8);
                exchange.sendResponseHeaders(200, bytes.length == 0 ? -1 : bytes.length);
                if (bytes.length > 0) exchange.getResponseBody().write(bytes);
            }
        }

        @Override
        public void close() {
            server.stop(0);
        }
    }
}
