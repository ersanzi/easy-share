package org.dromara.easyshare.drive;

import org.apache.ibatis.session.Configuration;
import org.dromara.easyshare.drive.mapper.EsPurgedContentMapper;
import org.junit.jupiter.api.Test;

import java.util.Map;

import static org.junit.jupiter.api.Assertions.*;

/** 解析真实 mapper 注解，防漏掉引用类型、物理空间或持久重试条件；实库并发另行验证。 */
class PurgedContentMapperTest {
    @Test void everyReferenceBranchUsesPhysicalSpaceAndKeyWithoutDependingOnReusedLogicalIdentity() {
        var statement = statement("referenced", Map.of("space", "shared", "owner", 0L, "key", ".content/test"));
        String sql = normalize(statement.getSql());
        assertTrue(sql.startsWith("select exists ("));
        String[] branches = sql.split(" union all "); assertEquals(4, branches.length);
        for (String branch : branches) {
            assertTrue(branch.contains("space_type = ? and owner_id = ?"));
            assertFalse(branch.contains("file_id ="), "同名重建和不同 fileId 也可引用同一正文");
        }
        assertTrue(branches[0].contains("from es_file where"));
        assertTrue(branches[0].contains("state is null or state != 'purged'"));
        assertTrue(branches[0].contains("content_path = ? or recycle_storage_path = ?"));
        assertTrue(branches[0].contains("content_path is null and file_path = ?"));
        assertTrue(branches[1].contains("from es_file_version")); assertTrue(branches[1].contains("storage_path = ?"));
        assertTrue(branches[2].contains("from es_delivery"));
        assertTrue(branches[2].contains("content_path = ?"));
        assertTrue(branches[2].contains("state in ('pending', 'downloaded')"));
        assertTrue(branches[3].contains("from es_upload_session"));
        assertTrue(branches[3].contains("status is null or status not in ('1', '2')"));
        assertTrue(branches[3].contains("sealed_path = ? or staging_path = ? or file_path = ?"));
        assertEquals(java.util.List.of("space", "owner", "key", "key", "key", "space", "owner", "key",
            "space", "owner", "key", "space", "owner", "key", "key", "key"), statement.getParameterMappings().stream().map(p -> p.getProperty()).toList());
    }

    @Test void candidatePagingIncludesRetainedPointersAndAlwaysAdvancesByStableId() {
        String sql = normalize(statement("candidates", Map.of("afterId", 7L, "limit", 100)).getSql());
        assertTrue(sql.contains("state = 'purged' and file_id > ?"));
        assertTrue(sql.contains("content_path is not null or recycle_storage_path is not null"));
        assertTrue(sql.endsWith("order by file_id limit ?"));
        assertFalse(sql.contains("offset")); assertFalse(sql.contains("deleted_at"));
    }

    @Test void cleanupLocksOnlyCommittedTombstoneAndRefusesToWaitBehindInvertedLockOrder() {
        String sql = normalize(statement("lockPurged", Map.of("fileId", 7L)).getSql());
        assertEquals("select * from es_file where file_id = ? and state = 'purged' for update nowait", sql);
    }

    @Test void cleanupWritesOnlyPointerAndChecksExactPurgedIdentityWithoutRemovingPathTombstone() {
        for (String method : new String[]{"clearContent", "clearRecycle"}) {
            String field = method.equals("clearContent") ? "content_path" : "recycle_storage_path";
            String sql = normalize(statement(method, Map.of("fileId", 7L, "key", "key")).getSql());
            assertEquals("update es_file set " + field + " = null where file_id = ? and state = 'purged' and " + field + " = ?", sql);
        }
    }

    private static org.apache.ibatis.mapping.BoundSql statement(String method, Map<String, Object> parameters) {
        Configuration config = new Configuration(); config.setMapUnderscoreToCamelCase(true);
        config.addMapper(EsPurgedContentMapper.class);
        return config.getMappedStatement(EsPurgedContentMapper.class.getName() + "." + method).getBoundSql(parameters);
    }
    private static String normalize(String value) { return value.replaceAll("\\s+", " ").trim().toLowerCase(java.util.Locale.ROOT); }
}

