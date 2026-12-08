package org.dromara.easyshare.drive.service;

import lombok.RequiredArgsConstructor;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.DriveObject;
import org.dromara.easyshare.drive.domain.EsFile;
import org.dromara.easyshare.drive.domain.EsFileMember;
import org.dromara.easyshare.drive.domain.EsSpace;
import org.dromara.easyshare.drive.domain.EsSpaceMember;
import org.dromara.easyshare.drive.domain.SysDeptRow;
import org.dromara.easyshare.drive.domain.SysUserDept;
import org.dromara.easyshare.drive.mapper.EsFileMapper;
import org.dromara.easyshare.drive.mapper.EsFileMemberMapper;
import org.dromara.easyshare.drive.mapper.SysDeptRowMapper;
import org.dromara.easyshare.drive.mapper.SysUserDeptMapper;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.Set;

/**
 * 文档级成员角色：四档梯子**一处收口**，列表过滤与动作拦截共用同一份裁决。
 * <p>
 * 裁决前必须仍是有效共享空间成员。裁决顺序（{@link #ladder}，企业权限第三片，参照钉钉文档权限模型
 * docs/intelligence/2026-11-05-dingtalk-docs-permission-reverse.md）：
 * <ol>
 *   <li>上传者恒 manage（隐式，不落表——今天上传者可改可见性，升级为全权）；</li>
 *   <li>{@code es_file_member} 成员行：user 行与 dept 行取高，覆盖一切默认；</li>
 *   <li>{@code es_file.visible_depts} 命中本人部门 → download（既有语义：可见即可下载）；</li>
 *   <li>文件未限制可见性时按空间权限取默认：write 成员 manage / read 成员 download——
 *       即「未配任何成员角色的文件，行为与引入本表之前完全一致」；</li>
 *   <li>其余不可见。</li>
 * </ol>
 * 护栏（对齐钉钉错误码语义 52610016/52610018）：不能修改自己的角色行；
 * 仅上传者与 manage 档可授权。删除是 manage 独占，改名/上传新版 edit 起步。
 *
 * @author EasyShare
 */
@Service
@RequiredArgsConstructor
public class FileRoleService {

    /** 可管理：预览/下载/改名/删除/分享/上传新版/授权他人/改可见性 */
    public static final String ROLE_MANAGE = "manage";

    /** 可编辑：预览/下载/上传新版/改名/分享（删除是 manage 独占） */
    public static final String ROLE_EDIT = "edit";

    /** 可查看下载：预览/下载 */
    public static final String ROLE_DOWNLOAD = "download";

    /** 仅可查看：仅预览，不能下载 */
    public static final String ROLE_READ = "read";

    private final EsFileMemberMapper memberMapper;
    private final EsFileMapper fileMapper;
    private final SpaceService spaceService;
    private final SysUserDeptMapper sysUserDeptMapper;
    private final SysDeptRowMapper sysDeptRowMapper;
    private final PermissionWriteService writes;

    /** 档位高低（比较用）：manage > edit > download > read；未知档位按 0 处理（宁少勿错） */
    public static int rank(String role) {
        return switch (role == null ? "" : role) {
            case ROLE_MANAGE -> 4;
            case ROLE_EDIT -> 3;
            case ROLE_DOWNLOAD -> 2;
            case ROLE_READ -> 1;
            default -> 0;
        };
    }

    /**
     * 生效档位（纯函数核心；{@code row} 必须是共享空间的 active 行）。
     * 未登记的行（{@code row == null}）不走本方法——调用方按「可见、空间级权限」处理，
     * 与既有「目录层没有行不拦」的口径一致。
     *
     * @param row             文件行（共享空间）
     * @param userId          查看者账号 ID
     * @param deptId          查看者部门 ID（可空）
     * @param spacePermission 查看者对共享空间的权限（write/read/null）
     * @param userRoleRow     该查看者在本文件上的用户行角色（可空）
     * @param deptRoleRow     查看者部门在本文件上的部门行角色（可空）
     * @return manage/edit/download/read；null = 不可见
     */
    public static String ladder(EsFile row, Long userId, Long deptId, String spacePermission,
                                String userRoleRow, String deptRoleRow) {
        if (row == null || !EsSpace.TYPE_SHARED.equals(row.getSpaceType())
            || !EsFile.STATE_ACTIVE.equals(row.getState())
            || (!EsSpaceMember.PERM_READ.equals(spacePermission) && !EsSpaceMember.PERM_WRITE.equals(spacePermission) && !"manage".equals(spacePermission))) {
            return null;
        }
        if ("manage".equals(spacePermission)) return ROLE_MANAGE;
        // 1. 上传者恒 manage（存量补账行 uploadBy=0 不认，避免「全网上传者」）
        if (userId != null && row.getUploadBy() != null && row.getUploadBy() > 0
            && row.getUploadBy().equals(userId)) {
            return ROLE_MANAGE;
        }
        // 2. 显式成员行覆盖一切默认（user 行与 dept 行取高，与空间权限 widen 取宽同向）
        String explicit = higher(userRoleRow, deptRoleRow);
        if (userRoleRow != null || deptRoleRow != null) {
            return explicit;
        }
        boolean restricted = row.getVisibleDepts() != null && !row.getVisibleDepts().isBlank();
        if (restricted) {
            // 3. 受限文件：部门命中 → download（今天语义：可见即可下载）；无行未命中 → 不可见
            if (deptId != null && DriveFileService.deptListContains(row.getVisibleDepts(), deptId)) {
                return ROLE_DOWNLOAD;
            }
            return null;
        }
        // 4. 未限制文件按空间权限取默认——「未配角色 = 行为与今天完全一致」的兼容前提
        if (EsSpaceMember.PERM_WRITE.equals(spacePermission)) {
            return ROLE_MANAGE;
        }
        if (spacePermission != null) {
            return ROLE_DOWNLOAD;
        }
        return null;
    }

    /** 两档取高；同档取任一（null 与 null 还是 null） */
    private static String higher(String a, String b) {
        if (rank(a) == 0) a = null;
        if (rank(b) == 0) b = null;
        if (a == null) {
            return b;
        }
        if (b == null) {
            return a;
        }
        return rank(a) >= rank(b) ? a : b;
    }

    /** 查看者对某共享空间文件的生效档位；null = 不可见 */
    public String effective(EsFile row, Long userId) {
        if (row == null || userId == null) {
            return null;
        }
        Long deptId = spaceService.deptIdOf(userId);
        String access = row.getOwnerId() != null && row.getOwnerId() > 0
            ? spaceService.fileScopePermission(row.getOwnerId(), userId) : spaceService.sharedPermissionOf(userId);
        return ladder(row, userId, deptId, access,
            memberMapper.selectRole(row.getFileId(), EsFileMember.TYPE_USER, userId),
            deptId != null && deptId > 0
                ? memberMapper.selectRole(row.getFileId(), EsFileMember.TYPE_DEPT, deptId)
                : null);
    }

    /** 查看者能否看到某文件（列表过滤与下载授权共用的可见性判据） */
    public boolean visible(EsFile row, Long userId) {
        return effective(row, userId) != null;
    }

    /**
     * 共享列表过滤（唯一列举出口）：生效档位非空即可见。
     * 未登记的行按可见处理（与既有「未登记不拦」口径一致）。
     * 成员行按查看者各查一次（用户行 + 部门行），整批共用，不逐文件查库。
     */
    public List<DriveObject> filterSharedVisible(List<DriveObject> objects,
                                                 Map<String, EsFile> rowsByPath, Long userId) {
        return filterSharedVisible(objects, rowsByPath, userId, 0L);
    }

    public List<DriveObject> filterSharedVisible(List<DriveObject> objects,
                                                 Map<String, EsFile> rowsByPath, Long userId, Long owner) {
        Long deptId = spaceService.deptIdOf(userId);
        String spacePermission = owner != null && owner > 0
            ? spaceService.fileScopePermission(owner, userId) : spaceService.sharedPermissionOf(userId);
        if (!EsSpaceMember.PERM_READ.equals(spacePermission) && !EsSpaceMember.PERM_WRITE.equals(spacePermission) && !"manage".equals(spacePermission))
            return List.of();
        Set<Long> ids = new HashSet<>();
        for (DriveObject object : objects) {
            EsFile row = rowsByPath.get(object.path());
            if (row != null && row.getFileId() != null) ids.add(row.getFileId());
        }
        Map<Long, String> userRows = new HashMap<>();
        for (EsFileMember member : rowsForFiles(EsFileMember.TYPE_USER, userId, ids)) {
            userRows.put(member.getFileId(), member.getRole());
        }
        Map<Long, String> deptRows = new HashMap<>();
        if (deptId != null && deptId > 0) {
            for (EsFileMember member : rowsForFiles(EsFileMember.TYPE_DEPT, deptId, ids)) {
                deptRows.put(member.getFileId(), member.getRole());
            }
        }
        List<DriveObject> visible = new ArrayList<>(objects.size());
        for (DriveObject object : objects) {
            EsFile row = rowsByPath.get(object.path());
            String role = row == null
                ? (EsSpaceMember.PERM_WRITE.equals(spacePermission) || "manage".equals(spacePermission) ? ROLE_MANAGE : ROLE_DOWNLOAD)
                : ladder(row, userId, deptId, spacePermission,
                    userRows.get(row.getFileId()), deptRows.get(row.getFileId()));
            if (role != null) {
                visible.add(new DriveObject(object.path(), object.size(), object.lastModified(), role));
            }
        }
        return visible;
    }

    /** 候选身份分块，限定每条 SQL 的参数规模；不缓存跨请求权限。 */
    private List<EsFileMember> rowsForFiles(String type, Long subject, Set<Long> ids) {
        List<Long> all = new ArrayList<>(ids);
        List<EsFileMember> rows = new ArrayList<>();
        for (int start = 0; start < all.size(); start += 500) {
            rows.addAll(memberMapper.selectRowsForFiles(type, subject,
                all.subList(start, Math.min(start + 500, all.size()))));
        }
        return rows;
    }

    /** 回收条目只在授权投影中视为活动；同路径多次删除以稳定身份分别裁决。 */
    public List<EsFile> filterRecycledVisible(List<EsFile> rows, Long userId, Long owner) {
        Map<String, EsFile> projections = new HashMap<>();
        List<DriveObject> objects = new ArrayList<>();
        for (EsFile row : rows) {
            if (!EsFile.TYPE_SHARED.equals(row.getSpaceType()) || !Objects.equals(owner, row.getOwnerId())
                || !EsFile.STATE_RECYCLED.equals(row.getState())) continue;
            EsFile projection = new EsFile();
            projection.setFileId(row.getFileId()); projection.setSpaceType(row.getSpaceType());
            projection.setOwnerId(row.getOwnerId()); projection.setUploadBy(row.getUploadBy());
            projection.setVisibleDepts(row.getVisibleDepts()); projection.setState(EsFile.STATE_ACTIVE);
            String identity = row.getFileId().toString();
            projections.put(identity, projection);
            objects.add(new DriveObject(identity, 0L, null));
        }
        Set<String> visible = new HashSet<>();
        filterSharedVisible(objects, projections, userId, owner).forEach(object -> visible.add(object.path()));
        return rows.stream().filter(row -> visible.contains(row.getFileId().toString())).toList();
    }

    /**
     * 下载/预览签发授权：档位必须 ≥ download（read 档仅预览在线内容，拿不到文件本体）。
     *
     * @throws ServiceException read 档或不可见
     */
    public void assertDownloadable(EsFile row, Long userId) {
        String role = effective(row, userId);
        if (role == null) {
            throw new ServiceException("文件不存在或无权访问");
        }
        if (rank(role) < rank(ROLE_DOWNLOAD)) {
            throw new ServiceException("当前权限仅可在线预览，不能下载");
        }
    }

    /** 删除/授权门槛：manage 档（未登记行不拦，沿用空间级写权限口径） */
    public void assertManage(EsFile row, Long userId) {
        if (row == null) {
            return;
        }
        if (!ROLE_MANAGE.equals(effective(row, userId))) {
            throw new ServiceException("只有可管理权限的成员可以执行此操作");
        }
    }

    /** 回收操作按当前成员权限裁决；仅在授权投影中视为活动文件，不开放已删除正文的下载。 */
    public void assertRecycleManage(EsFile row, Long userId) {
        if (row == null || !EsFile.TYPE_SHARED.equals(row.getSpaceType()) || !EsFile.STATE_RECYCLED.equals(row.getState()))
            throw new ServiceException("回收站文件状态无效");
        EsFile projection = new EsFile();
        projection.setFileId(row.getFileId()); projection.setSpaceType(row.getSpaceType());
        projection.setOwnerId(row.getOwnerId()); projection.setUploadBy(row.getUploadBy());
        projection.setVisibleDepts(row.getVisibleDepts()); projection.setState(EsFile.STATE_ACTIVE);
        if (!ROLE_MANAGE.equals(effective(projection, userId)))
            throw new ServiceException("只有当前可管理权限的成员可以恢复或清理文件");
    }

    /** 改名/上传新版门槛：edit 起步 */
    public void assertEditable(EsFile row, Long userId) {
        if (row == null) {
            return;
        }
        if (rank(effective(row, userId)) < rank(ROLE_EDIT)) {
            throw new ServiceException("当前权限不能修改此文件，需要可编辑及以上权限");
        }
    }

    /** 改可见性门槛：上传者恒可（既有行为），其余按 manage 档 */
    public void assertVisibilityManageable(EsFile row, Long userId) {
        assertManage(row, userId);
    }

    // ── 成员角色管理（授权面） ──────────────────────────────────────

    /** 最小候选投影；所有标识固定为字符串，不依赖Jackson大数阈值。 */
    public record Candidate(String memberType, String memberId, String memberName, boolean grantable) { }

    /** 先校验文件manage，再按关键词有限搜索；超管也不绕过共享空间范围。 */
    public List<Candidate> candidatesOf(Long fileId, Long operatorId, String keyword, int limit) {
        EsFile scope = requireManageable(fileId, operatorId);
        Long owner = scope.getOwnerId();
        String query = keyword == null ? "" : keyword.trim();
        if (query.isEmpty() || query.length() > 64) {
            throw new ServiceException("搜索关键词需为1至64个字符");
        }
        int cap = Math.max(1, Math.min(limit, 50));
        List<Candidate> result = new ArrayList<>();
        List<SysUserDept> users = owner != null && owner > 0 ? sysUserDeptMapper.searchOrganizationCandidates(query, cap) : sysUserDeptMapper.searchSharedCandidates(query, cap);
        for (SysUserDept user : users) {
            EsFileMember subject = new EsFileMember(); subject.setMemberType("user"); subject.setMemberId(user.getUserId());
            if (grantable(subject, owner)) {
                result.add(new Candidate("user", user.getUserId().toString(), displayName(user), true));
            }
        }
        if (result.size() < cap) {
            List<SysDeptRow> depts = owner != null && owner > 0 ? sysDeptRowMapper.searchOrganizationCandidates(query, cap - result.size()) : sysDeptRowMapper.searchSharedCandidates(query, cap - result.size());
            for (SysDeptRow dept : depts) {
                EsFileMember subject = new EsFileMember(); subject.setMemberType("dept"); subject.setMemberId(dept.getDeptId());
                if (grantable(subject, owner)) result.add(new Candidate("dept", dept.getDeptId().toString(), dept.getDeptName(), true));
            }
        }
        return result.stream().limit(cap).toList();
    }

    /** 现有行仅补显示名，不让旧授权主体变成可枚举的候选范围。 */
    public List<MemberView> memberViewsOf(Long fileId, Long operatorId) {
        Long owner = requireManageable(fileId, operatorId).getOwnerId();
        return membersOf(fileId, operatorId).stream().map(row -> {
            String name = "#" + row.getMemberId();
            if (EsFileMember.TYPE_USER.equals(row.getMemberType())) {
                SysUserDept user = sysUserDeptMapper.selectById(row.getMemberId());
                if (user != null) name = displayName(user);
            } else {
                SysDeptRow dept = sysDeptRowMapper.selectById(row.getMemberId());
                if (dept != null) name = dept.getDeptName();
            }
            return new MemberView(row.getMemberType(), row.getMemberId().toString(), row.getRole(), name, grantable(row, owner));
        }).toList();
    }

    public record MemberView(String memberType, String memberId, String role, String memberName, boolean grantable) { }

    private boolean grantable(EsFileMember row, Long owner) {
        try { validateSubject(row, owner); return true; }
        catch (ServiceException e) { return false; }
    }

    private static String displayName(SysUserDept user) {
        return user.getNickName() == null || user.getNickName().isBlank() ? user.getUserName() : user.getNickName();
    }

    /** 某文件的成员角色行（manage 门） */
    public List<EsFileMember> membersOf(Long fileId, Long operatorId) {
        requireManageable(fileId, operatorId);
        return memberMapper.selectByFile(fileId);
    }

    /**
     * 整组替换成员角色行（manage 门）。
     * <p>
     * 护栏：不能修改操作者自己的用户行（对齐钉钉 52610018）——显式拿到 manage 档的
     * 成员若能给自己改行，等于可自我提权；上传者虽是隐式 manage 不受行影响，
     * 仍按同一规则拒绝，口径只有一条。操作者已有的用户行在整组替换中**原样保留**。
     *
     * @param fileId     文件 ID（共享空间 active 行）
     * @param members    新的成员行集合（整组替换）
     * @param operatorId 操作者
     */
    @Transactional(rollbackFor = Exception.class)
    public void replaceMembers(Long fileId, List<EsFileMember> members, Long operatorId) {
        if (members == null || members.stream().anyMatch(Objects::isNull))
            throw new ServiceException("成员列表非法；清空授权请明确提交空列表");
        List<Long> affected = new ArrayList<>();
        affected.add(operatorId);
        for (EsFileMember member : members)
            if (EsFileMember.TYPE_USER.equals(member.getMemberType())) affected.add(member.getMemberId());
        writes.begin(affected.toArray(Long[]::new));
        lockFile(fileId);
        Long spaceOwner = requireManageable(fileId, operatorId).getOwnerId();
        String keepOperatorRole = memberMapper.selectRole(fileId, EsFileMember.TYPE_USER, operatorId);
        List<EsFileMember> before = memberMapper.selectByFile(fileId);
        Map<String, String> existing = new HashMap<>();
        for (EsFileMember row : before) {
            existing.put(row.getMemberType() + ":" + row.getMemberId(), row.getRole());
        }
        Set<String> seen = new HashSet<>();
        List<EsFileMember> rows = new ArrayList<>();
        for (EsFileMember member : members) {
            validateRole(member.getRole());
            // 自改护栏先于主体存在性校验：护栏是授权语义，不该被「主体查不到」抢先后掩盖
            if (EsFileMember.TYPE_USER.equals(member.getMemberType())
                && Objects.equals(operatorId, member.getMemberId())) {
                throw new ServiceException("不能修改自己的角色");
            }
            // 已失效主体可原样保留或删除，不可借编辑角色重新授权。
            String oldRole = existing.get(member.getMemberType() + ":" + member.getMemberId());
            if (!Objects.equals(oldRole, member.getRole())) {
                validateSubject(member, spaceOwner);
            }
            member.setFileId(fileId);
            if (!seen.add(member.getMemberType() + ":" + member.getMemberId())) {
                throw new ServiceException("同一主体重复出现，请合并为一行");
            }
            rows.add(member);
        }
        memberMapper.deleteByFile(fileId);
        for (EsFileMember member : rows) {
            memberMapper.insertRow(member.getFileId(), member.getMemberType(),
                member.getMemberId(), member.getRole());
        }
        // 操作者既有行原样保留：整组替换不该把授权者自己刷掉
        if (keepOperatorRole != null) {
            memberMapper.insertRow(fileId, EsFileMember.TYPE_USER, operatorId, keepOperatorRole);
        }
        writes.audit("file.members.replace", fileId, before, memberMapper.selectByFile(fileId));
    }

    /** 删除单条成员行（manage 门 + 不能删自己的行） */
    @Transactional(rollbackFor = Exception.class)
    public void removeMember(Long fileId, String memberType, Long memberId, Long operatorId) {
        writes.begin(operatorId);
        lockFile(fileId);
        requireManageable(fileId, operatorId);
        if (EsFileMember.TYPE_USER.equals(memberType) && Objects.equals(operatorId, memberId)) {
            throw new ServiceException("不能修改自己的角色");
        }
        String before = memberMapper.selectRole(fileId, memberType, memberId);
        memberMapper.deleteRow(fileId, memberType, memberId);
        writes.audit("file.member.remove", fileId + ":" + memberType + ":" + memberId, before, null);
    }

    /** 可见部门也是授权状态，必须与成员替换、空间撤权共用同一事务写边界。 */
    @Transactional(rollbackFor = Exception.class)
    public String replaceVisibleDepts(Long fileId, Long operatorId, String visibleDepts) {
        writes.begin(operatorId);
        lockFile(fileId);
        EsFile row = requireManageable(fileId, operatorId);
        String before = row.getVisibleDepts();
        if (visibleDepts != null && !visibleDepts.isBlank()) {
            for (String id : visibleDepts.split(",")) {
                Long deptId;
                try { deptId = Long.valueOf(id); }
                catch (NumberFormatException e) { throw new ServiceException("部门标识非法"); }
                // 失效的既有条目允许保留或移除，但不能重新添加。
                if (deptId <= 0) throw new ServiceException("部门标识非法");
                if (before != null && DriveFileService.deptListContains(before, deptId)) continue;
                SysDeptRow dept = sysDeptRowMapper.selectById(deptId);
                if (dept == null || !"0".equals(dept.getStatus()) || !"0".equals(dept.getDelFlag()))
                    throw new ServiceException("部门不存在或已停用");
            }
        }
        row.setVisibleDepts(visibleDepts);
        fileMapper.updateById(row);
        writes.audit("file.visibility", fileId, before, visibleDepts);
        return visibleDepts;
    }

    private void lockFile(Long fileId) {
        if (fileId == null || fileMapper.lockForPermissionUpdate(fileId) == null)
            throw new ServiceException("文件不存在或已删除");
    }

    /** 文件删除（purge）时随行清理，防孤儿行 */
    public void purgeWithFile(Long fileId) {
        memberMapper.deleteByFile(fileId);
    }

    private EsFile requireManageable(Long fileId, Long operatorId) {
        EsFile row = fileId == null ? null : fileMapper.selectById(fileId);
        if (row == null || !EsFile.STATE_ACTIVE.equals(row.getState())) {
            throw new ServiceException("文件不存在或已删除");
        }
        if (!EsSpace.TYPE_SHARED.equals(row.getSpaceType())) {
            throw new ServiceException("个人空间文件不需要成员角色");
        }
        if (!ROLE_MANAGE.equals(effective(row, operatorId))) {
            throw new ServiceException("只有可管理权限的成员可以授权");
        }
        return row;
    }

    private static void validateRole(String role) {
        if (role == null || rank(role) == 0) {
            throw new ServiceException("未知的角色档位：" + role);
        }
    }

    /** 主体存在性校验：账号须存在且未删除，部门须存在 */
    private void validateSubject(EsFileMember member, Long owner) {
        if (member.getMemberId() == null || member.getMemberId() <= 0) {
            throw new ServiceException("成员标识非法");
        }
        if (EsFileMember.TYPE_USER.equals(member.getMemberType())) {
            SysUserDept user = sysUserDeptMapper.selectById(member.getMemberId());
            if (user == null || !"0".equals(user.getDelFlag()) || !"0".equals(user.getStatus())) {
                throw new ServiceException("账号不存在或已停用");
            }
            if (user.getDeptId() != null && user.getDeptId() > 0) {
                SysDeptRow dept = sysDeptRowMapper.selectById(user.getDeptId());
                if (dept == null || !"0".equals(dept.getDelFlag()) || !"0".equals(dept.getStatus())) {
                    throw new ServiceException("账号所属部门已停用");
                }
            }
            String access = owner != null && owner > 0 ? spaceService.fileScopePermission(owner, member.getMemberId()) : spaceService.sharedPermissionOf(member.getMemberId());
            if (access == null) {
                throw new ServiceException("只能授权同一共享空间的有效成员");
            }
        } else if (EsFileMember.TYPE_DEPT.equals(member.getMemberType())) {
            SysDeptRow dept = sysDeptRowMapper.selectById(member.getMemberId());
            if (dept == null || !"0".equals(dept.getDelFlag()) || !"0".equals(dept.getStatus())) {
                throw new ServiceException("部门不存在或已停用");
            }
            boolean shared = (owner != null && owner > 0 ? spaceService.listMembersForFileScope(owner) : spaceService.listSharedMembers()).stream().anyMatch(row ->
                EsSpaceMember.TYPE_DEPT.equals(row.getMemberType())
                    && Objects.equals(row.getUserId(), member.getMemberId())
                    && (EsSpaceMember.PERM_READ.equals(row.getPermission()) || EsSpaceMember.PERM_WRITE.equals(row.getPermission()) || "manage".equals(row.getPermission())));
            if (owner != null && owner > 0 && Objects.equals(spaceService.collaboration(owner).getDeptId(), member.getMemberId())) shared = true;
            if (!shared) {
                throw new ServiceException("只能授权同一共享空间的有效部门");
            }
        } else {
            throw new ServiceException("未知的主体类型：" + member.getMemberType());
        }
    }
}
