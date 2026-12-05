package org.dromara.easyshare.drive;

import org.dromara.common.core.exception.ServiceException;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.test.util.ReflectionTestUtils;
import software.amazon.awssdk.awscore.exception.AwsErrorDetails;
import software.amazon.awssdk.services.s3.S3AsyncClient;
import software.amazon.awssdk.services.s3.model.HeadObjectRequest;
import software.amazon.awssdk.services.s3.model.HeadObjectResponse;
import software.amazon.awssdk.services.s3.model.S3Exception;

import java.util.concurrent.CompletableFuture;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.*;

/** 精确区分缺对象和权限/服务异常，不将错误吞成不存在。 */
class DriveStorageMetadataTest {
    private DriveStorage storage;
    private S3AsyncClient client;
    private DriveProperties properties;

    @BeforeEach
    void setUp() {
        properties = new DriveProperties();
        properties.setBucket("isolated-test-bucket");
        storage = new DriveStorage(properties);
        client = mock(S3AsyncClient.class);
        ReflectionTestUtils.setField(storage, "client", client);
    }

    @Test
    void readsEmptyObjectMetadataAndStripsETagQuotes() {
        when(client.headObject(any(HeadObjectRequest.class))).thenReturn(CompletableFuture.completedFuture(
            HeadObjectResponse.builder().contentLength(0L).eTag("\"d41d8cd98f00b204e9800998ecf8427e\"").build()));
        var metadata = storage.metadataAt("users/1/", "empty.txt");
        assertTrue(metadata.matches(0, "d41d8cd98f00b204e9800998ecf8427e"));
        assertFalse(metadata.matches(1, "d41d8cd98f00b204e9800998ecf8427e"));
        var request = org.mockito.ArgumentCaptor.forClass(HeadObjectRequest.class);
        verify(client).headObject(request.capture());
        assertEquals("users/1/empty.txt", request.getValue().key());
        assertEquals("isolated-test-bucket", request.getValue().bucket());
    }

    @Test
    void missingObjectOnlyReturnsNull() {
        for (String code : new String[]{"NoSuchKey", "NotFound", "404"}) {
            when(client.headObject(any(HeadObjectRequest.class))).thenReturn(CompletableFuture.failedFuture(
                S3Exception.builder().statusCode(404)
                    .awsErrorDetails(AwsErrorDetails.builder().errorCode(code).build()).build()));
            assertNull(storage.metadataAt("users/1/", "missing.txt"));
        }
    }

    @Test
    void accessDeniedAndMissingBucketDoNotBecomeMissingObject() {
        for (var failure : new RuntimeException[]{
            S3Exception.builder().statusCode(403).message("denied").build(),
            S3Exception.builder().statusCode(404).awsErrorDetails(AwsErrorDetails.builder().errorCode("NoSuchBucket").build()).build(),
            S3Exception.builder().statusCode(503).message("unavailable").build()}) {
            when(client.headObject(any(HeadObjectRequest.class))).thenReturn(CompletableFuture.failedFuture(failure));
            assertThrows(ServiceException.class, () -> storage.metadataAt("users/1/", "file.txt"));
        }
    }

    @Test
    void networkFailureIsNotMissingObject() {
        when(client.headObject(any(HeadObjectRequest.class))).thenReturn(CompletableFuture.failedFuture(
            new IllegalStateException("network failed")));
        assertThrows(ServiceException.class, () -> storage.metadataAt("users/1/", "file.txt"));
    }

    @Test void logicalReadsResolvePublishedIdentityAndInternalKeysRemainLiteral() {
        var mapper = mock(org.dromara.easyshare.drive.mapper.EsFileMapper.class);
        ReflectionTestUtils.setField(storage, "fileMapper", mapper);
        var row = new org.dromara.easyshare.drive.domain.EsFile(); row.setContentPath(".content/published");
        when(mapper.selectOne(any())).thenReturn(row);
        when(client.headObject(any(HeadObjectRequest.class))).thenReturn(CompletableFuture.completedFuture(
            HeadObjectResponse.builder().contentLength(7L).eTag("tag").build()));
        storage.metadataAt("users/1/", "report.txt");
        storage.metadataAt("users/1/", ".uploads/pending");
        storage.metadataAt("users/1/", ".versions/history");
        var requests = org.mockito.ArgumentCaptor.forClass(HeadObjectRequest.class);
        verify(client, times(3)).headObject(requests.capture());
        assertEquals(java.util.List.of("users/1/.content/published", "users/1/.uploads/pending", "users/1/.versions/history"),
            requests.getAllValues().stream().map(HeadObjectRequest::key).toList());
        verify(mapper, times(1)).selectOne(any());
    }

    @Test void abortUploadTargetsExactMultipartSession() {
        when(client.abortMultipartUpload(org.mockito.ArgumentMatchers.<java.util.function.Consumer<
            software.amazon.awssdk.services.s3.model.AbortMultipartUploadRequest.Builder>>any()))
            .thenAnswer(invocation -> {
                java.util.function.Consumer<software.amazon.awssdk.services.s3.model.AbortMultipartUploadRequest.Builder> configure = invocation.getArgument(0);
                var builder = software.amazon.awssdk.services.s3.model.AbortMultipartUploadRequest.builder();
                configure.accept(builder); var request = builder.build();
                assertEquals("isolated-test-bucket", request.bucket());
                assertEquals("users/1/.content/sealed", request.key());
                assertEquals("upload-one", request.uploadId());
                return CompletableFuture.completedFuture(software.amazon.awssdk.services.s3.model.AbortMultipartUploadResponse.builder().build());
            });
        assertDoesNotThrow(() -> storage.abortUpload("users/1/", ".content/sealed", "upload-one"));
    }

    @Test void abortOnlyTreatsMissingUploadAsIdempotentSuccess() {
        stubAbortFailure(S3Exception.builder().statusCode(404)
            .awsErrorDetails(AwsErrorDetails.builder().errorCode("NoSuchUpload").build()).build());
        assertDoesNotThrow(() -> storage.abortUpload("users/1/", ".content/sealed", "upload-one"));
    }

    @Test void abortOperationalFailuresRemainRetryableAndDoNotExposeSdkMessage() {
        for (var failure : new RuntimeException[]{
            S3Exception.builder().statusCode(403).message("private-sdk-message").build(),
            S3Exception.builder().statusCode(404).awsErrorDetails(AwsErrorDetails.builder().errorCode("NoSuchBucket").build()).build(),
            S3Exception.builder().statusCode(404).build(),
            S3Exception.builder().statusCode(503).message("private-sdk-message").build(),
            new IllegalStateException("private-sdk-message")}) {
            stubAbortFailure(failure);
            var error = assertThrows(ServiceException.class,
                () -> storage.abortUpload("users/1/", ".content/sealed", "upload-one"));
            assertFalse(error.getMessage().contains("private-sdk-message"));
        }
    }

    private void stubAbortFailure(RuntimeException failure) {
        when(client.abortMultipartUpload(org.mockito.ArgumentMatchers.<java.util.function.Consumer<
            software.amazon.awssdk.services.s3.model.AbortMultipartUploadRequest.Builder>>any()))
            .thenReturn(CompletableFuture.failedFuture(failure));
    }


    @Test void singlePutSignsTheConfiguredLifetimeUpToFifteenMinutes() {
        try (var presigner = offlinePresigner()) {
            ReflectionTestUtils.setField(storage, "presigner", presigner);
            for (var expiry : new java.time.Duration[]{java.time.Duration.ofSeconds(1),
                java.time.Duration.ofMinutes(5), java.time.Duration.ofSeconds(899), java.time.Duration.ofMinutes(15)}) {
                properties.setPutExpiry(expiry);
                String url = storage.presignPutAt("users/1/", ".uploads/isolated", 0);
                assertEquals(Long.toString(expiry.toSeconds()), signedQuery(url).get("X-Amz-Expires"));
                assertEquals("content-length;host", signedQuery(url).get("X-Amz-SignedHeaders"));
                assertTrue(java.net.URI.create(url).getPath().endsWith("/users/1/.uploads/isolated"));
            }
        }
        verifyNoInteractions(client);
    }

    @Test void multipartPutSignsTheSameLifetimeBoundAndExactPartIdentity() {
        try (var presigner = offlinePresigner()) {
            ReflectionTestUtils.setField(storage, "presigner", presigner);
            for (var expiry : new java.time.Duration[]{java.time.Duration.ofSeconds(1), java.time.Duration.ofMinutes(15)}) {
                properties.setPutExpiry(expiry);
                var query = signedQuery(storage.presignPartAt("users/1/", ".content/isolated", "upload-one", 2, 17));
                assertEquals(Long.toString(expiry.toSeconds()), query.get("X-Amz-Expires"));
                assertEquals("content-length;host", query.get("X-Amz-SignedHeaders"));
                assertEquals("upload-one", query.get("uploadId")); assertEquals("2", query.get("partNumber"));
            }
        }
        verifyNoInteractions(client);
    }

    @Test void singlePutRejectsUnsetNonpositiveAndOverLimitExpiryBeforeSigning() {
        var presigner = mock(software.amazon.awssdk.services.s3.presigner.S3Presigner.class);
        ReflectionTestUtils.setField(storage, "presigner", presigner);
        for (var expiry : unsafeExpiries()) {
            properties.setPutExpiry(expiry);
            assertThrows(ServiceException.class, () -> storage.presignPutAt("users/1/", ".uploads/isolated", 0), String.valueOf(expiry));
        }
        verifyNoInteractions(presigner, client);
    }

    @Test void multipartPutRejectsUnsetNonpositiveAndOverLimitExpiryBeforeSigning() {
        var presigner = mock(software.amazon.awssdk.services.s3.presigner.S3Presigner.class);
        ReflectionTestUtils.setField(storage, "presigner", presigner);
        for (var expiry : unsafeExpiries()) {
            properties.setPutExpiry(expiry);
            assertThrows(ServiceException.class,
                () -> storage.presignPartAt("users/1/", ".content/isolated", "upload-one", 2, 17), String.valueOf(expiry));
        }
        verifyNoInteractions(presigner, client);
    }

    private static java.time.Duration[] unsafeExpiries() {
        return new java.time.Duration[]{null, java.time.Duration.ZERO, java.time.Duration.ofSeconds(-1),
            java.time.Duration.ofMinutes(15).plusNanos(1), java.time.Duration.ofMinutes(16)};
    }

    @Test void invalidDeclaredLengthAndPartIdentityNeverReachPresigner() {
        var presigner = mock(software.amazon.awssdk.services.s3.presigner.S3Presigner.class);
        ReflectionTestUtils.setField(storage, "presigner", presigner);
        assertThrows(ServiceException.class, () -> storage.presignPutAt("users/1/", ".uploads/isolated", -1));
        for (long size : new long[]{-1, 0})
            assertThrows(ServiceException.class, () -> storage.presignPartAt("users/1/", ".content/isolated", "upload-one", 1, size));
        for (int number : new int[]{0, 10001})
            assertThrows(ServiceException.class, () -> storage.presignPartAt("users/1/", ".content/isolated", "upload-one", number, 1));
        verifyNoInteractions(presigner, client);
    }

    /** 真实 SDK 只在本地计算签名；固定测试凭据、区域和回环地址，绝不发现生产配置或发请求。 */
    private static software.amazon.awssdk.services.s3.presigner.S3Presigner offlinePresigner() {
        return software.amazon.awssdk.services.s3.presigner.S3Presigner.builder()
            .region(software.amazon.awssdk.regions.Region.US_EAST_1)
            .credentialsProvider(software.amazon.awssdk.auth.credentials.StaticCredentialsProvider.create(
                software.amazon.awssdk.auth.credentials.AwsBasicCredentials.create("test-access", "test-secret")))
            .endpointOverride(java.net.URI.create("http://127.0.0.1:9"))
            .serviceConfiguration(software.amazon.awssdk.services.s3.S3Configuration.builder().pathStyleAccessEnabled(true).build())
            .build();
    }

    private static java.util.Map<String, String> signedQuery(String url) {
        java.util.Map<String, String> query = new java.util.HashMap<>();
        for (String pair : java.net.URI.create(url).getRawQuery().split("&")) {
            String[] parts = pair.split("=", 2);
            query.put(java.net.URLDecoder.decode(parts[0], java.nio.charset.StandardCharsets.UTF_8),
                java.net.URLDecoder.decode(parts[1], java.nio.charset.StandardCharsets.UTF_8));
        }
        return query;
    }

    @Test void metadataReadFailureNeverFallsBackToOldLogicalAlias() {
        var mapper = mock(org.dromara.easyshare.drive.mapper.EsFileMapper.class);
        ReflectionTestUtils.setField(storage, "fileMapper", mapper);
        when(mapper.selectOne(any())).thenThrow(new IllegalStateException("database unavailable"));
        assertThrows(IllegalStateException.class, () -> storage.metadataAt("users/1/", "report.txt"));
        verifyNoInteractions(client);
    }
}
