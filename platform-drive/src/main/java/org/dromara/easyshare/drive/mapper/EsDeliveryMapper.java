package org.dromara.easyshare.drive.mapper;

import org.apache.ibatis.annotations.*;
import org.dromara.common.mybatis.core.mapper.BaseMapperPlus;
import org.dromara.easyshare.drive.domain.*;
import java.time.LocalDateTime;
import java.util.List;

/** 投递、接收偏好与成员查找均以当前登录账号为边界。 */
public interface EsDeliveryMapper extends BaseMapperPlus<EsDelivery, EsDelivery> {
    String MEMBER_SQL = """
        SELECT CAST(u.user_id AS varchar) AS user_id, u.user_name, u.nick_name,
          COALESCE(d.dept_name, '') AS dept_name, '' AS avatar
        FROM sys_user u JOIN sys_user actor ON actor.user_id = #{actorId}
        LEFT JOIN sys_dept d ON d.dept_id = u.dept_id
        WHERE u.user_id != actor.user_id
          AND u.status = '0' AND u.del_flag = '0'
          AND (u.dept_id IS NULL OR u.dept_id = 0 OR (d.status = '0' AND d.del_flag = '0'))
        """;

    @Select(MEMBER_SQL + " AND u.user_id = #{memberId}")
    DeliveryMember member(@Param("actorId") Long actorId, @Param("memberId") Long memberId);

    @Select(MEMBER_SQL + """
        AND (POSITION(LOWER(#{keyword}) IN LOWER(u.user_name)) > 0
          OR POSITION(LOWER(#{keyword}) IN LOWER(COALESCE(u.nick_name, ''))) > 0
          OR POSITION(LOWER(#{keyword}) IN LOWER(COALESCE(d.dept_name, ''))) > 0)
        ORDER BY u.nick_name, u.user_id LIMIT #{limit}
        """)
    List<DeliveryMember> members(@Param("actorId") Long actorId, @Param("keyword") String keyword, @Param("limit") int limit);

    @Select("SELECT * FROM es_delivery WHERE sender_id = #{actorId} AND request_id = #{requestId}")
    EsDelivery byRequest(@Param("actorId") Long actorId, @Param("requestId") String requestId);

    @Select("SELECT * FROM es_delivery WHERE delivery_id = #{id} AND (sender_id = #{actorId} OR recipient_id = #{actorId})")
    EsDelivery owned(@Param("actorId") Long actorId, @Param("id") String id);

    @Select("SELECT * FROM es_delivery WHERE delivery_id = #{id} AND (sender_id = #{actorId} OR recipient_id = #{actorId}) FOR UPDATE")
    EsDelivery lockOwned(@Param("actorId") Long actorId, @Param("id") String id);

    @Select("""
        <script>
        SELECT * FROM es_delivery WHERE (sender_id = #{actorId} OR recipient_id = #{actorId})
        <if test="direction == 'received'">AND recipient_id = #{actorId}</if>
        <if test="direction == 'sent'">AND sender_id = #{actorId}</if>
        AND (POSITION(LOWER(#{keyword}) IN LOWER(file_name)) > 0
          OR POSITION(LOWER(#{keyword}) IN LOWER(sender_name)) > 0
          OR POSITION(LOWER(#{keyword}) IN LOWER(recipient_name)) > 0)
        <if test="afterTime != null">AND (created_at, delivery_id) &lt; (#{afterTime}, #{afterId})</if>
        ORDER BY created_at DESC, delivery_id DESC LIMIT #{limit}
        </script>
        """)
    List<EsDelivery> history(@Param("actorId") Long actorId, @Param("direction") String direction,
        @Param("afterTime") LocalDateTime afterTime, @Param("afterId") String afterId, @Param("limit") int limit, @Param("keyword") String keyword);

    @Select("""
        <script>SELECT * FROM es_delivery
        WHERE (sender_id = #{actorId} OR recipient_id = #{actorId}) AND delivery_id IN
        <foreach collection="ids" item="id" open="(" close=")" separator=",">#{id}</foreach>
        </script>
        """)
    List<EsDelivery> states(@Param("actorId") Long actorId, @Param("ids") List<String> ids);

    @Select("""
        SELECT e.* FROM es_delivery e
        LEFT JOIN es_delivery_preference p ON p.recipient_id = e.recipient_id AND p.sender_id = e.sender_id
        WHERE e.recipient_id = #{actorId} AND e.state = 'pending'
          AND (e.notified_at IS NULL OR p.mode = 'auto') AND COALESCE(p.mode, '') != 'blocked'
        ORDER BY e.created_at, e.delivery_id LIMIT 100
        """)
    List<EsDelivery> pending(@Param("actorId") Long actorId);

    @Select("SELECT mode FROM es_delivery_preference WHERE recipient_id = #{actorId} AND sender_id = #{senderId}")
    String mode(@Param("actorId") Long actorId, @Param("senderId") Long senderId);

    @Select("""
        SELECT CAST(p.sender_id AS varchar) AS sender_id,
          COALESCE(NULLIF(u.nick_name, ''), u.user_name, '已离开团队的成员') AS sender_name, p.mode
        FROM es_delivery_preference p LEFT JOIN sys_user u ON u.user_id = p.sender_id
        WHERE p.recipient_id = #{actorId} ORDER BY p.updated_at DESC
        """)
    List<DeliveryPreference> preferences(@Param("actorId") Long actorId);

    @Select("SELECT COUNT(*) FROM es_delivery WHERE recipient_id = #{actorId} AND sender_id = #{senderId}")
    long knownSender(@Param("actorId") Long actorId, @Param("senderId") Long senderId);

    @Insert("""
        INSERT INTO es_delivery_preference(recipient_id, sender_id, mode, updated_at)
        VALUES(#{actorId}, #{senderId}, #{mode}, CURRENT_TIMESTAMP AT TIME ZONE 'UTC')
        ON CONFLICT(recipient_id, sender_id) DO UPDATE SET mode = EXCLUDED.mode, updated_at = EXCLUDED.updated_at
        """)
    int setMode(@Param("actorId") Long actorId, @Param("senderId") Long senderId, @Param("mode") String mode);

    @Insert("""
        INSERT INTO es_delivery_preference(recipient_id, sender_id, mode, updated_at)
        VALUES(#{actorId}, #{senderId}, #{mode}, CURRENT_TIMESTAMP AT TIME ZONE 'UTC')
        ON CONFLICT(recipient_id, sender_id) DO NOTHING
        """)
    int setInitialMode(@Param("actorId") Long actorId, @Param("senderId") Long senderId, @Param("mode") String mode);

    @Update("UPDATE es_delivery SET notified_at = COALESCE(notified_at, CURRENT_TIMESTAMP AT TIME ZONE 'UTC') WHERE delivery_id = #{id} AND recipient_id = #{actorId}")
    int markSeen(@Param("actorId") Long actorId, @Param("id") String id);

    @Update("""
        UPDATE es_delivery SET state = #{next}, completed_at = CURRENT_TIMESTAMP AT TIME ZONE 'UTC'
        WHERE delivery_id = #{id} AND state = #{expected}
        """)
    int transition(@Param("id") String id, @Param("expected") String expected, @Param("next") String next);
}
