package org.dromara.easyshare.drive.mapper;

import org.apache.ibatis.annotations.Param;
import org.apache.ibatis.annotations.Select;
import org.apache.ibatis.annotations.Update;
import org.dromara.easyshare.drive.domain.EsFile;

import java.util.List;

/** 已提交的 purged 墓碑就是持久清理队列；只清引用，不删行或路径。 */
public interface EsPurgedContentMapper {
    @Select("""
        SELECT file_id FROM es_file
        WHERE state = 'purged' AND file_id > #{afterId}
          AND (content_path IS NOT NULL OR recycle_storage_path IS NOT NULL)
        ORDER BY file_id LIMIT #{limit}
        """)
    List<Long> candidates(@Param("afterId") long afterId, @Param("limit") int limit);

    @Select("SELECT * FROM es_file WHERE file_id = #{fileId} AND state = 'purged' FOR UPDATE NOWAIT")
    EsFile lockPurged(@Param("fileId") Long fileId);

    /**
     * 调用方已取全局发布/权限写保护，再持有墓碑行锁。每个引用都限定物理空间。
     * 未知状态保守算作活引用；完成/放弃的上传回执本身不保留正文。
     */
    @Select("""
        SELECT EXISTS (
            SELECT 1 FROM es_file
            WHERE space_type = #{space} AND owner_id = #{owner}
              AND (state IS NULL OR state != 'purged')
              AND (content_path = #{key} OR recycle_storage_path = #{key}
                   OR (content_path IS NULL AND file_path = #{key}))
            UNION ALL
            SELECT 1 FROM es_file_version
            WHERE space_type = #{space} AND owner_id = #{owner} AND storage_path = #{key}
            UNION ALL
            SELECT 1 FROM es_delivery
            WHERE space_type = #{space} AND owner_id = #{owner} AND content_path = #{key}
              AND state IN ('pending', 'downloaded')
            UNION ALL
            SELECT 1 FROM es_upload_session
            WHERE space_type = #{space} AND owner_id = #{owner}
              AND (status IS NULL OR status NOT IN ('1', '2'))
              AND (sealed_path = #{key} OR staging_path = #{key} OR file_path = #{key})
        )
        """)
    Boolean referenced(@Param("space") String space, @Param("owner") Long owner, @Param("key") String key);

    @Update("""
        UPDATE es_file SET content_path = NULL
        WHERE file_id = #{fileId} AND state = 'purged' AND content_path = #{key}
        """)
    int clearContent(@Param("fileId") Long fileId, @Param("key") String key);

    @Update("""
        UPDATE es_file SET recycle_storage_path = NULL
        WHERE file_id = #{fileId} AND state = 'purged' AND recycle_storage_path = #{key}
        """)
    int clearRecycle(@Param("fileId") Long fileId, @Param("key") String key);
}

