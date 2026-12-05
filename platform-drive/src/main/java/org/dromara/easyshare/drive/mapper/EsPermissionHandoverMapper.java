package org.dromara.easyshare.drive.mapper;

import org.apache.ibatis.annotations.Param;
import org.apache.ibatis.annotations.Select;
import org.dromara.easyshare.drive.domain.PermissionHandoverAssets;

/** 只读聚合不访问对象存储，也不泄露共享资产名称。 */
public interface EsPermissionHandoverMapper {
    @Select("""
        SELECT
          (SELECT COUNT(*) FROM es_file WHERE space_type = 'personal' AND owner_id = #{userId}
            AND state = 'active' AND COALESCE(directory, FALSE) = FALSE) AS personal_active_files,
          (SELECT COUNT(*) FROM es_file WHERE space_type = 'personal' AND owner_id = #{userId}
            AND state = 'recycled' AND COALESCE(directory, FALSE) = FALSE) AS personal_recycled_files,
          (SELECT COALESCE(SUM(GREATEST(COALESCE(file_size, 0), 0)), 0) FROM es_file
            WHERE space_type = 'personal' AND owner_id = #{userId} AND state IN ('active','recycled')
              AND COALESCE(directory, FALSE) = FALSE) AS personal_registered_bytes,
          (SELECT COUNT(*) FROM es_file WHERE space_type = 'shared' AND upload_by = #{userId}
            AND state IN ('active','recycled') AND COALESCE(directory, FALSE) = FALSE) AS shared_uploaded_files,
          (SELECT COUNT(*) FROM es_space_member WHERE member_type = 'user' AND user_id = #{userId}) AS explicit_space_grants,
          (SELECT COUNT(*) FROM es_file_member WHERE member_type = 'user' AND member_id = #{userId}) AS explicit_file_grants
        """)
    PermissionHandoverAssets summarize(@Param("userId") Long userId);
}
