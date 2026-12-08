package org.dromara.easyshare.drive;

import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.domain.EsFile;

/** 空间选择与内部文件分区的唯一转换处；授权由 SpaceService 执行。 */
public final class DriveScope {
    private DriveScope() { }

    /** 旧个人/公司别名继续有效，新协同空间只接受正整数稳定 ID。 */
    public static String selector(String raw) {
        String value = raw == null || raw.isBlank() ? "personal" : raw.trim();
        if ("personal".equals(value) || "shared".equals(value)) return value;
        if (!value.matches("[1-9][0-9]{0,18}")) throw new ServiceException("空间标识无效");
        try {
            if (Long.parseLong(value) <= 1) throw new ServiceException("请使用公司空间入口");
        } catch (NumberFormatException e) { throw new ServiceException("空间标识无效"); }
        return value;
    }

    public static boolean collaborative(String selector) { return !"personal".equals(selector(selector)); }

    /** es_file 复用既有 shared 生命周期；正 owner 分区表示独立空间，不是用户归属。 */
    public static String fileType(String selector) { return collaborative(selector) ? "shared" : "personal"; }

    public static Long owner(String selector, Long userId) {
        String value = selector(selector);
        if ("personal".equals(value)) return userId;
        return "shared".equals(value) ? EsFile.SHARED_OWNER : Long.parseLong(value);
    }

    /** 前缀只由服务端空间分区推导，调用者不能传入对象存储命名空间。 */
    public static String prefix(String fileType, Long owner) {
        if (owner == null || owner < 0) throw new ServiceException("文件空间无效");
        if ("personal".equals(fileType)) {
            if (owner == 0) throw new ServiceException("个人空间归属无效");
            return DriveKeys.userPrefix(owner);
        }
        if (!"shared".equals(fileType)) throw new ServiceException("文件空间无效");
        return owner == 0 ? DriveKeys.sharedPrefix() : "spaces/" + owner + "/";
    }

    public static String selectorOf(String fileType, Long owner) {
        if ("personal".equals(fileType)) return "personal";
        prefix(fileType, owner);
        return owner == 0 ? "shared" : owner.toString();
    }
}
