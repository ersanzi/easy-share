package org.dromara.easyshare.drive;

import cn.dev33.satoken.annotation.SaCheckLogin;
import cn.dev33.satoken.annotation.SaCheckRole;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.domain.R;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.AdminUserDirectoryRow;
import org.dromara.easyshare.drive.mapper.AdminUserDirectoryMapper;
import org.dromara.easyshare.drive.service.PermissionWriteService;
import org.dromara.easyshare.drive.service.PermissionSubjectService;
import org.springframework.transaction.annotation.Isolation;
import org.springframework.transaction.annotation.Transactional;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PutMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;

import java.util.List;

/** 管理成员目录：姓名和账号一起查找，分页响应只返回管理界面需要的字段。 */
@SaCheckLogin
@SaCheckRole("superadmin")
@RestController
@RequiredArgsConstructor
@RequestMapping("/easyshare/admin/users")
public class AdminUserDirectoryController {
    private final AdminUserDirectoryMapper directory;
    private final PermissionWriteService writes;
    private final PermissionSubjectService subjects;

    @GetMapping
    @Transactional(readOnly = true, isolation = Isolation.REPEATABLE_READ)
    public R<UserPage> query(@RequestParam(defaultValue = "1") int pageNum,
                             @RequestParam(defaultValue = "30") int pageSize,
                             @RequestParam(defaultValue = "") String keyword,
                             @RequestParam(defaultValue = "") String status) {
        String term = keyword == null ? "" : keyword.trim();
        String state = status == null ? "" : status.trim();
        if (pageNum < 1 || pageNum > 100000 || pageSize < 1 || pageSize > 100
            || term.codePointCount(0, term.length()) > 100
            || !List.of("", "0", "1").contains(state)) {
            throw new ServiceException("成员查询条件无效");
        }
        Long actorId = LoginHelper.getUserId();
        long count = directory.count(actorId, term, state);
        var rows = directory.list(actorId, term, state, pageSize, (long) (pageNum - 1) * pageSize);
        return R.ok(new UserPage(count, rows));
    }

    public record UserPage(long total, List<AdminUserDirectoryRow> rows) { }

    /** 部门归属与协同空间授权共用写锁，变更后下一次文件请求即按新部门裁决。 */
    @PutMapping("/{userId}/department")
    @Transactional(rollbackFor = Exception.class)
    public R<Void> setDepartment(@PathVariable String userId, @RequestBody DepartmentBo body) {
        Long target = positiveId(userId);
        if (LoginHelper.isSuperAdmin(target)) throw new ServiceException("超级管理员的部门归属不能在此修改");
        if (body == null) throw new ServiceException("缺少部门设置");
        Long dept = body.deptId() == null || body.deptId().isBlank() ? null : positiveId(body.deptId());
        writes.begin(target); writes.requireSuperAdmin();
        if (dept != null && !subjects.activeDept(dept)) throw new ServiceException("请选择有效的部门");
        String before = directory.departmentOf(target);
        if (before == null) throw new ServiceException("成员不存在或已删除");
        if (directory.setDepartment(target, dept, LoginHelper.getUserId()) != 1) throw new ServiceException("成员部门未更新，请重试");
        writes.audit("member.department", target, before, dept == null ? "" : dept.toString());
        return R.ok();
    }

    private static Long positiveId(String value) {
        try { if (value == null || !value.matches("[1-9][0-9]{0,18}")) throw new NumberFormatException(); return Long.valueOf(value); }
        catch (NumberFormatException e) { throw new ServiceException("成员或部门标识无效"); }
    }
    public record DepartmentBo(String deptId) { }
}
