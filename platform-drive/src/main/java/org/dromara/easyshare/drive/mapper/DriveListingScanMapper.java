package org.dromara.easyshare.drive.mapper;

import lombok.Data;
import org.apache.ibatis.annotations.Insert;
import org.apache.ibatis.annotations.Param;
import org.apache.ibatis.annotations.Select;
import org.apache.ibatis.annotations.Update;

/** 历史目录扫描只领取一批，存储请求期间不持数据库事务或行锁。 */
public interface DriveListingScanMapper {
    @Data
    class Scan {
        private String directory;
        private String continuation;
    }

    @Insert("INSERT INTO es_drive_listing_scan(space_type, owner_id, directory) "
        + "VALUES(#{space}, #{owner}, #{directory}) ON CONFLICT DO NOTHING")
    void register(@Param("space") String space, @Param("owner") Long owner,
                  @Param("directory") String directory);

    @Select("WITH candidate AS (SELECT directory FROM es_drive_listing_scan "
        + "WHERE space_type=#{space} AND owner_id=#{owner} AND NOT done "
        + "AND (lease_until IS NULL OR lease_until < CURRENT_TIMESTAMP) "
        + "ORDER BY directory COLLATE \"C\" LIMIT 1 FOR UPDATE SKIP LOCKED) "
        + "UPDATE es_drive_listing_scan s SET lease_token=#{lease}, "
        + "lease_until=CURRENT_TIMESTAMP + INTERVAL '2 minutes' FROM candidate c "
        + "WHERE s.space_type=#{space} AND s.owner_id=#{owner} AND s.directory=c.directory "
        + "RETURNING s.directory, s.continuation")
    Scan claim(@Param("space") String space, @Param("owner") Long owner, @Param("lease") String lease);

    @Select("SELECT EXISTS(SELECT 1 FROM es_drive_listing_scan WHERE "
        + "space_type=#{space} AND owner_id=#{owner} AND NOT done)")
    boolean pending(@Param("space") String space, @Param("owner") Long owner);

    @Update("UPDATE es_drive_listing_scan SET continuation=#{continuation}, done=#{done}, "
        + "lease_token=NULL, lease_until=NULL WHERE space_type=#{space} AND owner_id=#{owner} "
        + "AND directory=#{directory} AND lease_token=#{lease}")
    int checkpoint(@Param("space") String space, @Param("owner") Long owner,
                   @Param("directory") String directory, @Param("lease") String lease,
                   @Param("continuation") String continuation, @Param("done") boolean done);

    @Update("UPDATE es_drive_listing_scan SET lease_token=NULL, lease_until=NULL "
        + "WHERE space_type=#{space} AND owner_id=#{owner} AND directory=#{directory} AND lease_token=#{lease}")
    void release(@Param("space") String space, @Param("owner") Long owner,
                 @Param("directory") String directory, @Param("lease") String lease);
}
