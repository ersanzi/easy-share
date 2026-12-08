-- 独立部门与项目团队空间。必须在升级控制面前应用；重复执行不改变已有文件正文。
BEGIN;
ALTER TABLE es_space ADD COLUMN IF NOT EXISTS dept_id BIGINT;
ALTER TABLE es_space ADD COLUMN IF NOT EXISTS description VARCHAR(300) NOT NULL DEFAULT '';
ALTER TABLE es_file_mark ALTER COLUMN space_type TYPE VARCHAR(32);
COMMENT ON COLUMN es_space.dept_id IS '部门空间所属部门；团队与个人空间为空';
COMMENT ON COLUMN es_space.description IS '空间用途说明';
COMMENT ON COLUMN es_space.space_type IS 'personal 个人、shared 公司、department 部门、team 项目团队';
DROP INDEX IF EXISTS uk_es_space_owner;
CREATE UNIQUE INDEX uk_es_space_owner ON es_space (space_type, owner_id)
    WHERE space_type IN ('personal', 'shared');
CREATE UNIQUE INDEX IF NOT EXISTS uk_es_space_department ON es_space (dept_id)
    WHERE space_type = 'department';
-- 旧个人/公司分区保持不变；新协同文件用 shared + owner_id=space_id 隔离整套生命周期。
COMMENT ON COLUMN es_file.owner_id IS 'personal=用户；shared=0 公司，正数=独立协同空间ID';
-- 批次回收同样使用独立空间分区；保留原操作身份和成员快照约束。
ALTER TABLE es_recycle_batch DROP CONSTRAINT IF EXISTS ck_es_recycle_batch_identity;
ALTER TABLE es_recycle_batch ADD CONSTRAINT ck_es_recycle_batch_identity CHECK (
    batch_id ~ '^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$'
    AND operation_id ~ '^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$'
    AND space_type IN ('personal','shared')
    AND ((space_type='personal' AND owner_id>0) OR (space_type='shared' AND (owner_id=0 OR owner_id>1)))
    AND operator_id>0 AND (root_file_id IS NULL OR root_file_id>0)
    AND (expected_version IS NULL OR expected_version>=0) AND member_count>=0
);
COMMIT;
