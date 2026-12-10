package org.dromara.easyshare.drive.service;

import com.baomidou.mybatisplus.core.toolkit.Wrappers;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.DriveKeys;
import org.dromara.easyshare.drive.DriveScope;
import org.dromara.easyshare.drive.domain.EsSpace;
import org.dromara.easyshare.drive.domain.EsSpaceMember;
import org.dromara.easyshare.drive.mapper.EsSpaceMapper;
import org.dromara.easyshare.drive.mapper.EsSpaceMemberMapper;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;

import java.util.List;
import java.util.Objects;
import org.dromara.common.satoken.utils.LoginHelper;

/**
 * 空间授权与配额。
 * <p>
 * 这里是「一个地方砍空间」的落点：共享空间与个人空间的容量都从这里设定。
 *
 * @author EasyShare
 */
@Service
@RequiredArgsConstructor
public class SpaceService {

    private final EsSpaceMapper spaceMapper;
    private final EsSpaceMemberMapper memberMapper;
    private final SpaceUsageService usageService;
    private final CapacityService capacityService;
    private final org.dromara.easyshare.drive.mapper.SysUserDeptMapper sysUserDeptMapper;
    private final org.dromara.easyshare.drive.mapper.SysDeptRowMapper sysDeptRowMapper;
    private final FeaturePermissionService featurePermission;
    private final PermissionSubjectService subjects;
    private final PermissionWriteService writes;

    /**
     * 取个人空间，未开通返回 null。
     *
     * @param userId 用户 ID
     * @return 空间，或 null
     */
    public EsSpace findPersonal(Long userId) {
        return spaceMapper.selectOne(Wrappers.<EsSpace>lambdaQuery()
            .eq(EsSpace::getSpaceType, EsSpace.TYPE_PERSONAL)
            .eq(EsSpace::getOwnerId, userId));
    }

    /**
     * 取共享空间。DDL 预置，正常不会缺失。
     *
     * @return 共享空间
     */
    public EsSpace findShared() {
        EsSpace shared = spaceMapper.selectById(EsSpace.SHARED_SPACE_ID);
        if (shared == null) {
            throw new ServiceException("共享空间未初始化，请执行 deploy/ruoyi-db/easyshare-space.sql");
        }
        return shared;
    }

    /**
     * 列举全部个人空间，供管理页按账号显示配额。
     *
     * @return 个人空间列表
     */
    public List<EsSpace> listPersonal() {
        return spaceMapper.selectList(Wrappers.<EsSpace>lambdaQuery()
            .eq(EsSpace::getSpaceType, EsSpace.TYPE_PERSONAL));
    }

    /**
     * 列举全部空间（含共享），供容量总览统计已承诺总量。
     *
     * @return 全部空间
     */
    public List<EsSpace> listAll() {
        return spaceMapper.selectList(Wrappers.<EsSpace>lambdaQuery());
    }

    /**
     * 设定某账号的个人空间容量。没有空间行则开通，有则改容量——管理页的「开通」与
     * 「改配额」是同一个动作，不需要两个接口。
     *
     * @param userId     账号 ID
     * @param quotaBytes 配额字节数：0 收回（待开空间）、-1 不限
     */
    @Transactional(rollbackFor = Exception.class)
    public void setPersonalQuota(Long userId, long quotaBytes) {
        if (userId == null || userId <= 0) {
            throw new ServiceException("账号标识非法");
        }
        validateQuota(quotaBytes);
        EsSpace existing = findPersonal(userId);
        if (existing == null) {
            EsSpace space = new EsSpace();
            space.setSpaceType(EsSpace.TYPE_PERSONAL);
            space.setOwnerId(userId);
            space.setSpaceName("个人空间");
            space.setQuotaBytes(quotaBytes);
            space.setStatus("0");
            spaceMapper.insert(space);
            return;
        }
        existing.setQuotaBytes(quotaBytes);
        spaceMapper.updateById(existing);
    }

    /**
     * 设定共享空间容量。
     *
     * @param quotaBytes 配额字节数
     */
    public void setSharedQuota(long quotaBytes) {
        validateQuota(quotaBytes);
        EsSpace shared = findShared();
        shared.setQuotaBytes(quotaBytes);
        spaceMapper.updateById(shared);
    }

    /**
     * 授予或撤销某账号对共享空间的权限。
     *
     * @param userId     账号 ID
     * @param permission read 只读、write 读写、null/空 撤销
     */
    @Transactional(rollbackFor = Exception.class)
    public void grantShared(Long userId, String permission) {
        grantSharedTo(EsSpaceMember.TYPE_USER, userId, permission);
    }

    /**
     * 授予或撤销某主体（账号/部门）对共享空间的权限（部门级权限片 1，2026-09-06）。
     *
     * @param memberType user=账号、dept=部门
     * @param memberId   主体 ID（账号 ID 或部门 ID）
     * @param permission read 只读、write 读写、null/空 撤销
     */
    @Transactional(rollbackFor = Exception.class)
    public void grantSharedTo(String memberType, Long memberId, String permission) {
        writes.begin(EsSpaceMember.TYPE_USER.equals(memberType) ? memberId : null);
        writes.requireSuperAdmin();
        if (!EsSpaceMember.TYPE_USER.equals(memberType) && !EsSpaceMember.TYPE_DEPT.equals(memberType)) {
            throw new ServiceException("授权主体类型非法");
        }
        if (memberId == null || memberId <= 0) {
            throw new ServiceException("授权主体标识非法");
        }
        EsSpaceMember existing = memberMapper.selectOne(Wrappers.<EsSpaceMember>lambdaQuery()
            .eq(EsSpaceMember::getSpaceId, EsSpace.SHARED_SPACE_ID)
            .eq(EsSpaceMember::getMemberType, memberType)
            .eq(EsSpaceMember::getUserId, memberId));
        String before = existing == null ? null : existing.getPermission();
        if (permission == null || permission.isBlank()) {
            if (existing != null) {
                memberMapper.deleteById(existing.getId());
            }
            writes.audit("space.revoke", memberType + ":" + memberId, before, null);
            return;
        }
        if (!EsSpaceMember.PERM_READ.equals(permission) && !EsSpaceMember.PERM_WRITE.equals(permission)) {
            throw new ServiceException("权限取值只能是 read 或 write");
        }
        if (EsSpaceMember.TYPE_USER.equals(memberType)) subjects.requireActiveUser(memberId);
        else if (!subjects.activeDept(memberId)) throw new ServiceException("部门不存在或已停用");
        if (existing == null) {
            EsSpaceMember member = new EsSpaceMember();
            member.setSpaceId(EsSpace.SHARED_SPACE_ID);
            member.setMemberType(memberType);
            member.setUserId(memberId);
            member.setPermission(permission);
            memberMapper.insert(member);
        } else {
            existing.setPermission(permission);
            memberMapper.updateById(existing);
        }
        writes.audit("space.grant", memberType + ":" + memberId, before, permission);
    }

    /**
     * 部门下拉数据源：启用中且未删除的部门。
     */
    public List<org.dromara.easyshare.drive.domain.SysDeptRow> listDepts() {
        return sysDeptRowMapper.selectList(Wrappers.<org.dromara.easyshare.drive.domain.SysDeptRow>lambdaQuery()
            .eq(org.dromara.easyshare.drive.domain.SysDeptRow::getStatus, "0")
            .eq(org.dromara.easyshare.drive.domain.SysDeptRow::getDelFlag, "0")
            .orderByAsc(org.dromara.easyshare.drive.domain.SysDeptRow::getDeptId));
    }

    /**
     * 用户所属部门 ID；无部门（超管/独立账号）返回 null。
     */
    public Long deptIdOf(Long userId) {
        org.dromara.easyshare.drive.domain.SysUserDept user = subjects.activeUser(userId);
        return user == null ? null : user.getDeptId();
    }

    /** 目录页读取与权限写入共用实时账号有效性判据。 */
    public void requireReadableAccount(Long userId) {
        subjects.requireActiveUser(userId);
    }

    /**
     * 列举共享空间的成员授权。
     *
     * @return 成员列表
     */
    public List<EsSpaceMember> listSharedMembers() {
        return memberMapper.selectList(Wrappers.<EsSpaceMember>lambdaQuery()
            .eq(EsSpaceMember::getSpaceId, EsSpace.SHARED_SPACE_ID));
    }

    /**
     * 取某账号对共享空间的**生效权限**：显式个人行与所属部门行取宽（write > read）。
     * 显式个人授权不会被部门只读压窄——收窄要么删个人行、要么删部门行，规则可预期。
     * <p>
     * 功能开关是前置条件：drive 或 shared 关掉时，这里直接返回 null，
     * 共享空间便从空间列表、读取入口、写入入口同时消失——一处收口，不漏出口。
     *
     * @param userId 账号 ID
     * @return read / write / null（未授权或功能未开通）
     */
    public String sharedPermissionOf(Long userId) {
        if (subjects.activeUser(userId) == null || !featurePermission.sharedFeatureEnabled(userId)) {
            return null;
        }
        EsSpace shared = findShared();
        if (!"0".equals(shared.getStatus())) return null;
        String effective = memberPermissionOf(EsSpaceMember.TYPE_USER, userId);
        Long deptId = deptIdOf(userId);
        if (deptId != null && deptId > 0) {
            effective = widen(effective, memberPermissionOf(EsSpaceMember.TYPE_DEPT, deptId));
        }
        return effective;
    }

    private String memberPermissionOf(String memberType, Long memberId) {
        return memberPermissionOf(EsSpace.SHARED_SPACE_ID, memberType, memberId);
    }

    private String memberPermissionOf(Long spaceId, String memberType, Long memberId) {
        EsSpaceMember member = memberMapper.selectOne(Wrappers.<EsSpaceMember>lambdaQuery()
            .eq(EsSpaceMember::getSpaceId, spaceId)
            .eq(EsSpaceMember::getMemberType, memberType)
            .eq(EsSpaceMember::getUserId, memberId));
        if (member == null) return null;
        String permission = member.getPermission();
        return EsSpaceMember.PERM_READ.equals(permission) || EsSpaceMember.PERM_WRITE.equals(permission) || "manage".equals(permission)
            ? permission : null;
    }

    private static String widen(String current, String candidate) {
        if (candidate == null) {
            return current;
        }
        if (current == null) {
            return candidate;
        }
        if ("manage".equals(current) || "manage".equals(candidate)) return "manage";
        return EsSpaceMember.PERM_WRITE.equals(current) || EsSpaceMember.PERM_WRITE.equals(candidate)
            ? EsSpaceMember.PERM_WRITE
            : EsSpaceMember.PERM_READ;
    }

    /**
     * 校验个人空间可否再写入 size 字节，通过则返回该空间的对象键前缀。
     * <p>
     * 这是配额唯一能强制的时机：签名一旦签出，字节直传 RustFS 不经控制面。
     *
     * @param userId 登录用户 ID
     * @param size   本次要写入的字节数
     * @return 空间前缀
     */
    public String checkPersonalWritable(Long userId, long size) {
        EsSpace space = findPersonal(userId);
        if (space == null || space.getQuotaBytes() == null
            || space.getQuotaBytes() == EsSpace.QUOTA_UNSET) {
            throw new ServiceException("尚未分配个人空间，请联系管理员开通");
        }
        if (!"0".equals(space.getStatus())) {
            throw new ServiceException("个人空间已停用");
        }
        String prefix = DriveKeys.userPrefix(userId);
        assertFits(prefix, space.getQuotaBytes(), size);
        return prefix;
    }

    /** 已签发会话的实时写权限检查，不把正在上传的字节再次计入新增额度。 */
    public void requireUploadPermission(Long userId, boolean shared) {
        if (!featurePermission.enabled(userId, FeaturePermissionService.DRIVE))
            throw new ServiceException("你的账号未开通网盘功能");
        EsSpace space = shared ? findShared() : findPersonal(userId);
        if (space == null || !"0".equals(space.getStatus()) || space.getQuotaBytes() == null
            || space.getQuotaBytes() == EsSpace.QUOTA_UNSET)
            throw new ServiceException("空间未开通或已停用");
        if (shared && !EsSpaceMember.PERM_WRITE.equals(sharedPermissionOf(userId)))
            throw new ServiceException("没有共享空间的写入权限");
    }

    /**
     * 校验共享空间可否再写入 size 字节，通过则返回共享前缀。
     *
     * @param userId 登录用户 ID
     * @param size   本次要写入的字节数
     * @return 共享前缀
     */
    public String checkSharedWritable(Long userId, long size) {
        if (!featurePermission.sharedFeatureEnabled(userId)) {
            throw new ServiceException("你的账号未开通共享空间功能，请联系管理员");
        }
        EsSpace shared = findShared();
        if (shared.getQuotaBytes() == null || shared.getQuotaBytes() == EsSpace.QUOTA_UNSET) {
            throw new ServiceException("共享空间尚未分配容量");
        }
        if (!EsSpaceMember.PERM_WRITE.equals(sharedPermissionOf(userId))) {
            throw new ServiceException("没有共享空间的写入权限");
        }
        String prefix = DriveKeys.sharedPrefix();
        assertFits(prefix, shared.getQuotaBytes(), size);
        return prefix;
    }

    /**
     * 校验某账号可否读共享空间，通过则返回共享前缀。
     *
     * @param userId 登录用户 ID
     * @return 共享前缀
     */
    public String checkSharedReadable(Long userId) {
        if (!featurePermission.sharedFeatureEnabled(userId)) {
            throw new ServiceException("你的账号未开通共享空间功能，请联系管理员");
        }
        if (sharedPermissionOf(userId) == null) {
            throw new ServiceException("没有共享空间的访问权限");
        }
        return DriveKeys.sharedPrefix();
    }

    /** 只解析已登记的新协同空间，未知 ID 绝不回落到个人文件。 */
    public EsSpace collaboration(Long spaceId) {
        EsSpace space = spaceMapper.selectById(spaceId);
        if (space == null || !(EsSpace.TYPE_DEPARTMENT.equals(space.getSpaceType()) || EsSpace.TYPE_TEAM.equals(space.getSpaceType())))
            throw new ServiceException("协同空间不存在");
        return space;
    }

    public List<EsSpace> listCollaboration() {
        return spaceMapper.selectList(Wrappers.<EsSpace>lambdaQuery()
            .in(EsSpace::getSpaceType, EsSpace.TYPE_DEPARTMENT, EsSpace.TYPE_TEAM)
            .orderByAsc(EsSpace::getSpaceType, EsSpace::getSpaceName));
    }

    public String collaborationPermission(EsSpace space, Long userId) {
        if (space == null || !"0".equals(space.getStatus()) || subjects.activeUser(userId) == null
            || !featurePermission.sharedFeatureEnabled(userId)) return null;
        if (space.getDeptId() != null && !subjects.activeDept(space.getDeptId())) return null;
        if (LoginHelper.isSuperAdmin(userId) || Objects.equals(space.getOwnerId(), userId)) return "manage";
        String permission = memberPermissionOf(space.getSpaceId(), "user", userId);
        Long deptId = deptIdOf(userId);
        if (deptId != null && deptId > 0) {
            permission = widen(permission, memberPermissionOf(space.getSpaceId(), "dept", deptId));
            if (EsSpace.TYPE_DEPARTMENT.equals(space.getSpaceType()) && deptId.equals(space.getDeptId()))
                permission = widen(permission, EsSpaceMember.PERM_WRITE);
        }
        return permission;
    }

    public String fileScopePermission(Long owner, Long userId) {
        return owner == null || owner == 0 ? sharedPermissionOf(userId) : collaborationPermission(collaboration(owner), userId);
    }

    public List<EsSpaceMember> listMembersForFileScope(Long owner) {
        return memberMapper.selectList(Wrappers.<EsSpaceMember>lambdaQuery().eq(EsSpaceMember::getSpaceId, owner));
    }

    public String checkReadableSelector(Long userId, String selector) {
        String selected = DriveScope.selector(selector);
        if ("personal".equals(selected)) return DriveKeys.userPrefix(userId);
        if ("shared".equals(selected)) return checkSharedReadable(userId);
        EsSpace space = collaboration(Long.parseLong(selected));
        if (collaborationPermission(space, userId) == null) throw new ServiceException("没有该协同空间的访问权限");
        return DriveScope.prefix("shared", space.getSpaceId());
    }

    public String checkWritableSelector(Long userId, String selector, long size) {
        String selected = DriveScope.selector(selector);
        if ("personal".equals(selected)) return checkPersonalWritable(userId, size);
        if ("shared".equals(selected)) return checkSharedWritable(userId, size);
        EsSpace space = collaboration(Long.parseLong(selected));
        String permission = collaborationPermission(space, userId);
        if (!("manage".equals(permission) || EsSpaceMember.PERM_WRITE.equals(permission)))
            throw new ServiceException("没有该协同空间的维护权限");
        if (space.getQuotaBytes() == null || space.getQuotaBytes() == EsSpace.QUOTA_UNSET)
            throw new ServiceException("空间尚未分配容量，请联系管理员");
        String prefix = DriveScope.prefix("shared", space.getSpaceId());
        assertFits(prefix, space.getQuotaBytes(), size);
        return prefix;
    }

    public void requireFileScopeUpload(Long userId, String fileType, Long owner) {
        if ("personal".equals(fileType)) {
            if (!Objects.equals(userId, owner)) throw new ServiceException("个人空间归属无效");
            requireUploadPermission(userId, false);
        } else if (owner != null && owner == 0) requireUploadPermission(userId, true);
        else checkWritableSelector(userId, DriveScope.selectorOf(fileType, owner), 0);
    }

    public String checkWritableFileScope(Long userId, String fileType, Long owner, long size) {
        if ("personal".equals(fileType) && !Objects.equals(userId, owner)) throw new ServiceException("个人空间归属无效");
        return checkWritableSelector(userId, DriveScope.selectorOf(fileType, owner), size);
    }

    public String checkReadableFileScope(Long userId, String fileType, Long owner) {
        if ("personal".equals(fileType) && !Objects.equals(userId, owner)) throw new ServiceException("个人空间归属无效");
        return checkReadableSelector(userId, DriveScope.selectorOf(fileType, owner));
    }

    public static String prefixOf(EsSpace space) {
        return DriveScope.prefix(EsSpace.TYPE_PERSONAL.equals(space.getSpaceType()) ? "personal" : "shared",
            EsSpace.TYPE_PERSONAL.equals(space.getSpaceType()) ? space.getOwnerId()
                : EsSpace.TYPE_SHARED.equals(space.getSpaceType()) ? 0L : space.getSpaceId());
    }

    private EsSpace requireCollaborationManage(Long spaceId, Long actor) {
        subjects.requireActiveUser(actor);
        EsSpace space = collaboration(spaceId);
        if (!LoginHelper.isSuperAdmin(actor) && !"manage".equals(collaborationPermission(space, actor)))
            throw new ServiceException("只有空间管理员可以管理成员");
        return space;
    }

    @Transactional(rollbackFor = Exception.class)
    public EsSpace createCollaboration(String type, String name, String description, Long deptId, Long ownerId, long quota) {
        writes.begin(ownerId); writes.requireSuperAdmin();
        validateQuota(quota);
        if (quota == 0) throw new ServiceException("请为协同空间分配容量");
        if (!EsSpace.TYPE_DEPARTMENT.equals(type) && !EsSpace.TYPE_TEAM.equals(type)) throw new ServiceException("空间类型无效");
        String title = name == null ? "" : name.trim();
        if (title.isBlank() || title.length() > 64) throw new ServiceException("空间名称需为1至64个字符");
        String detail = description == null ? "" : description.trim();
        if (detail.length() > 300) throw new ServiceException("用途说明不能超过300个字符");
        Long owner = ownerId == null ? LoginHelper.getUserId() : ownerId;
        subjects.requireActiveUser(owner);
        if (!featurePermission.sharedFeatureEnabled(owner)) throw new ServiceException("空间负责人尚未开通协同网盘");
        if (EsSpace.TYPE_DEPARTMENT.equals(type)) {
            if (!subjects.activeDept(deptId)) throw new ServiceException("请选择有效部门");
            if (spaceMapper.selectCount(Wrappers.<EsSpace>lambdaQuery().eq(EsSpace::getSpaceType, type).eq(EsSpace::getDeptId, deptId)) > 0)
                throw new ServiceException("该部门已有文档空间");
        } else deptId = null;
        EsSpace space = new EsSpace();
        space.setSpaceType(type); space.setSpaceName(title); space.setDescription(detail);
        space.setDeptId(deptId); space.setOwnerId(owner); space.setQuotaBytes(quota);
        space.setStatus("0"); space.setSpaceVersion(0L);
        spaceMapper.insert(space);
        writes.audit("space.create", space.getSpaceId(), null, space);
        return space;
    }

    public List<EsSpaceMember> collaborationMembers(Long spaceId, Long actor) {
        requireCollaborationManage(spaceId, actor);
        return memberMapper.selectList(Wrappers.<EsSpaceMember>lambdaQuery().eq(EsSpaceMember::getSpaceId, spaceId));
    }

    public EsSpace manageableCollaboration(Long spaceId, Long actor) { return requireCollaborationManage(spaceId, actor); }

    @Transactional(rollbackFor = Exception.class)
    public void grantCollaboration(Long spaceId, Long actor, String type, Long memberId, String permission) {
        writes.begin(actor, "user".equals(type) ? memberId : null);
        EsSpace space = requireCollaborationManage(spaceId, actor);
        if (!("user".equals(type) || "dept".equals(type)) || memberId == null || memberId <= 0) throw new ServiceException("成员标识无效");
        if ("user".equals(type) && Objects.equals(memberId, space.getOwnerId())
            || "dept".equals(type) && Objects.equals(memberId, space.getDeptId())) throw new ServiceException("空间负责人和所属部门自动加入，无需修改");
        if ("user".equals(type) && Objects.equals(memberId, actor)) throw new ServiceException("不能修改自己的空间角色");
        String role = permission == null ? "" : permission;
        if (!role.isEmpty() && !List.of("read", "write", "manage").contains(role)) throw new ServiceException("成员权限无效");
        EsSpaceMember old = memberMapper.selectOne(Wrappers.<EsSpaceMember>lambdaQuery()
            .eq(EsSpaceMember::getSpaceId, spaceId).eq(EsSpaceMember::getMemberType, type).eq(EsSpaceMember::getUserId, memberId));
        String before = old == null ? null : old.getPermission();
        if (!role.isEmpty()) {
            if ("user".equals(type)) {
                subjects.requireActiveUser(memberId);
                if (!featurePermission.sharedFeatureEnabled(memberId)) throw new ServiceException("该成员尚未开通协同网盘");
            } else if (!subjects.activeDept(memberId)) throw new ServiceException("部门已失效");
            if (old == null) {
                EsSpaceMember member = new EsSpaceMember(); member.setSpaceId(spaceId); member.setMemberType(type);
                member.setUserId(memberId); member.setPermission(role); memberMapper.insert(member);
            } else { old.setPermission(role); memberMapper.updateById(old); }
        } else if (old != null) memberMapper.deleteById(old.getId());
        writes.audit(role.isEmpty() ? "space.revoke" : "space.grant", spaceId + ":" + type + ":" + memberId,
            before, role.isEmpty() ? null : role);
    }

    @Transactional(rollbackFor = Exception.class)
    public void updateCollaboration(Long spaceId, Long actor, String name, String description, Long quota, String status) {
        writes.begin(actor);
        EsSpace space = requireCollaborationManage(spaceId, actor);
        java.util.Map<String, Object> before = new java.util.LinkedHashMap<>();
        before.put("spaceName", space.getSpaceName()); before.put("description", space.getDescription());
        before.put("quotaBytes", space.getQuotaBytes()); before.put("status", space.getStatus());
        String title = name == null ? "" : name.trim();
        String detail = description == null ? "" : description.trim();
        if (title.isBlank() || title.length() > 64 || detail.length() > 300) throw new ServiceException("空间名称或用途说明无效");
        if (quota != null || status != null) {
            writes.requireSuperAdmin();
            if (quota != null) { validateQuota(quota); space.setQuotaBytes(quota); }
            if (status != null) {
                if (!List.of("0", "1").contains(status)) throw new ServiceException("空间状态无效");
                space.setStatus(status);
            }
        }
        space.setSpaceName(title); space.setDescription(detail); spaceMapper.updateById(space);
        writes.audit("space.update", spaceId, before, space);
    }

    /**
     * 配额判定：已用 + 本次 <= 上限。
     */
    private void assertFits(String prefix, long quota, long size) {
        if (size < 0) {
            throw new ServiceException("文件大小非法");
        }
        // 池上限先判：磁盘真满时，用户删自己的文件也没用，得让他知道该找管理员
        assertPoolFits(size);
        if (quota == EsSpace.QUOTA_UNLIMITED) {
            return;
        }
        long used = usageService.usedBytes(prefix);
        if (used + size > quota) {
            throw new ServiceException(String.format(
                "你的空间已满：已用 %s，配额 %s，本次需 %s。请清理文件或联系管理员扩容",
                readable(used), readable(quota), readable(size)));
        }
    }

    /**
     * 池上限判定：全部空间的实际用量之和不得超过物理可用容量（扣除预留水位）。
     * <p>
     * 与逐空间配额是两件事，错误信息必须分得清——这是本判定的主要价值：
     * 「你的空间满了」用户自己删文件即可，「服务器存储不足」删自己的文件没有用。
     * 两者混成一句会让用户白忙。
     */
    private void assertPoolFits(long size) {
        long pool = capacityService.poolBytes();
        if (pool < 0) {
            // 未配置容量探测，或探测失败：不判池上限，行为与引入前一致
            return;
        }
        long totalUsed = usageService.usedBytesGrouped().values().stream()
            .mapToLong(Long::longValue).sum();
        if (totalUsed + size > pool) {
            throw new ServiceException(String.format(
                "服务器存储不足：已用 %s，可用 %s，本次需 %s。请联系管理员",
                readable(totalUsed), readable(pool), readable(size)));
        }
    }

    private static void validateQuota(long quotaBytes) {
        if (quotaBytes < EsSpace.QUOTA_UNLIMITED) {
            throw new ServiceException("配额取值非法");
        }
    }

    private static String readable(long bytes) {
        if (bytes < 1024) {
            return bytes + " B";
        }
        String[] units = {"KB", "MB", "GB", "TB"};
        double value = bytes / 1024.0;
        int unit = 0;
        while (value >= 1024 && unit < units.length - 1) {
            value /= 1024;
            unit++;
        }
        return String.format("%.2f %s", value, units[unit]);
    }
}
