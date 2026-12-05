-- 权限日常治理：先完成 permission-hardening，再停旧写实例、执行本迁移、启动新 Java。
-- PostgreSQL；与权限写同一互斥行，任一错误回滚。重跑不为迁移后创建的账号补旧默认。
BEGIN;
SELECT guard_id FROM es_permission_write_guard WHERE guard_id = 1 FOR UPDATE;

ALTER TABLE es_user_permission ADD COLUMN IF NOT EXISTS permission_source VARCHAR(32) NOT NULL DEFAULT 'explicit';
ALTER TABLE es_user_permission ADD COLUMN IF NOT EXISTS baseline_revision BIGINT;
ALTER TABLE es_permission_audit ADD COLUMN IF NOT EXISTS subject_user_id BIGINT;
ALTER TABLE es_permission_audit ADD COLUMN IF NOT EXISTS subject_dept_id BIGINT;
CREATE INDEX IF NOT EXISTS idx_es_permission_audit_subject_page
    ON es_permission_audit(subject_dept_id, subject_user_id, audit_id DESC);
CREATE INDEX IF NOT EXISTS idx_es_permission_audit_time_page
    ON es_permission_audit(create_time, audit_id DESC);

CREATE TABLE IF NOT EXISTS es_permission_baseline (
    policy_id SMALLINT PRIMARY KEY CHECK (policy_id = 1),
    revision BIGINT NOT NULL CHECK (revision > 0),
    knowledge BOOLEAN NOT NULL DEFAULT FALSE,
    meeting BOOLEAN NOT NULL DEFAULT FALSE,
    drive BOOLEAN NOT NULL DEFAULT FALSE,
    shared BOOLEAN NOT NULL DEFAULT FALSE,
    plugin BOOLEAN NOT NULL DEFAULT FALSE,
    update_time TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CHECK (NOT shared OR drive)
);

-- CTE 的 RETURNING 只在首次创建策略时有一行。保留既有显式授权，不更改角色绑定。
WITH first_install AS (
    INSERT INTO es_permission_baseline(policy_id, revision) VALUES (1, 1)
    ON CONFLICT (policy_id) DO NOTHING RETURNING policy_id
)
INSERT INTO es_user_permission(user_id, knowledge, meeting, drive, shared, plugin,
    permission_source, create_time, update_time)
SELECT u.user_id, TRUE, TRUE, TRUE, TRUE, TRUE, 'legacy_default', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
FROM sys_user u CROSS JOIN first_install
WHERE u.del_flag = '0'
ON CONFLICT (user_id) DO NOTHING;

-- 新增的空权限行也采用安全默认；已有行完全不更新。
ALTER TABLE es_user_permission ALTER COLUMN knowledge SET DEFAULT FALSE;
ALTER TABLE es_user_permission ALTER COLUMN meeting SET DEFAULT FALSE;
ALTER TABLE es_user_permission ALTER COLUMN drive SET DEFAULT FALSE;
ALTER TABLE es_user_permission ALTER COLUMN shared SET DEFAULT FALSE;
ALTER TABLE es_user_permission ALTER COLUMN plugin SET DEFAULT FALSE;
COMMENT ON TABLE es_permission_baseline IS '新账号初始功能基线；首次权限解析固定快照，不授予管理范围';
COMMENT ON COLUMN es_user_permission.permission_source IS 'explicit/initial_baseline/legacy_default/role_snapshot';
COMMENT ON COLUMN es_permission_audit.subject_dept_id IS '变更当时的目标部门，历史未知行只对超管可见';
COMMIT;
