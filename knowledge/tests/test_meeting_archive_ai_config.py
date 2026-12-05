"""会议同步归档与管理员模型切换的并发回归。"""
from concurrent.futures import ThreadPoolExecutor
from types import SimpleNamespace
import threading

from fastapi import FastAPI
from fastapi.testclient import TestClient

from app.admin.routes import router as admin_router
from app.ai_config import AiConfigStore
from app.meetings.routes import router as meetings_router
from app.meetings.store import MeetingStore
from tests.helpers import make_services


def test_archive_finishes_old_embedding_write_before_admin_can_switch_space(tmp_path, monkeypatch):
    services = make_services(tmp_path, config_overrides={
        "runtime_config_path": str(tmp_path / "runtime.json"),
        "control_plane_service_secret": "service-secret",
        "llm_base_url": "", "llm_api_key": "", "llm_model": "",
        "embedding_base_url": "", "embedding_api_key": "", "embedding_model": "",
        "rerank_base_url": "", "rerank_api_key": "", "rerank_model": "",
    })
    store = MeetingStore(tmp_path / "meetings")
    identity = {"owner_authority": "ruoyi", "owner_subject": "42", "owner_issuer": "http://control-plane"}
    meeting = store.create(title="周会", owner="alice")
    store.update(meeting["id"], **identity)
    services.meetings = SimpleNamespace(
        store=store,
        archive_markdown=lambda _: ("周会.md", "本周会议纪要与转写内容", "alice"),
        shutdown=lambda: None,
    )
    app = FastAPI()
    app.state.services = services

    @app.middleware("http")
    async def current_user(request, call_next):
        request.state.user = {"username": "alice", "authority": "ruoyi", "subject_id": "42",
                              "issuer": "http://control-plane", "role": "user"}
        return await call_next(request)

    app.include_router(admin_router)
    app.include_router(meetings_router)
    old_embedder = services.embedder
    original_embed = old_embedder.embed
    embedding_started = threading.Event()
    release_embedding = threading.Event()
    change_started = threading.Event()
    change_finished = threading.Event()

    def blocked_embed(chunks):
        embedding_started.set()
        assert release_embedding.wait(5), "归档向量计算未收到继续信号"
        return original_embed(chunks)

    original_reload = type(services).reload_ai_components

    def reload_config(self, overlay):
        change_started.set()
        return original_reload(self, overlay)

    monkeypatch.setattr(old_embedder, "embed", blocked_embed)
    monkeypatch.setattr(type(services), "reload_ai_components", reload_config)
    try:
        with TestClient(app) as client, ThreadPoolExecutor(max_workers=2) as executor:
            archive = executor.submit(client.post, f"/meetings/{meeting['id']}/archive")
            assert embedding_started.wait(5)
            assert services.vector_store.count() == 0

            def change_config():
                try:
                    return client.put("/admin/ai-config", headers={"X-Service-Secret": "service-secret"},
                                      json={"embeddingDim": 3})
                finally:
                    change_finished.set()

            change = executor.submit(change_config)
            try:
                assert change_started.wait(5)
                assert not change_finished.wait(0.3), "旧模型归档未写入完成时模型空间已切换"
            finally:
                release_embedding.set()
            response = archive.result(timeout=5)
            assert response.status_code == 200, response.text
            rejection = change.result(timeout=5)
            assert rejection.status_code == 409, rejection.text
            records = services.vector_store.get_doc(response.json()["doc_id"])
            assert records
            assert all(len(record["embedding"]) == 32 for record in records)
            assert all(record["metadata"] == {"filename": "周会.md", "owner": "alice", **identity}
                       for record in records)
            assert services.config.embedding_dim == 32
            assert services.embedder is old_embedder
            assert AiConfigStore(services.config.runtime_config_path).load() == {}
    finally:
        release_embedding.set()
        services.close()
