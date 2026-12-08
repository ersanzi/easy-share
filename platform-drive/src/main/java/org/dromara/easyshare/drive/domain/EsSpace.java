package org.dromara.easyshare.drive.domain;

import com.baomidou.mybatisplus.annotation.TableId;
import com.baomidou.mybatisplus.annotation.TableName;
import lombok.Data;
import lombok.EqualsAndHashCode;
import org.dromara.common.mybatis.core.domain.BaseEntity;

/**
 * 空间实体：一行一个空间。
 * <p>
 * 刻意**不存已用量**：签发预签名 URL 后客户端直传 RustFS，控制面不在数据路径上，
 * 库里的用量字段必然与真实脱节。用量一律由 {@link SpaceUsageService} 实时聚合。
 *
 * @author EasyShare
 */
@Data
@EqualsAndHashCode(callSuper = true)
@TableName("es_space")
public class EsSpace extends BaseEntity {

    /** 个人空间 */
    public static final String TYPE_PERSONAL = "personal";

    /** 共享空间 */
    public static final String TYPE_SHARED = "shared";

    public static final String TYPE_DEPARTMENT = "department";
    public static final String TYPE_TEAM = "team";

    /** 共享空间是全局单例，DDL 预置的固定 ID */
    public static final Long SHARED_SPACE_ID = 1L;

    /** 配额未分配：客户端显示「待开空间」 */
    public static final long QUOTA_UNSET = 0L;

    /** 配额不限 */
    public static final long QUOTA_UNLIMITED = -1L;

    @TableId(value = "space_id")
    private Long spaceId;

    /** personal / shared */
    private String spaceType;

    /** 归属用户 ID，共享空间为 0 */
    private Long ownerId;

    private String spaceName;

    /** 部门空间的组织归属，同部门有效成员自动取得维护权限。 */
    private Long deptId;
    private String description;

    /** 配额字节数：0 未分配、-1 不限 */
    private Long quotaBytes;

    /** 0 正常、1 停用 */
    private String status;

    /**
     * 空间级单调递增版本（增量列举，路线图切片 2）。
     *
     * <p>任何文件生命周期变更（新建/覆盖/软删/还原/移动/彻底删除）都会 +1，
     * 并写入 es_file_change_log。客户端记住上次看到的版本，
     * 下一次只拉它之后的变更。</p>
     */
    private Long spaceVersion;
}
