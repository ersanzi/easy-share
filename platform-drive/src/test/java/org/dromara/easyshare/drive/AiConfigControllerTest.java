package org.dromara.easyshare.drive;

import cn.dev33.satoken.annotation.SaCheckRole;
import com.baomidou.mybatisplus.core.MybatisConfiguration;
import com.baomidou.mybatisplus.core.conditions.query.LambdaQueryWrapper;
import com.baomidou.mybatisplus.core.metadata.TableInfoHelper;
import com.sun.net.httpserver.HttpServer;
import org.apache.ibatis.builder.MapperBuilderAssistant;
import org.dromara.easyshare.drive.domain.SysConfigRow;
import org.dromara.easyshare.drive.mapper.SysConfigRowMapper;
import org.junit.jupiter.api.BeforeAll;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import tools.jackson.databind.json.JsonMapper;

import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.HashMap;
import java.util.Map;
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.*;

/** 配置接口只回密钥掩码；知识服务拒绝时权威配置保持原值。 */
class AiConfigControllerTest {
    private final SysConfigRowMapper mapper = mock(SysConfigRowMapper.class);
    private final Map<String, SysConfigRow> rows = new HashMap<>();
    private final AiConfigController controller = new AiConfigController(mapper);
    private static final JsonMapper JSON = JsonMapper.builder().build();

    @BeforeAll
    static void tableInfo() {
        TableInfoHelper.initTableInfo(new MapperBuilderAssistant(new MybatisConfiguration(), "ai-config"), SysConfigRow.class);
    }

    @BeforeEach
    void setup() {
        when(mapper.selectOne(any())).thenAnswer(invocation -> {
            LambdaQueryWrapper<SysConfigRow> wrapper = invocation.getArgument(0);
            wrapper.getSqlSegment();
            return rows.get(wrapper.getParamNameValuePairs().values().iterator().next().toString());
        });
        when(mapper.insert(any(SysConfigRow.class))).thenAnswer(invocation -> {
            SysConfigRow row = invocation.getArgument(0);
            rows.put(row.getConfigKey(), row);
            return 1;
        });
        when(mapper.updateById(any(SysConfigRow.class))).thenReturn(1);
    }

    private void config(String key, String value) {
        SysConfigRow row = new SysConfigRow();
        row.setConfigKey(key);
        row.setConfigValue(value);
        rows.put(key, row);
    }

    private AiConfigController.SaveBo body() {
        AiConfigController.SaveBo body = new AiConfigController.SaveBo();
        body.setLlmBaseUrl("https://chat.example/v1");
        body.setLlmModel("admin-chat");
        body.setLlmApiKey("chat-key-12345");
        body.setEmbeddingBaseUrl("https://embedding.example/v1");
        body.setEmbeddingModel("admin-embedding");
        body.setEmbeddingDim(1536);
        body.setEmbeddingApiKey("embedding-key-12345");
        body.setRerankBaseUrl("https://rerank.example/v1");
        body.setRerankModel("admin-rerank");
        body.setRerankApiKey("rerank-key-12345");
        return body;
    }

    @Test
    void initiallyEmptyConfigIsReadableAndAllKeyFlagsRoundTrip() {
        assertFalse(controller.config().getData().isApiKeySet());
        assertFalse(controller.config().getData().isEmbeddingApiKeySet());
        assertFalse(controller.config().getData().isRerankApiKeySet());
        controller.save(body());
        AiConfigController.AiConfigVo read = controller.config().getData();
        assertTrue(read.isApiKeySet());
        assertTrue(read.isEmbeddingApiKeySet());
        assertTrue(read.isRerankApiKeySet());
        assertEquals("****2345", read.getApiKeyMasked());
        assertEquals("admin-embedding", read.getEmbeddingModel());
        assertEquals(1536, read.getEmbeddingDim());
        String response = JSON.writeValueAsString(read);
        assertFalse(response.contains("chat-key-12345"));
        assertFalse(response.contains("embedding-key-12345"));
        assertFalse(response.contains("rerank-key-12345"));
    }

    @Test
    void configurationPushUsesPrivateEndpointInsteadOfPublishedClientOrigin() throws Exception {
        AtomicReference<String> secret = new AtomicReference<>();
        HttpServer internal = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        internal.createContext("/admin/ai-config", exchange -> {
            secret.set(exchange.getRequestHeaders().getFirst("X-Service-Secret"));
            exchange.getRequestBody().readAllBytes();
            byte[] response = "{}".getBytes(StandardCharsets.UTF_8);
            exchange.sendResponseHeaders(200, response.length);
            exchange.getResponseBody().write(response);
            exchange.close();
        });
        internal.start();
        try {
            config(ServiceConfigController.KNOWLEDGE_URL_KEY, "https://published-client.example:11080");
            config(AiConfigController.AI_SECRET_KEY, "fixture-service-secret");
            org.springframework.test.util.ReflectionTestUtils.setField(controller, "internalKnowledgeUrl",
                "http://127.0.0.1:" + internal.getAddress().getPort() + "/");
            assertTrue(controller.save(body()).getData().isPushed());
            assertEquals("fixture-service-secret", secret.get());
        } finally {
            internal.stop(0);
        }
    }

    @Test
    void discoveredDimensionIsPersistedWithoutSendingOldDimensionAsOverride() throws Exception {
        AtomicReference<String> payload = new AtomicReference<>();
        HttpServer internal = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        internal.createContext("/admin/ai-config", exchange -> {
            payload.set(new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8));
            byte[] response = "{\"embeddingDim\":768}".getBytes(StandardCharsets.UTF_8);
            exchange.sendResponseHeaders(200, response.length);
            exchange.getResponseBody().write(response);
            exchange.close();
        });
        internal.start();
        try {
            config(ServiceConfigController.KNOWLEDGE_URL_KEY, "http://127.0.0.1:" + internal.getAddress().getPort());
            config(AiConfigController.AI_SECRET_KEY, "fixture-service-secret");
            AiConfigController.SaveBo initial = body();
            initial.setEmbeddingDim(null);
            assertEquals(768, controller.save(initial).getData().getEmbeddingDim());
            assertTrue(JSON.readTree(payload.get()).path("embeddingDim").isNull());
            assertEquals(768, controller.config().getData().getEmbeddingDim());
            AiConfigController.SaveBo changed = body();
            changed.setEmbeddingModel("another-model");
            changed.setEmbeddingDim(null);
            assertEquals(768, controller.save(changed).getData().getEmbeddingDim());
            assertTrue(JSON.readTree(payload.get()).path("embeddingDim").isNull());
            assertEquals(768, JSON.readTree(rows.get(AiConfigController.AI_CONFIG_KEY).getConfigValue()).path("embeddingDim").asInt());
        } finally {
            internal.stop(0);
        }
    }

    @Test
    void blankKeysRetainServerValuesIncludingEscapedCharacters() {
        AiConfigController.SaveBo body = body();
        body.setEmbeddingApiKey("key-\\n-\"-秘密-12345");
        controller.save(body);
        String before = rows.get(AiConfigController.AI_CONFIG_KEY).getConfigValue();
        body.setLlmApiKey("");
        body.setEmbeddingApiKey(" ");
        body.setRerankApiKey(null);
        controller.save(body);
        assertEquals(before, rows.get(AiConfigController.AI_CONFIG_KEY).getConfigValue());
        assertTrue(controller.config().getData().isEmbeddingApiKeySet());
    }

    @Test
    void firstSavePushesCompleteConfigurationAndRejectedSwitchDoesNotOverwriteIt() throws Exception {
        AtomicReference<String> payload = new AtomicReference<>();
        AtomicReference<Integer> status = new AtomicReference<>(200);
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/admin/ai-config", exchange -> {
            assertEquals("shared-service-secret", exchange.getRequestHeaders().getFirst("X-Service-Secret"));
            payload.set(new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8));
            byte[] response = (status.get() == 200 ? "{\"applied\":[\"embedding\"]}"
                : "{\"detail\":\"existing vectors require rebuild\"}").getBytes(StandardCharsets.UTF_8);
            exchange.sendResponseHeaders(status.get(), response.length);
            exchange.getResponseBody().write(response);
            exchange.close();
        });
        server.start();
        try {
            config(ServiceConfigController.KNOWLEDGE_URL_KEY, "http://127.0.0.1:" + server.getAddress().getPort());
            config(AiConfigController.AI_SECRET_KEY, "shared-service-secret");
            assertTrue(controller.save(body()).getData().isPushed());
            assertEquals("admin-embedding", JSON.readTree(payload.get()).path("embeddingModel").asText());
            assertEquals(1536, JSON.readTree(payload.get()).path("embeddingDim").asInt());
            String before = rows.get(AiConfigController.AI_CONFIG_KEY).getConfigValue();
            status.set(409);
            AiConfigController.SaveBo incompatible = body();
            incompatible.setEmbeddingModel("different-space");
            assertEquals("existing vectors require rebuild", controller.save(incompatible).getMsg());
            assertEquals(before, rows.get(AiConfigController.AI_CONFIG_KEY).getConfigValue());
            assertEquals("admin-embedding", controller.config().getData().getEmbeddingModel());
        } finally {
            server.stop(0);
        }
    }

    @Test
    void legacySaveRetainsConfiguredProvidersAndPushesExistingVectorSpace() throws Exception {
        controller.save(body());
        AtomicReference<String> payload = new AtomicReference<>();
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/admin/ai-config", exchange -> {
            assertEquals("shared-service-secret", exchange.getRequestHeaders().getFirst("X-Service-Secret"));
            payload.set(new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8));
            var submitted = JSON.readTree(payload.get());
            boolean sameSpace = submitted.path("embeddingBaseUrl").asText().equals("https://embedding.example/v1")
                && submitted.path("embeddingModel").asText().equals("admin-embedding")
                && submitted.path("embeddingDim").asInt() == 1536;
            byte[] response = (sameSpace ? "{}" : "{\"detail\":\"existing vectors require rebuild\"}")
                .getBytes(StandardCharsets.UTF_8);
            exchange.sendResponseHeaders(sameSpace ? 200 : 409, response.length);
            exchange.getResponseBody().write(response);
            exchange.close();
        });
        server.start();
        try {
            config(ServiceConfigController.KNOWLEDGE_URL_KEY, "http://127.0.0.1:" + server.getAddress().getPort());
            config(AiConfigController.AI_SECRET_KEY, "shared-service-secret");
            AiConfigController.SaveBo legacy = JSON.readValue("""
                {"llmBaseUrl":"https://replacement-chat.example/v1","llmModel":"replacement-chat",
                 "llmApiKey":"","asrEnabled":true,"asrSpeakerEnabled":false}
                """, AiConfigController.SaveBo.class);

            AiConfigController.AiConfigVo result = controller.save(legacy).getData();
            assertNotNull(result);
            assertTrue(result.isPushed());
            assertEquals("replacement-chat", result.getLlmModel());
            assertTrue(result.getAsrEnabled());
            assertFalse(result.getAsrSpeakerEnabled());
            assertEquals("https://embedding.example/v1", result.getEmbeddingBaseUrl());
            assertEquals("admin-embedding", result.getEmbeddingModel());
            assertEquals(1536, result.getEmbeddingDim());
            assertEquals("https://rerank.example/v1", result.getRerankBaseUrl());
            assertEquals("admin-rerank", result.getRerankModel());
            assertTrue(result.isEmbeddingApiKeySet());
            assertTrue(result.isRerankApiKeySet());
            String response = JSON.writeValueAsString(result);
            assertFalse(response.contains("chat-key-12345"));
            assertFalse(response.contains("embedding-key-12345"));
            assertFalse(response.contains("rerank-key-12345"));
            var saved = JSON.readTree(rows.get(AiConfigController.AI_CONFIG_KEY).getConfigValue());
            assertEquals(saved, JSON.readTree(payload.get()));
            assertEquals("chat-key-12345", saved.path("llmApiKey").asText());
            assertEquals("embedding-key-12345", saved.path("embeddingApiKey").asText());
            assertEquals("rerank-key-12345", saved.path("rerankApiKey").asText());
            assertEquals("admin-rerank", controller.config().getData().getRerankModel());
        } finally {
            server.stop(0);
        }
    }

    @Test
    void explicitEmptyProviderFieldsClearOverridesAndBlankKeysStillRetainValues() {
        controller.save(body());
        AiConfigController.SaveBo clear = JSON.readValue("""
            {"embeddingBaseUrl":"","embeddingModel":"","embeddingApiKey":"",
             "rerankBaseUrl":" ","rerankModel":"","rerankApiKey":""}
            """, AiConfigController.SaveBo.class);
        AiConfigController.AiConfigVo result = controller.save(clear).getData();
        assertEquals("", result.getEmbeddingBaseUrl());
        assertEquals("", result.getEmbeddingModel());
        assertEquals(1536, result.getEmbeddingDim());
        assertEquals("", result.getRerankBaseUrl());
        assertEquals("", result.getRerankModel());
        assertTrue(result.isEmbeddingApiKeySet());
        assertTrue(result.isRerankApiKeySet());
    }

    @Test
    void offlineSaveSaysResaveInsteadOfClaimingRestartAppliesIt() {
        AiConfigController.AiConfigVo result = controller.save(body()).getData();
        assertFalse(result.isPushed());
        assertTrue(result.getPushError().contains("重新保存"));
        assertFalse(result.getPushError().contains("重启后生效"));
    }

    @Test
    void endpointsRetainSuperadminOnlyGuard() throws Exception {
        assertArrayEquals(new String[]{"superadmin"}, AiConfigController.class.getMethod("config").getAnnotation(SaCheckRole.class).value());
        assertArrayEquals(new String[]{"superadmin"}, AiConfigController.class.getMethod("save", AiConfigController.SaveBo.class).getAnnotation(SaCheckRole.class).value());
    }

    @Test
    void invalidDimensionDoesNotSave() {
        AiConfigController.SaveBo body = body();
        body.setEmbeddingDim(0);
        assertThrows(IllegalArgumentException.class, () -> controller.save(body));
        assertFalse(rows.containsKey(AiConfigController.AI_CONFIG_KEY));
    }
}
