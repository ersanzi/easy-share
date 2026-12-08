package org.dromara.easyshare.drive.mapper;

import org.apache.ibatis.annotations.Param;
import org.apache.ibatis.annotations.Select;
import org.dromara.easyshare.drive.domain.AdminUserDirectoryRow;

import java.util.List;

/** 复用控制面系统表的只读投影，保持 platform-drive 独立于 RuoYi 系统模块。 */
public interface AdminUserDirectoryMapper {
    String FILTER_SQL = """
        FROM sys_user u JOIN sys_user actor ON actor.user_id = #{actorId}
        LEFT JOIN sys_dept d ON d.dept_id = u.dept_id
        WHERE actor.status = '0' AND actor.del_flag = '0' AND u.del_flag = '0'
          AND (#{status} = '' OR u.status = #{status})
          AND (POSITION(LOWER(#{keyword}) IN LOWER(COALESCE(u.user_name, ''))) > 0
            OR POSITION(LOWER(#{keyword}) IN LOWER(COALESCE(u.nick_name, ''))) > 0)
        """;

    @Select("SELECT COUNT(*) " + FILTER_SQL)
    long count(@Param("actorId") Long actorId, @Param("keyword") String keyword, @Param("status") String status);

    @Select("""
        SELECT CAST(u.user_id AS varchar) AS user_id, u.user_name, COALESCE(u.nick_name, '') AS nick_name,
          COALESCE(d.dept_name, '') AS dept_name, u.status,
          COALESCE(CAST(u.create_time AS varchar), '') AS create_time,
          COALESCE(CAST(u.login_date AS varchar), '') AS login_date,
          COALESCE(CAST(u.dept_id AS varchar), '') AS dept_id
        """ + FILTER_SQL + " ORDER BY u.user_id LIMIT #{limit} OFFSET #{offset}")
    List<AdminUserDirectoryRow> list(@Param("actorId") Long actorId, @Param("keyword") String keyword,
                                    @Param("status") String status, @Param("limit") int limit, @Param("offset") long offset);

    @Select("SELECT COALESCE(CAST(dept_id AS varchar), '') FROM sys_user WHERE user_id=#{userId} AND del_flag='0'")
    String departmentOf(@Param("userId") Long userId);

    @org.apache.ibatis.annotations.Update("UPDATE sys_user SET dept_id=#{deptId}, update_by=#{actorId}, update_time=NOW() WHERE user_id=#{userId} AND del_flag='0'")
    int setDepartment(@Param("userId") Long userId, @Param("deptId") Long deptId, @Param("actorId") Long actorId);
}
