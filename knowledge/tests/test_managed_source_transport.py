"""真实本机 HTTP 边界验证：内网正文冻结及重定向时的凭据隔离。"""
import hashlib
import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from types import SimpleNamespace

import pytest
from fastapi import HTTPException

from app.auth.sso import ControlPlaneSSO
from app.rag.access import KnowledgeAccess
from tests.helpers import make_services


@pytest.fixture
def source_transport():
    content = b"immutable source downloaded through internal HTTP"
    state = {"content": content, "calls": [], "mode": "ok", "binding": {
        "authority": "ruoyi", "fileId": "42", "versionId": "3", "objectKey": "shared/policy.txt",
        "bucket": "easyshare", "sourceSha256": hashlib.sha256(content).hexdigest(),
        "sourceBytes": len(content), "filename": "policy.txt"}}

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, format, *args):
            pass

        def _capture(self, body=None):
            state["calls"].append((self.command, self.path,
                {key.lower(): value for key, value in self.headers.items()}, body))

        def _respond(self, body):
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def _redirect(self, code):
            self.send_response(code)
            self.send_header("Location", f"http://localhost:{self.server.server_port}/leaked")
            self.send_header("Content-Length", "0")
            self.end_headers()

        def do_POST(self):
            body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            self._capture(body)
            if self.path.endswith("/presign-source"):
                if state["mode"] == "control_redirect":
                    self._redirect(302)
                    return
                data = {key: state["binding"][key]
                    for key in ("fileId", "versionId", "sourceSha256", "sourceBytes")}
                data["url"] = state["base"] + "/source?X-Amz-Signature=transport-secret"
            else:
                data = state["binding"]
            self._respond(json.dumps({"code": 200, "data": data}).encode())

        def do_GET(self):
            self._capture()
            if state["mode"] == "source_redirect" and self.path.startswith("/source"):
                self._redirect(302)
                return
            self._respond(state["content"])

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    state["base"] = f"http://127.0.0.1:{server.server_port}"
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        yield state
    finally:
        server.shutdown()
        server.server_close()
        thread.join(timeout=5)


def _access(services, state):
    services.sso = ControlPlaneSSO(state["base"], client_id="knowledge-client", users=services.users)
    services.config.control_plane_service_secret = "internal-service-secret"
    state["binding"]["bucket"] = services.config.rustfs_bucket
    request = SimpleNamespace(state=SimpleNamespace(user={"authority": "ruoyi"},
        control_plane_token="user-jwt"))
    return KnowledgeAccess(services, request)


def test_real_internal_http_download_creates_verified_source_snapshot(tmp_path, source_transport):
    services = make_services(tmp_path)
    access = _access(services, source_transport)
    binding, _ = access.bind(file_id="42", version_id="3")
    snapshot = access.freeze(binding, "drive-42", "v3-test")
    assert snapshot == "derived/drive-42/v3-test/source"
    assert services.storage.read(snapshot) == source_transport["content"]
    assert services.storage.content_types[snapshot] == "application/octet-stream"
    source_transport["content"] = b"a replacement at the remote endpoint"
    assert services.storage.read(snapshot) != source_transport["content"]
    for method, path, headers, body in source_transport["calls"]:
        if path.endswith("/presign-source"):
            assert method == "POST"
            assert body == {"fileId": "42", "expectedVersionId": "3"}
            assert headers["authorization"] == "Bearer user-jwt"
            assert headers["clientid"] == "knowledge-client"
            assert headers["x-service-secret"] == "internal-service-secret"
        else:
            assert "x-service-secret" not in headers
        if method == "GET":
            assert "authorization" not in headers
            assert "clientid" not in headers
    assert all(b"transport-secret" not in body and b"internal-service-secret" not in body
        for body in services.storage.objects.values())


@pytest.mark.parametrize("mode, status", [("control_redirect", 403), ("source_redirect", 503)])
def test_real_http_redirect_cannot_forward_service_or_user_credentials(tmp_path, source_transport, mode, status):
    services = make_services(tmp_path)
    access = _access(services, source_transport)
    binding, _ = access.bind(file_id="42", version_id="3")
    source_transport["mode"] = mode
    with pytest.raises(HTTPException) as rejected:
        access.freeze(binding, "drive-42", "v3-test")
    assert rejected.value.status_code == status
    assert not any(path == "/leaked" for _, path, _, _ in source_transport["calls"])
    assert services.storage.objects == {}
    assert services.job_store.list_recent() == []
