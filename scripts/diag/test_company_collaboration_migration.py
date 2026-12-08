"""部署清单必须把协同迁移排在其真实表依赖之后。"""
import importlib.util
from pathlib import Path
import tempfile
import unittest

REPO = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("company_migration_ops", REPO / "deploy/server-linux/ops.py")
ops = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(ops)


class CollaborationMigrationTest(unittest.TestCase):
    def test_deployed_manifest_keeps_collaboration_after_space_marks_and_recycle_ledger(self):
        with tempfile.TemporaryDirectory() as root:
            entries = ops.sql_manifest(REPO, Path(root) / "manifest.json")
        names = [entry["name"] for entry in entries]
        collaboration = names.index("easyshare-collaboration-spaces.sql")
        for dependency in ("easyshare-space.sql", "easyshare-file-mark.sql", "easyshare-recycle-snapshot.sql"):
            self.assertLess(names.index(dependency), collaboration)
        self.assertEqual(names.count("easyshare-collaboration-spaces.sql"), 1)


if __name__ == "__main__":
    unittest.main()
