"""知识公开 API 的权限闭环；只替换控制面 HTTP 与对象存储边界。"""
import io
import json
import time
import hashlib
import urllib.request
from types import SimpleNamespace

import pytest

from fastapi.testclient import TestClient

from app.auth.sso import ControlPlaneSSO
from app.main import create_app
from tests.helpers import FakeStorage, make_services


@pytest.mark.parametrize("key", ["shared/policy.txt", "spaces/1001/policy.txt"])
def test_managed_source_never_falls_back_to_anonymous_shared(tmp_path, key):
    services = make_services(tmp_path, FakeStorage({key: b"secret policy"}))
    with TestClient(create_app(services)) as client:
        response = client.post("/documents/process", json={
            "file_id": "lab-name", "version_id": "v1", "object_key": key,
        })
        assert response.status_code == 403


def _control_plane(monkeypatch, services, content=b"policy secret travel"):
    state = {"role": "download", "version": "3", "key": "shared/policy.txt", "calls": [], "fail": False,
             "download": content, "signed_url": "http://object-store.test/shared/.content/immutable?signature=secret"}
    services.sso = ControlPlaneSSO("http://control-plane.test", client_id="knowledge-client", users=services.users)
    services.config.control_plane_service_secret = "source-service-secret"
    def urlopen(request, **kwargs):
        state["calls"].append((request.full_url, request.headers, json.loads(request.data) if request.data else None))
        if request.full_url == state["signed_url"]:
            assert request.get_header("Authorization") is None
            assert request.get_header("Clientid") is None
            assert request.get_header("X-service-secret") is None
            if state.get("download_error"):
                raise OSError("signed URL failed: signature=secret")
            if state.get("version_after_download"):
                state["version"] = state["version_after_download"]
            if state.get("revoke_after_download"):
                state["role"] = None
            return io.BytesIO(state["download"])
        if request.full_url.endswith("getInfo"):
            if request.get_header("Authorization") not in ("Bearer trusted-sso", "Bearer fixture-sso"):
                return io.BytesIO(json.dumps({"code": 401}).encode())
            data = {"user": {"userId": "2", "userName": "reader", "deptId": "10"}, "roles": [], "permissions": []}
        elif request.full_url.endswith("/mine"):
            data = {"knowledge": True}
        elif state["fail"]:
            raise OSError("control plane unavailable")
        elif request.full_url.endswith("/bind"):
            body = json.loads(request.data)
            if state["role"] is None or (body.get("action", "download") == "download" and state["role"] == "read"):
                return io.BytesIO(json.dumps({"code": 403}).encode())
            data = {"authority": "ruoyi", "fileId": "42", "versionId": state["version"], "objectKey": state["key"],
                    "bucket": services.config.rustfs_bucket, "sourceSha256": hashlib.sha256(content).hexdigest(),
                    "sourceBytes": len(content), "filename": "policy.txt"}
        elif request.full_url.endswith("/presign-source"):
            assert request.get_header("X-service-secret") == "source-service-secret"
            data = {"url": state["signed_url"], "fileId": "42", "versionId": state["version"],
                    "sourceSha256": hashlib.sha256(content).hexdigest(), "sourceBytes": len(content)}
            data.update(state.get("signed_overrides", {}))
        else:
            body = json.loads(request.data)
            data = [{"fileId": fid, "read": state["role"] is not None,
                     "download": state["role"] in ("download", "edit", "manage"),
                     "objectKey": state["key"]} for fid in body["fileIds"]]
        return io.BytesIO(json.dumps({"code": 200, "data": data}).encode())
    monkeypatch.setattr(urllib.request, "urlopen", urlopen)
    monkeypatch.setattr(urllib.request, "build_opener", lambda *args: SimpleNamespace(open=urlopen))
    return state


@pytest.mark.parametrize("strategy", ["hybrid_rerank", "multi_hop"])
def test_revocation_during_embedding_does_not_disclose_to_external_model(tmp_path, monkeypatch, strategy):
    from app.rag.multi_hop import MultiHopRetriever
    services = make_services(tmp_path, FakeStorage())
    state = _control_plane(monkeypatch, services)
    headers = {"Authorization": "Bearer trusted-sso"}
    external_calls = []
    class External:
        def rerank(self, question, texts, top_k):
            external_calls.append(texts)
            raise AssertionError("撤权正文不得发送给外部精排")
        def judge(self, question, records):
            external_calls.append(records)
            raise AssertionError("撤权正文不得发送给外部裁判")
    with TestClient(create_app(services)) as client:
        _wait(client, client.post("/documents/process-drive", json={"file_id": "42", "version_id": "3"}, headers=headers).json(), headers)
        embed = services.retriever.embedder.embed
        def revoke(texts):
            vectors = embed(texts)
            state["role"] = None
            return vectors
        monkeypatch.setattr(services.retriever.embedder, "embed", revoke)
        services.orchestrator.strategy = strategy
        services.orchestrator.reranker = External()
        if strategy == "multi_hop":
            services.orchestrator.multi_hop = MultiHopRetriever(retriever=services.retriever,
                bm25=services.orchestrator.bm25, judge=External(), max_hops=2)
        response = client.post("/query", json={"question": "policy", "mode": "search"}, headers=headers)
        assert response.status_code == 200
        assert response.json()["contexts"] == []
        assert external_calls == []


@pytest.mark.parametrize("legacy_content", [None, b"obsolete logical object"])
@pytest.mark.parametrize("logical_key", ["shared/policy.txt", "users/2/policy.txt", "personal/2/policy.txt", "spaces/1001/policy.txt"])
def test_published_drive_source_uses_signed_content_pointer(tmp_path, monkeypatch, legacy_content, logical_key):
    content = b"published immutable content"
    storage = FakeStorage({logical_key: legacy_content} if legacy_content else {})
    services = make_services(tmp_path, storage)
    state = _control_plane(monkeypatch, services, content)
    state["key"] = logical_key
    headers = {"Authorization": "Bearer trusted-sso"}
    with TestClient(create_app(services), raise_server_exceptions=False) as client:
        response = client.post("/documents/process-drive", json={"file_id": "42", "version_id": "3"}, headers=headers)
        assert response.status_code == 202, response.text
        job = _wait(client, response.json(), headers)
        source = client.get(f"/documents/{job['file_id']}/versions/{job['version_id']}/source", headers=headers)
        assert source.content == content
        assert any(url.endswith("/presign-source") and body == {"fileId": "42", "expectedVersionId": "3"}
                   for url, _, body in state["calls"])
        assert not any("/drive/presign-get" in url for url, _, _ in state["calls"])
        assert all(headers.get("X-service-secret") == "source-service-secret" if url.endswith("/presign-source")
                   else "X-service-secret" not in headers for url, headers, _ in state["calls"])
        assert all(b"signature=secret" not in value for value in storage.objects.values())


@pytest.mark.parametrize("key", [".content/private.txt", "nested/.CONTENT/private.txt",
    "shared/.uploads/staging.txt", "users/2/.versions/old.txt", "personal/2/policy.txt"])
def test_internal_or_personal_source_cannot_enter_unbound(tmp_path, key):
    services = make_services(tmp_path, FakeStorage({key: b"private internal object"}))
    with TestClient(create_app(services)) as client:
        response = client.post("/documents/process", json={"file_id": "untrusted", "version_id": "v1", "object_key": key})
        assert response.status_code == 403, response.text
        assert services.job_store.list_recent() == []


@pytest.mark.parametrize("fault, status", [("digest", 409), ("unreachable", 503),
    ("version", 403), ("revocation", 403), ("scheme", 503), ("too_large", 413)])
def test_signed_source_failure_never_uses_logical_object_fallback(tmp_path, monkeypatch, fault, status):
    content = b"correct original content"
    storage = FakeStorage({"shared/policy.txt": content})
    services = make_services(tmp_path, storage)
    state = _control_plane(monkeypatch, services, content)
    if fault == "digest":
        state["download"] = b"x" * len(content)
    elif fault == "unreachable":
        state["download_error"] = True
    elif fault == "version":
        state["version_after_download"] = "4"
    elif fault == "revocation":
        state["revoke_after_download"] = True
    elif fault == "scheme":
        state["signed_url"] = "file:///private-secret"
    else:
        services.config.max_source_bytes = 64
        state["download"] = b"x" * 65
    with TestClient(create_app(services)) as client:
        response = client.post("/documents/process-drive", json={"file_id": "42", "version_id": "3"},
            headers={"Authorization": "Bearer trusted-sso"})
        assert response.status_code == status, response.text
        assert "signature=secret" not in response.text
        assert services.job_store.list_recent() == []
        assert not any(key.startswith("derived/") for key in storage.objects)


@pytest.mark.parametrize("overrides", [{"fileId": "43"}, {"fileId": 42}, {"versionId": "4"},
    {"sourceSha256": "0" * 64}, {"sourceBytes": 0}, {"sourceBytes": True}])
def test_internal_signed_source_binding_must_match_before_download(tmp_path, monkeypatch, overrides):
    services = make_services(tmp_path, FakeStorage({"shared/policy.txt": b"policy secret travel"}))
    state = _control_plane(monkeypatch, services)
    state["signed_overrides"] = overrides
    with TestClient(create_app(services)) as client:
        response = client.post("/documents/process-drive", json={"file_id": "42", "version_id": "3"},
            headers={"Authorization": "Bearer trusted-sso"})
        assert response.status_code == 409, response.text
        assert all(url != state["signed_url"] for url, _, _ in state["calls"])
        assert services.job_store.list_recent() == []
        assert not any(key.startswith("derived/") for key in services.storage.objects)


@pytest.mark.parametrize("address", ["file:///private-secret", "http://user:password@store.test/source",
    "http://@store.test/source", "http://store.test/source#fragment", " http://store.test/source",
    "http://store.test/sour\nce", "https:///missing-host", "http://store.test:bad/source", None, 42])
def test_invalid_source_url_cannot_receive_control_plane_credentials(tmp_path, monkeypatch, address):
    services = make_services(tmp_path)
    state = _control_plane(monkeypatch, services)
    state["signed_overrides"] = {"url": address}
    with TestClient(create_app(services)) as client:
        response = client.post("/documents/process-drive", json={"file_id": "42", "version_id": "3"},
            headers={"Authorization": "Bearer trusted-sso"})
        assert response.status_code == 503, response.text
        assert all(url.startswith("http://control-plane.test/") for url, _, _ in state["calls"])
        assert services.job_store.list_recent() == []


def test_internal_source_requires_service_secret_before_request(tmp_path, monkeypatch):
    services = make_services(tmp_path)
    state = _control_plane(monkeypatch, services)
    services.config.control_plane_service_secret = ""
    with TestClient(create_app(services)) as client:
        response = client.post("/documents/process-drive", json={"file_id": "42", "version_id": "3"},
            headers={"Authorization": "Bearer trusted-sso"})
        assert response.status_code == 403, response.text
        assert not any(url.endswith("/presign-source") for url, _, _ in state["calls"])
        assert services.job_store.list_recent() == []


def _wait(client, job, headers):
    for _ in range(200):
        response = client.get(f"/jobs/{job['id']}", headers=headers)
        assert response.status_code == 200, response.text
        result = response.json()
        if result["status"] in ("completed", "failed"):
            assert result["status"] == "completed", result
            return result
        time.sleep(.01)
    raise AssertionError("processing did not complete")


def test_drive_process_freezes_verified_source_before_worker_and_download(tmp_path, monkeypatch):
    content = b"policy secret travel"
    storage = FakeStorage({"shared/policy.txt": content})
    services = make_services(tmp_path, storage)
    state = _control_plane(monkeypatch, services, content)
    headers = {"Authorization": "Bearer trusted-sso"}
    with TestClient(create_app(services)) as client:
        response = client.post("/documents/process-drive", json={"file_id": "42", "version_id": "3"}, headers=headers)
        assert response.status_code == 202, response.text
        job = _wait(client, response.json(), headers)
        assert job["file_id"] == "drive-42"
        storage.objects["shared/policy.txt"] = b"replaced unrelated body"
        source = client.get(f"/documents/{job['file_id']}/versions/{job['version_id']}/source", headers=headers)
        assert source.status_code == 200, source.text
        assert source.content == content
        view = client.get(f"/documents/{job['file_id']}/versions/{job['version_id']}/view", headers=headers)
        assert view.json()["manifest"]["source_binding"]["file_id"] == "42"
        assert any(body == {"fileId": "42", "expectedVersionId": "3"} for _, _, body in state["calls"])


def test_read_role_searches_and_views_but_cannot_download_source(tmp_path, monkeypatch):
    services = make_services(tmp_path, FakeStorage({"shared/policy.txt": b"policy secret travel"}))
    state = _control_plane(monkeypatch, services)
    headers = {"Authorization": "Bearer trusted-sso"}
    with TestClient(create_app(services)) as client:
        job = _wait(client, client.post("/documents/process-drive", json={"file_id": "42", "version_id": "3"}, headers=headers).json(), headers)
        state["role"] = "read"
        base = f"/documents/{job['file_id']}/versions/{job['version_id']}"
        assert client.get(base + "/view", headers=headers).status_code == 200
        assert client.get(base + "/artifacts/clean.md", headers=headers).status_code == 200
        assert client.get(base + "/source", headers=headers).status_code == 403
        assert client.post("/query", json={"question": "policy", "mode": "search"}, headers=headers).json()["contexts"]
        assert client.get("/documents", headers=headers).json()["documents"][0]["can_download"] is False


@pytest.mark.parametrize("key", ["shared/policy.txt", "spaces/1001/policy.txt"])
def test_revocation_immediately_removes_query_list_view_and_artifacts(tmp_path, monkeypatch, key):
    services = make_services(tmp_path, FakeStorage({key: b"policy secret travel"}))
    state = _control_plane(monkeypatch, services)
    state["key"] = key
    headers = {"Authorization": "Bearer trusted-sso"}
    with TestClient(create_app(services)) as client:
        job = _wait(client, client.post("/documents/process-drive", json={"file_id": "42", "version_id": "3"}, headers=headers).json(), headers)
        assert client.post("/query", json={"question": "policy"}, headers=headers).json()["contexts"]
        state["role"] = None
        assert client.post("/query", json={"question": "policy"}, headers=headers).json()["contexts"] == []
        assert client.get("/documents", headers=headers).json()["documents"] == []
        for suffix in ("view", "source", "artifacts", "artifacts/document.json"):
            assert client.get(f"/documents/{job['file_id']}/versions/{job['version_id']}/{suffix}", headers=headers).status_code == 403
        assert client.get(f"/jobs/{job['id']}", headers=headers).status_code == 403


def test_legacy_managed_manifest_migrates_only_with_matching_server_digest(tmp_path, monkeypatch):
    content = b"policy secret travel"
    storage = FakeStorage({"source/legacy.txt": content, "shared/policy.txt": content})
    services = make_services(tmp_path, storage)
    state = _control_plane(monkeypatch, services)
    headers = {"Authorization": "Bearer trusted-sso"}
    with TestClient(create_app(services)) as client:
        job = _wait(client, client.post("/documents/process", json={"file_id": "legacy", "version_id": "v1", "object_key": "source/legacy.txt"}, headers=headers).json(), headers)
        # 模拟升级前已有受管来源、但无控制面绑定的产物和索引。
        key = "derived/legacy/v1/manifest.json"
        manifest = json.loads(storage.objects[key]); manifest["object_key"] = "shared/policy.txt"
        storage.objects[key] = json.dumps(manifest).encode()
        records = services.vector_store.get_doc("legacy")
        for record in records: record["metadata"]["object_key"] = "shared/policy.txt"
        services.vector_store.replace_doc("legacy", records)
        base = "/documents/legacy/versions/v1"
        view = client.get(base + "/view", headers=headers)
        assert view.status_code == 200, view.text
        assert view.json()["manifest"]["source_binding"]["file_id"] == "42"
        state["key"] = "shared/renamed.txt"
        storage.objects["shared/policy.txt"] = b"unrelated new contents"
        assert client.get(base + "/source", headers=headers).content == content
        state["role"] = None
        assert client.post("/query", json={"question": "policy"}, headers=headers).json()["contexts"] == []


def test_local_same_name_cannot_impersonate_sso_legacy_owner(tmp_path, monkeypatch):
    services = make_services(tmp_path, FakeStorage({"source/policy.txt": b"policy secret travel"}))
    _control_plane(monkeypatch, services)
    services.users.create_user("reader", "password")
    local, _ = services.users.issue_token("reader")
    trusted = {"Authorization": "Bearer trusted-sso"}
    with TestClient(create_app(services)) as client:
        job = _wait(client, client.post("/documents/process", json={"file_id": "sso-private", "version_id": "v1", "object_key": "source/policy.txt"}, headers=trusted).json(), trusted)
        local_headers = {"Authorization": f"Bearer {local}"}
        assert client.get(f"/documents/{job['file_id']}/versions/v1/view", headers=local_headers).status_code == 401
        assert client.post("/query", json={"question": "policy"}, headers=local_headers).status_code == 401


def test_text_or_untrusted_process_cannot_replace_bound_drive_document(tmp_path, monkeypatch):
    services = make_services(tmp_path, FakeStorage({"shared/policy.txt": b"policy secret travel", "source/mine.txt": b"attacker text"}))
    _control_plane(monkeypatch, services)
    headers = {"Authorization": "Bearer trusted-sso"}
    with TestClient(create_app(services)) as client:
        job = _wait(client, client.post("/documents/process-drive", json={"file_id": "42", "version_id": "3"}, headers=headers).json(), headers)
        response = client.post("/ingest", json={"source": "text", "content": "attacker text", "doc_id": job["file_id"]}, headers=headers)
        assert response.status_code == 403
        response = client.post("/documents/process", json={"file_id": job["file_id"], "version_id": "v999", "object_key": "source/mine.txt", "force": True}, headers=headers)
        assert response.status_code == 403
        assert "attacker" not in client.post("/query", json={"question": "policy"}, headers=headers).text


def test_public_ingestion_cannot_launder_managed_or_derived_source_keys(tmp_path):
    secrets = {"shared/private.txt": b"secret", "users/1/private.txt": b"secret", "derived/drive-42/v3/source": b"secret",
               "./shared/private.txt": b"secret", "source/../shared/private.txt": b"secret", "spaces/1001/private.txt": b"secret"}
    services = make_services(tmp_path, FakeStorage(secrets))
    with TestClient(create_app(services)) as client:
        for key in secrets:
            ingest = client.post("/ingest", json={"source": "rustfs", "key": key})
            assert ingest.status_code == 403, (key, ingest.text)
            process = client.post("/documents/process", json={"file_id": "mine", "version_id": "v1", "object_key": key})
            assert process.status_code == 403, (key, process.text)
