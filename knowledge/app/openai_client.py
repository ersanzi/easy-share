"""OpenAI 兼容客户端的统一构造工厂。

收口 embedder、reranker、contextual、generator、multi_hop 五处重复构造，
后续调整默认超时或代理策略（如 trust_env）只需修改这一处。
"""
from __future__ import annotations

from typing import Any


def build_openai_client(*, base_url: str, api_key: str) -> Any:
    """延迟导入并构造 OpenAI SDK 客户端（未启用 LLM/Embedding 时保持零依赖开销）。"""
    from openai import OpenAI

    return OpenAI(base_url=base_url, api_key=api_key)
