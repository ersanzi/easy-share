package org.dromara.easyshare.drive;

import cn.dev33.satoken.annotation.SaCheckLogin;
import cn.dev33.satoken.annotation.SaCheckRole;
import com.baomidou.mybatisplus.core.conditions.query.LambdaQueryWrapper;
import lombok.RequiredArgsConstructor;
import lombok.extern.slf4j.Slf4j;
import org.dromara.common.core.domain.R;
import org.dromara.easyshare.drive.domain.SysConfigRow;
import org.dromara.easyshare.drive.mapper.SysConfigRowMapper;
import org.springframework.validation.annotation.Validated;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.web.bind.annotation.*;

import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.time.Duration;
import tools.jackson.databind.json.JsonMapper;

/**
 * AI 能力配置：LLM、Embedding、Rerank 服务商地址/模型/密钥与听记开关。
 * <p>
 * 设计：sys_config 是权威源（单键 JSON，{@value #AI_CONFIG_KEY}），桌面端管理页
 * 经这里读写；保存后同步推送到知识服务 {@code PUT /admin/ai-config} 热生效，
 * 推送鉴权用共享服务密钥（{@value #AI_SECRET_KEY}，deploy 脚本生成、与知识服务
 * .env CONTROL_PLANE_SERVICE_SECRET 同值）。推送失败不阻断保存——配置已入
 * sys_config，重新保存即重推。
 * <p>
 * 权限：读写均仅超管（配置含 LLM 密钥）。密钥明文存 sys_config 的边界：同机
 * 部署下 DB 访问本就等价于持有密钥（与 .env 同级），访问面用超管收口。
 * <p>
 * JSON 使用控制面已有 Jackson 依赖，密钥中的转义字符也须无损保留。
 *
 * @author EasyShare
 */
@Slf4j
@Validated
@SaCheckLogin
@RestController
@RequiredArgsConstructor
@RequestMapping("/easyshare/service")
public class AiConfigController {

    /** AI 配置的 sys_config 键（JSON 值） */
    public static final String AI_CONFIG_KEY = "drive.service.ai.config";
    /** 服务间推送密钥的 sys_config 键 */
    public static final String AI_SECRET_KEY = "drive.service.ai.secret";

    private final SysConfigRowMapper configMapper;
    // 管理下发走部署内网；客户端公布的知识域名只作未配置时的兼容回退。
    @Value("${easyshare.knowledge.internal-url:}")
    private String internalKnowledgeUrl = "";
    private static final JsonMapper JSON = JsonMapper.builder().build();

    /** 读取配置（超管）：密钥只回掩码，明文不出控制面。未配置项为空串/null。 */
    @SaCheckRole("superadmin")
    @GetMapping("/ai-config")
    public R<AiConfigVo> config() {
        State state = readState();
        return R.ok(toVo(state));
    }

    /**
     * 保存配置并推送知识服务（超管）。llmApiKey 留空 = 保持已有密钥不变；
     * 推送结果在返回值里（pushed/pushError），保存本身不受推送失败影响。
     */
    @SaCheckRole("superadmin")
    @PutMapping("/ai-config")
    public synchronized R<AiConfigVo> save(@Validated @RequestBody SaveBo body) {
        State old = readState();
        String baseUrl = serviceUrl(body.getLlmBaseUrl(), "LLM");
        // 旧客户端不提交新增能力字段；缺省保持配置，显式空串才清除覆盖项。
        String embeddingUrl = serviceUrl(retainOmitted(body.getEmbeddingBaseUrl(), old.embeddingBaseUrl()), "Embedding");
        String embeddingModel = retainOmitted(body.getEmbeddingModel(), old.embeddingModel());
        boolean embeddingSpaceChanged = !embeddingUrl.equals(old.embeddingBaseUrl())
            || !embeddingModel.equals(old.embeddingModel());
        boolean embeddingModelConfigured = !embeddingUrl.isEmpty() && !embeddingModel.isEmpty();
        String rerankUrl = serviceUrl(retainOmitted(body.getRerankBaseUrl(), old.rerankBaseUrl()), "Rerank");
        if (body.getEmbeddingDim() != null && (body.getEmbeddingDim() < 1 || body.getEmbeddingDim() > 65536)) {
            throw new IllegalArgumentException("Embedding 维度必须是 1 到 65536 的整数");
        }
        State next = new State(baseUrl, trim(body.getLlmModel()), retainKey(body.getLlmApiKey(), old.llmApiKey()),
            embeddingUrl, embeddingModel, retainKey(body.getEmbeddingApiKey(), old.embeddingApiKey()),
            body.getEmbeddingDim() == null && (!embeddingSpaceChanged || !embeddingModelConfigured)
                ? old.embeddingDim() : body.getEmbeddingDim(),
            rerankUrl, retainOmitted(body.getRerankModel(), old.rerankModel()), retainKey(body.getRerankApiKey(), old.rerankApiKey()),
            body.getAsrEnabled(), body.getAsrSpeakerEnabled());
        // 先让知识服务验证兼容性。明确拒绝的候选不能进入权威配置。
        PushResult push = pushToKnowledgeService(next);
        if (push.rejected()) {
            return R.fail(push.error());
        }
        if (push.embeddingDim() != null) {
            next = new State(next.llmBaseUrl(), next.llmModel(), next.llmApiKey(),
                next.embeddingBaseUrl(), next.embeddingModel(), next.embeddingApiKey(), push.embeddingDim(),
                next.rerankBaseUrl(), next.rerankModel(), next.rerankApiKey(), next.asrEnabled(), next.asrSpeakerEnabled());
        }
        upsert(AI_CONFIG_KEY, "AI 能力配置", toJson(next));

        AiConfigVo vo = toVo(next);
        vo.setPushed(push.pushed());
        vo.setPushError(push.error());
        return R.ok(vo);
    }

    // --- 推送到知识服务 ---

    private record PushResult(boolean pushed, String error, boolean rejected, Integer embeddingDim) {
        PushResult(boolean pushed, String error, boolean rejected) {
            this(pushed, error, rejected, null);
        }
    }

    private PushResult pushToKnowledgeService(State next) {
        String knowledgeUrl = internalKnowledgeUrl.isBlank()
            ? configValue(ServiceConfigController.KNOWLEDGE_URL_KEY)
            : internalKnowledgeUrl.trim().replaceAll("/+$", "");
        String secret = configValue(AI_SECRET_KEY);
        if (knowledgeUrl.isEmpty()) {
            return new PushResult(false, "知识服务地址未登记，请登记地址后重新保存下发", false);
        }
        if (secret.isEmpty()) {
            return new PushResult(false, "服务密钥未配置（drive.service.ai.secret），配置尚未下发，请修复后重新保存", false);
        }
        try {
            HttpRequest request = HttpRequest.newBuilder()
                .uri(URI.create(knowledgeUrl + "/admin/ai-config"))
                .timeout(Duration.ofSeconds(10))
                .header("Content-Type", "application/json")
                .header("X-Service-Secret", secret)
                .PUT(HttpRequest.BodyPublishers.ofString(toJson(next)))
                .build();
            // 刻意钉死 HTTP/1.1：JDK 客户端默认 HTTP/2 语义，对明文地址会带
            // h2c 升级头（Upgrade: h2c），uvicorn/h11 对此回 422（排障实录见迭代文档）
            HttpResponse<String> response = HttpClient.newBuilder()
                .version(HttpClient.Version.HTTP_1_1)
                .build()
                .send(request, HttpResponse.BodyHandlers.ofString());
            if (response.statusCode() >= 300) {
                log.warn("AI 配置推送失败: status={}", response.statusCode());
                if (response.statusCode() == 409) {
                    String reason = "知识服务拒绝配置，已有索引的 Embedding 模型空间不能直接切换，请先完成索引重建";
                    try {
                        String detail = JSON.readTree(response.body()).path("detail").asText();
                        if (!detail.isEmpty()) reason = detail;
                    } catch (RuntimeException ignored) {
                        // 拒绝响应即使不是 JSON 也不能变成可保存的离线候选。
                    }
                    return new PushResult(false, reason, true);
                }
                return new PushResult(false, "知识服务返回 " + response.statusCode() + "，配置尚未生效，请修复后重新保存下发",
                    response.statusCode() < 500);
            }
            Integer effectiveDim = null;
            try {
                var value = JSON.readTree(response.body()).path("embeddingDim");
                if (value.isIntegralNumber() && value.canConvertToInt() && value.asInt() > 0 && value.asInt() <= 65536)
                    effectiveDim = value.asInt();
            } catch (RuntimeException ignored) {
                // 旧知识服务不返回有效维度，沿用请求值；不能从错误类型猜测维度。
            }
            log.info("AI 配置已推送知识服务: {}", knowledgeUrl);
            return new PushResult(true, "", false, effectiveDim);
        } catch (Exception e) {
            log.warn("AI 配置推送异常: {}", e.getMessage());
            return new PushResult(false, "无法连接知识服务，配置尚未生效；服务恢复后请重新保存下发", false);
        }
    }

    // --- sys_config 读写（与 ServiceConfigController 同模式） ---

    /** 配置状态：3 字符串 + 2 可空布尔（null=未设置，沿用知识服务 .env） */
    record State(String llmBaseUrl, String llmModel, String llmApiKey,
                 String embeddingBaseUrl, String embeddingModel, String embeddingApiKey, Integer embeddingDim,
                 String rerankBaseUrl, String rerankModel, String rerankApiKey,
                 Boolean asrEnabled, Boolean asrSpeakerEnabled) {
    }

    private State readState() {
        String raw = configValue(AI_CONFIG_KEY);
        if (raw.isEmpty()) {
            return new State("", "", "", "", "", "", null, "", "", "", null, null);
        }
        return JSON.readValue(raw, State.class);
    }

    private String configValue(String key) {
        SysConfigRow row = configMapper.selectOne(new LambdaQueryWrapper<SysConfigRow>()
            .eq(SysConfigRow::getConfigKey, key));
        return row == null || row.getConfigValue() == null ? "" : row.getConfigValue().trim();
    }

    private void upsert(String key, String name, String value) {
        SysConfigRow row = configMapper.selectOne(new LambdaQueryWrapper<SysConfigRow>()
            .eq(SysConfigRow::getConfigKey, key));
        if (row == null) {
            row = new SysConfigRow();
            row.setConfigName(name);
            row.setConfigKey(key);
            row.setConfigValue(value);
            row.setConfigType("N");
            row.setRemark("EasyShare AI 能力配置（客户端管理页维护）");
            configMapper.insert(row);
        } else {
            row.setConfigValue(value);
            configMapper.updateById(row);
        }
    }

    private AiConfigVo toVo(State state) {
        AiConfigVo vo = new AiConfigVo();
        vo.setLlmBaseUrl(trim(state.llmBaseUrl()));
        vo.setLlmModel(trim(state.llmModel()));
        String apiKey = trim(state.llmApiKey());
        vo.setApiKeySet(!apiKey.isEmpty());
        vo.setApiKeyMasked(maskedKey(apiKey));
        vo.setEmbeddingBaseUrl(trim(state.embeddingBaseUrl()));
        vo.setEmbeddingModel(trim(state.embeddingModel()));
        vo.setEmbeddingDim(state.embeddingDim());
        vo.setEmbeddingApiKeySet(!trim(state.embeddingApiKey()).isEmpty());
        vo.setEmbeddingApiKeyMasked(maskedKey(state.embeddingApiKey()));
        vo.setRerankBaseUrl(trim(state.rerankBaseUrl()));
        vo.setRerankModel(trim(state.rerankModel()));
        vo.setRerankApiKeySet(!trim(state.rerankApiKey()).isEmpty());
        vo.setRerankApiKeyMasked(maskedKey(state.rerankApiKey()));
        vo.setAsrEnabled(state.asrEnabled());
        vo.setAsrSpeakerEnabled(state.asrSpeakerEnabled());
        return vo;
    }

    // --- 固定形状的极简 JSON 读写 ---

    private static String toJson(State state) {
        return JSON.writeValueAsString(state);
    }

    private static String retainKey(String value, String old) {
        return trim(value).isEmpty() ? trim(old) : trim(value);
    }

    private static String retainOmitted(String value, String old) {
        return trim(value == null ? old : value);
    }

    private static String maskedKey(String value) {
        String key = trim(value);
        return key.isEmpty() ? "" : key.length() > 8 ? "****" + key.substring(key.length() - 4) : "****";
    }

    private static String serviceUrl(String value, String name) {
        String url = trim(value);
        if (!url.isEmpty()) {
            URI uri = URI.create(url);
            if (!("http".equals(uri.getScheme()) || "https".equals(uri.getScheme())) || uri.getHost() == null || uri.getUserInfo() != null) {
                throw new IllegalArgumentException(name + " 服务地址必须是无内嵌凭据的 HTTP(S) 地址");
            }
        }
        return url;
    }

    private static String trim(String value) {
        return value == null ? "" : value.trim();
    }

    @lombok.Data
    public static class AiConfigVo {
        private String llmBaseUrl;
        private String llmModel;
        private boolean apiKeySet;
        private String apiKeyMasked;
        private String embeddingBaseUrl;
        private String embeddingModel;
        private Integer embeddingDim;
        private boolean embeddingApiKeySet;
        private String embeddingApiKeyMasked;
        private String rerankBaseUrl;
        private String rerankModel;
        private boolean rerankApiKeySet;
        private String rerankApiKeyMasked;
        private Boolean asrEnabled;
        private Boolean asrSpeakerEnabled;
        private boolean pushed;
        private String pushError;
    }

    @lombok.Data
    public static class SaveBo {
        private String llmBaseUrl;
        private String llmModel;
        private String llmApiKey;
        private String embeddingBaseUrl;
        private String embeddingModel;
        private String embeddingApiKey;
        private Integer embeddingDim;
        private String rerankBaseUrl;
        private String rerankModel;
        private String rerankApiKey;
        private Boolean asrEnabled;
        private Boolean asrSpeakerEnabled;
    }
}
