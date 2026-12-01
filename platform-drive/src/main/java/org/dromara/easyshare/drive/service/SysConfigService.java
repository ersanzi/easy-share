package org.dromara.easyshare.drive.service;

import com.baomidou.mybatisplus.core.conditions.query.LambdaQueryWrapper;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.domain.SysConfigRow;
import org.dromara.easyshare.drive.mapper.SysConfigRowMapper;
import org.springframework.stereotype.Service;

/**
 * EasyShare 复用 {@code sys_config} 表的统一读写服务（服务拓扑地址、AI 能力配置等）。
 * <p>
 * 收口原本散落在 {@code ServiceConfigController} 与 {@code AiConfigController} 的重复
 * 查询/upsert 与 HTTP 地址校验逻辑，避免控制器直接依赖 Mapper 或抛出裸运行时异常。
 */
@Service
@RequiredArgsConstructor
public class SysConfigService {

    private final SysConfigRowMapper configMapper;

    /** 读取配置值；行不存在或值为 null 时返回空串。 */
    public String getValue(String key) {
        SysConfigRow row = configMapper.selectOne(new LambdaQueryWrapper<SysConfigRow>()
            .eq(SysConfigRow::getConfigKey, key));
        return row == null || row.getConfigValue() == null ? "" : row.getConfigValue().trim();
    }

    /** 按 configKey 执行 upsert：存在则更新值，不存在则插入系统参数行。 */
    public void upsert(String key, String name, String value, String remark) {
        SysConfigRow row = configMapper.selectOne(new LambdaQueryWrapper<SysConfigRow>()
            .eq(SysConfigRow::getConfigKey, key));
        if (row == null) {
            row = new SysConfigRow();
            row.setConfigName(name);
            row.setConfigKey(key);
            row.setConfigValue(value);
            row.setConfigType("N");
            row.setRemark(remark);
            configMapper.insert(row);
        } else {
            row.setConfigValue(value);
            configMapper.updateById(row);
        }
    }

    /**
     * 规范化可选的 HTTP(S) 服务地址：去首尾空白、可选去尾斜杠；空串允许（表示清空），
     * 非空且协议不是 http(s):// 时抛出业务异常 {@link ServiceException}。
     */
    public static String normalizeHttpUrl(String raw, boolean stripTrailingSlash, String errorMessage) {
        String trimmed = raw == null ? "" : raw.trim();
        if (trimmed.isEmpty()) {
            return "";
        }
        if (stripTrailingSlash) {
            while (trimmed.endsWith("/")) {
                trimmed = trimmed.substring(0, trimmed.length() - 1);
            }
        }
        if (!trimmed.startsWith("http://") && !trimmed.startsWith("https://")) {
            throw new ServiceException(errorMessage);
        }
        return trimmed;
    }
}
