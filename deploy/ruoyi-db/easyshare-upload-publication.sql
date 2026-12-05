-- 上传发布协议 v2。先停旧写实例并等待旧 PUT 签名过期，再执行迁移与升级。
-- 依赖 easyshare-file.sql / easyshare-upload-session.sql；旧数据保留原对象键。
BEGIN;
ALTER TABLE es_file ADD COLUMN IF NOT EXISTS content_path VARCHAR(768);
ALTER TABLE es_upload_session ADD COLUMN IF NOT EXISTS staging_path VARCHAR(768);
ALTER TABLE es_upload_session ADD COLUMN IF NOT EXISTS sealed_path VARCHAR(768);
ALTER TABLE es_upload_session ADD COLUMN IF NOT EXISTS upload_mode VARCHAR(16);
ALTER TABLE es_upload_session ADD COLUMN IF NOT EXISTS committed_file_id BIGINT;
ALTER TABLE es_upload_session ADD COLUMN IF NOT EXISTS expected_file_id BIGINT;
ALTER TABLE es_upload_session ADD COLUMN IF NOT EXISTS visible_depts TEXT;
ALTER TABLE es_upload_session ADD COLUMN IF NOT EXISTS completion_digest VARCHAR(64);
CREATE INDEX IF NOT EXISTS idx_es_file_content_path ON es_file (space_type, owner_id, content_path)
    WHERE content_path IS NOT NULL;
COMMENT ON COLUMN es_file.content_path IS '已发布的不可变正文键；NULL为升级前逻辑路径对象';
COMMENT ON COLUMN es_upload_session.upload_mode IS 'single/multipart；NULL旧会话禁止完成，须重新上传';
COMMENT ON COLUMN es_upload_session.expected_file_id IS '签发时的文件身份；NULL表示当时目标不存在';
COMMIT;
