"""知识生命周期失败边界：真实存储/执行器，不依赖外部服务。"""
from __future__ import annotations

import time

import pytest
from fastapi.testclient import TestClient

from app.main import create_app
from app.rag.permissions import can_view_document
from app.watcher.service import DirectoryWatcher
from tests.helpers import FakeStorage, make_services


def wait_jobs(services):
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        jobs = services.job_store.list_recent(limit=100)
        if jobs and all(j.status in {"completed", "failed"} for j in jobs) and not services.job_runner.active:
            return jobs
        time.sleep(.01)
    raise AssertionError("任务未结束")


@pytest.fixture
def env(tmp_path):
    root = tmp_path / "watched"
    root.mkdir()
    services = make_services(tmp_path, FakeStorage(), config_overrides={"watch_dirs": str(root)})
    watcher = DirectoryWatcher(services, stable_seconds=0)
    yield services, watcher, root
    services.close()


@pytest.mark.parametrize("fallback", [False, True])
def test_same_count_replacement_refreshes_both_retrieval_paths(env, monkeypatch, fallback):
    services, _, _ = env
    def record(text):
        return {"id": "chunk", "doc_id": "doc", "text": text, "metadata": {},
                "embedding": services.embedder.embed([text])[0]}
    old = record("oldquartz")
    new = record("newzephyr")
    services.vector_store.replace_doc("doc", [old])
    if fallback:
        monkeypatch.setattr(services.embedder, "embed", lambda _: (_ for _ in ()).throw(RuntimeError("offline")))
    services.orchestrator.retrieve("oldquartz")
    services.vector_store.replace_doc("doc", [new])
    result = services.orchestrator.retrieve("newzephyr")
    assert result.contexts
    assert {r["text"] for r in result.contexts} == {"newzephyr"}
    assert services.bm25.query("oldquartz") == []


def test_confirmed_delete_withdraws_index_and_completed_inventory_across_restart(env):
    services, watcher, root = env
    doc = root / "policy.txt"
    doc.write_text("confirmed deletion must remove this knowledge", encoding="utf-8")
    watcher.scan_once()
    job = wait_jobs(services)[0]
    doc.unlink()
    watcher = DirectoryWatcher(services, stable_seconds=0)
    watcher.scan_once()
    watcher.scan_once()
    assert services.vector_store.get_doc(job.file_id) == []
    assert services.job_store.latest_completed_docs() == []
    assert services.job_store.list_documents() == []


def test_unreachable_root_does_not_withdraw_success(env):
    services, watcher, root = env
    (root / "policy.txt").write_text("retain when directory goes offline", encoding="utf-8")
    watcher.scan_once()
    job = wait_jobs(services)[0]
    root.rename(root.with_name("offline"))
    watcher.scan_once()
    watcher.scan_once()
    assert services.vector_store.get_doc(job.file_id)
    assert services.job_store.latest_completed_docs() == [(job.file_id, job.version_id)]


def test_async_failure_retries_without_creating_duplicate_job(env, monkeypatch):
    services, watcher, root = env
    (root / "policy.txt").write_text("retry asynchronous embedding failure", encoding="utf-8")
    original = services.pipeline.embedder.embed
    monkeypatch.setattr(services.pipeline.embedder, "embed", lambda _: (_ for _ in ()).throw(RuntimeError("offline")))
    watcher.scan_once()
    failed = wait_jobs(services)[0]
    assert failed.status == "failed"
    monkeypatch.setattr(services.pipeline.embedder, "embed", original)
    now = time.time()
    monkeypatch.setattr("app.watcher.service.time.time", lambda: now + 3600)
    watcher = DirectoryWatcher(services, stable_seconds=0)
    watcher.scan_once()
    jobs = wait_jobs(services)
    assert len(jobs) == 1
    assert jobs[0].id == failed.id
    assert jobs[0].status == "completed"
    assert jobs[0].retry_count == 1


@pytest.mark.parametrize("legacy_authority", [None, "ruoyi", "local"])
def test_enterprise_username_reuse_cannot_claim_legacy_private_data(legacy_authority):
    manifest = {"owner": "reused", "owner_authority": legacy_authority}
    user = {"username": "reused", "authority": "ruoyi", "subject_id": "202", "role": "member"}
    assert not can_view_document(manifest, user)


def test_liveness_survives_dependency_failure_and_readiness_is_redacted(tmp_path, monkeypatch):
    services = make_services(tmp_path)
    app = create_app(services)
    with TestClient(app) as client:
        def offline():
            raise RuntimeError("https://user:secret@private.example/bucket?token=private")
        monkeypatch.setattr(services.vector_store, "count", offline)
        health = client.get("/health")
        assert health.status_code == 200
        ready = client.get("/ready")
        assert ready.status_code == 503
        assert ready.json()["status"] == "not_ready"
        assert "secret" not in ready.text and "private.example" not in ready.text


def test_rename_and_same_content_reappearance(env):
    services, watcher, root = env
    original = root / "old.txt"
    original.write_text("rename and restore successful knowledge", encoding="utf-8")
    watcher.scan_once()
    first = wait_jobs(services)[0]
    original.rename(root / "new.txt")
    watcher.scan_once()
    wait_jobs(services)
    watcher.scan_once()
    assert services.vector_store.get_doc(first.file_id) == []
    assert len(services.job_store.latest_completed_docs()) == 1
    original.write_text("rename and restore successful knowledge", encoding="utf-8")
    watcher.scan_once()
    wait_jobs(services)
    assert services.vector_store.get_doc(first.file_id)
    assert not services.job_store.is_withdrawn(first.file_id)


def test_partial_scan_and_replaced_root_never_confirm_delete(env, monkeypatch):
    services, watcher, root = env
    (root / "doc.txt").write_text("partial scan must not delete knowledge", encoding="utf-8")
    watcher.scan_once()
    job = wait_jobs(services)[0]
    import os
    scandir = os.scandir
    def denied(path):
        raise PermissionError("share offline")
    monkeypatch.setattr(os, "scandir", denied)
    watcher.scan_once()
    watcher.scan_once()
    assert services.vector_store.get_doc(job.file_id)
    monkeypatch.setattr(os, "scandir", scandir)
    root.rename(root.with_name("disconnected"))
    root.mkdir()
    watcher.scan_once()
    watcher.scan_once()
    assert services.vector_store.get_doc(job.file_id)


def test_same_stat_content_change_and_failed_update_keep_success(env, monkeypatch):
    services, watcher, root = env
    doc = root / "policy.txt"
    doc.write_text("oldquartz policy", encoding="utf-8")
    watcher.scan_once()
    first = wait_jobs(services)[0]
    before = doc.stat()
    doc.write_text("newzephyr policy", encoding="utf-8")
    import os
    os.utime(doc, ns=(before.st_atime_ns, before.st_mtime_ns))
    monkeypatch.setattr(services.embedder, "embed", lambda _: (_ for _ in ()).throw(RuntimeError("offline")))
    assert watcher.scan_once() == ["policy.txt"]
    latest = wait_jobs(services)[0]
    assert latest.status == "failed"
    assert services.job_store.active_completed(first.file_id).id == first.id
    assert {r["version_id"] for r in services.vector_store.get_doc(first.file_id)} == {first.version_id}
    assert services.retriever.retrieve("oldquartz")
    assert not services.retriever.retrieve("newzephyr")


def test_watcher_retry_backoff_and_limit_survive_database_reopen(env, monkeypatch):
    from app.jobs.store import JobStore
    services, watcher, root = env
    (root / "doc.txt").write_text("permanent failure", encoding="utf-8")
    monkeypatch.setattr(services.embedder, "embed", lambda _: (_ for _ in ()).throw(RuntimeError("offline")))
    watcher.scan_once()
    first = wait_jobs(services)[0]
    watcher.scan_once()
    assert services.job_store.get(first.id).retry_count == 0
    original = time.time()
    monkeypatch.setattr("app.watcher.service.time.time", lambda: original + 10000)
    for _ in range(3):
        watcher.scan_once()
        wait_jobs(services)
    assert services.job_store.get(first.id).retry_count == 3
    services.job_store.close()
    services.job_store = JobStore(services.config.job_store_path)
    services.job_runner.store = services.job_store
    watcher = DirectoryWatcher(services, stable_seconds=0)
    watcher.scan_once()
    assert services.job_store.get(first.id).retry_count == 3
    assert len(services.job_store.list_recent()) == 1


def test_deleted_source_cannot_be_resurrected_by_running_worker(env):
    from concurrent.futures import ThreadPoolExecutor
    import threading
    services, watcher, root = env
    entered, release = threading.Event(), threading.Event()
    original = services.job_runner.processor
    def blocked(job, report):
        entered.set()
        assert release.wait(5)
        return original(job, report)
    services.job_runner.processor = blocked
    doc = root / "doc.txt"
    doc.write_text("delete while processing", encoding="utf-8")
    watcher.scan_once()
    assert entered.wait(5)
    doc.unlink()
    watcher.scan_once()
    with ThreadPoolExecutor() as executor:
        deletion = executor.submit(watcher.scan_once)
        release.set()
        deletion.result(timeout=5)
    job = wait_jobs(services)[0]
    assert services.vector_store.get_doc(job.file_id) == []
    assert services.job_store.active_completed(job.file_id) is None


def test_withdrawal_replays_index_delete_after_storage_failure(env, monkeypatch):
    services, watcher, root = env
    doc = root / "doc.txt"
    doc.write_text("delete failure recovery", encoding="utf-8")
    watcher.scan_once()
    job = wait_jobs(services)[0]
    doc.unlink()
    watcher.scan_once()
    original = services.vector_store.delete_doc
    monkeypatch.setattr(services.vector_store, "delete_doc", lambda _: (_ for _ in ()).throw(OSError("disk offline")))
    with pytest.raises(OSError):
        watcher.scan_once()
    assert services.job_store.is_withdrawn(job.file_id)
    assert services.job_store.latest_completed_docs() == []
    monkeypatch.setattr(services.vector_store, "delete_doc", original)
    root.rename(root.with_name("offline"))
    DirectoryWatcher(services, stable_seconds=0).scan_once()
    assert services.vector_store.get_doc(job.file_id) == []


def test_concurrent_create_and_retry_are_idempotent_across_connections(tmp_path):
    from concurrent.futures import ThreadPoolExecutor
    from app.jobs.store import JobStore
    stores = [JobStore(str(tmp_path / "jobs.db")) for _ in range(8)]
    try:
        def create(store):
            return store.create_or_get(file_id="one", version_id="v1", object_key="source/a", filename="a.txt")
        with ThreadPoolExecutor(max_workers=8) as executor:
            created = list(executor.map(create, stores))
        assert sum(int(new) for _, new in created) == 1
        job = created[0][0]
        stores[0].claim(job.id)
        stores[0].fail(job.id, error_code="offline", error_message="offline")
        with ThreadPoolExecutor(max_workers=8) as executor:
            retried = list(executor.map(lambda store: store.retry(job.id, expected_retry_count=0), stores))
        assert {j.retry_count for j in retried} == {1}
        stores[0].claim(job.id)
        stores[0].fail(job.id, error_code="offline", error_message="offline")
        assert stores[0].retry(job.id, expected_retry_count=0).status == "failed"
        assert stores[0].get(job.id).retry_count == 1
    finally:
        for store in stores:
            store.close()


def test_failed_old_version_cannot_replace_new_success(env):
    services, _, _ = env
    storage = services.storage
    first, _ = services.job_store.create_or_get(file_id="doc", version_id="v1", object_key="old.txt", filename="old.txt")
    services.job_runner.submit(first.id)
    assert wait_jobs(services)[0].status == "failed"
    storage.objects["new.txt"] = b"new successful version"
    second, _ = services.job_store.create_or_get(file_id="doc", version_id="v2", object_key="new.txt", filename="new.txt")
    services.job_runner.submit(second.id)
    wait_jobs(services)
    with pytest.raises(ValueError, match="更新版本"):
        services.job_runner.retry(first.id)
    assert services.job_store.active_completed("doc").id == second.id


def test_enterprise_subject_rename_reuse_and_retry_authorization(tmp_path):
    from types import SimpleNamespace
    from tests.test_api import _wait_for_terminal
    services = make_services(tmp_path, FakeStorage({"source/a.txt": b"private secret"}))
    user = {"username": "alice", "authority": "ruoyi", "subject_id": "1", "issuer": "tenant-1",
            "role": "member", "authorization_role": "member", "features": {"knowledge": True}}
    services.sso = SimpleNamespace(resolve=lambda _: dict(user))
    headers = {"Authorization": "Bearer trusted"}
    with TestClient(create_app(services)) as client:
        client.headers.update(headers)
        response = client.post("/documents/process", json={"file_id": "doc", "version_id": "v1", "object_key": "source/a.txt"})
        assert response.status_code == 202
        job = _wait_for_terminal(client, response.json()["id"])
        assert job["status"] == "completed"
        manifest = services.pipeline.read_manifest("doc", "v1")
        assert manifest["owner_subject"] == "1" and manifest["owner_issuer"] == "tenant-1"
        user["username"] = "renamed"
        assert len(client.get("/documents").json()["documents"]) == 1
        failed = client.post("/documents/process", json={"file_id": "doc", "version_id": "v2", "object_key": "missing.txt"}).json()
        _wait_for_terminal(client, failed["id"])
        row = client.get("/documents").json()["documents"][0]
        assert row["can_retry"] and row["ready"] and row["read_version_id"] == "v1"
        user.update(username="alice", subject_id="2", role="admin", authorization_role="admin")
        assert client.get("/documents").json()["documents"] == []
        assert client.get("/jobs/" + failed["id"]).status_code == 403
        assert client.post("/jobs/" + failed["id"] + "/retry", json={"expected_retry_count": 0}).status_code == 403
        assert client.get("/documents/doc/versions/v1/view").status_code == 403
        assert client.post("/query", json={"question": "private secret"}).json()["contexts"] == []
        assert client.post("/ingest", json={"source": "text", "doc_id": "doc", "content": "stolen"}).status_code == 403


def test_successful_version_bytes_survive_same_version_force_failure(env):
    services, _, _ = env
    services.storage.objects["source/a.txt"] = b"immutable first version"
    kwargs = dict(file_id="doc", version_id="v1", object_key="source/a.txt", filename="a.txt")
    first, _ = services.job_store.create_or_get(**kwargs)
    services.job_runner.submit(first.id)
    wait_jobs(services)
    before = dict(services.storage.objects)
    services.storage.objects["source/a.txt"] = b"must not overwrite successful artifact"
    second, _ = services.job_store.create_or_get(**kwargs, force=True)
    services.job_runner.submit(second.id)
    assert wait_jobs(services)[0].status == "failed"
    for key, data in before.items():
        if key.startswith("derived/"):
            assert services.storage.objects[key] == data
    assert services.job_store.active_completed("doc").id == first.id


def test_readiness_storage_failure_has_no_probe_writes(tmp_path, monkeypatch):
    services = make_services(tmp_path)
    with TestClient(create_app(services)) as client:
        assert client.get("/ready").status_code == 200
        def offline():
            raise OSError("secret credential inside exception")
        monkeypatch.setattr(services.storage, "check_ready", offline)
        response = client.get("/ready")
        assert response.status_code == 503
        assert response.json()["checks"]["storage"] == "unavailable"
        assert "credential" not in response.text
        assert services.storage.objects == {}
        assert client.get("/health").status_code == 200


def test_failed_job_completion_rolls_back_index_and_hides_unpublished_artifacts(tmp_path, monkeypatch):
    from tests.test_api import _wait_for_terminal
    services = make_services(tmp_path, FakeStorage({"v1.txt": b"oldquartz policy", "v2.txt": b"newzephyr policy"}))
    with TestClient(create_app(services)) as client:
        first = client.post("/documents/process", json={"file_id": "doc", "version_id": "v1", "object_key": "v1.txt"}).json()
        _wait_for_terminal(client, first["id"])
        complete = services.job_store.complete
        def fail_commit(job_id, result):
            raise OSError("simulated sqlite commit failure")
        monkeypatch.setattr(services.job_store, "complete", fail_commit)
        second = client.post("/documents/process", json={"file_id": "doc", "version_id": "v2", "object_key": "v2.txt"}).json()
        assert _wait_for_terminal(client, second["id"])["status"] == "failed"
        row = client.get("/documents").json()["documents"][0]
        assert row["ready"] and row["read_version_id"] == "v1"
        assert {r["version_id"] for r in services.vector_store.get_doc("doc")} == {"v1"}
        assert client.get("/documents/doc/versions/v2/view").status_code == 404
        monkeypatch.setattr(services.job_store, "complete", complete)


def test_recovery_uses_durable_old_index_after_interrupted_publish(env, monkeypatch):
    from app.jobs.store import JobStore
    services, _, _ = env
    services.storage.objects.update({"v1.txt": b"oldquartz policy", "v2.txt": b"newzephyr policy"})
    def submit(version):
        return services.job_store.create_or_get(file_id="doc", version_id=version,
            object_key=f"{version}.txt", filename="policy.txt")[0]
    first = submit("v1")
    services.job_runner.submit(first.id)
    wait_jobs(services)
    second = submit("v2")
    services.job_store.claim(second.id)
    before = services.vector_store.get_doc("doc")
    services.job_store.prepare_index_backup(second.id, before)
    services.pipeline.process(second, lambda *_: None)
    assert {r["version_id"] for r in services.vector_store.get_doc("doc")} == {"v2"}
    # 模拟向量已写、SQLite completed 尚未提交即进程中断。
    services.job_store.close()
    services.job_store = JobStore(services.config.job_store_path)
    services.job_runner.store = services.job_store
    monkeypatch.setattr(services.embedder, "embed", lambda _: (_ for _ in ()).throw(RuntimeError("offline")))
    services.job_runner.start()
    assert wait_jobs(services)[0].status == "failed"
    assert services.vector_store.get_doc("doc") == before
    assert services.job_store.active_completed("doc").id == first.id


def test_legacy_watcher_without_path_evidence_is_quarantined_until_observed(env):
    from app.jobs.store import JobStore
    services, watcher, root = env
    (root / "legacy.txt").write_text("legacy watched knowledge", encoding="utf-8")
    watcher.scan_once()
    job = wait_jobs(services)[0]
    with services.job_store.connection:
        services.job_store.connection.execute("DELETE FROM watched_sources")
        services.job_store.connection.execute("DELETE FROM document_lifecycle")
    services.job_store.close()
    services.job_store = JobStore(services.config.job_store_path)
    services.job_runner.store = services.job_store
    assert services.job_store.is_withdrawn(job.file_id)
    assert services.job_store.latest_completed_docs() == []
    DirectoryWatcher(services, stable_seconds=0).scan_once()
    wait_jobs(services)
    assert not services.job_store.is_withdrawn(job.file_id)
    assert services.vector_store.get_doc(job.file_id)


def test_retry_http_expected_count_does_not_repeat_a_failed_attempt(tmp_path):
    from tests.test_api import _wait_for_terminal
    services = make_services(tmp_path)
    with TestClient(create_app(services)) as client:
        job = client.post("/documents/process", json={"file_id": "doc", "version_id": "v1", "object_key": "missing.txt"}).json()
        _wait_for_terminal(client, job["id"])
        route = f"/jobs/{job['id']}/retry"
        assert client.post(route, json={"expected_retry_count": 0}).status_code == 202
        assert _wait_for_terminal(client, job["id"])["retry_count"] == 1
        repeated = client.post(route, json={"expected_retry_count": 0})
        assert repeated.status_code == 202
        assert repeated.json()["retry_count"] == 1 and repeated.json()["status"] == "failed"
        assert client.post(route, json={"expected_retry_count": 9}).status_code == 409


def test_watcher_return_to_prior_content_reconciles_latest_failed_task(env, monkeypatch):
    services, watcher, root = env
    doc = root / "policy.txt"
    doc.write_text("oldquartz policy", encoding="utf-8")
    watcher.scan_once()
    first = wait_jobs(services)[0]
    original = services.embedder.embed
    doc.write_text("newzephyr policy", encoding="utf-8")
    monkeypatch.setattr(services.embedder, "embed", lambda _: (_ for _ in ()).throw(RuntimeError("offline")))
    watcher.scan_once()
    assert wait_jobs(services)[0].status == "failed"
    monkeypatch.setattr(services.embedder, "embed", original)
    doc.write_text("oldquartz policy", encoding="utf-8")
    watcher.scan_once()
    latest = wait_jobs(services)[0]
    assert latest.status == "completed" and latest.version_id == first.version_id
    assert services.job_store.list_documents()[0][0].id == latest.id
    assert services.job_store.active_completed(first.file_id).id == latest.id


def test_withdrawn_documents_do_not_consume_visible_inventory_limit(env):
    services, _, _ = env
    for name in ("visible", "withdrawn"):
        job, _ = services.job_store.create_or_get(file_id=name, version_id="v1", object_key="a", filename="a.txt")
    services.job_store.set_withdrawn("withdrawn", True)
    groups = services.job_store.list_documents(limit=1)
    assert len(groups) == 1 and groups[0][0].file_id == "visible"
