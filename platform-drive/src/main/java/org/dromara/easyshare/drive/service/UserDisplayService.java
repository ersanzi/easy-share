package org.dromara.easyshare.drive.service;

import lombok.RequiredArgsConstructor;
import org.dromara.easyshare.drive.domain.SysDeptRow;
import org.dromara.easyshare.drive.domain.SysUserDept;
import org.dromara.easyshare.drive.mapper.SysDeptRowMapper;
import org.dromara.easyshare.drive.mapper.SysUserDeptMapper;
import org.springframework.stereotype.Service;

import java.util.Collection;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.stream.Collectors;

/**
 * 账号与部门展示名的批量解析服务。
 * <p>
 * 统一「优先 nickName、为空回退 userName」的展示口径，并全部走批量 {@code selectByIds}，
 * 避免控制器直接注入 Mapper 或在列表循环中触发 N+1 查询。
 */
@Service
@RequiredArgsConstructor
public class UserDisplayService {

    private final SysUserDeptMapper userDeptMapper;
    private final SysDeptRowMapper deptRowMapper;

    /** 批量解析账号展示名（userId → nickName / userName；缺失或空白项不入表）。 */
    public Map<Long, String> userNamesById(Collection<Long> rawIds) {
        if (rawIds == null || rawIds.isEmpty()) {
            return Map.of();
        }
        Set<Long> ids = rawIds.stream()
            .filter(id -> id != null && id > 0)
            .collect(Collectors.toSet());
        if (ids.isEmpty()) {
            return Map.of();
        }
        List<SysUserDept> rows = userDeptMapper.selectByIds(ids);
        if (rows == null || rows.isEmpty()) {
            return Map.of();
        }
        Map<Long, String> names = new HashMap<>();
        for (SysUserDept user : rows) {
            if (user == null || user.getUserId() == null) {
                continue;
            }
            String name = displayNameOf(user);
            if (name != null && !name.isBlank()) {
                names.put(user.getUserId(), name);
            }
        }
        return names;
    }

    /** 批量解析部门名称（deptId → deptName；缺失或空白项不入表）。 */
    public Map<Long, String> deptNamesById(Collection<Long> rawIds) {
        if (rawIds == null || rawIds.isEmpty()) {
            return Map.of();
        }
        Set<Long> ids = rawIds.stream()
            .filter(id -> id != null && id > 0)
            .collect(Collectors.toSet());
        if (ids.isEmpty()) {
            return Map.of();
        }
        List<SysDeptRow> rows = deptRowMapper.selectByIds(ids);
        if (rows == null || rows.isEmpty()) {
            return Map.of();
        }
        Map<Long, String> names = new HashMap<>();
        for (SysDeptRow dept : rows) {
            if (dept != null && dept.getDeptId() != null && dept.getDeptName() != null) {
                names.put(dept.getDeptId(), dept.getDeptName());
            }
        }
        return names;
    }

    public static String displayNameOf(SysUserDept user) {
        if (user == null) {
            return "";
        }
        return user.getNickName() != null && !user.getNickName().isBlank()
            ? user.getNickName()
            : user.getUserName();
    }
}
