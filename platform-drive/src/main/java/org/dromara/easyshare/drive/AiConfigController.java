package org.dromara.easyshare.drive;

import cn.dev33.satoken.annotation.SaCheckLogin;
import cn.dev33.satoken.annotation.SaCheckRole;
import lombok.RequiredArgsConstructor;
import lombok.extern.slf4j.Slf4j;
import org.dromara.common.core.domain.R;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.service.PermissionSubjectService;
import org.dromara.easyshare.drive.service.SysConfigService;
import org.springframework.validation.annotation.Validated;
import org.springframework.web.bind.annotation.*;
import tools.jackson.core.JacksonException;
import tools.jackson.databind.json.JsonMapper;

import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.time.Duration;

/**
 * AI 能力配置（管理端配置化）：LLM 供应商/模型/密钥与听记开关。
 * <p>
 * 设计：sys_config 是权威源（单键 JSON，{@value #AI_CONFIG_KEY}），桌面端管理页
 * 经这里读写；保存后同步推送到知识服务 {@code PUT /admin/ai-config} 热生效，
 * 推送鉴权用共享服务密钥（{@value #AI_SECRET_KEY}，deploy 脚本生成、与知识服务
 * .env CONTROL_PLANE_SERVICE_SECRET 同值）。推送失败不阻断保存——配置已入
 * sys_config，重新保存即重推。
 * <p>
 * 权限：读写均仅超管（配置含 LLM 密钥）。密钥明文存 sys_config 的边界：同机
 * 部署下 DB 访问本就等价于持有密钥（与 .env 同级），访问面用超管收口。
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

    private static final String REMARK = "EasyShare AI 能力配置（客户端管理页维护）";

    // 刻意钉死 HTTP/1.1 并复用单例：JDK 客户端默认 HTTP/2 会带 h2c 升级头导致 uvicorn/h11 回 422，
    // 复用单例避免每次保存新建 selector 线程池。
    private static final HttpClient HTTP_CLIENT = HttpClient.newBuilder()
        .version(HttpClient.Version.HTTP_1_1)
        .build();

    private final SysConfigService sysConfigService;
    private final JsonMapper jsonMapper;
    private final PermissionSubjectService subjects;

    /** 读取配置（超管）：密钥只回掩码，明文不出控制面。未配置项为空串/null。 */
    @SaCheckRole("superadmin")
    @GetMapping("/ai-config")
    public R<AiConfigVo> config() {
        subjects.requireActiveSuperAdmin();
        State state = readState();
        return R.ok(toVo(state, ""));
    }

    /**
     * 保存配置并推送知识服务（超管）。llmApiKey 留空 = 保持已有密钥不变；
     * 推送结果在返回值里（pushed/pushError），保存本身不受推送失败影响。
     */
    @SaCheckRole("superadmin")
    @PutMapping("/ai-config")
    public R<AiConfigVo> save(@Validated @RequestBody SaveBo body) {
        subjects.requireActiveSuperAdmin();
        String baseUrl = SysConfigService.normalizeHttpUrl(
            body.getLlmBaseUrl(), false, "LLM 地址必须以 http:// 或 https:// 开头");
        State old = readState();
        String incomingKey = trim(body.getLlmApiKey());
        String apiKey = incomingKey.isEmpty() ? old.llmApiKey() : incomingKey;

        State next = new State(baseUrl, trim(body.getLlmModel()), apiKey, body.getAsrEnabled(), body.getAsrSpeakerEnabled());
        String serialized = serializeState(next);
        sysConfigService.upsert(AI_CONFIG_KEY, "AI 能力配置", serialized, REMARK);

        AiConfigVo vo = toVo(next, apiKey);
        PushResult push = pushToKnowledgeService(serialized);
        vo.setPushed(push.pushed());
        vo.setPushError(push.error());
        return R.ok(vo);
    }

    // --- 推送到知识服务 ---

    private record PushResult(boolean pushed, String error) {
    }

    private PushResult pushToKnowledgeService(String payloadJson) {
        String knowledgeUrl = sysConfigService.getValue(ServiceConfigController.KNOWLEDGE_URL_KEY);
        String secret = sysConfigService.getValue(AI_SECRET_KEY);
        if (knowledgeUrl.isEmpty()) {
            return new PushResult(false, "知识服务地址未登记（服务配置卡片），配置已保存、暂未下发");
        }
        if (secret.isEmpty()) {
            return new PushResult(false, "服务密钥未配置（drive.service.ai.secret），配置已保存、暂未下发");
        }
        try {
            HttpRequest request = HttpRequest.newBuilder()
                .uri(URI.create(knowledgeUrl + "/admin/ai-config"))
                .timeout(Duration.ofSeconds(10))
                .header("Content-Type", "application/json")
                .header("X-Service-Secret", secret)
                .PUT(HttpRequest.BodyPublishers.ofString(payloadJson))
                .build();
            HttpResponse<String> response = HTTP_CLIENT.send(request, HttpResponse.BodyHandlers.ofString());
            if (response.statusCode() >= 300) {
                log.warn("AI 配置推送失败: status={} body={}", response.statusCode(), response.body());
                return new PushResult(false, "知识服务返回 " + response.statusCode() + "，配置已保存、重启后生效或重新保存重推");
            }
            log.info("AI 配置已推送知识服务: {}", knowledgeUrl);
            return new PushResult(true, "");
        } catch (Exception e) {
            log.warn("AI 配置推送异常: {}", e.getMessage());
            return new PushResult(false, "无法连接知识服务，配置已保存、重启后生效或重新保存重推");
        }
    }

    // --- sys_config 状态序列化（统一使用 Jackson JsonMapper） ---

    /** 配置状态：3 字符串 + 2 可空布尔（null=未设置，沿用知识服务 .env） */
    record State(String llmBaseUrl, String llmModel, String llmApiKey, Boolean asrEnabled, Boolean asrSpeakerEnabled) {
    }

    private State readState() {
        String raw = sysConfigService.getValue(AI_CONFIG_KEY);
        if (raw.isEmpty()) {
            return new State("", "", "", null, null);
        }
        try {
            State parsed = jsonMapper.readValue(raw, State.class);
            if (parsed == null) {
                return new State("", "", "", null, null);
            }
            return new State(
                trim(parsed.llmBaseUrl()),
                trim(parsed.llmModel()),
                trim(parsed.llmApiKey()),
                parsed.asrEnabled(),
                parsed.asrSpeakerEnabled()
            );
        } catch (JacksonException e) {
            log.warn("AI 配置 JSON 解析失败，回退默认空配置: {}", e.getMessage());
            return new State("", "", "", null, null);
        }
    }

    private String serializeState(State state) {
        try {
            return jsonMapper.writeValueAsString(state);
        } catch (JacksonException e) {
            throw new ServiceException("AI 配置序列化失败");
        }
    }

    private AiConfigVo toVo(State state, String apiKeyPlain) {
        AiConfigVo vo = new AiConfigVo();
        vo.setLlmBaseUrl(state.llmBaseUrl());
        vo.setLlmModel(state.llmModel());
        String apiKey = apiKeyPlain != null && !apiKeyPlain.isEmpty() ? apiKeyPlain : state.llmApiKey();
        vo.setApiKeySet(!apiKey.isEmpty());
        vo.setApiKeyMasked(apiKey.isEmpty() ? "" : "****" + apiKey.substring(Math.max(0, apiKey.length() - 4)));
        vo.setAsrEnabled(state.asrEnabled());
        vo.setAsrSpeakerEnabled(state.asrSpeakerEnabled());
        return vo;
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
        private Boolean asrEnabled;
        private Boolean asrSpeakerEnabled;
    }
}
