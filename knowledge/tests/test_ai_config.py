"""管理员首次配置、热生效、密钥保留与向量空间兼容性回归。"""
import json
import socket
import ssl
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from types import SimpleNamespace
from unittest.mock import Mock

import httpx
import openai
import pytest
from fastapi import FastAPI
from fastapi.testclient import TestClient

from app.admin.routes import router as admin_router
from app.ai_config import AiConfigStore
from app.api.routes import router as api_router
from app.config import Settings
from app.kb.embedder import HashEmbedder, OpenAIEmbedder, discover_embedding_dim
from app.kb import embedder as embedding_module
from app.kb.milvus_store import MilvusVectorStore
from app.meetings.summarizer import MeetingSummarizer
from app.services import build_services
from tests.helpers import FakeStorage, make_services


@pytest.fixture
def services(tmp_path):
    value = make_services(tmp_path, config_overrides={
        "runtime_config_path": str(tmp_path / "runtime.json"),
        "control_plane_service_secret": "service-secret",
        "llm_base_url": "", "llm_model": "", "llm_api_key": "",
        "embedding_base_url": "", "embedding_model": "", "embedding_api_key": "",
        "rerank_base_url": "", "rerank_model": "", "rerank_api_key": "",
    })
    value.base_config = value.config
    yield value
    value.close()


@pytest.fixture
def client(services):
    app = FastAPI()
    app.state.services = services
    app.include_router(admin_router)
    app.include_router(api_router)
    with TestClient(app) as value:
        yield value


@pytest.fixture
def ai_requests(monkeypatch):
    requests = []
    original = openai.OpenAI
    original_client = httpx.Client

    def handle(request):
        body = json.loads(request.content)
        requests.append((str(request.url), request.headers["authorization"], body))
        if request.url.path.endswith("/embeddings"):
            return httpx.Response(200, json={"object": "list", "data": [
                {"object": "embedding", "index": index, "embedding": [1.0, 0.0, 0.0]}
                for index in range(len(body["input"]))
            ], "model": body["model"], "usage": {"prompt_tokens": 1, "total_tokens": 1}})
        if request.url.path.endswith("/rerank"):
            return httpx.Response(200, json={"results": [{"index": 0, "relevance_score": 0.9}]})
        return httpx.Response(200, json={"id": "chat", "object": "chat.completion", "created": 1,
            "model": body["model"], "choices": [{"index": 0, "finish_reason": "stop",
                "message": {"role": "assistant", "content": "answer"}}]})

    def factory(**kwargs):
        kwargs["http_client"] = MockClient()
        return original(**kwargs)

    class MockClient(original_client):
        def __init__(self, **kwargs):
            kwargs["transport"] = httpx.MockTransport(handle)
            super().__init__(**kwargs)

    monkeypatch.setattr(openai, "OpenAI", factory)
    monkeypatch.setattr(httpx, "Client", MockClient)
    return requests


def configure(client, **extra):
    body = {
        "llmBaseUrl": "https://llm.example/v1", "llmModel": "admin-chat", "llmApiKey": "chat-key-12345",
        "embeddingBaseUrl": "https://embedding.example/v1", "embeddingModel": "admin-embedding",
        "embeddingApiKey": "embedding-key-12345", "embeddingDim": None,
        "rerankBaseUrl": "https://rerank.example/v1", "rerankModel": "admin-rerank", "rerankApiKey": "rerank-key-12345",
    } | extra
    return client.put("/admin/ai-config", headers={"X-Service-Secret": "service-secret"}, json=body)


def test_repeated_configuration_does_not_reload_unchanged_trust_bundle(client, services, ai_requests, monkeypatch):
    context = httpx.create_ssl_context()
    tls_calls = []
    release = threading.Event()
    finished = threading.Event()
    def certificate_loading(*args, **kwargs):
        tls_calls.append(time.monotonic())
        if len(tls_calls) > 1:
            try:
                assert release.wait(5)
            finally:
                finished.set()
        return context
    monkeypatch.delenv("SSL_CERT_FILE", raising=False)
    monkeypatch.delenv("SSL_CERT_DIR", raising=False)
    monkeypatch.setattr(ssl, "create_default_context", certificate_loading)
    cache = getattr(embedding_module, "_shared_probe_ssl_context", None)
    if cache:
        cache.cache_clear()
    try:
        first = configure(client)
        assert first.status_code == 200
        second = configure(client, embeddingModel="replacement")
        assert second.status_code == 200
        assert len(ai_requests) == 2
        assert len(tls_calls) == 1
        assert services.config.embedding_model == "replacement"
    finally:
        release.set()
        if len(tls_calls) > 1:
            assert finished.wait(2)
        if cache:
            cache.cache_clear()


@pytest.fixture
def local_embeddings():
    """真实本机 HTTP 服务验证 SDK 传输和总时限，不访问外部模型。"""
    state = {"dim": 7, "status": 200, "delay": 0, "requests": [], "data": None}

    class Handler(BaseHTTPRequestHandler):
        def do_POST(self):
            body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            state["requests"].append((self.path, self.headers.get("Authorization"), body))
            time.sleep(state["delay"])
            data = state["data"] if state["data"] is not None else [
                {"object": "embedding", "index": 0, "embedding": [1.0] * state["dim"]}
            ]
            content = json.dumps({"object": "list", "data": data, "model": body["model"],
                                  "usage": {"prompt_tokens": 1, "total_tokens": 1}}).encode()
            self.send_response(state["status"])
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(content)))
            self.end_headers()
            try:
                self.wfile.write(content)
            except (BrokenPipeError, ConnectionResetError):
                pass

        def log_message(self, *_):
            pass

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    server.daemon_threads = True
    worker = threading.Thread(target=server.serve_forever, daemon=True)
    worker.start()
    state["url"] = f"http://127.0.0.1:{server.server_address[1]}/v1"
    try:
        yield state
    finally:
        server.shutdown()
        server.server_close()
        worker.join(timeout=2)


def configure_local(client, local_embeddings, **extra):
    body = {"embeddingBaseUrl": local_embeddings["url"], "embeddingModel": "local-model",
            "embeddingApiKey": "local-probe-key"} | extra
    return client.put("/admin/ai-config", headers={"X-Service-Secret": "service-secret"}, json=body)


def test_local_api_detects_dimensions_and_model_change_survives_restart(client, services, local_embeddings, monkeypatch):
    response = configure_local(client, local_embeddings)
    assert response.status_code == 200, response.text
    assert response.json()["embeddingDim"] == 7
    assert services.embedder.dim == 7
    assert AiConfigStore(services.config.runtime_config_path).load()["embedding_dim"] == 7
    local_embeddings["dim"] = 11
    response = configure_local(client, local_embeddings, embeddingModel="replacement", embeddingDim=None)
    assert response.status_code == 200, response.text
    assert response.json()["embeddingDim"] == 11
    assert services.config.embedding_dim == services.pipeline.embedder.dim == 11
    assert len(local_embeddings["requests"]) == 2
    for path, authorization, body in local_embeddings["requests"]:
        assert path == "/v1/embeddings"
        assert authorization == "Bearer local-probe-key"
        assert body["input"] == ["EasyShare embedding dimension probe"]
        assert body["encoding_format"] == "float"
        assert "dimensions" not in body
    monkeypatch.setattr("app.services.RustFSStorage", lambda **kwargs: FakeStorage())
    restarted = build_services(services.base_config)
    try:
        assert restarted.config.embedding_dim == restarted.embedder.dim == 11
        assert len(local_embeddings["requests"]) == 2
        assert restarted.embedder.embed(["document"])[0] == [1.0] * 11
    finally:
        restarted.close()


@pytest.mark.parametrize("delay,status", [(4.5, 200), (0, 500)])
def test_local_probe_failure_keeps_effective_config_components_and_overlay(client, services, local_embeddings, delay, status):
    assert configure_local(client, local_embeddings).status_code == 200
    before = (services.config, services.embedder, services.vector_store, services.orchestrator)
    saved = AiConfigStore(services.config.runtime_config_path).load()
    local_embeddings.update(delay=delay, status=status)
    started = time.monotonic()
    response = configure_local(client, local_embeddings, embeddingModel="failure-candidate")
    elapsed = time.monotonic() - started
    assert response.status_code == 409
    assert "无法自动识别" in response.text
    assert "local-probe-key" not in response.text
    # 网络请求由总时限三秒终止，余量仅用于本机调度和响应序列化。
    assert elapsed < 3.8
    assert len(local_embeddings["requests"]) == 2
    assert (services.config, services.embedder, services.vector_store, services.orchestrator) == before
    assert AiConfigStore(services.config.runtime_config_path).load() == saved


def test_explicit_legacy_dimension_is_checked_against_real_response(client, services, local_embeddings):
    response = configure_local(client, local_embeddings, embeddingDim=3)
    assert response.status_code == 409
    assert "实际输出 7 维" in response.text
    assert AiConfigStore(services.config.runtime_config_path).load() == {}
    assert isinstance(services.embedder, HashEmbedder)
    assert configure_local(client, local_embeddings, embeddingDim=7).status_code == 200


@pytest.mark.parametrize("data", [[], [{"index": 0, "embedding": []}],
    [{"index": 1, "embedding": [1.0]}], [{"index": 0}],
    [{"index": 0, "embedding": [1.0]}, {"index": 1, "embedding": [1.0, 2.0]}]])
def test_invalid_probe_vectors_cannot_create_an_index(client, services, local_embeddings, data):
    local_embeddings["data"] = data
    assert configure_local(client, local_embeddings).status_code == 409
    assert AiConfigStore(services.config.runtime_config_path).load() == {}
    assert isinstance(services.embedder, HashEmbedder)


def test_first_semantic_configuration_with_existing_hash_vectors_rejects_before_network(client, services, local_embeddings):
    services.vector_store.replace_doc("existing", [{"id": "existing:0", "doc_id": "existing",
        "text": "kept", "embedding": [1.0] * 32}])
    assert configure_local(client, local_embeddings).status_code == 409
    assert local_embeddings["requests"] == []
    assert services.vector_store.count() == 1
    assert AiConfigStore(services.config.runtime_config_path).load() == {}


def test_probe_call_deadline_includes_slow_dns(services, local_embeddings, monkeypatch):
    original = socket.getaddrinfo
    hostname = "embedding-probe.easyshare.test"
    monkeypatch.setenv("NO_PROXY", hostname)
    dns_finished = threading.Event()

    def delayed_dns(host, *args, **kwargs):
        if host == hostname.encode() or host == hostname:
            time.sleep(5)
            try:
                return original("127.0.0.1", *args, **kwargs)
            finally:
                dns_finished.set()
        return original(host, *args, **kwargs)

    monkeypatch.setattr(socket, "getaddrinfo", delayed_dns)
    candidate = services.config.model_copy(update={
        "embedding_base_url": local_embeddings["url"].replace("127.0.0.1", hostname),
        "embedding_model": "slow-dns", "embedding_api_key": "local-probe-key",
    })
    started = time.monotonic()
    with pytest.raises(ValueError):
        discover_embedding_dim(candidate)
    elapsed = time.monotonic() - started
    print(f"cold DNS failure returned after {elapsed:.3f}s")
    assert dns_finished.wait(6), "延迟 DNS 线程没有退出"
    assert elapsed < 3.8


def test_probe_response_over_4mib_cannot_replace_configuration(client, services, local_embeddings, monkeypatch):
    original_client = httpx.Client
    chunks_read = []

    class OversizedStream(httpx.SyncByteStream):
        def __iter__(self):
            for index in range(12):
                chunks_read.append(index)
                yield b"x" * (512 * 1024)

    class OversizedClient(original_client):
        def __init__(self, **kwargs):
            kwargs["transport"] = httpx.MockTransport(
                lambda _: httpx.Response(200, stream=OversizedStream())
            )
            super().__init__(**kwargs)

    monkeypatch.setattr(httpx, "Client", OversizedClient)
    response = configure_local(client, local_embeddings)
    assert response.status_code == 409
    assert "4MiB" in response.text
    assert chunks_read == list(range(9))
    assert AiConfigStore(services.config.runtime_config_path).load() == {}
    assert isinstance(services.embedder, HashEmbedder)


def test_slow_dns_uses_bounded_capacity_and_releases_it(services, local_embeddings, monkeypatch):
    original = socket.getaddrinfo
    hostname = "embedding-capacity.easyshare.test"
    monkeypatch.setenv("NO_PROXY", hostname)
    # 这里验证真实 DNS 的容量与释放；冷证书加载的总时限由独立用例覆盖。
    tls_context = httpx.create_ssl_context()
    monkeypatch.setattr(httpx, "create_ssl_context", lambda *args, **kwargs: tls_context)
    release = threading.Event()
    both_started = threading.Event()
    lock = threading.Lock()
    dns_calls = []

    def blocked_dns(host, *args, **kwargs):
        if host == hostname.encode() or host == hostname:
            with lock:
                dns_calls.append(threading.current_thread().name)
                if len(dns_calls) == 2:
                    both_started.set()
            assert release.wait(6), "受控 DNS 没有收到释放信号"
            return original("127.0.0.1", *args, **kwargs)
        return original(host, *args, **kwargs)

    monkeypatch.setattr(socket, "getaddrinfo", blocked_dns)
    candidate = services.config.model_copy(update={
        "embedding_base_url": local_embeddings["url"].replace("127.0.0.1", hostname),
        "embedding_model": "bounded-dns", "embedding_api_key": "local-probe-key",
    })
    with ThreadPoolExecutor(max_workers=2) as callers:
        first = callers.submit(discover_embedding_dim, candidate)
        second = callers.submit(discover_embedding_dim, candidate)
        try:
            assert both_started.wait(2.5), "两个探测没有进入真实 DNS"
            started = time.monotonic()
            for _ in range(4):
                with pytest.raises(ValueError, match="仍在等待"):
                    discover_embedding_dim(candidate)
            assert time.monotonic() - started < 0.5
            assert len(dns_calls) == 2
            assert len(set(dns_calls)) == 2
        finally:
            release.set()
        assert first.result(timeout=4) == 7
        assert second.result(timeout=4) == 7
    assert discover_embedding_dim(candidate) == 7
    assert len(dns_calls) == 3


def test_environment_proxies_do_not_repeat_slow_certificate_loading(services, local_embeddings, monkeypatch):
    context = httpx.create_ssl_context()
    embedding_module._shared_probe_ssl_context.cache_clear()

    def slow_certificate_loading(*args, **kwargs):
        time.sleep(1.2)
        return context

    monkeypatch.setattr(ssl, "create_default_context", slow_certificate_loading)
    monkeypatch.setenv("HTTP_PROXY", "http://127.0.0.1:1")
    monkeypatch.setenv("HTTPS_PROXY", "http://127.0.0.1:2")
    monkeypatch.setenv("ALL_PROXY", "http://127.0.0.1:3")
    monkeypatch.setenv("NO_PROXY", "127.0.0.1")
    candidate = services.config.model_copy(update={"embedding_base_url": local_embeddings["url"],
        "embedding_model": "proxy-tls", "embedding_api_key": "local-probe-key"})
    started = time.monotonic()
    assert discover_embedding_dim(candidate) == 7
    assert time.monotonic() - started < 3.8


def test_no_ai_keys_can_boot_and_admin_config_remains_accessible(tmp_path, monkeypatch):
    storage = FakeStorage()
    storage.check_ready = lambda: None
    monkeypatch.setattr("app.services.RustFSStorage", lambda **kwargs: storage)
    config = Settings(_env_file=None, ocr_enabled=False, asr_enabled=False,
        llm_api_key="", embedding_api_key="", rerank_api_key="",
        control_plane_service_secret="service-secret", runtime_config_path=str(tmp_path / "runtime.json"),
        job_store_path=str(tmp_path / "jobs.db"), auth_db_path=str(tmp_path / "auth.db"),
        vector_store_path=str(tmp_path / "vectors.json"), query_log_path=str(tmp_path / "query.db"))
    services = build_services(config)
    try:
        app = FastAPI()
        app.state.services = services
        app.include_router(admin_router)
        app.include_router(api_router)
        with TestClient(app) as client:
            assert client.get("/ready").status_code == 200
            assert services.generator is None
            assert isinstance(services.embedder, HashEmbedder)
            assert client.put("/admin/ai-config", headers={"X-Service-Secret": "service-secret"}, json={}).status_code == 200
    finally:
        services.close()


def test_first_configuration_is_used_by_real_model_clients(client, services, ai_requests):
    services.meetings = SimpleNamespace(summarizer=MeetingSummarizer("", "", ""), shutdown=lambda: None)
    response = configure(client)
    assert response.status_code == 200
    assert response.json()["applied"] == ["llm", "embedding", "rerank"]
    assert response.json()["embeddingDim"] == 3
    assert "chat-key-12345" not in response.text
    assert isinstance(services.embedder, OpenAIEmbedder)
    assert services.generator.generate("question", [])['answer'] == "answer"
    assert services.orchestrator.multi_hop.judge.model == "admin-chat"
    assert services.pipeline.embedder.embed(["document"]) == [[1.0, 0.0, 0.0]]
    assert services.orchestrator.reranker.rerank("q", ["document"]) == [{"index": 0, "score": 0.9}]
    services.meetings.summarizer.ask_text("system", [{"role": "user", "content": "meeting"}])
    assert [body["model"] for _, _, body in ai_requests] == ["admin-embedding", "admin-chat", "admin-embedding", "admin-rerank", "admin-chat"]
    assert ai_requests[0][2]["input"] == ["EasyShare embedding dimension probe"]
    assert ai_requests[1][:2] == ("https://llm.example/v1/chat/completions", "Bearer chat-key-12345")
    assert ai_requests[2][:2] == ("https://embedding.example/v1/embeddings", "Bearer embedding-key-12345")
    count = len(ai_requests)
    response = client.put("/admin/ai-config", headers={"X-Service-Secret": "service-secret"},
        json={"llmModel": "replacement-chat", "llmApiKey": ""})
    assert response.status_code == 200
    assert len(ai_requests) == count
    services.generator.generate("question", [])
    services.meetings.summarizer.ask_text("system", [{"role": "user", "content": "meeting"}])
    assert services.orchestrator.multi_hop.judge.model == "replacement-chat"
    assert [body["model"] for _, _, body in ai_requests[-2:]] == ["replacement-chat", "replacement-chat"]


def test_blank_keys_retain_all_server_keys_and_partial_update(client, services, ai_requests):
    assert configure(client).status_code == 200
    response = client.put("/admin/ai-config", headers={"X-Service-Secret": "service-secret"},
        json={"llmApiKey": "", "embeddingApiKey": "", "rerankApiKey": "", "asrEnabled": False})
    assert response.status_code == 200
    saved = AiConfigStore(services.config.runtime_config_path).load()
    assert saved["llm_api_key"] == "chat-key-12345"
    assert saved["embedding_api_key"] == "embedding-key-12345"
    assert saved["rerank_api_key"] == "rerank-key-12345"
    assert saved["embedding_model"] == "admin-embedding"


def test_configured_reranker_is_used_by_default_production_retrieval(client, services, ai_requests):
    assert configure(client).status_code == 200
    services.vector_store.replace_doc("existing", [{"id": "existing:0", "doc_id": "existing", "text": "question", "embedding": [1, 0, 0]}])
    outcome = services.orchestrator.retrieve("question", top_k=1)
    assert outcome.strategy == "hybrid_rerank"
    assert ai_requests[-1][0] == "https://rerank.example/v1/rerank"
    assert ai_requests[-1][2]["model"] == "admin-rerank"


@pytest.mark.parametrize("strategy", ["vector", "multi_hop"])
def test_admin_model_configuration_keeps_explicit_retrieval_strategy(client, services, ai_requests, strategy):
    services.config = services.config.model_copy(update={"query_strategy": strategy})
    services.base_config = services.config
    assert configure(client).status_code == 200
    assert services.orchestrator.strategy == strategy


@pytest.mark.parametrize("field,value", [("embeddingModel", "different"), ("embeddingDim", 4),
    ("embeddingBaseUrl", "https://other.example/v1")])
def test_existing_vectors_reject_incompatible_configuration_without_persisting(client, services, ai_requests, field, value):
    assert configure(client).status_code == 200
    services.vector_store.replace_doc("existing", [{"id": "existing:0", "doc_id": "existing", "text": "kept", "embedding": [1, 0, 0]}])
    before = AiConfigStore(services.config.runtime_config_path).load()
    count = len(ai_requests)
    response = configure(client, **{field: value})
    assert response.status_code == 409
    assert AiConfigStore(services.config.runtime_config_path).load() == before
    assert services.vector_store.count() == 1
    assert services.embedder.model == "admin-embedding"
    assert len(ai_requests) == count


def test_running_ingestion_blocks_space_change_but_allows_key_rotation(client, services, ai_requests):
    assert configure(client).status_code == 200
    count = len(ai_requests)
    services.job_runner.active.add("running")
    assert configure(client, embeddingModel="different").status_code == 409
    assert configure(client, embeddingApiKey="rotated-key-67890").status_code == 200
    assert len(ai_requests) == count
    services.embedder.embed(["q"])
    assert ai_requests[-1][1] == "Bearer rotated-key-67890"
    services.job_runner.active.clear()


def test_admin_channel_rejects_missing_or_wrong_service_secret(client, services):
    for headers in ({}, {"X-Service-Secret": "wrong"}):
        assert client.put("/admin/ai-config", headers=headers, json={"llmModel": "bad"}).status_code == 403
    assert AiConfigStore(services.config.runtime_config_path).load() == {}


def test_saved_admin_models_survive_restart_without_deployment_ai_keys(client, services, ai_requests, monkeypatch):
    assert configure(client).status_code == 200
    monkeypatch.setattr("app.services.RustFSStorage", lambda **kwargs: FakeStorage())
    restarted = build_services(services.base_config)
    try:
        assert restarted.config.embedding_dim == 3
        assert restarted.config.embedding_api_key == "embedding-key-12345"
        restarted.generator.generate("question", [])
        restarted.embedder.embed(["document"])
        assert [body["model"] for _, _, body in ai_requests[-2:]] == ["admin-chat", "admin-embedding"]
        assert restarted.orchestrator.strategy == "hybrid_rerank"
    finally:
        restarted.close()


@pytest.mark.parametrize("has_records", [False, True])
def test_milvus_dimension_change_recreates_only_empty_schema(has_records, monkeypatch):
    # 未安装 pymilvus 的开发环境仍能验证 schema 保护行为。
    monkeypatch.setattr("app.kb.milvus_store.DataType", SimpleNamespace(VARCHAR="varchar", JSON="json", FLOAT_VECTOR="vector"), raising=False)
    store = MilvusVectorStore.__new__(MilvusVectorStore)
    store.collection_name = "test"
    store.dim = 3
    client = Mock()
    client.has_collection.return_value = True
    client.describe_collection.return_value = {"fields": [{"name": "embedding", "params": {"dim": 1024}}]}
    client.query.return_value = [{"id": "existing"}] if has_records else []
    store._client = client
    if has_records:
        with pytest.raises(ValueError):
            store._ensure_collection()
        client.drop_collection.assert_not_called()
    else:
        store._ensure_collection()
        client.drop_collection.assert_called_once_with("test")
        assert client.create_schema.return_value.add_field.call_args_list[-1].kwargs["dim"] == 3
