-- depends-on: easyshare-directory.sql
-- depends-on: easyshare-upload-publication.sql
-- depends-on: easyshare-file-member.sql
-- depends-on: easyshare-file-mark.sql
-- PostgreSQL：目录页直接读取已发布元数据，历史对象按批登记，不在每页重列整个桶。
BEGIN;
UPDATE es_file SET state = 'active' WHERE state IS NULL;
ALTER TABLE es_file ADD COLUMN IF NOT EXISTS parent_path TEXT
    GENERATED ALWAYS AS (COALESCE(substring(file_path from '^(.*)/[^/]+$'), '')) STORED;
ALTER TABLE es_file ADD COLUMN IF NOT EXISTS legacy_listing_verified BOOLEAN NOT NULL DEFAULT FALSE;
COMMENT ON COLUMN es_file.legacy_listing_verified IS '索引时旧逻辑路径对象存在；不表示正文封存，不改变 content_path=NULL 的旧对象语义';

CREATE INDEX IF NOT EXISTS idx_es_file_page_name ON es_file
    (space_type, owner_id, parent_path, (lower(file_name) COLLATE "C"), file_id)
    WHERE state = 'active' AND NOT directory AND (content_path IS NOT NULL OR legacy_listing_verified);
CREATE INDEX IF NOT EXISTS idx_es_file_page_size ON es_file
    (space_type, owner_id, parent_path, (COALESCE(file_size, 0)), file_id)
    WHERE state = 'active' AND NOT directory AND (content_path IS NOT NULL OR legacy_listing_verified);
CREATE INDEX IF NOT EXISTS idx_es_file_page_modified ON es_file
    (space_type, owner_id, parent_path, (COALESCE(update_time, create_time, TIMESTAMP '1970-01-01')), file_id)
    WHERE state = 'active' AND NOT directory AND (content_path IS NOT NULL OR legacy_listing_verified);
CREATE INDEX IF NOT EXISTS idx_es_file_page_parents ON es_file
    (space_type, owner_id, parent_path text_pattern_ops)
    WHERE state = 'active' AND (directory OR content_path IS NOT NULL OR legacy_listing_verified);
CREATE INDEX IF NOT EXISTS idx_es_file_page_subtree ON es_file
    (space_type, owner_id, file_path text_pattern_ops)
    WHERE state = 'active' AND (directory OR content_path IS NOT NULL OR legacy_listing_verified);

-- 结构约束仍包含未写入的 active 行；正文指针/版本/索引信息更新不改变目录结构。
CREATE INDEX IF NOT EXISTS idx_es_file_active_paths ON es_file
    (space_type, owner_id, file_path COLLATE "C") WHERE state = 'active';
CREATE OR REPLACE FUNCTION es_file_directory_guard() RETURNS TRIGGER AS $$
DECLARE
    st VARCHAR(16);
    oid BIGINT;
    parents TEXT[];
BEGIN
    IF TG_OP = 'DELETE' THEN st := OLD.space_type; oid := OLD.owner_id;
    ELSE st := NEW.space_type; oid := NEW.owner_id; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended('es_file:' || st || ':' || oid::text, 0));
    IF TG_OP <> 'INSERT' AND OLD.directory AND OLD.state = 'active' THEN
        IF TG_OP = 'DELETE' THEN
            IF EXISTS (SELECT 1 FROM es_file f WHERE f.space_type=st AND f.owner_id=oid AND f.state='active'
                AND f.file_path COLLATE "C" >= (OLD.file_path || '/') COLLATE "C"
                AND f.file_path COLLATE "C" < (OLD.file_path || '0') COLLATE "C") THEN
                RAISE EXCEPTION '目录非空，请先处理子项';
            END IF;
        ELSIF NEW.state <> 'active' OR NEW.file_path <> OLD.file_path THEN
            IF EXISTS (SELECT 1 FROM es_file f WHERE f.space_type=st AND f.owner_id=oid AND f.state='active'
                AND f.file_path COLLATE "C" >= (OLD.file_path || '/') COLLATE "C"
                AND f.file_path COLLATE "C" < (OLD.file_path || '0') COLLATE "C") THEN
                RAISE EXCEPTION '目录非空，请先处理子项';
            END IF;
        END IF;
    END IF;
    IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
    IF NEW.state = 'active' THEN
        parents := ARRAY(SELECT left(NEW.file_path, i-1) FROM generate_series(1, length(NEW.file_path)) i
            WHERE substring(NEW.file_path from i for 1)='/');
        IF EXISTS (SELECT 1 FROM es_file f WHERE f.space_type=st AND f.owner_id=oid AND f.state='active'
            AND NOT f.directory AND f.file_id <> NEW.file_id AND f.file_path COLLATE "C"=ANY(parents)) THEN
            RAISE EXCEPTION '父路径是文件，不能创建子项';
        END IF;
        IF NOT NEW.directory AND EXISTS (SELECT 1 FROM es_file f WHERE f.space_type=st AND f.owner_id=oid
            AND f.state='active' AND f.file_id <> NEW.file_id
            AND f.file_path COLLATE "C" >= (NEW.file_path || '/') COLLATE "C"
            AND f.file_path COLLATE "C" < (NEW.file_path || '0') COLLATE "C") THEN
            RAISE EXCEPTION '该位置已有子项，不能写入文件';
        END IF;
        IF TG_OP = 'UPDATE' AND OLD.directory <> NEW.directory THEN
            RAISE EXCEPTION '不允许将文件与目录互相覆盖';
        END IF;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS es_file_directory_guard_trigger ON es_file;
DROP TRIGGER IF EXISTS es_file_directory_insert_guard ON es_file;
DROP TRIGGER IF EXISTS es_file_directory_update_guard ON es_file;
DROP TRIGGER IF EXISTS es_file_directory_delete_guard ON es_file;
CREATE TRIGGER es_file_directory_insert_guard BEFORE INSERT ON es_file
    FOR EACH ROW EXECUTE FUNCTION es_file_directory_guard();
CREATE TRIGGER es_file_directory_update_guard
    BEFORE UPDATE OF space_type, owner_id, file_id, file_path, directory, state ON es_file
    FOR EACH ROW WHEN ((OLD.space_type, OLD.owner_id, OLD.file_id, OLD.file_path, OLD.directory, OLD.state)
        IS DISTINCT FROM (NEW.space_type, NEW.owner_id, NEW.file_id, NEW.file_path, NEW.directory, NEW.state))
    EXECUTE FUNCTION es_file_directory_guard();
CREATE TRIGGER es_file_directory_delete_guard BEFORE DELETE ON es_file
    FOR EACH ROW EXECUTE FUNCTION es_file_directory_guard();

-- 仅保存目录与 S3 分页位置；不保存账号令牌、签名地址或存储凭据。
CREATE TABLE IF NOT EXISTS es_drive_listing_scan (
    space_type VARCHAR(16) NOT NULL,
    owner_id BIGINT NOT NULL,
    directory VARCHAR(768) NOT NULL,
    continuation TEXT,
    done BOOLEAN NOT NULL DEFAULT FALSE,
    lease_token VARCHAR(64),
    lease_until TIMESTAMP,
    PRIMARY KEY (space_type, owner_id, directory)
);
CREATE INDEX IF NOT EXISTS idx_es_drive_listing_pending ON es_drive_listing_scan
    (space_type, owner_id, directory COLLATE "C") WHERE NOT done;
COMMENT ON TABLE es_drive_listing_scan IS '历史逻辑对象的有界登记检查点；完成后目录页只查询数据库';
COMMIT;
