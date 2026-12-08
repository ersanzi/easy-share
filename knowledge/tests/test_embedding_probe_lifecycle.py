"""维度探测的 TLS 生命周期与总体时限边界。"""
import os
import ssl
import threading
import time

import httpx
import pytest

from app.config import Settings
from app.kb import embedder


def test_repeated_probe_reuses_prepared_default_trust_context(monkeypatch):
    context = httpx.create_ssl_context()
    release = threading.Event()
    finished = threading.Event()
    tls_calls = []
    requests = []
    original_client = httpx.Client
    # 当前机器的代理仍按正常客户端设置处理；传输夹具仅替换真正的网络边界。
    class MockClient(original_client):
        def __init__(self, **kwargs):
            kwargs["transport"] = httpx.MockTransport(lambda request: (
                requests.append(time.monotonic()) or httpx.Response(200,
                    json={"data": [{"index": 0, "embedding": [1.0, 0.0, 0.0]}]})))
            super().__init__(**kwargs)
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
    monkeypatch.setattr(httpx, "Client", MockClient)
    cache = getattr(embedder, "_shared_probe_ssl_context", None)
    if cache:
        cache.cache_clear()
    config = Settings(_env_file=None, embedding_base_url="https://probe.invalid/v1",
                      embedding_model="fixture", embedding_api_key="fixture")
    try:
        assert embedder.discover_embedding_dim(config) == 3
        assert embedder.discover_embedding_dim(config) == 3
        assert len(requests) == 2
        assert len(tls_calls) == 1
    finally:
        release.set()
        if len(tls_calls) > 1:
            assert finished.wait(2)
        if cache:
            cache.cache_clear()


@pytest.mark.parametrize("environment", ["SSL_CERT_FILE", "SSL_CERT_DIR"])
def test_custom_ca_is_reloaded_even_when_path_is_unchanged(monkeypatch, environment):
    context = httpx.create_ssl_context()
    calls = []
    monkeypatch.setenv(environment, "fixture-custom-ca")
    monkeypatch.setattr(httpx, "create_ssl_context", lambda: calls.append(1) or context)
    assert embedder._probe_ssl_context() is context
    assert embedder._probe_ssl_context() is context
    assert len(calls) == 2


def test_default_bundle_replacement_invalidates_shared_context(monkeypatch, tmp_path):
    import certifi
    context = httpx.create_ssl_context()
    calls = []
    bundle = tmp_path / "roots.pem"
    bundle.write_bytes(b"first")
    monkeypatch.delenv("SSL_CERT_FILE", raising=False)
    monkeypatch.delenv("SSL_CERT_DIR", raising=False)
    monkeypatch.setattr(certifi, "where", lambda: str(bundle))
    monkeypatch.setattr(httpx, "create_ssl_context", lambda: calls.append(1) or context)
    embedder._shared_probe_ssl_context.cache_clear()
    try:
        embedder._probe_ssl_context()
        embedder._probe_ssl_context()
        assert len(calls) == 1
        state = bundle.stat()
        # 同路径、同长度替换也必须按修订时刻失效。
        bundle.write_bytes(b"other")
        os.utime(bundle, ns=(state.st_atime_ns, state.st_mtime_ns + 1_000_000))
        embedder._probe_ssl_context()
        assert len(calls) == 2
    finally:
        embedder._shared_probe_ssl_context.cache_clear()


def test_cold_trust_loading_is_still_inside_total_deadline(monkeypatch):
    context = httpx.create_ssl_context()
    release = threading.Event()
    finished = threading.Event()
    monkeypatch.delenv("SSL_CERT_FILE", raising=False)
    monkeypatch.delenv("SSL_CERT_DIR", raising=False)
    def blocked_loading(*args, **kwargs):
        try:
            assert release.wait(5)
            return context
        finally:
            finished.set()
    monkeypatch.setattr(httpx, "create_ssl_context", blocked_loading)
    embedder._shared_probe_ssl_context.cache_clear()
    candidate = Settings(_env_file=None, embedding_base_url="https://probe.invalid/v1",
                         embedding_model="fixture", embedding_api_key="fixture")
    started = time.monotonic()
    try:
        with pytest.raises(ValueError, match="无法自动识别"):
            embedder.discover_embedding_dim(candidate)
        assert time.monotonic() - started < 3.8
    finally:
        release.set()
        assert finished.wait(2)
        # 等工作线程完全退出再清理缓存，不能把受控延迟带入下一用例。
        deadline = time.monotonic() + 2
        while embedder._probe_slots._value != 2 and time.monotonic() < deadline:
            time.sleep(0.01)
        assert embedder._probe_slots._value == 2
        embedder._shared_probe_ssl_context.cache_clear()
