"""向量化：可替换网关。配置了 OpenAI 兼容 embedding 服务时用真实语义向量；
未配置时退回 HashEmbedder 仅用于跑通管线（无语义能力）。"""
import hashlib
import json
import logging
import math
import os
import ssl
import threading
import time
from abc import ABC, abstractmethod
from concurrent.futures import ThreadPoolExecutor, TimeoutError as FutureTimeoutError
from functools import lru_cache

from app.config import Settings, settings

logger = logging.getLogger(__name__)
_probe_executor = ThreadPoolExecutor(max_workers=2, thread_name_prefix="embedding-probe")
_probe_slots = threading.BoundedSemaphore(2)
_probe_timeout = 3
_probe_max_bytes = 4 * 1024 * 1024


@lru_cache(maxsize=1)
def _shared_probe_ssl_context(bundle: str, modified_ns: int, size: int) -> ssl.SSLContext:
    """默认信任包未变时复用 TLS 资源，避免每次探测重复读证书耗尽预算。"""
    import httpx

    return httpx.create_ssl_context()


def _probe_ssl_context() -> ssl.SSLContext:
    import certifi
    import httpx

    # 自定义 CA 可能在原路径原位更新；保持逐次加载，不缓存管理员的信任裁决。
    if os.environ.get("SSL_CERT_FILE") or os.environ.get("SSL_CERT_DIR"):
        return httpx.create_ssl_context()
    bundle = certifi.where()
    state = os.stat(bundle)
    return _shared_probe_ssl_context(bundle, state.st_mtime_ns, state.st_size)


def discover_embedding_dim(config: Settings) -> int:
    """只发送固定探测文本；总时限三秒、无重试，不读取任何业务文档。"""
    deadline = time.monotonic() + _probe_timeout
    # DNS 无法由 HTTP 超时可靠取消；固定线程和无排队槽位限制后台资源。
    if not _probe_slots.acquire(blocking=False):
        raise ValueError("Embedding 探测仍在等待服务响应，请稍后重新保存")
    try:
        future = _probe_executor.submit(_probe_embedding_dim, config, deadline)
    except Exception:
        _probe_slots.release()
        raise
    future.add_done_callback(lambda _: _probe_slots.release())
    try:
        return future.result(timeout=max(0, deadline - time.monotonic()))
    except FutureTimeoutError as exc:
        future.cancel()
        raise ValueError("无法自动识别 Embedding 维度，请检查服务地址、模型和密钥后重新保存") from exc


def _probe_embedding_dim(config: Settings, deadline: float) -> int:
    """工作线程只计算候选维度，不修改任何配置或索引。"""
    import httpx

    try:
        # SDK 平台探测和 asyncio 退出时等待 DNS 线程均可能拖长保存，直接使用兼容协议。
        # 多种环境代理会重复加载证书；共享一次构造的 TLS 上下文，保留代理和自定义 CA 行为。
        tls_context = _probe_ssl_context()
        with httpx.Client(base_url=config.embedding_base_url.rstrip("/") + "/", timeout=_probe_timeout,
                          verify=tls_context) as client:
            if time.monotonic() >= deadline:
                raise ValueError("Embedding 维度探测已超时，请重新保存")
            with client.stream(
                "POST", "embeddings", headers={"Authorization": f"Bearer {config.embedding_api_key}"},
                json={"model": config.embedding_model, "input": ["EasyShare embedding dimension probe"],
                      "encoding_format": "float"},
            ) as response:
                response.raise_for_status()
                body = bytearray()
                for chunk in response.iter_bytes():
                    if time.monotonic() >= deadline:
                        raise ValueError("Embedding 维度探测已超时，请重新保存")
                    if len(body) + len(chunk) > _probe_max_bytes:
                        raise ValueError("Embedding 探测响应超过 4MiB，请检查模型服务")
                    body.extend(chunk)
                data = json.loads(body)["data"]
        if not isinstance(data, list) or len(data) != 1 or data[0]["index"] != 0:
            raise ValueError("Embedding 探测应返回一个向量")
        vector = data[0]["embedding"]
        if not isinstance(vector, list) or not 1 <= len(vector) <= 65536 or any(
            isinstance(value, bool) or not isinstance(value, (float, int)) or not math.isfinite(value)
            for value in vector
        ):
            raise ValueError("Embedding 探测返回了无效的向量")
        return len(vector)
    except (httpx.HTTPError, OSError, json.JSONDecodeError, KeyError, TypeError, OverflowError) as exc:
        # 不把服务响应或请求头拼入错误，避免泄露模型密钥。
        raise ValueError("无法自动识别 Embedding 维度，请检查服务地址、模型和密钥后重新保存") from exc


class Embedder(ABC):
    dim: int

    @abstractmethod
    def embed(self, texts: list[str]) -> list[list[float]]:
        ...


class OpenAIEmbedder(Embedder):
    def __init__(self, base_url: str, api_key: str, model: str, dim: int) -> None:
        from openai import OpenAI

        self.dim = dim
        self.model = model
        self.client = OpenAI(base_url=base_url, api_key=api_key)

    def embed(self, texts: list[str]) -> list[list[float]]:
        resp = self.client.embeddings.create(model=self.model, input=texts)
        vectors = [d.embedding for d in sorted(resp.data, key=lambda item: item.index)]
        if len(vectors) != len(texts) or any(len(vector) != self.dim for vector in vectors):
            raise ValueError("Embedding 返回的向量数量或维度与当前索引不符")
        return vectors


class HashEmbedder(Embedder):
    """占位嵌入：字符 n-gram 哈希生成确定性向量，仅用于在没有 embedding 服务时
    跑通整条管线，不具备语义检索能力。配置真实 embedding 后应自动替换。"""

    def __init__(self, dim: int) -> None:
        self.dim = dim

    def embed(self, texts: list[str]) -> list[list[float]]:
        return [self._one(t) for t in texts]

    def _one(self, text: str) -> list[float]:
        vec = [0.0] * self.dim
        if not text:
            return vec
        for i in range(max(1, len(text) - 2)):
            token = text[i : i + 3]
            h = int(hashlib.md5(token.encode("utf-8")).hexdigest(), 16)
            vec[h % self.dim] += 1.0
        norm = math.sqrt(sum(v * v for v in vec)) or 1.0
        return [v / norm for v in vec]


def build_embedder(config: Settings = settings) -> Embedder:
    if config.embedding_api_key and config.embedding_base_url and config.embedding_model:
        logger.info("使用 OpenAI 兼容 embedding: %s", config.embedding_model)
        return OpenAIEmbedder(
            config.embedding_base_url,
            config.embedding_api_key,
            config.embedding_model,
            config.embedding_dim,
        )
    logger.warning("未配置 embedding 服务，退回 HashEmbedder（仅跑通管线，无语义能力）")
    return HashEmbedder(config.embedding_dim)
