package org.dromara.easyshare.drive.mapper;

import java.time.LocalDateTime;
import java.util.Map;

/** 分页 SQL 的排序与作用域均来自白名单，用户文本只通过绑定参数进入查询。 */
public final class DriveDirectoryPageSql {
    private DriveDirectoryPageSql() { }
    /** 直接从当前 JDK 推导字符集，使 SQL 与 String.isBlank/trim 的权限语义一致。 */
    public static final String BLANK_CHARACTERS = blankCharacters();
    public static final String TRIM_CHARACTERS = java.util.stream.IntStream.rangeClosed(1, 32)
        .collect(StringBuilder::new, StringBuilder::appendCodePoint, StringBuilder::append).toString();

    private static String blankCharacters() {
        StringBuilder value = new StringBuilder();
        for (int code = 1; code <= Character.MAX_CODE_POINT; code++) if (Character.isWhitespace(code)) value.appendCodePoint(code);
        return value.toString();
    }

    public record Query(String spaceType, Long ownerId, Long userId, Long deptId,
                        String permission, String selector, String directory, String prefix,
                        String prefixPattern, String queryPattern, boolean searching,
                        String filter, String sort, String direction, String afterDirectory,
                        String afterName, Long afterSize, LocalDateTime afterModified,
                        Long afterId, int limit, String blankCharacters, String trimCharacters) { }

    private static Query query(Map<String, Object> parameters) {
        return (Query) parameters.get("q");
    }

    /** 与 FileRoleService.ladder 同序：空间管理、上传者、显式角色、部门限制、空间默认。 */
    private static String scope(Query q) {
        String sql = " FROM es_file f ";
        if ("shared".equals(q.spaceType())) {
            sql += "LEFT JOIN es_file_member mu ON mu.file_id=f.file_id AND mu.member_type='user' AND mu.member_id=#{q.userId} "
                + "LEFT JOIN es_file_member md ON md.file_id=f.file_id AND md.member_type='dept' AND md.member_id=#{q.deptId} AND #{q.deptId}>0 ";
        }
        sql += "WHERE f.space_type=#{q.spaceType} AND f.owner_id=#{q.ownerId} AND f.state='active' "
            + "AND (f.directory OR f.content_path IS NOT NULL OR f.legacy_listing_verified) ";
        if ("shared".equals(q.spaceType())) {
            sql += "AND (#{q.permission}='manage' OR (f.upload_by > 0 AND f.upload_by=#{q.userId}) "
                + "OR mu.role IN ('manage','edit','download','read') OR md.role IN ('manage','edit','download','read') "
                + "OR (mu.file_id IS NULL AND md.file_id IS NULL AND (COALESCE(btrim(f.visible_depts, #{q.blankCharacters}), '')='' "
                + "OR (#{q.deptId}>0 AND EXISTS(SELECT 1 FROM unnest(string_to_array(f.visible_depts, ',')) d "
                + "WHERE btrim(d, #{q.trimCharacters})=CAST(#{q.deptId} AS text)))))) ";
        }
        return sql;
    }

    public static String directories(Map<String, Object> parameters) {
        Query q = query(parameters);
        String sql = "WITH visible_paths AS (SELECT CASE WHEN f.directory AND f.parent_path=#{q.directory} "
            + "THEN f.file_path ELSE #{q.prefix} || split_part(substring(f.file_path from char_length(#{q.prefix})+1), '/', 1) END AS path"
            + scope(q) + "AND ((f.directory AND f.parent_path=#{q.directory}) OR "
            + "(f.parent_path LIKE #{q.prefixPattern} ESCAPE '\\' AND f.parent_path<>#{q.directory}))) "
            + "SELECT path FROM visible_paths WHERE path<>'' ";
        if (q.afterDirectory() != null) sql += "AND path COLLATE \"C\" > CAST(#{q.afterDirectory} AS text) COLLATE \"C\" ";
        return sql + "GROUP BY path ORDER BY path COLLATE \"C\" LIMIT #{q.limit}";
    }

    public static String files(Map<String, Object> parameters) {
        Query q = query(parameters);
        String sql = "SELECT f.*, lower(f.file_name) AS page_name" + scope(q)
            + "AND NOT f.directory AND (f.content_path IS NOT NULL OR f.legacy_listing_verified) ";
        if ("all".equals(q.filter())) {
            sql += q.searching()
                ? "AND f.file_path LIKE #{q.prefixPattern} ESCAPE '\\' "
                : "AND f.parent_path=#{q.directory} ";
        } else {
            sql += "AND EXISTS(SELECT 1 FROM es_file_mark m WHERE m.user_id=#{q.userId} "
                + "AND m.space_type=#{q.selector} AND m.file_path=f.file_path AND m.kind="
                + ("starred".equals(q.filter()) ? "'star') " : "'recent') ");
        }
        if (q.searching()) sql += "AND lower(f.file_name) LIKE #{q.queryPattern} ESCAPE '\\' ";
        String column = switch (q.sort()) {
            case "name" -> "lower(f.file_name) COLLATE \"C\"";
            case "size" -> "COALESCE(f.file_size, 0)";
            case "lastModified" -> "COALESCE(f.update_time, f.create_time, TIMESTAMP '1970-01-01')";
            default -> throw new IllegalArgumentException("未知目录排序");
        };
        if (q.afterId() != null) {
            String value = switch (q.sort()) {
                case "name" -> "CAST(#{q.afterName} AS text) COLLATE \"C\"";
                case "size" -> "#{q.afterSize}";
                default -> "#{q.afterModified}";
            };
            sql += "AND (" + column + ", f.file_id) " + ("asc".equals(q.direction()) ? ">" : "<")
                + " (" + value + ", #{q.afterId}) ";
        }
        String order = "asc".equals(q.direction()) ? " ASC" : " DESC";
        return sql + "ORDER BY " + column + order + ", f.file_id" + order + " LIMIT #{q.limit}";
    }
}
