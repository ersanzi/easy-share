package org.dromara.easyshare.drive.mapper;

import org.dromara.common.mybatis.core.mapper.BaseMapperPlus;
import org.dromara.easyshare.drive.domain.EsFile;

/**
 * 文件目录层 Mapper。
 *
 * @author EasyShare
 */
public interface EsFileMapper extends BaseMapperPlus<EsFile, EsFile> {
    /** 目录候选只返回本页；权限过滤发生在 LIMIT 之前。 */
    @org.apache.ibatis.annotations.SelectProvider(type = DriveDirectoryPageSql.class, method = "directories")
    java.util.List<String> pageDirectories(@org.apache.ibatis.annotations.Param("q") DriveDirectoryPageSql.Query query);

    @org.apache.ibatis.annotations.SelectProvider(type = DriveDirectoryPageSql.class, method = "files")
    java.util.List<PageRow> pageFiles(@org.apache.ibatis.annotations.Param("q") DriveDirectoryPageSql.Query query);

    /** 排序名称由数据库计算，游标不能用另一种 Unicode 小写规则重算。 */
    @lombok.Data
    @lombok.EqualsAndHashCode(callSuper = true)
    class PageRow extends EsFile {
        private String pageName;
    }

    /** 老对象补登记保留并发发布者的身份；PostgreSQL 冲突不破坏当前事务。 */
    @org.apache.ibatis.annotations.Select("INSERT INTO es_file(file_id, space_type, owner_id, upload_by, file_path, "
        + "file_name, file_size, directory, state, version_id, legacy_listing_verified, create_time, update_time) "
        + "VALUES(#{row.fileId}, #{row.spaceType}, #{row.ownerId}, 0, #{row.filePath}, #{row.fileName}, "
        + "#{row.fileSize}, #{row.directory}, 'active', 1, #{row.legacyListingVerified}, #{row.createTime}, #{row.updateTime}) "
        + "ON CONFLICT (space_type, owner_id, file_path) WHERE state='active' DO NOTHING RETURNING file_id")
    Long insertLegacy(@org.apache.ibatis.annotations.Param("row") EsFile row);

    @org.apache.ibatis.annotations.Update("UPDATE es_file SET legacy_listing_verified=TRUE, file_size=#{row.fileSize}, "
        + "update_time=#{row.updateTime} WHERE file_id=#{row.fileId} AND space_type=#{row.spaceType} "
        + "AND owner_id=#{row.ownerId} AND state='active' AND content_path IS NULL AND NOT directory AND NOT legacy_listing_verified "
        + "AND COALESCE(version_id, 0)=#{version}")
    int confirmLegacy(@org.apache.ibatis.annotations.Param("row") EsFile row,
                      @org.apache.ibatis.annotations.Param("version") long version);
    /** ACL 修改与文件删除、移动串行，锁顺序始终在权限写保护之后。 */
    @org.apache.ibatis.annotations.Select("SELECT file_id FROM es_file WHERE file_id = #{fileId} FOR UPDATE")
    Long lockForPermissionUpdate(@org.apache.ibatis.annotations.Param("fileId") Long fileId);
}
