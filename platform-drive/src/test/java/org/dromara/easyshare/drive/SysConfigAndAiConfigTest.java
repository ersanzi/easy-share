package org.dromara.easyshare.drive;

import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.domain.SysConfigRow;
import org.dromara.easyshare.drive.mapper.SysConfigRowMapper;
import org.dromara.easyshare.drive.service.PermissionSubjectService;
import org.dromara.easyshare.drive.service.SysConfigService;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;
import tools.jackson.databind.json.JsonMapper;

import java.util.HashMap;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.*;

class SysConfigAndAiConfigTest {

    @Test
    void sysConfigServiceNormalizesHttpUrlsAndThrowsServiceException() {
        assertEquals("", SysConfigService.normalizeHttpUrl("   ", true, "bad"));
        assertEquals("https://kb.example.com",
            SysConfigService.normalizeHttpUrl(" https://kb.example.com/// ", true, "bad"));
        assertEquals("https://api.example.com/v1/",
            SysConfigService.normalizeHttpUrl(" https://api.example.com/v1/ ", false, "bad"));

        ServiceException ex = assertThrows(ServiceException.class,
            () -> SysConfigService.normalizeHttpUrl("ftp://invalid", true, "协议非法"));
        assertEquals("协议非法", ex.getMessage());
    }

    @Test
    void serviceConfigControllerDelegatesToSysConfigService() {
        SysConfigRowMapper mapper = mock(SysConfigRowMapper.class);
        SysConfigService service = new SysConfigService(mapper);
        ServiceConfigController controller = new ServiceConfigController(service, mock(PermissionSubjectService.class));

        controller.saveConfig(new ServiceConfigController.SaveBo(" https://kb.corp.local/ "));
        ArgumentCaptor<SysConfigRow> captor = ArgumentCaptor.forClass(SysConfigRow.class);
        verify(mapper).insert(captor.capture());
        assertEquals(ServiceConfigController.KNOWLEDGE_URL_KEY, captor.getValue().getConfigKey());
        assertEquals("https://kb.corp.local", captor.getValue().getConfigValue());

        assertThrows(ServiceException.class,
            () -> controller.saveConfig(new ServiceConfigController.SaveBo("ws://bad")));
    }

    @Test
    void aiConfigRoundTripsJsonWithJacksonAndPreservesExistingKeyOnBlankUpdate() {
        Map<String, String> store = new HashMap<>();
        SysConfigService configService = new SysConfigService(mock(SysConfigRowMapper.class)) {
            @Override
            public String getValue(String key) {
                return store.getOrDefault(key, "");
            }

            @Override
            public void upsert(String key, String name, String value, String remark) {
                store.put(key, value);
            }
        };
        AiConfigController controller = new AiConfigController(configService, JsonMapper.builder().build(), mock(PermissionSubjectService.class));

        AiConfigController.SaveBo first = new AiConfigController.SaveBo();
        first.setLlmBaseUrl("https://llm.example.com/v1");
        first.setLlmModel("qwen-plus");
        first.setLlmApiKey("sk-secret-\"quote\"\\9876");
        first.setAsrEnabled(Boolean.TRUE);
        first.setAsrSpeakerEnabled(Boolean.FALSE);

        AiConfigController.AiConfigVo saved = controller.save(first).getData();
        assertNotNull(saved);
        assertTrue(saved.isApiKeySet());
        assertEquals("****9876", saved.getApiKeyMasked());
        assertFalse(saved.isPushed());

        // GET 回显应保留脱敏状态而不暴露明文
        AiConfigController.AiConfigVo loaded = controller.config().getData();
        assertNotNull(loaded);
        assertEquals("https://llm.example.com/v1", loaded.getLlmBaseUrl());
        assertEquals("qwen-plus", loaded.getLlmModel());
        assertTrue(loaded.isApiKeySet());
        assertEquals("****9876", loaded.getApiKeyMasked());
        assertEquals(Boolean.TRUE, loaded.getAsrEnabled());
        assertEquals(Boolean.FALSE, loaded.getAsrSpeakerEnabled());

        // 二次保存留空 llmApiKey 时保留旧密钥
        AiConfigController.SaveBo second = new AiConfigController.SaveBo();
        second.setLlmBaseUrl("https://llm.example.com/v1");
        second.setLlmModel("qwen-max");
        second.setLlmApiKey("   ");
        second.setAsrEnabled(null);
        second.setAsrSpeakerEnabled(Boolean.TRUE);

        AiConfigController.AiConfigVo updated = controller.save(second).getData();
        assertNotNull(updated);
        assertEquals("qwen-max", updated.getLlmModel());
        assertTrue(updated.isApiKeySet());
        assertEquals("****9876", updated.getApiKeyMasked());
        assertNull(updated.getAsrEnabled());
        assertEquals(Boolean.TRUE, updated.getAsrSpeakerEnabled());
    }
}
