package org.dromara.easyshare.drive;

import cn.dev33.satoken.annotation.SaCheckLogin;
import cn.dev33.satoken.annotation.SaCheckRole;
import jakarta.validation.constraints.NotNull;
import jakarta.validation.constraints.Positive;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.domain.R;
import org.dromara.easyshare.drive.domain.*;
import org.dromara.easyshare.drive.service.*;
import org.springframework.http.HttpHeaders;
import org.springframework.http.MediaType;
import org.springframework.http.ResponseEntity;
import org.springframework.validation.annotation.Validated;
import org.springframework.web.bind.annotation.*;
import java.nio.charset.StandardCharsets;

/** 日常权限治理入口。管理资格由服务实时复核，不依赖旧会话角色或功能开关。 */
@Validated
@SaCheckLogin
@RestController
@RequiredArgsConstructor
@RequestMapping("/easyshare/permission/admin")
public class PermissionGovernanceController {
    private final PermissionBaselineService baseline;
    private final PermissionAuditService audits;
    private final PermissionHandoverService handover;

    @SaCheckRole("superadmin")
    @GetMapping("/baseline")
    public R<PermissionBaselineVo> baseline() { return R.ok(baseline.get()); }

    @SaCheckRole("superadmin")
    @PutMapping("/baseline")
    public R<PermissionBaselineVo> saveBaseline(@Validated @RequestBody BaselineBo body) {
        return R.ok(baseline.save(new PermissionBaselineVo(body.revision(), body.knowledge(), body.meeting(),
            body.drive(), body.shared(), body.plugin())));
    }

    @GetMapping("/audit")
    public R<PermissionAuditVo.Page> audit(@ModelAttribute PermissionAuditQuery query) {
        return R.ok(audits.page(query));
    }

    @GetMapping("/audit/export")
    public ResponseEntity<byte[]> export(@ModelAttribute PermissionAuditQuery query) {
        PermissionAuditVo.Page page = audits.page(query);
        var builder = ResponseEntity.ok()
            .contentType(new MediaType("text", "csv", StandardCharsets.UTF_8))
            .header(HttpHeaders.CONTENT_DISPOSITION, "attachment; filename=permission-audit.csv")
            .header(HttpHeaders.CACHE_CONTROL, "no-store")
            .header("X-Content-Type-Options", "nosniff")
            .header("X-Has-More", String.valueOf(page.hasMore()));
        if (page.nextBeforeId() != null) builder.header("X-Next-Before-Id", page.nextBeforeId());
        return builder.body(("\uFEFF" + audits.csv(page)).getBytes(StandardCharsets.UTF_8));
    }

    @GetMapping("/handover/{userId}/summary")
    public R<PermissionHandoverVo> handover(@PathVariable @Positive Long userId) {
        return R.ok(handover.summary(userId));
    }

    /** Boolean 而非 boolean：请求缺项/null 必须拒绝，不能悄悄当作关闭。 */
    public record BaselineBo(@NotNull @Positive Long revision,
        @NotNull Boolean knowledge, @NotNull Boolean meeting, @NotNull Boolean drive,
        @NotNull Boolean shared, @NotNull Boolean plugin) {}
}
