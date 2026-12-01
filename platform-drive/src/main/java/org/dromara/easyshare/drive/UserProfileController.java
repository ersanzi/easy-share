package org.dromara.easyshare.drive;

import cn.dev33.satoken.annotation.SaCheckLogin;
import cn.dev33.satoken.annotation.SaIgnore;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.domain.R;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.EsUserProfile;
import org.dromara.easyshare.drive.service.UserProfileService;
import org.springframework.http.CacheControl;
import org.springframework.http.MediaType;
import org.springframework.http.ResponseEntity;
import org.springframework.validation.annotation.Validated;
import org.springframework.web.bind.annotation.DeleteMapping;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;
import org.springframework.web.multipart.MultipartFile;

import java.io.IOException;
import java.time.Duration;

/**
 * 成员个人资料：头像的读写。
 * <p>
 * 昵称与密码走 RuoYi 标准个人中心接口（任何登录用户都能改自己的），本控制器只补头像——
 * 标准通道绑定 sys_oss 且要 {@code system:oss:upload} 权限，普通成员用不了。
 * <p>
 * 头像地址对外公开（不带鉴权）：桌面端用 {@code <img>} 直接加载，标签发不了
 * Authorization 头。头像是组织内部的可公开信息，与插件商城同一定位；不上传敏感图片。
 *
 * @author EasyShare
 */
@Validated
@SaCheckLogin
@RestController
@RequiredArgsConstructor
@RequestMapping("/easyshare/profile")
public class UserProfileController {

    private final UserProfileService profileService;

    /**
     * 当前账号的头像地址（空串表示没传过）。
     *
     * @return 头像地址
     */
    @GetMapping("/mine")
    public R<AvatarVo> mine() {
        return R.ok(new AvatarVo(profileService.avatarUrlOf(LoginHelper.getUserId())));
    }

    /**
     * 上传/替换自己的头像。
     *
     * @param file 图片文件（png / jpeg / gif / webp / bmp）
     * @return 新头像地址
     */
    @PostMapping("/avatar")
    public R<AvatarVo> upload(@RequestParam("file") MultipartFile file) {
        if (file == null || file.isEmpty()) {
            throw new ServiceException("请选择图片文件");
        }
        if (file.getSize() > UserProfileService.MAX_AVATAR_BYTES) {
            throw new ServiceException("头像不能超过 2MB");
        }
        byte[] data;
        try {
            data = file.getBytes();
        } catch (IOException e) {
            throw new ServiceException("读取图片失败，请重试");
        }
        return R.ok(new AvatarVo(profileService.saveAvatar(LoginHelper.getUserId(), data)));
    }

    /**
     * 清除自己的头像，回到昵称首字。
     *
     * @return 空响应
     */
    @DeleteMapping("/avatar")
    public R<Void> clear() {
        profileService.clearAvatar(LoginHelper.getUserId());
        return R.ok();
    }

    /**
     * 读某账号的头像字节。公开：头像要能被 {@code <img>} 直接引用。
     *
     * @param userId 账号 ID
     * @return 图片字节；未设置头像时 404
     */
    @SaIgnore
    @GetMapping("/avatars/{userId}")
    public ResponseEntity<byte[]> avatar(@PathVariable("userId") Long userId) {
        EsUserProfile row = profileService.loadAvatar(userId);
        if (row == null) {
            return ResponseEntity.notFound().build();
        }
        return ResponseEntity.ok()
            .contentType(MediaType.parseMediaType(row.getAvatarMime()))
            // 地址带内容版本号（?v=），内容变了 URL 就变，可以放心长缓存
            .cacheControl(CacheControl.maxAge(Duration.ofDays(7)).cachePublic())
            .body(row.getAvatarData());
    }

    static String detectImageMime(byte[] data) {
        return UserProfileService.detectImageMime(data);
    }

    /**
     * 头像地址响应。
     *
     * @param avatarUrl 相对控制面的地址；空串表示未设置
     */
    public record AvatarVo(String avatarUrl) {
    }
}
