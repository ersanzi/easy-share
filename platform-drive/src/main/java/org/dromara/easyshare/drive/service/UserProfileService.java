package org.dromara.easyshare.drive.service;

import com.baomidou.mybatisplus.core.toolkit.Wrappers;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.domain.EsUserProfile;
import org.dromara.easyshare.drive.mapper.EsUserProfileMapper;
import org.springframework.stereotype.Service;

import java.time.LocalDateTime;
import java.time.ZoneId;

/**
 * 成员个人头像持久化与魔数校验服务。
 * <p>
 * 将 {@code EsUserProfileMapper} 访问与图片魔数嗅探下沉到服务层，
 * 保持 {@code UserProfileController} 仅负责 HTTP 适配与缓存响应头。
 */
@Service
@RequiredArgsConstructor
public class UserProfileService {

    /** 头像大小上限：够放一张手机照片，又不至于把库撑大 */
    public static final long MAX_AVATAR_BYTES = 2L * 1024 * 1024;

    private final EsUserProfileMapper mapper;

    /** 当前账号的头像地址（空串表示未设置）。 */
    public String avatarUrlOf(Long userId) {
        return formatAvatarUrl(metaOf(userId));
    }

    /** 保存/替换头像字节并返回新的带版本号 URL。 */
    public String saveAvatar(Long userId, byte[] data) {
        if (data == null || data.length == 0) {
            throw new ServiceException("请选择图片文件");
        }
        if (data.length > MAX_AVATAR_BYTES) {
            throw new ServiceException("头像不能超过 2MB");
        }
        String mime = detectImageMime(data);
        if (mime == null) {
            throw new ServiceException("只支持 png / jpeg / gif / webp / bmp 图片");
        }
        EsUserProfile existing = mapper.selectById(userId);
        if (existing == null) {
            EsUserProfile row = new EsUserProfile();
            row.setUserId(userId);
            row.setAvatarMime(mime);
            row.setAvatarData(data);
            mapper.insert(row);
        } else {
            existing.setAvatarMime(mime);
            existing.setAvatarData(data);
            mapper.updateById(existing);
        }
        return formatAvatarUrl(metaOf(userId));
    }

    /** 清除指定账号的头像记录。 */
    public void clearAvatar(Long userId) {
        mapper.deleteById(userId);
    }

    /** 按账号读取完整头像行（含字节与 MIME）；不存在或无有效字节时返回 null。 */
    public EsUserProfile loadAvatar(Long userId) {
        if (userId == null || userId <= 0) {
            return null;
        }
        EsUserProfile row = mapper.selectById(userId);
        if (row == null || row.getAvatarData() == null || row.getAvatarData().length == 0) {
            return null;
        }
        return row;
    }

    /** 只取头像元信息，避免为了拼 URL 把 2MB 字节读出来 */
    private EsUserProfile metaOf(Long userId) {
        return mapper.selectOne(Wrappers.<EsUserProfile>lambdaQuery()
            .select(EsUserProfile::getUserId, EsUserProfile::getAvatarMime, EsUserProfile::getUpdateTime)
            .eq(EsUserProfile::getUserId, userId));
    }

    private static String formatAvatarUrl(EsUserProfile meta) {
        if (meta == null || meta.getAvatarMime() == null) {
            return "";
        }
        LocalDateTime updated = meta.getUpdateTime();
        long version = updated == null ? 0L
            : updated.atZone(ZoneId.systemDefault()).toInstant().toEpochMilli();
        return "/easyshare/profile/avatars/" + meta.getUserId() + "?v=" + version;
    }

    /**
     * 按文件头判断图片类型。不信客户端申报的 Content-Type——
     * 伪装成图片的任意文件会被浏览器按图片渲染，等于给攻击者一个可控的字节出口。
     * 刻意不支持 SVG：它是可执行文档（内嵌脚本），当图片直出等于存储型 XSS。
     */
    public static String detectImageMime(byte[] data) {
        if (data == null || data.length < 12) {
            return null;
        }
        if ((data[0] & 0xFF) == 0x89 && data[1] == 'P' && data[2] == 'N' && data[3] == 'G') {
            return "image/png";
        }
        if ((data[0] & 0xFF) == 0xFF && (data[1] & 0xFF) == 0xD8 && (data[2] & 0xFF) == 0xFF) {
            return "image/jpeg";
        }
        if (data[0] == 'G' && data[1] == 'I' && data[2] == 'F') {
            return "image/gif";
        }
        if (data[0] == 'R' && data[1] == 'I' && data[2] == 'F' && data[3] == 'F'
            && data[8] == 'W' && data[9] == 'E' && data[10] == 'B' && data[11] == 'P') {
            return "image/webp";
        }
        if (data[0] == 'B' && data[1] == 'M') {
            return "image/bmp";
        }
        return null;
    }
}
