package org.dromara.easyshare.drive.mapper;

import org.apache.ibatis.annotations.Param;
import org.apache.ibatis.annotations.Select;
import org.dromara.easyshare.drive.domain.*;
import java.util.List;

/** 在数据库分页之前执行范围裁剪；同时校验事件当时部门和当前部门，调岗不能带走旧部门审计。 */
public interface EsPermissionAuditMapper {
    @Select("""
        <script>
        SELECT a.audit_id, a.actor_id, a.action, a.target_id, a.subject_user_id,
               a.before_state, a.after_state, a.create_time
        FROM es_permission_audit a
        <if test="!scope.superAdmin">
            JOIN sys_user u ON u.user_id = a.subject_user_id
        </if>
        WHERE 1 = 1
        <if test="!scope.superAdmin">
            AND u.del_flag = '0' AND u.user_id != #{scope.protectedUserId}
            AND a.action IN ('feature.save', 'role.assign', 'baseline.initialize')
            <if test="!scope.all">
                AND u.dept_id IN
                <foreach collection="scope.deptIds" item="id" open="(" separator="," close=")">#{id}</foreach>
                AND a.subject_dept_id IN
                <foreach collection="scope.deptIds" item="id" open="(" separator="," close=")">#{id}</foreach>
            </if>
        </if>
        <if test="q.beforeId != null">AND a.audit_id &lt; #{q.beforeId}</if>
        <if test="q.targetUserId != null">AND a.subject_user_id = #{q.targetUserId}</if>
        <if test="q.actorId != null">AND a.actor_id = #{q.actorId}</if>
        <if test="q.action != null">AND a.action = #{q.action}</if>
        <if test="q.fromTime != null">AND a.create_time &gt;= #{q.fromTime}</if>
        <if test="q.toTime != null">AND a.create_time &lt; #{q.toTime}</if>
        ORDER BY a.audit_id DESC LIMIT #{take}
        </script>
        """)
    List<PermissionAuditRow> selectPage(@Param("q") PermissionAuditQuery query,
        @Param("scope") PermissionAuditScope scope, @Param("take") int take);
}
