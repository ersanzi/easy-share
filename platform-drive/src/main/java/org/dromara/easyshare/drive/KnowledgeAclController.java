package org.dromara.easyshare.drive;

import cn.dev33.satoken.annotation.SaCheckLogin;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.domain.R;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.SysConfigRow;
import org.dromara.easyshare.drive.mapper.SysConfigRowMapper;
import org.dromara.easyshare.drive.service.KnowledgeAclService;
import org.springframework.web.bind.annotation.*;
import com.baomidou.mybatisplus.core.conditions.query.LambdaQueryWrapper;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.List;

/** 知识来源授权专用入口，身份只取登录会话，不接受调用方用户标识。 */
@SaCheckLogin
@RestController
@RequiredArgsConstructor
@RequestMapping("/easyshare/knowledge/acl")
public class KnowledgeAclController {
    private final KnowledgeAclService service;
    private final SysConfigRowMapper configs;
    public record AccessBo(List<String> fileIds) {}
    public record BindBo(String fileId, String expectedVersionId, String objectKey, String action) {}
    public record SourceBo(String fileId, String expectedVersionId) {}

    /** 内网正文仅供知识服务使用：用户会话与服务密钥缺一不可。 */
    @PostMapping("/presign-source")
    public R<KnowledgeAclService.SourceVo> presignSource(@RequestBody SourceBo body,
        @RequestHeader(value = "X-Service-Secret", required = false) String suppliedSecret) {
        SysConfigRow config = configs.selectOne(new LambdaQueryWrapper<SysConfigRow>()
            .eq(SysConfigRow::getConfigKey, AiConfigController.AI_SECRET_KEY));
        String expected = config == null || config.getConfigValue() == null ? "" : config.getConfigValue().trim();
        if (expected.isEmpty() || suppliedSecret == null || suppliedSecret.isBlank()
            || !MessageDigest.isEqual(expected.getBytes(StandardCharsets.UTF_8), suppliedSecret.getBytes(StandardCharsets.UTF_8)))
            throw new ServiceException("知识服务身份校验失败", 403);
        return R.ok(service.presignSource(body, LoginHelper.getUserId()));
    }

    @PostMapping("/bind")
    public R<KnowledgeAclService.BindingVo> bind(@RequestBody BindBo body) {
        return R.ok(service.bind(body, LoginHelper.getUserId()));
    }

    @PostMapping("/access")
    public R<List<KnowledgeAclService.AccessVo>> access(@RequestBody AccessBo body) {
        return R.ok(service.access(body == null ? null : body.fileIds(), LoginHelper.getUserId()));
    }
}
