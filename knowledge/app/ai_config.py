"""AI 能力运行时配置：控制面（RuoYi sys_config）下发的覆盖层。

优先级：runtime overlay（data/runtime_config.json，控制面下发）> .env 默认值。
知识服务重启后 overlay 仍在（数据目录持久化）；控制面保存时同步推送到
PUT /admin/ai-config（X-Service-Secret 头），推送失败由控制面提示重存。

LLM、Embedding、Rerank 的服务商地址、模型与密钥均可管理；Embedding
空间变化由服务容器在写入前校验，不能与既有向量混用。
"""
from __future__ import annotations

import json
import logging
import threading
from pathlib import Path

from app.config import Settings

logger = logging.getLogger(__name__)

# 允许通过管理端覆盖的字段白名单（Settings 字段名）
OVERRIDABLE_FIELDS = (
    "llm_base_url",
    "llm_model",
    "llm_api_key",
    "embedding_base_url",
    "embedding_model",
    "embedding_api_key",
    "embedding_dim",
    "rerank_base_url",
    "rerank_model",
    "rerank_api_key",
    "asr_enabled",
    "asr_speaker_enabled",
)


class AiConfigStore:
    """runtime overlay 的读写；原子落盘。"""

    def __init__(self, path: str | Path) -> None:
        self._path = Path(path)
        self._lock = threading.Lock()

    def load(self) -> dict:
        try:
            data = json.loads(self._path.read_text(encoding="utf-8"))
        except FileNotFoundError:
            return {}
        except (json.JSONDecodeError, OSError):
            logger.warning("运行时 AI 配置损坏，忽略: %s", self._path)
            return {}
        return {key: data[key] for key in OVERRIDABLE_FIELDS if key in data}

    def save(self, overlay: dict) -> dict:
        clean = {key: overlay[key] for key in OVERRIDABLE_FIELDS if key in overlay}
        with self._lock:
            self._path.parent.mkdir(parents=True, exist_ok=True)
            temporary = self._path.with_suffix(".json.tmp")
            temporary.write_text(json.dumps(clean, ensure_ascii=False, indent=2), encoding="utf-8")
            temporary.replace(self._path)
        return clean


def apply_overlay(settings: Settings, overlay: dict) -> Settings:
    """把 overlay 合并进 Settings，返回新实例（原实例不动）。

    空串/None 字段视为「清除覆盖」回退 .env 值——由 store.load 时不写入
    空值保证；这里的 update 只接受白名单内的非空值与布尔值。
    """
    updates = {
        key: value
        for key, value in overlay.items()
        if key in OVERRIDABLE_FIELDS and value is not None and value != ""
    }
    if not updates:
        return settings
    return Settings(_env_file=None, **(settings.model_dump() | updates))


def masked_key(key: str) -> str:
    """密钥掩码展示：只露末 4 位。"""
    if not key:
        return ""
    return "****" + key[-4:] if len(key) > 8 else "****"


def normalize_overlay(raw: dict) -> tuple[dict, list[str]]:
    """校验控制面下发的配置体，返回 (干净 overlay, 错误列表)。

    语义：字符串字段空串=清除覆盖（回退 .env）；llm_api_key 空串=保持现有
    覆盖不变（密钥不走清空语义，防误触丢钥），由调用方在合并旧值后传入。
    """
    errors: list[str] = []
    clean: dict = {}
    from urllib.parse import urlsplit

    for capability in ("llm", "embedding", "rerank"):
        for suffix in ("base_url", "model", "api_key"):
            field = f"{capability}_{suffix}"
            if field not in raw:
                continue
            value = (raw[field] or "").strip()
            if suffix == "base_url" and value:
                url = urlsplit(value)
                if url.scheme not in {"http", "https"} or not url.hostname or url.username or url.password:
                    errors.append(f"{capability} 服务地址必须是无内嵌凭据的 HTTP(S) 地址")
                    continue
            # 所有密钥留空都保留当前值，不能作为清除指令。
            if suffix != "api_key" or value:
                clean[field] = value
    if raw.get("embedding_dim") is not None:
        dim = raw["embedding_dim"]
        if isinstance(dim, bool) or not isinstance(dim, int) or not 1 <= dim <= 65536:
            errors.append("Embedding 向量维度必须是 1 到 65536 的整数")
        else:
            clean["embedding_dim"] = dim
    for field in ("asr_enabled", "asr_speaker_enabled"):
        if field in raw and raw[field] is not None:
            clean[field] = bool(raw[field])
    return clean, errors
