package org.dromara.easyshare.drive.service;

import com.baomidou.mybatisplus.core.toolkit.Wrappers;
import tools.jackson.databind.json.JsonMapper;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.DriveKeys;
import org.dromara.easyshare.drive.DriveObject;
import org.dromara.easyshare.drive.DriveScope;
import org.dromara.easyshare.drive.domain.EsFile;
import org.dromara.easyshare.drive.mapper.DriveDirectoryPageSql;
import org.dromara.easyshare.drive.mapper.EsFileMapper;
import org.springframework.stereotype.Service;

import java.time.LocalDateTime;
import java.time.ZoneId;
import java.util.ArrayList;
import java.util.Base64;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.Set;

/** 目录页只交付有界元数据；游标绑定账号、查询和空间版本，不保存权限缓存。 */
@Service
@RequiredArgsConstructor
public class DriveDirectoryPageService {
    public static final String RESET = "DRIVE_DIRECTORY_RESET_REQUIRED";
    private static final LocalDateTime EPOCH = LocalDateTime.of(1970, 1, 1, 0, 0);
    private final EsFileMapper files;
    private final SpaceService spaces;
    private final FileRoleService roles;
    private final FileMarkService marks;
    private final DriveChangeLogService changes;
    private final DriveDirectoryIndexService index;
    private final JsonMapper json;

    public record Request(String directory, String query, String sort, String direction,
                          String filter, String kind, String cursor, int limit) { }
    public record Page(DriveFileService.Listing listing, String nextCursor, boolean hasMore,
                       boolean indexing, long spaceVersion, List<String> starredPaths) { }
    private record Cursor(int schema, String context, long version, String stage,
                          String directory, String name, Long size, String modified, Long id) { }

    public Page page(String selector, Long owner, Long user, String prefix, Request raw) {
        spaces.requireReadableAccount(user);
        String directory = raw.directory() == null || raw.directory().isBlank() ? "" : DriveKeys.normalizeRelative(raw.directory());
        String keyword = raw.query() == null ? "" : raw.query().trim();
        if (directory.length() > 768 || keyword.length() > 160 || raw.limit() < 1 || raw.limit() > 200
            || !Set.of("name", "size", "lastModified").contains(raw.sort())
            || !Set.of("asc", "desc").contains(raw.direction()) || !Set.of("all", "starred", "recent").contains(raw.filter())
            || !Set.of("all", "directories").contains(raw.kind())) throw new ServiceException("目录查询参数无效");
        if (!directory.isEmpty()) DriveKeys.requireUserPath(directory);
        boolean directoryStage = keyword.isEmpty() && "all".equals(raw.filter());
        if ("directories".equals(raw.kind()) && !directoryStage) throw new ServiceException("目录选择不能使用文件筛选");
        String type = DriveScope.fileType(selector);
        String permission = "shared".equals(type)
            ? owner > 0 ? spaces.fileScopePermission(owner, user) : spaces.sharedPermissionOf(user) : "manage";
        if (!Set.of("manage", "write", "read").contains(permission == null ? "" : permission))
            throw new ServiceException("此空间暂不可访问");
        Long department = "shared".equals(type) ? spaces.deptIdOf(user) : 0L;
        if (department == null) department = 0L;
        if (index.advance(selector, owner, prefix)) return new Page(empty(), "", false, true, 0L, List.of());
        long version = changes.currentVersion(selector, owner);
        String context = context(selector, owner, user, directory, keyword, raw);
        Cursor cursor = readCursor(raw.cursor(), context, version, directoryStage, raw.kind());
        List<String> directories = new ArrayList<>();
        List<EsFileMapper.PageRow> rows = new ArrayList<>();
        boolean more = false;
        String nextStage = "files";
        if ("directories".equals(cursor.stage())) {
            directories = new ArrayList<>(files.pageDirectories(query(type, owner, user, department, permission, selector,
                directory, keyword, raw, cursor, raw.limit() + 1)));
            if (directories.size() > raw.limit()) {
                directories.remove(directories.size() - 1); more = true; nextStage = "directories";
            }
        }
        if (!more && "all".equals(raw.kind())) {
            int remaining = raw.limit() - directories.size();
            rows = new ArrayList<>(files.pageFiles(query(type, owner, user, department, permission, selector,
                directory, keyword, raw, cursor, remaining + 1)));
            if (rows.size() > remaining) { rows.remove(rows.size() - 1); more = true; }
        }
        DriveFileService.Listing listing = listing(type, owner, user, directories, rows);
        spaces.requireReadableAccount(user);
        if ("shared".equals(type)) {
            String latestPermission = owner > 0 ? spaces.fileScopePermission(owner, user) : spaces.sharedPermissionOf(user);
            Long latestDepartment = spaces.deptIdOf(user);
            if (!Objects.equals(permission, latestPermission) || !Objects.equals(department, latestDepartment == null ? 0L : latestDepartment)) throw reset();
        }
        if (changes.currentVersion(selector, owner) != version) throw reset();
        String next = "";
        if (more) {
            EsFileMapper.PageRow last = rows.isEmpty() ? null : rows.get(rows.size() - 1);
            Cursor tail = new Cursor(1, context, version, nextStage,
                directories.isEmpty() ? cursor.directory() : directories.get(directories.size() - 1),
                last == null ? null : last.getPageName(), last == null ? null : size(last),
                last == null ? null : modified(last).toString(), last == null ? null : last.getFileId());
            next = encode(tail);
        }
        List<String> starred = new ArrayList<>(marks.starredPathsForPage(user, selector,
            rows.stream().map(EsFile::getFilePath).toList()));
        return new Page(listing, next, more, false, version, starred);
    }

    private DriveDirectoryPageSql.Query query(String type, Long owner, Long user, Long department,
        String permission, String selector, String directory, String keyword, Request raw, Cursor cursor, int limit) {
        String prefix = directory.isEmpty() ? "" : directory + "/";
        return new DriveDirectoryPageSql.Query(type, owner, user, department, permission, selector, directory,
            prefix, pattern(prefix) + "%", "%" + pattern(keyword.toLowerCase(java.util.Locale.ROOT)) + "%", !keyword.isEmpty(),
            raw.filter(), raw.sort(), raw.direction(), cursor.directory(), cursor.name(), cursor.size(),
            cursor.modified() == null ? null : LocalDateTime.parse(cursor.modified()), cursor.id(), limit,
            DriveDirectoryPageSql.BLANK_CHARACTERS, DriveDirectoryPageSql.TRIM_CHARACTERS);
    }

    private DriveFileService.Listing listing(String type, Long owner, Long user, List<String> directories,
                                             List<EsFileMapper.PageRow> pageFiles) {
        Map<String, EsFile> rows = new HashMap<>();
        pageFiles.forEach(row -> rows.put(row.getFilePath(), row));
        if (!directories.isEmpty()) files.selectList(Wrappers.<EsFile>lambdaQuery().eq(EsFile::getSpaceType, type)
            .eq(EsFile::getOwnerId, owner).eq(EsFile::getState, EsFile.STATE_ACTIVE).eq(EsFile::getDirectory, true)
            .in(EsFile::getFilePath, directories)).forEach(row -> rows.put(row.getFilePath(), row));
        List<DriveObject> candidates = rows.values().stream()
            .map(row -> new DriveObject(row.getFilePath(), size(row), modified(row).atZone(ZoneId.systemDefault()).toInstant(), "manage"))
            .toList();
        Map<String, String> effective = new HashMap<>();
        if ("shared".equals(type)) roles.filterSharedVisible(candidates, rows, user, owner)
            .forEach(object -> effective.put(object.path(), object.effectiveRole()));
        else candidates.forEach(object -> effective.put(object.path(), "manage"));
        // 文件 LIMIT 前后的授权若不一致，整个页作废；不能把隐藏候选写进游标。
        if (pageFiles.stream().anyMatch(row -> !effective.containsKey(row.getFilePath()))) throw reset();
        List<DriveObject> objects = new ArrayList<>();
        Map<String, EsFile> delivered = new HashMap<>();
        for (String directory : directories) {
            EsFile row = effective.containsKey(directory) ? rows.get(directory) : null;
            if (row == null) {
                // 隐式父目录只公开可见子项已经公开的名称，不带隐藏目录的身份、时间或权限。
                row = new EsFile(); row.setFilePath(directory); row.setDirectory(true);
                row.setFileId(0L); row.setVersionId(0L); row.setFileSize(0L);
                objects.add(new DriveObject(directory, 0L, null, "read"));
            } else objects.add(new DriveObject(directory, 0L, modified(row).atZone(ZoneId.systemDefault()).toInstant(), effective.get(directory)));
            delivered.put(directory, row);
        }
        for (EsFile row : pageFiles) {
            delivered.put(row.getFilePath(), row);
            objects.add(new DriveObject(row.getFilePath(), size(row), modified(row).atZone(ZoneId.systemDefault()).toInstant(), effective.get(row.getFilePath())));
        }
        Map<String, Long> ids = new HashMap<>(), versions = new HashMap<>();
        delivered.forEach((path, row) -> { ids.put(path, row.getFileId()); versions.put(path, row.getVersionId() == null ? 0L : row.getVersionId()); });
        return new DriveFileService.Listing(objects, ids, delivered, versions);
    }

    private Cursor readCursor(String token, String context, long version, boolean directories, String kind) {
        if (token == null || token.isEmpty()) return new Cursor(1, context, version, directories ? "directories" : "files", null, null, null, null, null);
        try {
            if (token.length() > 4096) throw reset();
            Cursor cursor = json.readValue(Base64.getUrlDecoder().decode(token), Cursor.class);
            if (cursor.schema() != 1 || !Objects.equals(cursor.context(), context) || cursor.version() != version
                || !Set.of("directories", "files").contains(cursor.stage())
                || !directories && "directories".equals(cursor.stage())
                || cursor.id() != null && cursor.id() <= 0 || cursor.directory() != null && cursor.directory().length() > 768
                || "directories".equals(cursor.stage()) && (cursor.directory() == null || cursor.id() != null)
                || "files".equals(cursor.stage()) && cursor.id() == null && (!directories || cursor.directory() == null || !"all".equals(kind))
                || cursor.id() != null && (cursor.name() == null || cursor.size() == null || cursor.modified() == null)) throw reset();
            if (cursor.modified() != null) LocalDateTime.parse(cursor.modified());
            return cursor;
        } catch (Exception ex) { throw reset(); }
    }

    private String context(String selector, Long owner, Long user, String directory, String keyword, Request raw) {
        try {
            byte[] data = json.writeValueAsBytes(List.of(selector, owner, user, directory, keyword, raw.sort(), raw.direction(), raw.filter(), raw.kind(), raw.limit()));
            return java.util.HexFormat.of().formatHex(java.security.MessageDigest.getInstance("SHA-256").digest(data));
        } catch (Exception ex) { throw new ServiceException("目录查询身份生成失败"); }
    }

    private String encode(Cursor cursor) {
        try { return Base64.getUrlEncoder().withoutPadding().encodeToString(json.writeValueAsBytes(cursor)); }
        catch (Exception ex) { throw new ServiceException("目录分页位置生成失败"); }
    }
    private static String pattern(String value) { return value.replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_"); }
    private static long size(EsFile row) { return row.getFileSize() == null ? 0L : row.getFileSize(); }
    private static LocalDateTime modified(EsFile row) { return row.getUpdateTime() != null ? row.getUpdateTime() : row.getCreateTime() != null ? row.getCreateTime() : EPOCH; }
    private static DriveFileService.Listing empty() { return new DriveFileService.Listing(List.of(), Map.of(), Map.of(), Map.of()); }
    private static ServiceException reset() { return new ServiceException(RESET + "：目录已更新，请重新读取第一页"); }
}
