package org.dromara.easyshare.drive;

import cn.dev33.satoken.annotation.SaCheckLogin;
import jakarta.validation.Valid;
import jakarta.validation.constraints.*;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.domain.R;
import org.dromara.easyshare.drive.domain.*;
import org.dromara.easyshare.drive.service.DeliveryService;
import org.springframework.validation.annotation.Validated;
import org.springframework.web.bind.annotation.*;
import java.util.List;

/** 成员投递仅使用当前登录身份；请求体不能指定发送人。 */
@Validated
@SaCheckLogin
@RestController
@RequiredArgsConstructor
@RequestMapping("/easyshare/delivery")
public class DeliveryController {
    private final DeliveryService service;
    public record SendRequest(@NotNull @Positive Long recipientId, @NotNull @Positive Long fileId,
        @Min(0) long sourceVersion, @NotBlank String requestId, @NotBlank String batchId) {}
    public record PreferenceRequest(@NotNull @Positive Long senderId, @NotBlank String mode, Boolean onlyIfUnset) {}
    public record ActionRequest(@NotBlank String action) {}
    public record DownloadRequest(Boolean automatic) {}

    @GetMapping("/members")
    public R<List<DeliveryMember>> members(@RequestParam(defaultValue = "") String keyword) { return R.ok(service.members(keyword)); }
    @PostMapping
    public R<DeliveryView> send(@Valid @RequestBody SendRequest body) {
        return R.ok(service.send(body.recipientId(), body.fileId(), body.sourceVersion(), body.requestId(), body.batchId()));
    }
    @GetMapping("/history")
    public R<DeliveryPage> history(@RequestParam(defaultValue = "all") String direction,
        @RequestParam(defaultValue = "") String cursor, @RequestParam(defaultValue = "40") @Min(1) @Max(100) int limit,
        @RequestParam(defaultValue = "") String keyword) {
        return R.ok(service.history(direction, cursor, limit, keyword));
    }
    @GetMapping("/pending")
    public R<List<DeliveryView>> pending() { return R.ok(service.pending()); }
    @PostMapping("/states")
    public R<List<DeliveryView>> states(@RequestBody List<String> ids) { return R.ok(service.states(ids)); }
    @GetMapping("/preferences")
    public R<List<DeliveryPreference>> preferences() { return R.ok(service.preferences()); }
    @PutMapping("/preferences")
    public R<String> preference(@Valid @RequestBody PreferenceRequest body) {
        return R.ok("接收方式已保存", service.preference(body.senderId(), body.mode(), Boolean.TRUE.equals(body.onlyIfUnset())));
    }
    @PostMapping("/{id}/seen")
    public R<Void> seen(@PathVariable String id) { service.seen(id); return R.ok(); }
    @PostMapping("/{id}/download")
    public R<DeliveryService.DownloadTicket> download(@PathVariable String id, @RequestBody(required = false) DownloadRequest body) {
        return R.ok(service.download(id, body != null && Boolean.TRUE.equals(body.automatic())));
    }
    @PostMapping("/{id}/action")
    public R<DeliveryView> action(@PathVariable String id, @Valid @RequestBody ActionRequest body) { return R.ok(service.transition(id, body.action())); }
}
