package org.dromara.easyshare.drive.service;

import lombok.RequiredArgsConstructor;
import org.dromara.common.core.constant.SystemConstants;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.*;
import org.dromara.easyshare.drive.mapper.EsPermissionAuditMapper;
import org.springframework.stereotype.Service;
import tools.jackson.databind.JsonNode;
import tools.jackson.databind.json.JsonMapper;
import java.util.List;
import java.util.Objects;
import java.util.Set;

/** 范围管理员只看范围内单账号事件，系统策略、角色整组、空间与文件事件由超管审计。 */
@Service
@RequiredArgsConstructor
public class PermissionAuditService {
    private static final Set<String> ACTIONS = Set.of("feature.save", "role.assign", "role.save", "role.delete",
        "baseline.save", "baseline.initialize", "space.grant", "space.revoke", "file.members.replace",
        "file.member.remove", "file.visibility", "space.create", "space.update", "member.department");
    private static final Set<String> ACCOUNT_ACTIONS = Set.of("feature.save", "role.assign", "baseline.initialize");
    private final EsPermissionAuditMapper mapper;
    private final PermissionRoleService roles;
    private final JsonMapper json;

    public PermissionAuditVo.Page page(PermissionAuditQuery query) {
        validate(query);
        Long actor = LoginHelper.getUserId();
        var range = roles.reviewRange(actor);
        boolean superAdmin = LoginHelper.isSuperAdmin(actor);
        if (query.getTargetUserId() != null) roles.requireReviewTarget(actor, query.getTargetUserId());
        if (!superAdmin && query.getActorId() != null && !Objects.equals(actor, query.getActorId()))
            throw new ServiceException("范围管理员只能按本人筛选操作者");
        if (!superAdmin && query.getAction() != null && !ACCOUNT_ACTIONS.contains(query.getAction()))
            throw new ServiceException("当前管理范围不能查询该类审计");
        if (!range.all() && range.deptIds().isEmpty()) throw new ServiceException("管理范围为空");
        var scope = new PermissionAuditScope(superAdmin, range.all(), range.deptIds(), SystemConstants.SUPER_ADMIN_USER_ID);
        List<PermissionAuditRow> rows = mapper.selectPage(query, scope, query.getLimit() + 1);
        boolean more = rows.size() > query.getLimit();
        var items = rows.stream().limit(query.getLimit()).map(row -> project(row, actor, superAdmin)).toList();
        return new PermissionAuditVo.Page(items, more ? items.getLast().auditId() : null, more);
    }

    /** 导出逐页只读；与列表共用权限和过滤，最多每次 100 条，不提供绕过范围的全量旁路。 */
    public String csv(PermissionAuditVo.Page page) {
        StringBuilder out = new StringBuilder("auditId,actorId,action,targetId,targetUserId,createTime,beforePermissions,afterPermissions\r\n");
        for (var row : page.items()) {
            String[] values = {row.auditId(), row.actorId(), row.action(), row.targetId(), row.targetUserId(),
                String.valueOf(row.createTime()), row.beforePermissions() == null ? null : json.writeValueAsString(row.beforePermissions()),
                row.afterPermissions() == null ? null : json.writeValueAsString(row.afterPermissions())};
            out.append(java.util.Arrays.stream(values).map(PermissionAuditService::cell)
                .collect(java.util.stream.Collectors.joining(","))).append("\r\n");
        }
        return out.toString();
    }

    private PermissionAuditVo project(PermissionAuditRow row, Long actor, boolean superAdmin) {
        String action = ACTIONS.contains(row.getAction()) ? row.getAction() : "other";
        String target = row.getTargetId();
        if (target == null || !target.matches("[0-9]+|(?:user|dept):[0-9]+|[0-9]+:(?:user|dept):[0-9]+")) target = null;
        boolean flags = "feature.save".equals(action) || "baseline.save".equals(action) || "baseline.initialize".equals(action);
        return new PermissionAuditVo(String.valueOf(row.getAuditId()),
            superAdmin || Objects.equals(actor, row.getActorId()) ? String.valueOf(row.getActorId()) : null,
            action, target, row.getSubjectUserId() == null ? null : String.valueOf(row.getSubjectUserId()), row.getCreateTime(),
            flags ? flags(row.getBeforeState()) : null, flags ? flags(row.getAfterState()) : null);
    }

    private PermissionAuditVo.Flags flags(String text) {
        if (text == null || text.length() > 32768) return null;
        try {
            JsonNode node = json.readTree(text);
            if (node == null || !node.isObject()) return null;
            if (node.has("permissions")) node = node.get("permissions");
            if (node == null || !node.isObject()) return null;
            Boolean k = flag(node, "knowledge"), m = flag(node, "meeting"), d = flag(node, "drive"),
                s = flag(node, "shared"), p = flag(node, "plugin");
            if (k == null && m == null && d == null && s == null && p == null) return null;
            return new PermissionAuditVo.Flags(k, m, d, s, p);
        } catch (tools.jackson.core.JacksonException e) {
            return null;
        }
    }

    private static Boolean flag(JsonNode node, String key) {
        JsonNode value = node.get(key);
        return value != null && value.isBoolean() ? value.booleanValue() : null;
    }

    private static String cell(String value) {
        if (value == null) return "";
        if (value.matches("^[=+@-].*")) value = "'" + value;
        return "\"" + value.replace("\"", "\"\"") + "\"";
    }

    private static void validate(PermissionAuditQuery query) {
        if (query == null || query.getLimit() < 1 || query.getLimit() > 100
            || (query.getBeforeId() != null && query.getBeforeId() <= 0)
            || (query.getActorId() != null && query.getActorId() <= 0)
            || (query.getTargetUserId() != null && query.getTargetUserId() <= 0)
            || (query.getAction() != null && !ACTIONS.contains(query.getAction()))
            || (query.getFromTime() != null && query.getToTime() != null && !query.getFromTime().isBefore(query.getToTime())))
            throw new ServiceException("审计筛选条件非法");
    }
}
