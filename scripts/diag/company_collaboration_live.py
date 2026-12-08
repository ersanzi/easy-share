"""公司协同验收的隔离活栈：复用编排，使用本迭代独立容器与私有配置。"""
from __future__ import annotations

import argparse
from pathlib import Path
import tempfile

import member_delivery_live_stack as stack

stack.PRIVATE = Path(tempfile.gettempdir()) / "easyshare-company-proof-01a25339"
stack.PROJECT = "easyshare-company-proof-01a25339"
stack.OUTPUT = stack.REPO / "build/diag/company-collaboration-live"


def verify_migration() -> None:
    command = ("exec", "-T", "postgres", "psql", "-U", "memberproof", "-d", "member_proof", "-v", "ON_ERROR_STOP=1", "-At")
    counts = b"SELECT (SELECT COUNT(*) FROM es_space)||':'||(SELECT COUNT(*) FROM es_file)||':'||(SELECT COUNT(*) FROM es_file_version)||':'||(SELECT COUNT(*) FROM es_recycle_batch);"
    before = stack.compose(*command, data=counts)
    sql = (stack.REPO / "deploy/ruoyi-db/easyshare-collaboration-spaces.sql").read_bytes()
    stack.compose(*command, data=sql)
    stack.compose(*command, data=sql)
    after = stack.compose(*command, data=counts)
    if before != after:
        raise RuntimeError("迁移重放改变了现有空间、文件、版本或回收记录数量")
    # 正数协同分区可写，旧个人/公司仍可写；非法身份和版本不能因扩展分区而绕过约束。
    stack.compose(*command, data=b"""
BEGIN;
INSERT INTO es_recycle_batch(batch_id,space_type,owner_id,operator_id,operation_id,root_path)
VALUES ('company-migration-valid','shared',2,1,'company-migration-valid','proof');
DO $$ DECLARE partition BIGINT; BEGIN
    FOREACH partition IN ARRAY ARRAY[-1::BIGINT,1::BIGINT] LOOP
        BEGIN
            INSERT INTO es_recycle_batch(batch_id,space_type,owner_id,operator_id,operation_id,root_path)
            VALUES ('company-migration-invalid','shared',partition,1,'company-migration-invalid','proof');
            RAISE EXCEPTION 'invalid owner was accepted';
        EXCEPTION WHEN check_violation THEN NULL; END;
    END LOOP;
    BEGIN
        INSERT INTO es_recycle_batch(batch_id,space_type,owner_id,operator_id,operation_id,root_path,expected_version)
        VALUES ('company-migration-negative-version','shared',2,1,'company-migration-negative-version','proof',-1);
        RAISE EXCEPTION 'negative version was accepted';
    EXCEPTION WHEN check_violation THEN NULL; END;
END $$;
ROLLBACK;
""")
    stack.save(stack.OUTPUT / "migration-proof.json", {"source": "独立真实 PostgreSQL", "replayed": 2, "recordsPreserved": True, "collaborationPartitionAccepted": True, "invalidPartitionsDenied": True, "negativeVersionDenied": True, "counts": after.decode().strip()})
    print("协同迁移重复执行保留记录，空间分区与版本约束验证通过", flush=True)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["setup", "verify-migration", "stop"])
    args = parser.parse_args()
    if args.action == "setup":
        stack.setup()
    elif args.action == "verify-migration":
        verify_migration()
    else:
        stack.compose("down")
        print("公司协同测试容器已停止；独立数据卷保留", flush=True)


if __name__ == "__main__":
    main()
