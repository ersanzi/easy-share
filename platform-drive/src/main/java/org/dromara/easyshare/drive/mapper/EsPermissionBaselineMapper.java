package org.dromara.easyshare.drive.mapper;

import org.apache.ibatis.annotations.Param;
import org.apache.ibatis.annotations.Select;
import org.apache.ibatis.annotations.Update;
import org.dromara.easyshare.drive.domain.PermissionBaselineVo;

/** 策略写入由权限事务锁保护，额外使用版本校验避免旧表单覆盖新策略。 */
public interface EsPermissionBaselineMapper {
    @Select("SELECT revision, knowledge, meeting, drive, shared, plugin FROM es_permission_baseline WHERE policy_id = 1")
    PermissionBaselineVo selectPolicy();

    @Update("""
        UPDATE es_permission_baseline SET revision = revision + 1,
        knowledge = #{p.knowledge}, meeting = #{p.meeting}, drive = #{p.drive},
        shared = #{p.shared}, plugin = #{p.plugin}, update_time = CURRENT_TIMESTAMP
        WHERE policy_id = 1 AND revision = #{p.revision}
        """)
    int updatePolicy(@Param("p") PermissionBaselineVo policy);
}
