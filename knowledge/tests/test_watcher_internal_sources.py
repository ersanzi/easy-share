"""监听普通共享文件夹时，存储内部对象不得成为无 ACL 的知识来源。"""
import hashlib

import pytest

from app.jobs.store import JobStore
from app.watcher.service import DirectoryWatcher, _stable_file_id
from tests.helpers import make_services
from tests.test_knowledge_lifecycle import wait_jobs


def test_watcher_prunes_internal_trees_but_keeps_regular_documents(tmp_path):
    root = tmp_path / "share"
    root.mkdir()
    (root / "public.txt").write_text("public policy")
    for index, name in enumerate((".content", ".uploads", ".versions", ".recycle", "uploads", "versions", "derived", ".CONTENT")):
        internal = root / f"nested{index}" / name
        internal.mkdir(parents=True)
        (internal / "private.txt").write_text("private internal object")
    services = make_services(tmp_path, config_overrides={"watch_dirs": str(root)})
    try:
        watcher = DirectoryWatcher(services, stable_seconds=0)
        assert watcher.scan_once() == ["public.txt"]
        jobs = wait_jobs(services)
        assert len(jobs) == 1 and jobs[0].filename == "public.txt"
    finally:
        services.close()


@pytest.mark.parametrize("nested", [False, True])
def test_explicit_internal_watch_root_is_not_ingested(tmp_path, nested):
    root = tmp_path / ".content"
    if nested:
        root = root / "uuid"
    root.mkdir(parents=True)
    (root / "private.txt").write_text("private internal object")
    services = make_services(tmp_path, config_overrides={"watch_dirs": str(root)})
    try:
        assert DirectoryWatcher(services, stable_seconds=0).scan_once() == []
        assert services.job_store.list_recent() == []
    finally:
        services.close()


def test_previously_indexed_internal_source_is_quarantined_before_recovery(tmp_path):
    root = tmp_path / "share"
    source = root / ".content" / "private.txt"
    source.parent.mkdir(parents=True)
    source.write_bytes(b"previous private internal object")
    services = make_services(tmp_path, config_overrides={"watch_dirs": str(root)})
    try:
        # 重建旧版监听器曾写出的真实任务和路径账本。
        file_id = _stable_file_id(str(source))
        content = source.read_bytes()
        version = hashlib.sha256(content).hexdigest()[:12]
        object_key = f"watched/{file_id}/{version}/private.txt"
        services.storage.write(object_key, content, content_type="text/plain")
        services.job_store.save_watched_source(str(source), str(root), {"file_id": file_id})
        job, _ = services.job_store.create_or_get(file_id=file_id, version_id=version,
            object_key=object_key, filename="private.txt")
        services.job_runner.submit(job.id)
        wait_jobs(services)
        assert services.vector_store.get_doc(file_id)
        services.job_store.close()
        services.job_store = JobStore(services.config.job_store_path)
        services.job_runner.store = services.job_store
        # 不等待首次扫描或依赖共享目录可达性，就应拒绝清单/阅读/重试。
        assert services.job_store.is_withdrawn(file_id)
        assert services.job_store.list_documents() == []
        with pytest.raises(ValueError):
            services.job_runner.retry(job.id)
        root.rename(tmp_path / "offline")
        DirectoryWatcher(services, stable_seconds=0).scan_once()
        assert services.vector_store.get_doc(file_id) == []
    finally:
        services.close()
