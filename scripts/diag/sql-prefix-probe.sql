-- 在独立 PostgreSQL 会话里验证真实 LIKE/ESCAPE 行为；只创建会话临时表。
\set ON_ERROR_STOP on
CREATE TEMP TABLE engineering_paths (file_path text NOT NULL, owner_id bigint NOT NULL);
INSERT INTO engineering_paths VALUES
  ('a_b/file.txt', 7), ('axb/other.txt', 7),
  ('a%b/file.txt', 7), ('aZZb/other.txt', 7),
  ('wow!_50%/file.txt', 7), ('wowX150Y/other.txt', 7),
  ('a\b/file.txt', 7), ('a\b/file.txt', 8),
  ('测试_100%/文档.txt', 7), ('测试X100Y/其他.txt', 7);

DO $$
DECLARE
    prefix text;
    escaped text;
    found bigint;
BEGIN
    FOREACH prefix IN ARRAY ARRAY['a_b/', 'a%b/', 'wow!_50%/', 'a\b/', '测试_100%/'] LOOP
        -- 与 DriveKeys.sqlLikePrefix 的替换顺序和独立 ! 转义符一致。
        escaped := replace(replace(replace(prefix, '!', '!!'), '%', '!%'), '_', '!_') || '%';
        SELECT count(*) INTO found FROM engineering_paths
            WHERE owner_id = 7 AND file_path LIKE escaped ESCAPE '!';
        IF found <> 1 THEN
            RAISE EXCEPTION '字面前缀 % 错误命中 % 项', prefix, found;
        END IF;
    END LOOP;
    -- 证明未经转义的旧写法确实误匹配，测试不是只有成功样本。
    SELECT count(*) INTO found FROM engineering_paths WHERE owner_id = 7 AND file_path LIKE 'a_b/%';
    IF found <> 4 THEN
        RAISE EXCEPTION '旧通配符反例未建立：% 项', found;
    END IF;
END $$;
SELECT 'literal_prefix_and_owner' AS check_name, 'passed' AS result;
