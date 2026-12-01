"""知识服务 SQLite 连接与事务初始化的唯一权威实现。

统一确保父目录创建、Row 工厂、WAL 模式（文件库）和 busy_timeout，
并通过上下文管理器保证短连接提交/回滚后确定关闭，避免句柄泄漏。
"""
from __future__ import annotations

from contextlib import contextmanager
from pathlib import Path
import sqlite3
from typing import Iterator


def open_sqlite(path: str, *, busy_timeout_ms: int = 5000) -> sqlite3.Connection:
    """打开并初始化 SQLite 连接（文件库自动启用 WAL 与锁等待）。"""
    if path != ":memory:":
        Path(path).parent.mkdir(parents=True, exist_ok=True)
    conn = sqlite3.connect(path, check_same_thread=False)
    conn.row_factory = sqlite3.Row
    if path != ":memory:":
        conn.execute("PRAGMA journal_mode=WAL")
    conn.execute(f"PRAGMA busy_timeout={int(busy_timeout_ms)}")
    return conn


@contextmanager
def sqlite_transaction(path: str, *, busy_timeout_ms: int = 5000) -> Iterator[sqlite3.Connection]:
    """在单次事务中打开 SQLite 连接，退出时提交/回滚并关闭连接。"""
    conn = open_sqlite(path, busy_timeout_ms=busy_timeout_ms)
    try:
        with conn:
            yield conn
    finally:
        conn.close()
